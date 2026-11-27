package evm

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

func publicHoldingsFixture(owner, contract string) string {
	return `<html><div id="ContentPlaceHolder1_divTokenHolding"><h4>Token Holdings</h4><div id="ContentPlaceHolder1_tokenbalance"><div id="availableBalance"><a class="nav-link" href="/token/` + contract + `?a=` + owner + `">UNTRUSTED SYMBOL AND AMOUNT</a></div></div></div></html>`
}

func mainnetDiscoveryNode(t *testing.T, status int, body string) (*nodeFixture, model.Account, *int) {
	t.Helper()
	metadata, _ := importedNode(t)
	f := fakeNode(t, "base-mainnet")
	f.intercept = metadata.intercept
	account, err := f.a.Derive(syntheticSeed(), 0, "base-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	requests := new(int)
	transport := f.a.HTTPClient.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	f.a.HTTPClient.Transport = discoveryTransport(func(request *http.Request) (*http.Response, error) {
		if request.URL.Host != "base.blockscout.com" && request.URL.Host != "basescan.org" {
			return transport.RoundTrip(request)
		}
		*requests++
		if request.Method != "GET" || request.Body != nil || request.URL.RawQuery != "" || request.Header.Get("Authorization") != "" || request.Header.Get("Cookie") != "" {
			t.Error("candidate index leaked authority, cookies or a caller-selected query")
		}
		code, raw := 403, "PRIVATE-INDEXER-ERROR"
		if request.URL.Host == "basescan.org" {
			if request.URL.Path != "/address/"+strings.ToLower(account.Address) {
				t.Error("public fallback lost exact owner binding")
			}
			code, raw = status, strings.ReplaceAll(body, "OWNER", account.Address)
		} else if request.URL.Path != "/api/v2/addresses/"+account.Address+"/token-balances" {
			t.Error("indexer lost exact owner binding")
		}
		return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(raw)), Request: request}, nil
	})
	return f, account, requests
}

func TestBaseDiscoveryPublicHoldingsFallbackChecksRPCAndRemainsPartial(t *testing.T) {
	contract := importedTokenFixture().Asset.Contract
	f, account, requests := mainnetDiscoveryNode(t, 200, publicHoldingsFixture("OWNER", contract))
	jar, _ := cookiejar.New(nil)
	for _, host := range []string{"https://base.blockscout.com", "https://basescan.org"} {
		u, _ := url.Parse(host)
		jar.SetCookies(u, []*http.Cookie{{Name: "private-session-canary", Value: "not-for-indexes"}})
	}
	f.a.HTTPClient.Jar = jar
	result, err := f.a.DiscoverTokens(context.Background(), account)
	if err != nil || *requests != 2 || result.Source != "basescan-holdings" || !result.Limited || result.IndexerError != "PROVIDER_ACCESS_DENIED" || len(result.Items) != 1 || result.Items[0].Token.Asset.Symbol != "TEST" || result.Items[0].Balance.Atomic != "1000000000000000000000000" {
		t.Fatal("public holdings did not yield an independent partial RPC observation", err, result)
	}
	if len(f.a.tokens) != 0 || f.sent != "" || f.calls["eth_getLogs"] != 0 || f.calls["eth_getBlockByNumber"] != 1 {
		t.Fatal("fallback installed authority, scanned unrelated logs or mixed head blocks")
	}
	plan := fixturePlan(t, f.a, account.Network)
	plan.Asset = result.Items[0].Token.Asset.ID
	plan.ID = planID(plan)
	if f.a.ValidatePlan(plan) == nil {
		t.Fatal("unapproved public candidate could spend")
	}
	// A changed runtime or failed balance must never become the HTML's amount.
	f.rpcError = "eth_call"
	result, err = f.a.DiscoverTokens(context.Background(), account)
	if err != nil || !result.Limited || len(result.Items) != 0 || result.Unavailable != 1 {
		t.Fatal("unverified public candidate became a balance", err, result)
	}
}

func TestBaseDiscoveryPublicHoldingsParserOwnsItsContainerAndExactAddress(t *testing.T) {
	owner := "0x1111111111111111111111111111111111111111"
	contract := importedTokenFixture().Asset.Contract
	valid := publicHoldingsFixture(owner, contract)
	for _, scenario := range []struct {
		name, body string
		want       bool
	}{
		{"valid", valid, true},
		{"outside widget", `<a href="/token/` + contract + `?a=` + owner + `">outside</a>`, false},
		{"foreign owner", strings.ReplaceAll(valid, owner, "0x2222222222222222222222222222222222222222"), false},
		{"missing owner", strings.ReplaceAll(valid, "?a="+owner, ""), false},
		{"extra query", strings.ReplaceAll(valid, "?a="+owner, "?a="+owner+"&extra=1"), false},
		{"duplicate owner", strings.ReplaceAll(valid, "?a="+owner, "?a="+owner+"&a="+owner), false},
		{"absolute link", strings.ReplaceAll(valid, "/token/", "https://untrusted.invalid/token/"), false},
		{"bad contract", strings.ReplaceAll(valid, contract, "0xinvalid"), false},
		{"duplicate container", valid + valid, false},
		{"unclosed container", strings.ReplaceAll(valid, "</div>", ""), false},
		{"challenge", `<html>Access denied; no inventory available</html>`, false},
		{"empty", `<div id="ContentPlaceHolder1_tokenbalance"></div>`, false},
		{"oversized", strings.Repeat(" ", (2<<20)+1), false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			contracts, err := publicBaseTokenContracts([]byte(scenario.body), owner)
			if (err == nil) != scenario.want || scenario.want && (len(contracts) != 1 || contracts[0] != contract) {
				t.Fatal("unbound/challenge inventory accepted or valid owner rejected", err, contracts)
			}
		})
	}
	entries := ""
	for index := 1; index <= 257; index++ {
		entries += fmt.Sprintf(`<a href="/token/0x%040x?a=%s">x</a>`, index, owner)
	}
	if _, err := publicBaseTokenContracts([]byte(`<div id="ContentPlaceHolder1_tokenbalance">`+entries+`</div>`), owner); err == nil {
		t.Fatal("public candidate count was unbounded")
	}
}

func discoveryLog(account model.Account, contract string) map[string]any {
	return map[string]any{"address": contract, "topics": []string{crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")).Hex(), common.BytesToHash(common.HexToAddress(account.Address).Bytes()).Hex(), common.BytesToHash(common.HexToAddress("0x2222222222222222222222222222222222222222").Bytes()).Hex()}, "data": "0x" + strings.Repeat("0", 63) + "1", "blockNumber": "0x10", "blockHash": "0x" + strings.Repeat("a", 64), "transactionHash": "0x" + strings.Repeat("b", 64), "logIndex": "0x0", "removed": false}
}

func TestBaseDiscoveryRecentTransfersFallbackIsBoundedOwnedAndRPCVerified(t *testing.T) {
	for _, mode := range []string{"valid", "empty", "foreign", "wrong event", "future block", "removed", "malformed", "too many", "unsupported RPC"} {
		t.Run(mode, func(t *testing.T) {
			f, account, requests := mainnetDiscoveryNode(t, 403, "PRIVATE-PUBLIC-INDEX-ERROR")
			original := f.intercept
			if mode == "unsupported RPC" {
				f.rpcError = "eth_getLogs"
			}
			f.intercept = func(method string, args []json.RawMessage) (any, bool) {
				if method != "eth_getLogs" {
					return original(method, args)
				}
				var filter map[string]any
				if len(args) != 1 || json.Unmarshal(args[0], &filter) != nil || len(filter) != 3 || filter["fromBlock"] != "0x0" || filter["toBlock"] != "0x10" {
					t.Error("recent discovery expanded scope or included transaction authority")
				}
				topics := filter["topics"].([]any)
				if len(topics) == 3 || mode == "empty" {
					return []any{}, true
				}
				log := discoveryLog(account, importedTokenFixture().Asset.Contract)
				switch mode {
				case "foreign":
					log["topics"] = []string{crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")).Hex(), "0x" + strings.Repeat("0", 24) + strings.Repeat("3", 40), "0x" + strings.Repeat("0", 24) + strings.Repeat("4", 40)}
				case "wrong event":
					log["topics"].([]string)[0] = "0x" + strings.Repeat("f", 64)
				case "future block":
					log["blockNumber"] = "0x11"
				case "removed":
					log["removed"] = true
				case "malformed":
					log["data"] = "0x"
				case "too many":
					logs := make([]any, 257)
					for index := range logs {
						logs[index] = log
					}
					return logs, true
				}
				return []any{log}, true
			}
			result, err := f.a.DiscoverTokens(context.Background(), account)
			if mode != "valid" && mode != "empty" && mode != "removed" {
				if err == nil || len(result.Items) != 0 || ipc.PublicErrorCode(err) != "PROVIDER_ACCESS_DENIED" {
					t.Fatal("unavailable/foreign scan became inventory", err, result)
				}
				return
			}
			want := 0
			if mode == "valid" {
				want = 1
			}
			if err != nil || len(result.Items) != want || !result.Limited || result.Source != "rpc-recent-transfers" || result.RecentBlocks != 17 || result.IndexerError != "PROVIDER_ACCESS_DENIED" || *requests != 2 || f.calls["eth_getLogs"] != 2 || f.calls["eth_getBlockByNumber"] != 1 || len(f.a.tokens) != 0 || f.sent != "" {
				t.Fatal("bounded recent partial discovery failed", err, result)
			}
		})
	}
}

func TestBaseDiscoveryIndexerFailuresKeepExactSafeClassifications(t *testing.T) {
	for _, test := range []struct {
		status int
		code   string
	}{{401, "PROVIDER_AUTHENTICATION_FAILED"}, {403, "PROVIDER_ACCESS_DENIED"}, {429, "PROVIDER_RATE_LIMITED"}, {503, "PROVIDER_UNAVAILABLE"}, {302, "PROVIDER_REDIRECT_DENIED"}, {200, "PROVIDER_INVALID_RESPONSE"}} {
		f, account, _ := discoveryNode(t, "PRIVATE-BODY", test.status, false)
		if _, err := f.a.DiscoverTokens(context.Background(), account); ipc.PublicErrorCode(err) != test.code {
			t.Fatal("discovery lost its safe provider failure category", test.status, err)
		}
	}
}

func TestBaseDiscoveryPublicHoldingsRejectsUnavailableAndUnboundedPages(t *testing.T) {
	for _, scenario := range []struct {
		status     int
		body, code string
	}{
		{403, "PRIVATE-body", "PROVIDER_ACCESS_DENIED"},
		{302, "", "PROVIDER_REDIRECT_DENIED"},
		{200, "<html>PRIVATE-challenge</html>", "PROVIDER_INVALID_RESPONSE"},
		{200, strings.Repeat(" ", (2<<20)+1), "PROVIDER_INVALID_RESPONSE"},
	} {
		f, account, requests := mainnetDiscoveryNode(t, scenario.status, scenario.body)
		if contracts, err := f.a.publicBaseTokenCandidates(context.Background(), account); ipc.PublicErrorCode(err) != scenario.code || len(contracts) != 0 || *requests != 1 || len(f.calls) != 0 {
			t.Fatal("failed public page became inventory or unbounded follow-up", err)
		}
	}
}

func TestBaseDiscoveryRecentTransfersNeverExpandsPastItsRecentBlockBudget(t *testing.T) {
	f, account, _ := mainnetDiscoveryNode(t, 403, "")
	original := f.intercept
	f.intercept = func(method string, args []json.RawMessage) (any, bool) {
		if method == "eth_getBlockByNumber" {
			return map[string]string{"number": "0x10000", "hash": "0x" + strings.Repeat("a", 64), "timestamp": fmt.Sprintf("0x%x", time.Now().Unix()), "baseFeePerGas": "0x1"}, true
		}
		if method == "eth_getLogs" {
			var filter map[string]any
			_ = json.Unmarshal(args[0], &filter)
			if filter["fromBlock"] != "0xf801" || filter["toBlock"] != "0x10000" {
				t.Error("recent discovery exceeded its 2048-block window", filter)
			}
			return []any{}, true
		}
		return original(method, args)
	}
	result, err := f.a.DiscoverTokens(context.Background(), account)
	if err != nil || !result.Limited || result.Source != "rpc-recent-transfers" || result.RecentBlocks != MaxTokenDiscoveryRecentBlocks || len(result.Items) != 0 || f.calls["eth_getLogs"] != 2 {
		t.Fatal("bounded empty recent scan claimed full inventory", err, result)
	}
}

package near

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"localwallet/internal/model"
)

type incomingArchiveTransport struct {
	base     http.RoundTripper
	local    *url.URL
	seen     map[string]int
	scenario string
}

// Fixed public endpoint names exercise the reviewed archive selection; all
// requests go to the disposable RPC fixture, never the public network.
func (a incomingArchiveTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	host := req.URL.Hostname()
	if host != "rpc.testnet.near.org" && host != "archival-rpc.testnet.fastnear.com" && host != "127.0.0.1" {
		return nil, fmt.Errorf("unexpected test RPC host")
	}
	copy := req.Clone(req.Context())
	if host != "127.0.0.1" {
		copy.URL.Scheme, copy.URL.Host, copy.Host = a.local.Scheme, a.local.Host, a.local.Host
	}
	method := ""
	if req.Method == http.MethodPost && req.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(req.Body, 1<<20))
		if err != nil {
			return nil, err
		}
		var request struct {
			Method string `json:"method"`
		}
		if json.Unmarshal(raw, &request) != nil {
			return nil, fmt.Errorf("malformed test RPC request")
		}
		method = request.Method
		copy.Body = io.NopCloser(bytes.NewReader(raw))
	}
	a.seen[host+"/"+method]++
	response, err := a.base.RoundTrip(copy)
	if err != nil {
		return response, err
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	response.Body.Close()
	if err != nil {
		return nil, err
	}
	var envelope map[string]any
	if json.Unmarshal(raw, &envelope) != nil {
		return nil, fmt.Errorf("malformed test RPC response")
	}
	if result, ok := envelope["result"].(map[string]any); ok {
		if a.scenario == "archive-network" && host == "archival-rpc.testnet.fastnear.com" && method == "status" {
			result["chain_id"] = "mainnet"
		}
		if a.scenario == "archive-anchor" && host == "archival-rpc.testnet.fastnear.com" && method == "block" {
			result["header"].(map[string]any)["hash"] = historyHash(99)
		}
		if a.scenario == "source-state" && host == "rpc.testnet.near.org" && method == "query" {
			result["block_hash"] = "invalid-state-anchor"
		}
	}
	raw, _ = json.Marshal(envelope)
	response.Body, response.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	return response, nil
}

func TestNEARIncomingArchiveChecksNetworkAndFrozenStateBeforeCrediting(t *testing.T) {
	for _, scenario := range []string{"valid", "archive-network", "archive-anchor", "source-state", "invalid-owned-address", "invalid-hash", "index-unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			f := newHistoricalFixture(t, false)
			local, err := url.Parse(f.adapter.endpoints[f.account.Network])
			if err != nil {
				t.Fatal(err)
			}
			transport := &http.Transport{Proxy: nil}
			defer transport.CloseIdleConnections()
			seen := map[string]int{}
			f.adapter.client.HTTP.Transport = incomingArchiveTransport{base: transport, local: local, seen: seen, scenario: scenario}
			f.adapter.endpoints[f.account.Network] = "https://rpc.testnet.near.org"
			asset := model.Asset{ID: f.account.Network + ":native", Symbol: "NEAR", Decimals: 24}
			hash := historyHash(1)
			if scenario == "invalid-owned-address" {
				f.account.Address = "INVALID"
			}
			if scenario == "invalid-hash" {
				hash = "not-base58"
			}
			if scenario == "index-unavailable" {
				f.index = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }
			}
			receipt, err := f.adapter.VerifyIncoming(context.Background(), f.account, asset, hash)
			if scenario == "valid" {
				if err != nil || receipt.State != "CONFIRMED" || receipt.Identity != hash || len(receipt.Transfers) != 1 || receipt.Transfers[0].Atomic != "10001" || seen["rpc.testnet.near.org/status"] == 0 || seen["archival-rpc.testnet.fastnear.com/status"] == 0 || seen["archival-rpc.testnet.fastnear.com/tx"] != 1 {
					t.Fatal("exact archived credit was not checked against both selected ledgers", receipt, err, seen)
				}
			} else if err == nil || receipt.State == "CONFIRMED" {
				t.Fatal("unavailable or mismatched archive/source evidence confirmed a payout", scenario, receipt, err)
			}
			for key := range seen {
				if strings.Contains(key, "broadcast") {
					t.Fatal("incoming archive lookup submitted a payment")
				}
			}
		})
	}
}

func TestNEARIncomingFailedFinalExecutionIsNotAPayout(t *testing.T) {
	f := newHistoricalFixture(t, false)
	f.mutate = func(method string, result map[string]any) {
		if method == "tx" {
			failure := map[string]any{"Failure": map[string]any{"ActionError": "insufficient balance"}}
			result["status"] = failure
			result["receipts_outcome"].([]any)[0].(map[string]any)["outcome"].(map[string]any)["status"] = failure
		}
	}
	asset := model.Asset{ID: f.account.Network + ":native", Symbol: "NEAR", Decimals: 24}
	r, err := f.adapter.VerifyIncoming(context.Background(), f.account, asset, historyHash(1))
	if err != nil || r.State != "UNKNOWN" || len(r.Transfers) != 0 {
		t.Fatal("a final failed attempt supplied spendable received funds", r, err)
	}
}

func TestNEARIncomingTokenCreditExcludesSameTransactionNativeDebit(t *testing.T) {
	f := newHistoricalFixture(t, true)
	f.signer = f.account.Address
	f.index = func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"transaction_hash": historyHash(41), "signer_account_id": f.account.Address}})
	}
	f.mutate = func(method string, value map[string]any) {
		if method == "tx" {
			tx := value["transaction"].(map[string]any)
			tx["signer_id"] = f.account.Address
			tx["actions"].([]any)[0].(map[string]any)["FunctionCall"].(map[string]any)["deposit"] = "77"
		}
		if method == "EXPERIMENTAL_receipt" {
			action := value["receipt"].(map[string]any)["Action"].(map[string]any)
			action["signer_id"] = f.account.Address
			if value["receipt_id"] == historyHash(141) {
				value["predecessor_id"] = f.account.Address
				action["actions"].([]any)[0].(map[string]any)["FunctionCall"].(map[string]any)["deposit"] = "77"
			}
		}
	}
	asset := tokenPolicy("token.testnet", 6).Asset
	r, err := f.adapter.VerifyIncoming(context.Background(), f.account, asset, historyHash(41))
	if err != nil || r.State != "CONFIRMED" || len(r.Transfers) != 1 || r.Transfers[0].Asset != asset || r.Transfers[0].Atomic != "1041" {
		t.Fatal("native debit changed the exact same-transaction token credit", r, err)
	}
}

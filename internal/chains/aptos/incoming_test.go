package aptos

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aptos-labs/aptos-go-sdk/bcs"
	"localwallet/internal/intents"
	"localwallet/internal/model"
)

func TestAPTIncomingExactGoSignedBCSAndOwnedCommittedOutput(t *testing.T) {
	a := New()
	plan := fixturePlan(t, a)
	target, err := a.Derive(seed(), 1, plan.Account.Network)
	if err != nil {
		t.Fatal(err)
	}
	plan.Recipient = target.Address
	var payload Payload
	if err := json.Unmarshal(plan.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	raw, err := raw(plan, payload)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := bcs.Serialize(raw)
	if err != nil {
		t.Fatal(err)
	}
	payload.Raw = hex.EncodeToString(wire)
	plan.Payload, _ = json.Marshal(payload)
	signed, err := a.Sign(seed(), plan)
	if err != nil || a.verify(plan, signed) != nil || len(signed.Bytes) == 0 {
		t.Fatal("exact BCS signed payment", err)
	}
	reads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method != http.MethodGet {
			t.Error("incoming read attempted to submit", req.Method)
			w.WriteHeader(405)
			return
		}
		var result any
		switch req.URL.Path {
		case "/":
			result = map[string]any{"chain_id": 2, "ledger_version": "123", "ledger_timestamp": fmt.Sprint(time.Now().UnixMicro())}
		case "/accounts/" + target.Address:
			result = map[string]any{"sequence_number": "0", "authentication_key": target.Address}
		case "/transactions/by_hash/" + signed.Identity:
			reads++
			result = map[string]any{"type": "user_transaction", "hash": signed.Identity, "version": "122", "sender": plan.Account.Address, "sequence_number": plan.Nonce, "success": true, "timestamp": "1700000000123456", "payload": map[string]any{"type": "entry_function_payload", "function": "0x1::aptos_account::transfer", "type_arguments": []string{}, "arguments": []any{plan.Recipient, plan.Amount}}}
		default:
			t.Error("unexpected known-hash request", req.URL)
			w.WriteHeader(400)
			return
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(server.Close)
	if err := a.SetEndpoint(target.Network, server.URL); err != nil {
		t.Fatal(err)
	}
	if r, err := a.Reconcile(context.Background(), plan, signed); err != nil || r.State != "CONFIRMED" || r.Identity != signed.Identity {
		t.Fatal("original BCS payment reconciliation", r, err)
	}
	asset := model.Asset{ID: target.Network + ":native", Symbol: "APT", Decimals: 8}
	r, err := a.VerifyIncoming(context.Background(), target, asset, signed.Identity)
	if err != nil || r.State != "CONFIRMED" || r.Identity != signed.Identity || len(r.Transfers) != 1 || r.Transfers[0].Atomic != plan.Amount || r.Transfers[0].Destination != target.Address || reads != 2 {
		t.Fatal("exact owned committed BCS transfer effects", r, err, reads)
	}
}

func aptIncomingFixture(t *testing.T, mode string, edit func(map[string]any)) (*accountHistoryFixture, string, *int) {
	t.Helper()
	f := newAccountHistoryFixture(t, mode)
	baseTransport := f.adapter.client.HTTP.Transport
	hash := "0x" + fmt.Sprintf("%064x", 44)
	reads := new(int)
	f.adapter.client.HTTP.Transport = historyRoundTripper(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.Path, "/transactions/by_hash/") {
			*reads++
			if req.Method != http.MethodGet || req.URL.Path != "/v1/transactions/by_hash/"+hash {
				t.Error("exact incoming lookup changed", req.Method, req.URL)
			}
			if strings.HasPrefix(mode, "archive") && req.URL.Host != "archive.mainnet.aptoslabs.com" {
				return &http.Response{StatusCode: 410, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
			}
			if mode == "not-found" {
				return &http.Response{StatusCode: 404, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
			}
			tx := f.transaction(44)
			if edit != nil {
				edit(tx)
			}
			raw, _ := json.Marshal(tx)
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw))), Request: req}, nil
		}
		return baseTransport.RoundTrip(req)
	})
	return f, hash, reads
}

func TestAPTIncomingKnownHashFinalityAssetAndExactLedgerBounds(t *testing.T) {
	for _, mode := range []string{"exact-native", "events", "archive", "rest-chain", "authority", "archive-chain", "archive-behind", "archive-stale", "archive-http", "not-found", "bad-rest-hash", "missing-timestamp", "future-timestamp", "no-success", "pending", "failed", "uninterpreted", "future-ledger-version", "foreign-owner", "wrong-precision", "foreign-contract"} {
		t.Run(mode, func(t *testing.T) {
			f, hash, reads := aptIncomingFixture(t, mode, func(tx map[string]any) {
				if mode == "future-ledger-version" {
					tx["version"] = "9000001"
				}
				if mode == "foreign-owner" {
					tx["payload"].(map[string]any)["arguments"] = []any{"0xa", "123456789"}
				}
			})
			asset := model.Asset{ID: "aptos-mainnet:native", Symbol: "APT", Decimals: 8}
			if mode == "wrong-precision" {
				asset.Decimals = 6
			}
			if mode == "foreign-contract" {
				asset.Contract = "0xbeef::coin::APT"
			}
			r, err := f.adapter.VerifyIncoming(context.Background(), f.account, asset, hash)
			positive := mode == "exact-native" || mode == "events" || mode == "archive"
			if positive {
				minimum := "123456789"
				if mode == "events" {
					minimum = "456789"
				}
				if err != nil || !intents.ReceiptMatches(r, hash, f.account, asset, minimum, 1699999999) {
					t.Fatal("exact committed APT incoming evidence was lost", r, err)
				}
				if intents.ReceiptMatches(r, hash, f.account, asset, strconv.FormatInt(func() int64 {
					if mode == "events" {
						return 456790
					}
					return 123456790
				}(), 10), 1699999999) {
					t.Fatal("APT credit exceeded its checked effect amount")
				}
			} else if err == nil && intents.ReceiptMatches(r, hash, f.account, asset, "1", 1699999999) {
				t.Fatal("unfinal, foreign or out-of-ledger effects established delivery", r)
			}
			if f.queries != 0 || len(f.reads) != 0 || *reads > 2 {
				t.Fatal("known hash relied on a history index/window or unbounded retry", f.queries, f.reads, *reads)
			}
		})
	}
}

func TestAPTIncomingLocalArchiveFailureDoesNotContactPublicNetworks(t *testing.T) {
	a := New()
	account, _ := a.Derive(seed(), 0, "aptos-localnet")
	hash := "0x" + strings.Repeat("1", 64)
	requests := 0
	a.client.HTTP.Transport = historyRoundTripper(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.URL.Host != "127.0.0.1:8080" {
			t.Error("local incoming read contacted a public chain", req.URL.Host)
		}
		status := 200
		var body string
		switch req.URL.Path {
		case "/v1":
			body = fmt.Sprintf(`{"chain_id":4,"ledger_version":"123","ledger_timestamp":"%d"}`, time.Now().UnixMicro())
		case "/v1/accounts/" + account.Address:
			body = fmt.Sprintf(`{"sequence_number":"0","authentication_key":%q}`, account.Address)
		default:
			status, body = 410, `{}`
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})
	r, err := a.VerifyIncoming(context.Background(), account, model.Asset{ID: "aptos-localnet:native", Symbol: "APT", Decimals: 8}, hash)
	if err == nil || r.State == "CONFIRMED" || requests != 3 {
		t.Fatal("local archival absence escaped its selected chain", r, err, requests)
	}
}

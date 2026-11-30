package aptos

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/chains/chainutil"
)

func TestReconcileAbsentOriginalRemainsUnknownUntilCheckedCommit(t *testing.T) {
	for _, success := range []bool{true, false} {
		t.Run(strconv.FormatBool(success), func(t *testing.T) {
			a := New()
			plan := fixturePlan(t, a)
			signed, err := a.Sign(seed(), plan)
			if err != nil {
				t.Fatal(err)
			}
			var reads, posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet {
					posts.Add(1)
					t.Error("reconciliation attempted a transaction submission", r.Method)
					w.WriteHeader(http.StatusMethodNotAllowed)
					return
				}
				if r.URL.Path == "/" {
					_ = json.NewEncoder(w).Encode(map[string]any{"chain_id": 2, "ledger_version": "123", "ledger_timestamp": strconv.FormatInt(time.Now().UnixMicro(), 10)})
					return
				}
				if r.URL.Path != "/transactions/by_hash/"+signed.Identity {
					t.Error("reconciliation changed the original signed hash", r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				switch reads.Add(1) {
				case 1, 2:
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"error_code":"transaction_not_found","message":"original not observed yet"}`))
				case 3:
					_ = json.NewEncoder(w).Encode(map[string]any{"type": "pending_transaction", "hash": signed.Identity})
				default:
					_ = json.NewEncoder(w).Encode(map[string]any{"type": "user_transaction", "hash": signed.Identity, "sender": plan.Account.Address, "sequence_number": plan.Nonce, "version": "124", "success": success})
				}
			}))
			defer server.Close()
			if err = a.SetEndpoint(plan.Account.Network, server.URL); err != nil {
				t.Fatal(err)
			}
			final := "CONFIRMED"
			if !success {
				final = "FAILED"
			}
			for _, expected := range []string{"UNKNOWN", "UNKNOWN", "SUBMITTED", final} {
				receipt, err := a.Reconcile(context.Background(), plan, signed)
				if err != nil || receipt.Identity != signed.Identity || receipt.State != expected || expected == "UNKNOWN" && receipt.Block != "" {
					t.Fatalf("original visibility gap changed its identity or invented completion: %+v, %v; wanted %s", receipt, err, expected)
				}
			}
			if reads.Load() != 4 || posts.Load() != 0 {
				t.Fatal("reconciliation changed the original request or submitted another transaction")
			}
		})
	}
}

func TestReconcileVisibilityKeepsOtherHTTPFailuresAndLedgerNotFound(t *testing.T) {
	for _, route := range []string{"ledger", "original"} {
		for _, status := range []int{400, 401, 403, 404, 410, 429, 500} {
			t.Run(route+"/"+strconv.Itoa(status), func(t *testing.T) {
				a := New()
				plan := fixturePlan(t, a)
				signed, err := a.Sign(seed(), plan)
				if err != nil {
					t.Fatal(err)
				}
				var reads, posts atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet {
						posts.Add(1)
						t.Error("read failure gained submission authority", r.Method)
					}
					if r.URL.Path == "/" && route != "ledger" {
						_ = json.NewEncoder(w).Encode(map[string]any{"chain_id": 2, "ledger_version": "123", "ledger_timestamp": strconv.FormatInt(time.Now().UnixMicro(), 10)})
						return
					}
					if r.URL.Path != "/" {
						if r.URL.Path != "/transactions/by_hash/"+signed.Identity {
							t.Error("lookup used a foreign identity", r.URL.Path)
						}
						reads.Add(1)
					}
					w.WriteHeader(status)
				}))
				defer server.Close()
				if err = a.SetEndpoint(plan.Account.Network, server.URL); err != nil {
					t.Fatal(err)
				}
				for range 3 {
					receipt, err := a.Reconcile(context.Background(), plan, signed)
					if receipt.Identity != signed.Identity || receipt.State != "UNKNOWN" || receipt.Block != "" {
						t.Fatal("failed read invented a final outcome or changed identity", receipt)
					}
					if route == "original" && status == http.StatusNotFound {
						if err != nil {
							t.Fatal("not-observed original could not remain UNKNOWN", err)
						}
					} else {
						var httpError *chainutil.HTTPError
						if !errors.As(err, &httpError) || httpError.Status != status {
							t.Fatal("unrelated HTTP failure was hidden", err)
						}
					}
				}
				if posts.Load() != 0 || route == "ledger" && reads.Load() != 0 || route == "original" && reads.Load() != 3 {
					t.Fatal("unverified ledger enabled lookup or missing receipt caused submission")
				}
			})
		}
	}
}

func TestReconcileVisibilityDoesNotBypassSignedRequestOrChainIdentity(t *testing.T) {
	for _, scenario := range []string{"signed bytes", "signed identity", "plan amount", "wrong chain", "stale ledger"} {
		t.Run(scenario, func(t *testing.T) {
			a := New()
			plan := fixturePlan(t, a)
			signed, err := a.Sign(seed(), plan)
			if err != nil {
				t.Fatal(err)
			}
			var calls, lookups atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				if r.Method != http.MethodGet || r.URL.Path != "/" {
					lookups.Add(1)
					t.Error("unverified signed request or chain enabled transaction lookup/submission", r.Method, r.URL.Path)
				}
				chain, timestamp := 2, time.Now().UnixMicro()
				if scenario == "wrong chain" {
					chain = 1
				} else if scenario == "stale ledger" {
					timestamp = time.Now().Add(-time.Hour).UnixMicro()
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"chain_id": chain, "ledger_version": "123", "ledger_timestamp": strconv.FormatInt(timestamp, 10)})
			}))
			defer server.Close()
			if err = a.SetEndpoint(plan.Account.Network, server.URL); err != nil {
				t.Fatal(err)
			}
			switch scenario {
			case "signed bytes":
				signed.Bytes = append([]byte(nil), signed.Bytes...)
				signed.Bytes[len(signed.Bytes)-1] ^= 1
			case "signed identity":
				signed.Identity += "0"
			case "plan amount":
				plan.Amount = "1"
			}
			receipt, err := a.Reconcile(context.Background(), plan, signed)
			if err == nil || receipt.State != "UNKNOWN" || receipt.Identity != signed.Identity || lookups.Load() != 0 {
				t.Fatal("invalid signed request/chain became observed or gained authority", receipt, err)
			}
			if scenario != "wrong chain" && scenario != "stale ledger" && calls.Load() != 0 {
				t.Fatal("signature failure reached the network")
			}
		})
	}
}

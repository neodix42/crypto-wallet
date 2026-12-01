package near

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"localwallet/internal/model"
)

func TestNEARIncomingKnownHashChecksFINALNativeAndNEP141ReceiptGraphs(t *testing.T) {
	for _, kind := range []string{"direct-native", "contract-native", "nep141"} {
		t.Run(kind, func(t *testing.T) {
			f := newHistoricalFixture(t, kind == "nep141")
			id, amount := byte(1), "10001"
			asset := model.Asset{ID: f.account.Network + ":native", Symbol: "NEAR", Decimals: 24}
			if kind == "contract-native" {
				id, amount = 31, "555"
			}
			if kind == "nep141" {
				id, amount, asset = 41, "1041", tokenPolicy("token.testnet", 6).Asset
			}
			r, err := f.adapter.VerifyIncoming(context.Background(), f.account, asset, historyHash(id))
			if err != nil || r.State != "CONFIRMED" || r.Identity != historyHash(id) || r.Timestamp != 1690000000 || len(r.Transfers) != 1 || r.Transfers[0].Atomic != amount || r.Transfers[0].Asset != asset || r.Transfers[0].Destination != f.account.Address {
				t.Fatal("exact FINAL transaction/receipt graph did not establish owned credit", r, err)
			}
			if len(f.requests) != 1 || f.requests[0] != "/v3/txns/"+historyHash(id) {
				t.Fatal("known hash was replaced by a limited recent address scan", f.requests)
			}
			position, err := f.adapter.historyPosition(context.Background(), f.account, "")
			if err != nil {
				t.Fatal(err)
			}
			position.Phase = "txns"
			signer, receiver := f.peers(id)
			observed, err := f.adapter.historicalTransaction(context.Background(), f.account, historyHash(id), signer, historicalCandidate{Hash: historyHash(id), Signer: signer, Receiver: receiver}, position)
			if err != nil || observed.Row.State != "OBSERVED" || !observed.VerifiedFinal {
				t.Fatal("read-only incoming capability changed the ordinary inert history state", observed, err)
			}
		})
	}
}

func TestNEARIncomingRefusesUnboundFinalityGraphAndAssetEvidence(t *testing.T) {
	for _, scenario := range []string{"index-hash", "index-signer", "index-missing", "tx-hash", "tx-signer", "not-final", "missing-child", "cyclic-child", "duplicate-child", "failed-child", "wrong-executor", "wrong-receipt", "wrong-block", "changed-runtime", "foreign-token", "wrong-precision", "foreign-owner", "unsupported-asset", "unknown-transaction", "unavailable-index"} {
		t.Run(scenario, func(t *testing.T) {
			f := newHistoricalFixture(t, true)
			asset := tokenPolicy("token.testnet", 6).Asset
			hash := historyHash(41)
			if strings.HasPrefix(scenario, "index-") {
				f.index = func(w http.ResponseWriter, req *http.Request) {
					detail := map[string]any{"transaction_hash": hash, "signer_account_id": "sender.testnet"}
					if scenario == "index-hash" {
						detail["transaction_hash"] = historyHash(42)
					}
					if scenario == "index-signer" {
						detail["signer_account_id"] = "INVALID"
					}
					if scenario == "index-missing" {
						_ = json.NewEncoder(w).Encode(map[string]any{"data": nil})
						return
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"data": detail})
				}
			}
			f.mutate = func(method string, value map[string]any) {
				if method == "tx" {
					tx := value["transaction"].(map[string]any)
					receipts := value["receipts_outcome"].([]any)
					root := receipts[0].(map[string]any)["outcome"].(map[string]any)
					child := receipts[1].(map[string]any)["outcome"].(map[string]any)
					switch scenario {
					case "tx-hash":
						tx["hash"] = historyHash(42)
					case "tx-signer":
						tx["signer_id"] = "other.testnet"
					case "not-final":
						value["final_execution_status"] = "EXECUTED"
					case "missing-child":
						root["receipt_ids"] = []string{historyHash(99)}
					case "cyclic-child":
						root["receipt_ids"] = []string{historyHash(141)}
					case "duplicate-child":
						value["receipts_outcome"] = append(receipts, receipts[1])
					case "failed-child":
						child["status"] = map[string]any{"Failure": map[string]any{"ActionError": "failed"}}
					case "wrong-executor":
						child["executor_id"] = "foreign.testnet"
					case "foreign-owner":
						child["logs"] = []string{`EVENT_JSON:{"standard":"nep141","version":"1.0.0","event":"ft_transfer","data":[{"old_owner_id":"sender.testnet","new_owner_id":"foreign.testnet","amount":"1041"}]}`}
					}
				}
				if method == "EXPERIMENTAL_receipt" && scenario == "wrong-receipt" {
					value["receipt_id"] = historyHash(99)
				}
				if method == "block" && scenario == "wrong-block" {
					value["header"].(map[string]any)["hash"] = historyHash(99)
				}
			}
			switch scenario {
			case "foreign-token":
				asset.Contract = "foreign.testnet"
			case "wrong-precision":
				asset.Decimals = 18
			case "unsupported-asset":
				asset.ID = "ethereum-mainnet:USDT"
			case "unknown-transaction":
				f.unknown = hash
			case "changed-runtime":
				policy := tokenPolicy("token.testnet", 6)
				policy.CodeHash = historyHash(99)
				var err error
				f.adapter, err = f.adapter.WithTokens([]model.NEP141Token{policy})
				if err != nil {
					t.Fatal(err)
				}
			case "unavailable-index":
				f.adapter.historyEndpoints[f.account.Network] = ""
			}
			r, err := f.adapter.VerifyIncoming(context.Background(), f.account, asset, hash)
			if r.State == "CONFIRMED" {
				t.Fatal("unbound, nonfinal or foreign evidence established a credit", r, err)
			}
		})
	}
}

func TestNEARIncomingFundingBorshUsesNativeTransferOrExactNEP141WithoutRegistration(t *testing.T) {
	for _, kind := range []string{"managed-native", "managed-nep141"} {
		t.Run(kind, func(t *testing.T) {
			var a *Adapter
			var plan model.Plan
			var rpc *tokenRPCFixture
			if kind == "managed-native" {
				a = New()
				plan = fixturePlan(t, a)
				plan.Recipient = "managed-deposit.testnet"
			} else {
				rpc = newTokenRPC(t)
				a = rpc.adapter
				transfer := rpc.transfer()
				transfer.Recipient = "managed-deposit.testnet"
				var err error
				plan, err = a.Prepare(context.Background(), rpc.account, transfer)
				if err != nil {
					t.Fatal(err)
				}
			}
			signed, err := a.Sign(seed(), plan)
			if err != nil || len(signed.Bytes) == 0 || a.verify(plan, signed) != nil {
				t.Fatal("exact signed funding Borsh", err)
			}
			var payload Payload
			if json.Unmarshal(plan.Payload, &payload) != nil {
				t.Fatal("missing interpreted funding payload")
			}
			if kind == "managed-native" {
				if payload.Token != nil || plan.Asset != plan.FeeAsset || plan.Recipient == "intents.near" || plan.Recipient == "wrap.near" {
					t.Fatal("native managed deposit became a verifier/token call", plan)
				}
			} else {
				if payload.Token == nil || payload.Token.Method != "ft_transfer" || payload.Token.Deposit != "1" || plan.Asset == plan.FeeAsset || IsTokenRegistrationPlan(plan) || !strings.Contains(payload.Token.Args, `"receiver_id":"managed-deposit.testnet"`) {
					t.Fatal("NEP-141 funding changed native attachment, method or exact deposit", plan)
				}
				rpc.plan, rpc.identity = plan, signed.Identity
				if r, err := a.Submit(context.Background(), plan, signed); err != nil || r.State != "CONFIRMED" {
					t.Fatal("local serialized token payment", r, err)
				}
				if r, err := a.Reconcile(context.Background(), plan, signed); err != nil || r.State != "CONFIRMED" || rpc.sends != 1 {
					t.Fatal("incoming task replayed original funding or registered an account", r, err, rpc.sends)
				}
			}
			changed := plan
			changed.Recipient = "other-deposit.testnet"
			if a.verify(changed, signed) == nil {
				t.Fatal("signed funding bytes authorized a different managed deposit address")
			}
		})
	}
}

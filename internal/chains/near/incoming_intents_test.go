package near

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"testing"

	"localwallet/internal/model"
)

// This synthetic graph follows the publicly observed managed native payout
// topology: intents -> wrapped-token withdrawal -> native return -> callbacks
// -> owned native Transfer. Its testnet names, hashes and amounts are fixtures;
// no user transaction, address or provider response is retained here.
func TestNEARIncomingManagedNativePayoutRequiresFinalOwnedTransferAfterUnwrap(t *testing.T) {
	for _, scenario := range []string{"native-transfer", "event-without-transfer", "wrapped-only", "failed-payout", "unlinked-payout", "foreign-payout", "not-final"} {
		t.Run(scenario, func(t *testing.T) {
			f := newHistoricalFixture(t, false)
			const signer, wrapper = "intents.testnet", "wrap.testnet"
			const amount = "1234567890123456789012345"
			hash := historyHash(31)
			f.signer = signer
			f.index = func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "GET" || r.URL.Path != "/v3/txns/"+hash {
					t.Error("managed native payout did not use its exact original hash", r.URL)
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"transaction_hash": hash, "signer_account_id": signer}})
			}
			call := func(method, args, deposit string) []any {
				return []any{map[string]any{"FunctionCall": map[string]any{"method_name": method, "args": base64.StdEncoding.EncodeToString([]byte(args)), "deposit": deposit, "gas": 30000000000000}}}
			}
			rootActions := call("execute_intents", `{}`, "0")
			type leg struct {
				id                    byte
				predecessor, receiver string
				actions               []any
				children              []string
			}
			legs := []leg{
				{131, signer, signer, rootActions, []string{historyHash(132), historyHash(133)}},
				{132, signer, wrapper, call("near_withdraw", `{"amount":"`+amount+`"}`, "1"), []string{historyHash(134)}},
				{134, wrapper, signer, []any{map[string]any{"Transfer": map[string]any{"deposit": amount}}}, []string{}},
				{133, signer, signer, call("native_withdraw_callback", `{}`, "0"), []string{historyHash(135)}},
				{135, signer, signer, call("native_withdraw_finish", `{}`, "0"), []string{historyHash(231)}},
				{231, signer, f.account.Address, []any{map[string]any{"Transfer": map[string]any{"deposit": amount}}}, []string{}},
			}
			if scenario == "event-without-transfer" {
				legs[5].actions = call("callback_without_payment", `{}`, "0")
			}
			if scenario == "wrapped-only" {
				legs[5].receiver = wrapper
				legs[5].actions = call("ft_transfer", `{"receiver_id":"`+f.account.Address+`","amount":"`+amount+`"}`, "1")
			}
			if scenario == "unlinked-payout" {
				legs[4].children = []string{}
			}
			if scenario == "foreign-payout" {
				legs[5].receiver = "foreign.testnet"
			}
			f.mutate = func(method string, value map[string]any) {
				if method == "tx" {
					outcomes := make([]any, 0, len(legs))
					for _, leg := range legs {
						status := map[string]any{"SuccessValue": ""}
						if leg.id == 132 {
							status = map[string]any{"SuccessReceiptId": historyHash(134)}
						}
						if scenario == "failed-payout" && leg.id == 231 {
							status = map[string]any{"Failure": map[string]any{"ActionError": "synthetic native payout failure"}}
						}
						logs := []string{}
						if leg.id == 131 {
							// An earlier successful withdrawal event is not owned
							// receipt evidence, and cannot set its atomic amount.
							logs = []string{`EVENT_JSON:{"standard":"nep297","version":"1.0.0","event":"native_withdraw","data":[{"receiver_id":"` + f.account.Address + `","amount":"9999999999999999999999999"}]}`}
						}
						outcomes = append(outcomes, map[string]any{"id": historyHash(leg.id), "block_hash": historyHash(250), "outcome": map[string]any{"executor_id": leg.receiver, "status": status, "receipt_ids": leg.children, "logs": logs}})
					}
					value["transaction"] = map[string]any{"hash": hash, "signer_id": signer, "receiver_id": signer, "nonce": 131, "public_key": f.account.PublicKey, "actions": rootActions}
					value["transaction_outcome"] = map[string]any{"block_hash": historyHash(250), "outcome": map[string]any{"receipt_ids": []string{historyHash(131)}}}
					value["receipts_outcome"] = outcomes
					if scenario == "not-final" {
						value["final_execution_status"] = "EXECUTED"
					}
				}
				if method == "EXPERIMENTAL_receipt" {
					id := value["receipt_id"]
					for _, leg := range legs {
						if id == historyHash(leg.id) {
							value["predecessor_id"], value["receiver_id"] = leg.predecessor, leg.receiver
							value["receipt"] = map[string]any{"Action": map[string]any{"signer_id": signer, "actions": leg.actions}}
						}
					}
				}
			}
			asset := model.Asset{ID: f.account.Network + ":native", Symbol: "NEAR", Decimals: 24}
			r, err := f.adapter.VerifyIncoming(context.Background(), f.account, asset, hash)
			if scenario == "native-transfer" {
				if err != nil || r.State != "CONFIRMED" || r.Identity != hash || r.Timestamp != 1690000000 || len(r.Transfers) != 1 || r.Transfers[0].Source != signer || r.Transfers[0].Destination != f.account.Address || r.Transfers[0].Atomic != amount || r.Transfers[0].Asset != asset || r.Transfers[0].ID != "native:"+historyHash(231)+":0" {
					t.Fatal("managed unwrap/callback graph did not prove the exact owned native Transfer", r, err)
				}
			} else if r.State == "CONFIRMED" {
				t.Fatal("withdrawal event, wrapped token or unproven payout became native receipt proof", r, err)
			}
			if len(f.requests) != 1 {
				t.Fatal("exact payout verification changed into an unbounded address search", f.requests)
			}
		})
	}
}

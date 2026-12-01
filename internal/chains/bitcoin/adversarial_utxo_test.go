package bitcoin

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/btcsuite/btcd/wire"
)

func fundingJSON(f *esploraFixture) map[string]any {
	return map[string]any{"txid": f.funding.TxHash().String(), "vout": 0, "value": f.value, "status": f.status()}
}

func TestBitcoinUTXOCandidatesNeedEveryExactOwnedPrevoutAndSpendState(t *testing.T) {
	for _, mode := range []string{"null-page", "too-many", "missing-txid", "invalid-hash", "missing-vout", "negative-vout", "missing-value", "negative-value", "money-overflow", "missing-confirmed", "duplicate-point", "candidate-height", "candidate-hash", "out-of-range-vout", "unconfirmed", "status-pending", "outspend-missing", "outspend-http", "wrong-script", "zero-value", "spent"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			if mode == "wrong-script" {
				scripts, _ := OwnedScripts(f.recipient)
				f.funding.TxOut[0].PkScript = scripts[0]
			}
			if mode == "zero-value" {
				f.value = 0
				f.funding.TxOut[0].Value = 0
			}
			var serialized bytes.Buffer
			if err := f.funding.Serialize(&serialized); err != nil {
				t.Fatal(err)
			}
			f.fundingRaw = hex.EncodeToString(serialized.Bytes())
			row := fundingJSON(f)
			rows := []any{row}
			switch mode {
			case "null-page":
				rows = nil
			case "too-many":
				for len(rows) <= maxUTXOs {
					rows = append(rows, row)
				}
			case "missing-txid":
				delete(row, "txid")
			case "invalid-hash":
				row["txid"] = strings.Repeat("g", 64)
			case "missing-vout":
				delete(row, "vout")
			case "negative-vout":
				row["vout"] = -1
			case "missing-value":
				delete(row, "value")
			case "negative-value":
				row["value"] = -1
			case "money-overflow":
				row["value"] = MaxMoney + 1
			case "missing-confirmed":
				delete(row["status"].(map[string]any), "confirmed")
			case "duplicate-point":
				rows = append(rows, row)
			case "candidate-height":
				row["status"].(map[string]any)["block_height"] = 101
			case "candidate-hash":
				row["status"].(map[string]any)["block_hash"] = fixtureHash(101)
			case "out-of-range-vout":
				row["vout"] = 1
			case "unconfirmed":
				row["status"] = map[string]any{"confirmed": false}
			case "spent":
				f.spent = true
			}
			raw, _ := json.Marshal(rows)
			f.utxoBody = string(raw)
			bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
				if strings.Contains(r.URL.Path, "/outspend/") {
					if mode == "outspend-missing" {
						return 200, `{}`, true
					}
					if mode == "outspend-http" {
						return 503, "", true
					}
				}
				if strings.HasSuffix(r.URL.Path, "/status") && mode == "status-pending" {
					return 200, `{"confirmed":false}`, true
				}
				return 0, "", false
			})
			balances, err := f.a.Balance(context.Background(), f.account)
			zero := mode == "unconfirmed" || mode == "spent" || mode == "zero-value"
			if zero {
				if err != nil || len(balances) != 1 || balances[0].Atomic != "0" {
					t.Fatal("unconfirmed/spent/zero output became funds or an invented failure", balances, err)
				}
			} else if err == nil {
				t.Fatal("unbound UTXO metadata became a wallet balance", balances)
			}
			if f.posts != 0 {
				t.Fatal("UTXO observation submitted a payment")
			}
		})
	}
}

type testFundingOutput struct {
	branch uint32
	value  int64
}

func installBitcoinFundingSet(t *testing.T, f *esploraFixture, outputs []testFundingOutput) {
	t.Helper()
	scripts, _ := OwnedScripts(f.account)
	addresses, _ := OwnedAddresses(f.account)
	byAddress := map[string][]any{addresses[0]: {}, addresses[1]: {}}
	f.historyRaw = map[string]string{}
	for i, output := range outputs {
		tx := f.funding.Copy()
		tx.TxIn[0].SignatureScript = []byte{1, byte(i + 2)}
		tx.TxOut = []*wire.TxOut{wire.NewTxOut(output.value, scripts[output.branch])}
		var encoded bytes.Buffer
		if err := tx.Serialize(&encoded); err != nil {
			t.Fatal(err)
		}
		id := tx.TxHash().String()
		f.historyRaw[id] = hex.EncodeToString(encoded.Bytes())
		byAddress[addresses[output.branch]] = append(byAddress[addresses[output.branch]], map[string]any{"txid": id, "vout": 0, "value": output.value, "status": f.status()})
	}
	bitcoinHTTPOverride(f, func(r *http.Request) (int, string, bool) {
		for address, rows := range byAddress {
			if r.URL.Path == "/address/"+address+"/utxo" {
				raw, _ := json.Marshal(rows)
				return 200, string(raw), true
			}
		}
		if strings.Contains(r.URL.Path, "/outspend/") {
			return 200, `{"spent":false}`, true
		}
		return 0, "", false
	})
}

func TestBitcoinConfirmedReceiveAndChangeBalancesDoNotDoubleCountOrOverflow(t *testing.T) {
	for _, tc := range []struct {
		name    string
		outputs []testFundingOutput
		want    string
	}{{"receive-plus-change", []testFundingOutput{{0, 7000}, {1, 9000}}, "16000"}, {"empty-confirmed", nil, "0"}, {"supply-overflow", []testFundingOutput{{0, MaxMoney}, {1, 1}}, ""}} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEsploraFixture(t)
			installBitcoinFundingSet(t, f, tc.outputs)
			value, err := f.a.SpendableBalance(context.Background(), f.account, asset(f.account.Network))
			if tc.want == "" {
				if err == nil {
					t.Fatal("forged aggregate exceeds Bitcoin supply", value)
				}
			} else if err != nil || value != tc.want {
				t.Fatal("exact receive/change UTXO total lost", value, err)
			}
		})
	}
	f := newEsploraFixture(t)
	if _, err := f.a.SpendableBalance(context.Background(), f.account, "bitcoin-mainnet:USDC"); err == nil {
		t.Fatal("foreign asset became BTC balance")
	}
	f.genesis = strings.Repeat("0", 64)
	if _, err := f.a.SpendableBalance(context.Background(), f.account, asset(f.account.Network)); err == nil {
		t.Fatal("wrong-chain balance became spendable")
	}
}

func TestBitcoinPrepareTypedInsufficiencyDustAndInputLimitsNeverCreateAuthority(t *testing.T) {
	for _, mode := range []string{"empty", "insufficient-after-fee", "input-limit", "fee-limit"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			amount := "546"
			switch mode {
			case "empty":
				installBitcoinFundingSet(t, f, nil)
			case "insufficient-after-fee":
				amount = "100000"
			case "input-limit", "fee-limit":
				rows := make([]testFundingOutput, MaxInputs+1)
				for i := range rows {
					rows[i] = testFundingOutput{0, 2000}
				}
				installBitcoinFundingSet(t, f, rows)
				amount = "62000"
				if mode == "fee-limit" {
					f.feeRate = "1000"
				}
			}
			plan, err := f.a.Prepare(context.Background(), f.account, f.transfer(amount))
			if err == nil || plan.ID != "" || len(plan.Payload) != 0 || f.posts != 0 {
				t.Fatal("insufficient/oversized selection created a partial payment", plan, err)
			}
			if mode != "fee-limit" {
				var insufficient *InsufficientFeeBalanceError
				if !errors.As(err, &insufficient) || insufficient.FeeAsset != asset(f.account.Network) || insufficient.MaxFee == "" || !strings.Contains(insufficient.Error(), "network fee") {
					t.Fatal("insufficient native fee lost exact typed budget", err)
				}
			}
		})
	}
	for _, mode := range []string{"account", "asset", "memo", "recipient", "dust", "noncanonical", "money-overflow"} {
		t.Run(mode, func(t *testing.T) {
			f := newEsploraFixture(t)
			tr := f.transfer("10000")
			switch mode {
			case "account":
				tr.AccountID = "foreign"
			case "asset":
				tr.Asset = "bitcoin-mainnet:USDC"
			case "memo":
				tr.Memo = "hidden"
			case "recipient":
				tr.Recipient = "invalid"
			case "dust":
				tr.Amount = strconv.FormatInt(Dust-1, 10)
			case "noncanonical":
				tr.Amount = "001000"
			case "money-overflow":
				tr.Amount = strconv.FormatInt(MaxMoney+1, 10)
			}
			plan, err := f.a.Prepare(context.Background(), f.account, tr)
			if err == nil || plan.ID != "" || f.posts != 0 {
				t.Fatal("invalid source intent created payment authority", plan, err)
			}
		})
	}
}

func TestBitcoinCoinbaseMaturityAndDustRemainderBoundaries(t *testing.T) {
	for _, confirmations := range []uint32{99, 100} {
		t.Run(strconv.FormatUint(uint64(confirmations), 10), func(t *testing.T) {
			f := newEsploraFixture(t)
			f.tip = f.confirmedHeight + confirmations - 1
			balances, err := f.a.Balance(context.Background(), f.account)
			want := "0"
			if confirmations == 100 {
				want = "100000"
			}
			if err != nil || len(balances) != 1 || balances[0].Atomic != want {
				t.Fatal("coinbase maturity boundary changed spendable funds", balances, err)
			}
		})
	}
	for _, remainder := range []int64{0, Dust - 1, Dust} {
		t.Run("change-"+strconv.FormatInt(remainder, 10), func(t *testing.T) {
			f := newEsploraFixture(t)
			probe, err := f.a.Prepare(context.Background(), f.account, f.transfer("546"))
			if err != nil {
				t.Fatal(err)
			}
			fee, _ := strconv.ParseInt(probe.MaxFee, 10, 64)
			plan, err := f.a.Prepare(context.Background(), f.account, f.transfer(strconv.FormatInt(f.value-fee-remainder, 10)))
			if err != nil {
				t.Fatal("dust boundary refused exact budget", err)
			}
			var payload Payload
			_ = json.Unmarshal(plan.Payload, &payload)
			if remainder < Dust {
				if payload.Change != 0 || plan.MaxFee != strconv.FormatInt(fee+remainder, 10) {
					t.Fatal("subdust remainder became unowned output or disappeared", plan, payload)
				}
			} else if payload.Change != Dust {
				t.Fatal("exact dust change was lost", payload)
			}
			signed, err := f.a.Sign(f.seed, plan)
			if err != nil || ValidateSigned(plan, signed) != nil {
				t.Fatal("bounded dust plan failed actual witness validation", err)
			}
		})
	}
}

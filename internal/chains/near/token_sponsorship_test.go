package near

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"strings"
	"testing"

	"localwallet/internal/model"
)

func sponsoredTokenPlan(t *testing.T) (*tokenRPCFixture, model.Plan, Payload) {
	t.Helper()
	f := newTokenRPC(t)
	f.recipientRegistered = false
	plan, err := f.adapter.Prepare(context.Background(), f.account, f.transfer())
	if err != nil {
		t.Fatal(err)
	}
	var payload Payload
	if err := json.Unmarshal(plan.Payload, &payload); err != nil || payload.Token == nil {
		t.Fatal("invalid sponsored plan", err)
	}
	return f, plan, payload
}

func TestNEP141NewRecipientRegistrationAndTransferHaveExactSignedActions(t *testing.T) {
	f, plan, payload := sponsoredTokenPlan(t)
	call := payload.Token
	if call.RegistrationDeposit != "1250000000000000000000" || call.Method != "ft_transfer" || call.Deposit != "1" || call.Gas != TokenGas || plan.Asset != f.policies[0].Asset.ID || plan.FeeAsset != "near-testnet:native" || plan.Amount != "1234567" {
		t.Fatal("registration changed the token transfer or native deposit", plan)
	}
	attachment, err := TokenNativeDeposit(*call)
	if err != nil || attachment != "1250000000000000000001" {
		t.Fatal("storage deposit missing from native attachment", attachment, err)
	}
	gas, _ := new(big.Int).SetString(payload.Gas, 10)
	if gas.Cmp(big.NewInt(60_000_000_000_000)) < 0 || gas.Cmp(big.NewInt(80_000_000_000_000)) > 0 {
		t.Fatal("registration gas omitted from aggregate fee budget", payload.Gas)
	}
	text, valid := TokenEffects(plan)
	for _, wanted := range []string{plan.Recipient, "Recipient storage deposit: 0.00125 NEAR", "storage_deposit then ft_transfer", "Registration only: true", "60 Tgas", "1250000000000000000001"} {
		if !valid || !strings.Contains(text, wanted) {
			t.Fatal("exact approval omitted sponsored action", wanted, text)
		}
	}
	signed, err := f.adapter.Sign(seed(), plan)
	if err != nil {
		t.Fatal(err)
	}
	r := bytes.NewReader(signed.Bytes[:len(signed.Bytes)-65])
	read := func(n int) []byte {
		value := make([]byte, n)
		if _, err := io.ReadFull(r, value); err != nil {
			t.Fatal("truncated sponsored transaction", err)
		}
		return value
	}
	textValue := func() string { return string(read(int(binary.LittleEndian.Uint32(read(4))))) }
	if textValue() != plan.Account.Address || read(1)[0] != 0 {
		t.Fatal("source or public-key variant changed")
	}
	read(32)
	read(8)
	if textValue() != call.Policy.Asset.Contract {
		t.Fatal("actions target another token contract")
	}
	read(32)
	if binary.LittleEndian.Uint32(read(4)) != 2 {
		t.Fatal("sponsored transfer did not sign exactly two actions")
	}
	for _, wanted := range []struct{ method, args, deposit string }{
		{"storage_deposit", `{"account_id":"` + plan.Recipient + `","registration_only":true}`, call.RegistrationDeposit},
		{"ft_transfer", `{"receiver_id":"` + plan.Recipient + `","amount":"1234567"}`, "1"},
	} {
		if read(1)[0] != 2 || textValue() != wanted.method || textValue() != wanted.args || binary.LittleEndian.Uint64(read(8)) != 30_000_000_000_000 {
			t.Fatal("signed action order, method, beneficiary, arguments or gas changed")
		}
		deposit := read(16)
		for i, j := 0, len(deposit)-1; i < j; i, j = i+1, j-1 {
			deposit[i], deposit[j] = deposit[j], deposit[i]
		}
		if new(big.Int).SetBytes(deposit).String() != wanted.deposit {
			t.Fatal("signed native deposit changed")
		}
	}
	if r.Len() != 0 || f.sends != 0 {
		t.Fatal("extra action or preparation/signing broadcast")
	}
	f.plan, f.identity = plan, signed.Identity
	observed, err := f.adapter.Submit(context.Background(), plan, signed)
	if err != nil || observed.State != "CONFIRMED" || f.sends != 1 {
		t.Fatal("new recipient transfer did not confirm exact actions/event", observed, err)
	}
}

func TestNEP141SponsoredTransferRechecksRegistrationAndNativeBudget(t *testing.T) {
	for _, mode := range []string{"registered-race", "changed-minimum", "low-native", "sender-unregistered", "ordinary-recipient-unregistered"} {
		t.Run(mode, func(t *testing.T) {
			f, plan, _ := sponsoredTokenPlan(t)
			if mode == "ordinary-recipient-unregistered" {
				f.recipientRegistered = true
				var err error
				plan, err = f.adapter.Prepare(context.Background(), f.account, f.transfer())
				if err != nil {
					t.Fatal(err)
				}
				f.recipientRegistered = false
			}
			signed, err := f.adapter.Sign(seed(), plan)
			if err != nil {
				t.Fatal(err)
			}
			f.plan, f.identity = plan, signed.Identity
			switch mode {
			case "registered-race":
				f.recipientRegistered = true
			case "sender-unregistered":
				f.senderRegistered = false
			case "low-native":
				f.mode = "low-native"
			case "changed-minimum":
				f.hook = func(method string, params map[string]json.RawMessage, result any, failure *rpcError) (any, *rpcError) {
					if method == "query" && stringParam(params, "method_name") == "storage_balance_bounds" {
						// Keep the sender's existing storage balance valid so this
						// specifically exercises the exact recipient-deposit guard.
						changeView(result.(map[string]any), func(string) string { return `{"min":"1249999999999999999999","max":"1249999999999999999999"}` })
					}
					return result, failure
				}
			}
			observed, err := f.adapter.Submit(context.Background(), plan, signed)
			if mode == "registered-race" {
				if err != nil || observed.State != "CONFIRMED" || f.sends != 1 {
					t.Fatal("refund-safe registration race rejected", observed, err)
				}
				return
			}
			if err == nil || f.sends != 0 {
				t.Fatal("changed registration or native budget broadcast", observed, err)
			}
			if mode == "changed-minimum" && !errors.Is(err, ErrTokenRegistrationChanged) {
				t.Fatal("changed recipient minimum failed for an unrelated reason", err)
			}
		})
	}
	f, _, _ := sponsoredTokenPlan(t)
	f.mode = "low-native"
	if _, err := f.adapter.Prepare(context.Background(), f.account, f.transfer()); !errors.Is(err, ErrTokenNativeFundsInsufficient) {
		t.Fatal("registration used token holdings as native fees", err)
	}
	f, plan, payload := sponsoredTokenPlan(t)
	fee, _ := new(big.Int).SetString(plan.MaxFee, 10)
	reserve, _ := new(big.Int).SetString(payload.StorageReserve, 10)
	withoutRegistration := new(big.Int).Add(new(big.Int).Add(fee, reserve), big.NewInt(1)).String()
	f.hook = func(method string, params map[string]json.RawMessage, result any, failure *rpcError) (any, *rpcError) {
		if method == "query" && stringParam(params, "request_type") == "view_account" && stringParam(params, "account_id") == f.account.Address {
			result.(map[string]any)["amount"] = withoutRegistration
		}
		return result, failure
	}
	if _, err := f.adapter.Prepare(context.Background(), f.account, f.transfer()); !errors.Is(err, ErrTokenNativeFundsInsufficient) {
		t.Fatal("preparation omitted recipient storage from native debit", err)
	}
	signed, err := f.adapter.Sign(seed(), plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.adapter.Submit(context.Background(), plan, signed); !errors.Is(err, ErrTokenNativeFundsInsufficient) || f.sends != 0 {
		t.Fatal("submission omitted recipient storage from native debit", err)
	}
}

func TestNEP141SponsoredTransferRejectsUnapprovedAmountsAndActions(t *testing.T) {
	for _, mode := range []string{"zero", "leading-zero", "negative", "overflow", "cap", "self-registration", "missing-gas", "low-gas", "high-gas"} {
		t.Run(mode, func(t *testing.T) {
			f, plan, payload := sponsoredTokenPlan(t)
			switch mode {
			case "zero":
				payload.Token.RegistrationDeposit = "0"
			case "leading-zero":
				payload.Token.RegistrationDeposit = "0125"
			case "negative":
				payload.Token.RegistrationDeposit = "-1"
			case "overflow":
				payload.Token.RegistrationDeposit = "340282366920938463463374607431768211456"
			case "cap":
				payload.Token.RegistrationDeposit = "1000000000000000000000001"
			case "self-registration":
				payload.Token.Method = "storage_deposit"
				payload.Token.Args = tokenRegistrationArgs(plan.Account.Address)
				payload.Token.Deposit = plan.Amount
				plan.Asset, plan.Recipient = plan.FeeAsset, plan.Account.Address
			case "missing-gas":
				payload.Gas = TokenGas
			case "low-gas":
				payload.Gas = "59999999999999"
			case "high-gas":
				payload.Gas = "80000000000001"
			}
			if price, ok := new(big.Int).SetString(payload.GasPrice, 10); ok {
				gas, _ := new(big.Int).SetString(payload.Gas, 10)
				plan.MaxFee = new(big.Int).Mul(new(big.Int).Mul(gas, price), big.NewInt(2)).String()
			}
			plan.Payload, _ = json.Marshal(payload)
			if _, err := f.adapter.Sign(seed(), plan); err == nil {
				t.Fatal("unapproved registration plan signed")
			}
		})
	}
	f, plan, _ := sponsoredTokenPlan(t)
	signed, err := f.adapter.Sign(seed(), plan)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"missing", "reordered", "beneficiary", "registration-only", "deposit", "gas", "method", "extra"} {
		t.Run("receipt-"+mode, func(t *testing.T) {
			raw := tokenRPCExecution(plan, signed.Identity)
			actions := raw["transaction"].(map[string]any)["actions"].([]any)
			first := actions[0].(map[string]any)["FunctionCall"].(map[string]any)
			switch mode {
			case "missing":
				actions = actions[1:]
			case "reordered":
				actions[0], actions[1] = actions[1], actions[0]
			case "beneficiary":
				first["args"] = "different"
			case "registration-only":
				first["args"] = "not-registration-only"
			case "deposit":
				first["deposit"] = "1"
			case "gas":
				first["gas"] = json.Number("30000000000001")
			case "method":
				first["method_name"] = "storage_withdraw"
			case "extra":
				actions = append(actions, actions[0])
			}
			raw["transaction"].(map[string]any)["actions"] = actions
			encoded, _ := json.Marshal(raw)
			var response execution
			_ = json.Unmarshal(encoded, &response)
			observed, err := tokenReceipt(plan, signed.Identity, response)
			if err != nil || observed.State != "UNKNOWN" {
				t.Fatal("contradictory sponsored actions confirmed", observed, err)
			}
		})
	}
}

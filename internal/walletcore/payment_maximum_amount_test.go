package walletcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

func TestAmountOnlyMaximumActualEVMUsesPendingTokensAndBlockCheckpointWithoutSpendingGasInTokens(t *testing.T) {
	var fixture struct {
		Code string `json:"code"`
	}
	runtime, err := os.ReadFile(filepath.Join("..", "..", "tests", "oracles", "evm", "usdt-runtime.json"))
	if err != nil || json.Unmarshal(runtime, &fixture) != nil || fixture.Code == "" {
		t.Fatal("public USDT runtime fixture unavailable", err)
	}
	const checkpoint = "0xaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var gas, pending atomic.Int64
	var broadcasts atomic.Int32
	pending.Store(6_000_000)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string
			Params []json.RawMessage
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil {
			t.Error("invalid public RPC fixture request")
			w.WriteHeader(500)
			return
		}
		var value any
		switch request.Method {
		case "eth_chainId":
			value = "0x1"
		case "eth_getBlockByNumber":
			value = map[string]string{"number": "0x10", "hash": checkpoint, "timestamp": fmt.Sprintf("0x%x", time.Now().Unix()), "baseFeePerGas": "0x1"}
		case "eth_getBalance":
			value = fmt.Sprintf("0x%x", gas.Load())
		case "eth_getCode":
			var contract string
			_ = json.Unmarshal(request.Params[0], &contract)
			value = "0x"
			if strings.EqualFold(contract, evm.USDTContract) {
				value = fixture.Code
			}
		case "eth_getTransactionCount":
			value = "0x0"
		case "eth_maxPriorityFeePerGas":
			value = "0x1"
		case "eth_estimateGas":
			value = "0x186a0"
		case "eth_call":
			var call map[string]string
			_ = json.Unmarshal(request.Params[0], &call)
			switch {
			case call["data"] == "0x313ce567": // decimals()
				value = fmt.Sprintf("0x%064x", 6)
			case strings.HasPrefix(call["data"], "0x70a08231"): // balanceOf(address)
				var at string
				_ = json.Unmarshal(request.Params[1], &at)
				balance := int64(10_000_000)
				if at == "pending" {
					balance = pending.Load()
				}
				value = fmt.Sprintf("0x%064x", balance)
			case strings.HasPrefix(call["data"], "0xa9059cbb"):
				value = "0x" // The pinned original USDT transfer's documented return.
			default:
				value = fmt.Sprintf("0x%064x", 0) // No issuer pause, upgrade or transfer fee.
			}
		case "eth_sendRawTransaction":
			broadcasts.Add(1)
			t.Error("amount-only maximum broadcast a payment")
			w.WriteHeader(500)
			return
		default:
			t.Error("unrelated RPC during amount-only maximum", request.Method)
			w.WriteHeader(500)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1, "result": value})
	}))
	defer server.Close()
	adapter, err := evm.NewWithEndpoints(map[string]string{"ethereum-mainnet": server.URL})
	if err != nil {
		t.Fatal(err)
	}
	account, err := adapter.Derive(make([]byte, 64), 0, "ethereum-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	observed, err := adapter.Balance(context.Background(), account)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range observed {
		if value.Asset == evm.USDTAsset && value.At != checkpoint {
			t.Fatal("test no longer exercises a real EVM checkpoint", value)
		}
	}
	c, path := fakeCoordinator(t, &publicAdapter{}, nil)
	c.adapters = []model.Adapter{adapter}
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{account}
	writePublicState(t, path, state)
	draft := model.Transfer{AccountID: account.ID, Asset: evm.USDTAsset, Recipient: "0x1111111111111111111111111111111111111111"}
	request := quoteRequest(draft, true)
	request.AmountOnly = true
	for _, scenario := range []struct {
		pending, gas int64
		ready        bool
		amount       string
	}{
		{6_000_000, 0, false, "6000000"},
		{12_000_000, 0, false, "10000000"},
		{6_000_000, 1_000_000_000_000_000_000, true, "6000000"},
	} {
		pending.Store(scenario.pending)
		gas.Store(scenario.gas)
		out, err := c.handle(message("quotePayment", request))
		if err != nil {
			t.Fatal("real ERC-20 maximum failed", err)
		}
		quote, ok := out.(model.PaymentMaximumQuote)
		if !ok || quote.Account.ID != account.ID || quote.Asset != draft.Asset || quote.Recipient != draft.Recipient || quote.Memo != draft.Memo || quote.Amount != scenario.amount || quote.FeeReady != scenario.ready || quote.Expires <= time.Now().Unix() || quote.Expires > time.Now().Add(time.Minute).Unix() || scenario.ready && quote.FeeCode != "" || !scenario.ready && quote.FeeCode != "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT" {
			t.Fatal("token maximum lost spendable funds, fee domain or exact binding", out)
		}
		encoded, _ := json.Marshal(quote)
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(encoded, &fields)
		for _, forbidden := range []string{"id", "payload", "nonce", "maxFee", "feeAsset", "signed"} {
			if _, found := fields[forbidden]; found {
				t.Fatal("amount-only read leaked plan/authorization fields", forbidden)
			}
		}
	}
	gas.Store(0)
	if out, err := c.handle(message("quotePayment", quoteRequest(draft, true))); out != nil || ipc.PublicErrorCode(err) != "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT" {
		t.Fatal("ordinary maximum changed its plan/error contract", out, err)
	}
	pending.Store(0)
	if out, err := c.handle(message("quotePayment", request)); out != nil || ipc.PublicErrorCode(err) != "PAYMENT_QUOTE_INSUFFICIENT_FUNDS" {
		t.Fatal("zero pending tokens became a positive amount quote", out, err)
	}
	state = readPublicState(t, path)
	if len(state["ops"].([]any)) != 0 || broadcasts.Load() != 0 {
		t.Fatal("amount quote reserved or submitted a payment")
	}
	for _, call := range state["calls"].([]any) {
		if call == "prepare" || call == "sign" || call == "update" || call == "cancelPrepared" {
			t.Fatal("read-only maximum changed signer state", call)
		}
	}
}

func TestAmountOnlyMaximumRequestCannotSelectOtherModesOrCallerAuthority(t *testing.T) {
	adapter, account := maxFeeFixture("unit", "unit-testnet:native", "unit-testnet:native", "1000", "", "10", nil)
	c, path := fakeCoordinator(t, adapter.publicAdapter, nil)
	c.adapters = []model.Adapter{adapter}
	draft := model.Transfer{AccountID: account.ID, Asset: "unit-testnet:native", Recipient: "public-recipient"}
	for _, suffix := range []string{`,"amountOnly":true,"maximum":false`, `,"amountOnly":null,"maximum":true`, `,"amountOnly":"true","maximum":true`, `,"amountOnly":1,"maximum":true`, `,"AmountOnly":true,"maximum":true`, `,"amountOnly":true,"maximum":true,"feeReady":true`, `,"amountOnly":true,"maximum":true,"feeCode":"PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT"`} {
		raw, _ := json.Marshal(draft)
		body := strings.TrimSuffix(string(raw), "}") + suffix + "}"
		if _, err := c.handle(message("quotePayment", json.RawMessage(body))); ipc.PublicErrorCode(err) != "PAYMENT_QUOTE_INVALID_INPUT" {
			t.Fatal("caller changed maximum policy or injected verified result", body, err)
		}
	}
	for _, method := range []string{"max", "prepare"} {
		body := map[string]any{"accountId": account.ID, "asset": draft.Asset, "recipient": draft.Recipient, "amountOnly": true, "maximum": true}
		if _, err := c.handle(message(method, body)); err == nil {
			t.Fatal("amount-only flag acquired another method's authority", method)
		}
	}
	if adapter.prepares != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
		t.Fatal("invalid maximum schema reached adapter or signer mutation")
	}
}

func TestAmountOnlyMaximumSuccessStillDeductsNativeFeesFromNativeAssets(t *testing.T) {
	adapter, account := maxFeeFixture("unit", "unit-testnet:native", "unit-testnet:native", "1000", "", "10", nil)
	c, path := fakeCoordinator(t, adapter.publicAdapter, nil)
	c.adapters = []model.Adapter{adapter}
	draft := model.Transfer{AccountID: account.ID, Asset: "unit-testnet:native", Recipient: "public-recipient", Memo: "public comment"}
	request := quoteRequest(draft, true)
	request.AmountOnly = true
	out, err := c.handle(message("quotePayment", request))
	if err != nil {
		t.Fatal(err)
	}
	quote := out.(model.PaymentMaximumQuote)
	if quote.Amount != "990" || !quote.FeeReady || quote.FeeCode != "" || quote.Memo != draft.Memo || len(readPublicState(t, path)["ops"].([]any)) != 0 {
		t.Fatal("native amount quote omitted fee reservation or changed its draft", quote)
	}
}

type amountOnlyTokenAdapter struct {
	*maxAdapter
	spendable string
	failure   error
}

func (a *amountOnlyTokenAdapter) SpendableBalance(context.Context, model.Account, string) (string, error) {
	return a.spendable, nil
}

func (a *amountOnlyTokenAdapter) Prepare(ctx context.Context, account model.Account, draft model.Transfer) (model.Plan, error) {
	a.prepares++
	return model.Plan{}, a.failure
}

func TestAmountOnlyMaximumNeverProjectsUnverifiedTokenOrFeeDomains(t *testing.T) {
	const token, native = "unit-testnet:erc20:TOKEN", "unit-testnet:native"
	for _, scenario := range []string{"unknown-token", "duplicate-token", "zero-pending", "unknown-pending", "inflated-pending", "foreign-fee", "token-fee", "malformed-fee", "zero-fee", "untyped-fee"} {
		t.Run(scenario, func(t *testing.T) {
			base, account := maxFeeFixture("evm", token, native, "1000", "0", "10", nil)
			base.networks[0].Assets = []model.Asset{{ID: native}, {ID: token, Contract: "0x1111111111111111111111111111111111111111"}}
			a := &amountOnlyTokenAdapter{maxAdapter: base, spendable: "600", failure: &evm.InsufficientFeeBalanceError{FeeAsset: native, MaxFee: "10"}}
			switch scenario {
			case "unknown-token":
				base.balances[0].State = "unavailable"
			case "duplicate-token":
				base.balances = append(base.balances, base.balances[0])
			case "zero-pending":
				a.spendable = "0"
			case "unknown-pending":
				a.spendable = ""
			case "inflated-pending":
				a.spendable = "1001"
			case "foreign-fee":
				a.failure = &evm.InsufficientFeeBalanceError{FeeAsset: "foreign:native", MaxFee: "10"}
			case "token-fee":
				a.failure = &evm.InsufficientFeeBalanceError{FeeAsset: token, MaxFee: "10"}
			case "malformed-fee":
				a.failure = &evm.InsufficientFeeBalanceError{FeeAsset: native, MaxFee: "NaN"}
			case "zero-fee":
				a.failure = &evm.InsufficientFeeBalanceError{FeeAsset: native, MaxFee: "0"}
			case "untyped-fee":
				a.failure = errors.New("PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT private provider text")
			}
			c, path := fakeCoordinator(t, a.publicAdapter, nil)
			c.adapters = []model.Adapter{a}
			draft := model.Transfer{AccountID: account.ID, Asset: token, Recipient: "0x1111111111111111111111111111111111111111"}
			request := quoteRequest(draft, true)
			request.AmountOnly = true
			out, err := c.handle(message("quotePayment", request))
			if out != nil || err == nil || a.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("unverified native fee claim created a usable maximum", scenario, out, err)
			}
		})
	}
}

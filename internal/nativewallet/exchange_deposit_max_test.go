package nativewallet

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func depositMaximumFixture(t *testing.T) (*App, *testFrontend, *testBackend, model.Account, model.Asset) {
	t.Helper()
	a, ui, core, account, saved := automaticNativeFixture(t)
	p := freePreview(account, saved.SourceAsset)
	a.freeData().preview = &p
	_, asset, ok := a.freeSource()
	if !ok {
		t.Fatal("fixture source missing")
	}
	return a, ui, core, account, asset
}

func depositMaxPlan(account model.Account, asset model.Asset, request paymentQuoteRequest) model.Plan {
	value, _ := amount.Parse("1.234567891234567891", asset.Decimals)
	if asset.Decimals < 18 {
		value, _ = amount.Parse("1.234567", asset.Decimals)
	}
	return model.Plan{ID: "read-only-max", Account: account, Asset: asset.ID, Recipient: request.Recipient, Memo: request.Memo, Amount: value, FeeAsset: asset.ID, MaxFee: "100", Expires: time.Now().Add(time.Minute).Unix(), Payload: json.RawMessage(`{}`)}
}

func TestDepositMaxUsesReadOnlyFeeAwareQuoteAndKeepsTypedDraft(t *testing.T) {
	a, ui, core, account, asset := depositMaximumFixture(t)
	a.fields["freeDepositAmount"] = "0.5"
	reads := 0
	core.handler = func(g uint64, method string, body, out any) error {
		request, ok := body.(paymentQuoteRequest)
		if method != "quotePayment" || !ok || !request.Maximum || request.AccountID != account.ID || request.Asset != asset.ID || request.Recipient != a.freeData().preview.Address || request.Amount != "" {
			t.Error("max gained write authority or changed exact destination", method, body)
		}
		reads++
		return answer(out, depositMaxPlan(account, asset, request))
	}
	if !a.nextFreeDepositMax() || a.nextFreeDepositMax() || a.busy || a.background {
		t.Fatal("max duplicated its read or blocked UI")
	}
	a.event(webui.Event{ID: "field/freeDepositAmount", Value: "0.75"})
	ui.apply(t)
	button := a.freeDepositMaxButton(account, asset, false)
	if reads != 1 || a.fields["freeDepositAmount"] != "0.75" || button.Disabled || !strings.Contains(button.Text, "1.234567891234567891") || len(a.freeData().operations) != 0 || len(a.errorQueue) != 0 {
		t.Fatal("read-only maximum changed draft or lost exact precision", button, a.errorQueue)
	}
}

func TestDepositMaxClickOnlyFillsAmountUntilSeparateDepositClick(t *testing.T) {
	a, ui, core, account, asset := depositMaximumFixture(t)
	quotes, deposits := 0, 0
	core.handler = func(_ uint64, method string, body, out any) error {
		switch method {
		case "quotePayment":
			quotes++
			return answer(out, depositMaxPlan(account, asset, body.(paymentQuoteRequest)))
		case "exchangeDeposit":
			deposits++
			f := freeRequestFields(t, body)
			if f["amount"] != "1.234567891234567891" || f["accountId"] != account.ID || f["assetId"] != asset.ID || f["expectedAddress"] != a.freeData().preview.Address {
				t.Error("max changed requested payment", f)
			}
			return answer(out, wizardResult{ID: "new-reviewed-maximum", Kind: "deposit", State: "SUBMITTED"})
		case "exchangeWizardLoad":
			return answer(out, map[string]any{"operations": []any{}})
		default:
			t.Error("unexpected max operation", method)
			return ipc.NewRequestError("REQUEST_DENIED")
		}
	}
	a.freeDepositMaxAction("freeDepositMax")
	ui.apply(t)
	if quotes != 1 || deposits != 0 || len(a.freeData().operations) != 0 || a.fields["freeDepositAmount"] != "1.234567891234567891" || a.busy || a.background {
		t.Fatal("maximum click did more than fill the exact amount", quotes, deposits, a.fields["freeDepositAmount"])
	}
	a.freeExchangeAction("freeDeposit")
	ui.apply(t)
	if quotes != 1 || deposits != 1 || len(a.freeData().operations) != 1 || a.freeData().operations[0].ID != "new-reviewed-maximum" {
		t.Fatal("maximum did not use one separate reviewed deposit", quotes, deposits, a.freeData().operations)
	}
}

func TestDepositMaxDiscardsNavigationSelectionAndEditedClick(t *testing.T) {
	for _, change := range []string{"source", "step", "provider", "session", "draft", "background", "cancel"} {
		t.Run(change, func(t *testing.T) {
			a, ui, core, account, asset := depositMaximumFixture(t)
			calls := 0
			core.handler = func(_ uint64, method string, body, out any) error {
				calls++
				if method != "quotePayment" {
					t.Error("stale maximum sent a deposit", method)
				}
				return answer(out, depositMaxPlan(account, asset, body.(paymentQuoteRequest)))
			}
			a.freeDepositMaxAction("freeDepositMax")
			callback := depositPollCallback(t, ui)
			switch change {
			case "source":
				bitcoin, _ := freeBitcoinSource(t, a)
				a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
			case "step":
				a.event(webui.Event{ID: "wizardStep/2"})
			case "provider":
				a.fields["exchangeProvider"] = "binance"
			case "session":
				core.generation.Add(1)
			case "draft":
				a.event(webui.Event{ID: "field/freeDepositAmount", Value: "0.25"})
			case "background":
				a.background = true
			case "cancel":
				a.freeData().readCancels["depositMax"]()
			}
			before := map[string]string{}
			for k, v := range a.fields {
				before[k] = v
			}
			callback()
			if calls != 1 || len(a.freeData().operations) != 0 || change != "session" && !reflect.DeepEqual(before, a.fields) {
				t.Fatal("stale max changed fields or sent a payment", change, calls, a.fields)
			}
		})
	}
}

func TestDepositMaxNeverTurnsUnavailableIntoZero(t *testing.T) {
	for _, code := range []string{"PAYMENT_QUOTE_BALANCE_UNAVAILABLE", "PAYMENT_QUOTE_INSUFFICIENT_FUNDS"} {
		t.Run(code, func(t *testing.T) {
			a, ui, core, account, asset := depositMaximumFixture(t)
			core.handler = func(_ uint64, _ string, _, _ any) error { return ipc.NewRequestError(code) }
			a.nextFreeDepositMax()
			ui.apply(t)
			button := a.freeDepositMaxButton(account, asset, false)
			if code == "PAYMENT_QUOTE_INSUFFICIENT_FUNDS" {
				if !strings.Contains(button.Text, "(0)") || !button.Disabled {
					t.Fatal("verified zero-spend maximum not explicit", button)
				}
			} else if strings.Contains(button.Text, "(0)") {
				t.Fatal("unknown balance became zero", button)
			}
			if len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 {
				t.Fatal("background maximum created a dialog or payment")
			}
		})
	}
}

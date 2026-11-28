package nativewallet

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func zenDepositMaximumFixture(t *testing.T) (*App, *testFrontend, *testBackend, model.Account, model.Asset) {
	t.Helper()
	a, ui, core, _, _ := automaticNativeFixture(t)
	for _, account := range a.state.Accounts {
		if account.Network != "base-mainnet" {
			continue
		}
		for _, asset := range a.network(account.Network).Assets {
			if asset.Symbol != "ZEN" || asset.Contract == "" {
				continue
			}
			a.fields["freeAccount"], a.fields["freeAsset"] = account.ID, asset.ID
			preview := freePreview(account, asset.ID)
			preview.Coin, preview.Chain = "ZEN", "BASE"
			a.freeData().preview = &preview
			return a, ui, core, account, asset
		}
	}
	t.Fatal("canonical Base ZEN descriptor missing")
	return nil, nil, nil, model.Account{}, model.Asset{}
}

func zenMaximumBalance(asset model.Asset) model.Balance {
	atomic, _ := amount.Parse("2803.031871", asset.Decimals)
	return model.Balance{Asset: asset.ID, Atomic: atomic, State: "observed", At: time.Now().UTC().Format(time.RFC3339Nano)}
}

func zenMaximumQuote(account model.Account, asset model.Asset, request paymentQuoteRequest) model.PaymentMaximumQuote {
	return model.PaymentMaximumQuote{Account: account, Asset: asset.ID, Recipient: request.Recipient, Memo: request.Memo, Amount: zenMaximumBalance(asset).Atomic, Expires: time.Now().Add(time.Minute).Unix(), FeeReady: false, FeeCode: "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT"}
}

func TestZENMaximumUsesFullTokenBalanceWhenSeparateETHFeeIsInsufficient(t *testing.T) {
	a, ui, core, account, asset := zenDepositMaximumFixture(t)
	quotes := 0
	core.handler = func(_ uint64, method string, body, out any) error {
		if method != "quotePayment" {
			t.Error("Max acquired unrelated or payment authority", method)
			return errors.New("unexpected authority")
		}
		quotes++
		request := body.(paymentQuoteRequest)
		if !request.Maximum || !request.AmountOnly || request.AccountID != account.ID || request.Asset != asset.ID {
			t.Error("maximum changed token identity or requested a plan")
		}
		return answer(out, zenMaximumQuote(account, asset, request))
	}
	a.fields["freeDepositAmount"] = "12"
	if !a.nextFreeDepositMax() {
		t.Fatal("token maximum read did not start")
	}
	ui.apply(t)
	button := a.freeDepositMaxButton(account, asset, false)
	if button.Disabled || button.Text != "Deposit max (2803.031871)" || !strings.Contains(button.Tooltip, "native network currency") || a.fields["freeDepositAmount"] != "12" {
		t.Fatal("native fee shortage became zero ZEN or overwrote the draft", button)
	}
	a.event(webui.Event{ID: "freeDepositMax"})
	ui.apply(t)
	if quotes != 2 || a.fields["freeDepositAmount"] != "2803.031871" || a.busy || len(a.freeData().operations) != 0 || len(a.errorQueue) != 0 {
		t.Fatal("token maximum did more than fill exact verified spendable balance", quotes, a.fields)
	}
}

func TestZENMaximumUsesLowerSpendableQuoteInsteadOfConfirmedWalletBalance(t *testing.T) {
	a, ui, core, account, asset := zenDepositMaximumFixture(t)
	a.balances[account.ID] = []model.Balance{zenMaximumBalance(asset)}
	core.handler = func(_ uint64, method string, body, out any) error {
		if method != "quotePayment" {
			t.Fatal("maximum bypassed spendable quote with a confirmed-balance read", method)
		}
		quote := zenMaximumQuote(account, asset, body.(paymentQuoteRequest))
		quote.Amount, _ = amount.Parse("6", asset.Decimals)
		return answer(out, quote)
	}
	a.event(webui.Event{ID: "freeDepositMax"})
	ui.apply(t)
	if a.fields["freeDepositAmount"] != "6" {
		t.Fatal("maximum used confirmed tokens already pending", a.fields["freeDepositAmount"])
	}
}

func TestTokenMaximumRejectsUnboundExpiredAndInconsistentQuotes(t *testing.T) {
	for _, variant := range []string{"missing", "expired", "future", "unknown-fee", "wrong-account", "bad-atomic", "wrong-recipient", "wrong-memo", "inconsistent-fee", "untyped-error"} {
		t.Run(variant, func(t *testing.T) {
			a, ui, core, account, asset := zenDepositMaximumFixture(t)
			core.handler = func(_ uint64, method string, body, out any) error {
				if method != "quotePayment" {
					t.Fatal("unexpected authority", method)
				}
				if variant == "untyped-error" {
					return errors.New("PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT")
				}
				quote := zenMaximumQuote(account, asset, body.(paymentQuoteRequest))
				switch variant {
				case "missing":
					quote.Asset = ""
				case "expired":
					quote.Expires = time.Now().Add(-time.Minute).Unix()
				case "future":
					quote.Expires = time.Now().Add(time.Hour).Unix()
				case "unknown-fee":
					quote.FeeCode = "UNTRUSTED_PROVIDER_BODY"
				case "wrong-account":
					quote.Account.ID += "-foreign"
				case "bad-atomic":
					quote.Amount = "1e9"
				case "wrong-recipient":
					quote.Recipient = "0x3333333333333333333333333333333333333333"
				case "wrong-memo":
					quote.Memo = "another operation"
				case "inconsistent-fee":
					quote.FeeReady = true
				}
				return answer(out, quote)
			}
			a.fields["freeDepositAmount"] = "7"
			a.nextFreeDepositMax()
			ui.apply(t)
			button := a.freeDepositMaxButton(account, asset, false)
			if strings.Contains(button.Text, "(0)") || strings.Contains(button.Text, "2803") || a.fields["freeDepositAmount"] != "7" || len(a.freeData().operations) != 0 {
				t.Fatal("unverified quote gained maximum authority", variant, button)
			}
		})
	}
}

func TestMaximumAccountParametersAcceptOnlyExactPublicEncoding(t *testing.T) {
	a, _, _, account, asset := zenDepositMaximumFixture(t)
	account.Parameters = json.RawMessage(`{"walletId":42}`)
	_, _, draft, _ := a.freeDepositMaxDraft()
	quote := zenMaximumQuote(account, asset, paymentQuoteRequest{Recipient: draft.Recipient})
	encoded, _ := json.Marshal(string(account.Parameters))
	quote.Account.Parameters = encoded
	if !validDepositMaximumQuote(quote, account, asset, draft) {
		t.Fatal("public encoding of exact parameters was rejected")
	}
	quote.Account.Parameters = json.RawMessage(`{"walletId":43}`)
	if validDepositMaximumQuote(quote, account, asset, draft) {
		t.Fatal("changed account parameters acquired maximum authority")
	}
}

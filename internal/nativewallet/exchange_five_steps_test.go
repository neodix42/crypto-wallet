package nativewallet

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"localwallet/internal/webui"
)

func TestFiveStepExchangeLegacyProgressMapsWithoutChangingDurableState(t *testing.T) {
	for _, test := range []struct{ saved, visible int }{{1, 1}, {2, 2}, {3, 3}, {4, 5}, {5, 1}} {
		a, _, _, _, saved := freeNativeFixture(t)
		a.wizard = nil
		saved.Step = test.saved
		saved.TransferOperation, saved.TransferAmount = "old-transfer", "6"
		saved.SwapOperation, saved.OutputCoin, saved.OutputAmount = "old-swap", "USDT", "5"
		saved.WithdrawOperation = "old-withdraw"
		raw, _ := json.Marshal(map[string]any{"provider": "bybit", "wizard": saved})
		a.adoptExchangeWizard(raw)
		if a.wizard.viewStep != test.visible || a.wizard.state.Step != test.saved || a.wizard.state.DepositOperation != saved.DepositOperation {
			t.Fatal("visible five-step mapping changed legacy chronology", test, a.wizard)
		}
	}
}

func TestFiveStepExchangeReturnUsesUnifiedOnlyAndSeparateOriginalIdentity(t *testing.T) {
	a, ui, backend, source, saved := freeNativeFixture(t)
	a.event(webui.Event{ID: "wizardStep/4"})
	u := a.freeData()
	u.balances = []wizardBalance{{AccountType: "FUND", Coin: "ETH", Available: "100"}, {AccountType: "UNIFIED", Coin: "ETH", Available: "2.75"}}
	u.outputCoin, u.outputAmount, u.outputAccount = "ETH", "2.5", source.ID
	seedTransferFunds(t, a, "UNIFIED", map[string]string{"ETH": "2.75"})
	if button, _ := findNode(a.exchangePage(), "freeReturn"); button.Disabled || a.fields["freeReturnAmount"] != "2.75" {
		t.Fatal("selected Unified ledger maximum was overwritten by prior swap output")
	}
	a.fields["freeReturnAmount"] = "3"
	if button, _ := findNode(a.exchangePage(), "freeReturn"); !button.Disabled {
		t.Fatal("Funding balance incorrectly covered Unified insufficiency")
	}
	a.fields["freeReturnAmount"] = "2.5"
	moves, reads := 0, 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		switch method {
		case "exchangeVenueTransfer":
			fields := freeRequestFields(t, body)
			if len(fields) != 3 || fields["coin"] != "ETH" || fields["amount"] != "2.5" || fields["fromAccountType"] != "UNIFIED" {
				t.Error("reverse transfer authority changed", fields)
			}
			moves++
			return answer(out, wizardResult{ID: "separate-original-return", Kind: "transfer", State: "CONFIRMED"})
		case "exchangeTransferOptions":
			reads++
			page := nativeTransferPage("UNIFIED", "ETH")
			page.Coins[0].Available = "0.25"
			return answer(out, page)
		case "exchangeWizardLoad":
			return freeSavedAnswer(out, saved, []any{})
		default:
			t.Error("reverse transfer requested unexpected authority", method)
			return errors.New("unexpected reverse method")
		}
	}
	a.wizardAction("freeReturn")
	ui.apply(t)
	a.nextFreeTransferOptions()
	ui.apply(t)
	if moves != 1 || reads != 1 || len(u.operations) != 1 || u.operations[0].Stage != 4 || u.operations[0].ID != "separate-original-return" || a.fields["freeReturnAmount"] != "2.5" || a.freeTransferSelectionCurrent("UNIFIED") || a.wizard.state.DepositOperation != saved.DepositOperation || a.wizard.state.Step != saved.Step {
		t.Fatal("reverse transfer lost original identity, fresh pools or saved chronology", moves, reads, u.operations, a.fields)
	}
	if choices := a.freeTransferChoices("freeReturnAsset"); len(choices) != 1 || choices[0].Available != "0.25" {
		t.Fatal("remaining safe availability was not refreshed", choices)
	}
	if button, _ := findNode(a.exchangePage(), "freeReturn"); !button.Disabled {
		t.Fatal("an old selected transfer was implicitly authorized again")
	}
}

func TestFiveStepExchangeWithdrawalNeverCountsUnifiedOrRequiresItsAvailability(t *testing.T) {
	for _, unified := range []string{"", "0", "1000000"} {
		a, ui, backend, source, saved := freeNativeFixture(t)
		autoStatus(t, a)
		a.event(webui.Event{ID: "wizardStep/5"})
		a.freeData().balances = []wizardBalance{{AccountType: "FUND", Coin: "ETH", Available: "1.25"}, {AccountType: "UNIFIED", Coin: "ETH", Available: unified}}
		d := wizardDestination{AccountID: source.ID, AssetID: saved.SourceAsset, Network: source.Network, NetworkName: "Ethereum", Chain: "ETH", Coin: "ETH", Address: source.Address, Precision: "8", Minimum: "0.001", Fee: "0.0001", PercentageFee: "0"}
		backend.handler = func(g uint64, method string, body, out any) error {
			switch method {
			case "exchangeInventory":
				assertInventoryRead(t, g, method, body)
				page := nativeInventoryPage("ETH")
				page.Rows[0].Funding = freeInventoryPool{State: "observed", WalletBalance: "1.25"}
				page.Rows[0].Unified = freeInventoryPool{State: "unknown"}
				if unified != "" {
					page.Rows[0].Unified = freeInventoryPool{State: "observed", WalletBalance: unified}
				}
				return answer(out, page)
			case "exchangeWithdrawOptions":
				assertCoinWithdrawalRead(t, method, body, source, "ETH")
				return answer(out, readyRegisteredWithdrawalReply(d, "", "1.25"))
			default:
				t.Error("withdrawal observation acquired economic authority", method)
				return errors.New("unexpected withdrawal observation")
			}
		}
		a.nextFreeInventory()
		ui.apply(t)
		a.event(webui.Event{ID: "freeSelectWithdrawal/ETH"})
		ui.apply(t)
		a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: source.ID + "|ETH|"})
		if a.freeWithdrawalAvailable("ETH") != "1.25" || a.fields["freeWithdrawAmount"] != "1.25" {
			t.Fatal("withdrawal used Unified funds or blocked known Funding", unified)
		}
		if button, _ := findNode(a.exchangePage(), "freeWithdraw"); button.Disabled {
			t.Fatal("Funded withdrawal unavailable", unified)
		}
		a.fields["freeWithdrawAmount"] = "1.26"
		if button, _ := findNode(a.exchangePage(), "freeWithdraw"); !button.Disabled {
			t.Fatal("withdrawal implicitly used Unified", unified)
		}
		if strings.Contains(viewText(a.exchangePage()), "Available Funding + Unified") {
			t.Fatal("combined withdrawal source still advertised")
		}
	}
}

func TestFiveStepExchangeSpotReadsDeclareIndependentSpotPolicy(t *testing.T) {
	a, ui, backend, market := nativeSpotFixture(t, "Buy")
	a.freeSpotState().markets, a.freeSpotState().catalogueAt = nil, time.Time{}
	a.fields["freeTradeAmount"] = "NaN" // Invalid drafts cannot block read-only discovery.
	calls := []string{}
	backend.handler = func(_ uint64, method string, body, out any) error {
		calls = append(calls, method)
		switch method {
		case "exchangeSpotCatalogue":
			if len(freeRequestFields(t, body)) != 0 {
				t.Error("catalogue acquired wallet or economic authority", body)
			}
			return nativeSpotCatalogue(out, nativeSpotMarkets())
		case "exchangeSpotQuote":
			f := freeRequestFields(t, body)
			if len(f) != 2 || f["symbol"] != market.Symbol || f["side"] != "Buy" {
				t.Error("quote did not use the exact independently selected venue market", f)
			}
			return answer(out, nativeSpotQuote(market, "Buy", "10"))
		default:
			t.Error("spot reads requested unrelated authority", method)
			return errors.New("unexpected spot read")
		}
	}
	a.wizardAction("freeRefreshPairs")
	ui.apply(t)
	a.event(webui.Event{ID: "field/freePair", Value: market.Symbol})
	a.wizardAction("freeRefreshMarket")
	ui.apply(t)
	if strings.Join(calls, ",") != "exchangeSpotCatalogue,exchangeSpotQuote" || len(a.freeData().operations) != 0 || a.busy || a.background || !a.freeSpotQuoteCurrent() {
		t.Fatal("read-only Spot discovery acquired chronology or payment authority", calls)
	}
}

func TestFiveStepExchangePendingReturnReconcilesOriginalAndRefreshesFunding(t *testing.T) {
	a, ui, backend, source, saved := freeNativeFixture(t)
	a.event(webui.Event{ID: "wizardStep/4"})
	u := a.freeData()
	u.operations = []freeExchangeOperation{{Stage: 4, AccountID: source.ID, AssetID: saved.SourceAsset, wizardResult: wizardResult{ID: "pending-return", Kind: "transfer", State: "PENDING"}}}
	a.fields["freeReturnAmount"], a.fields["freeWithdrawAmount"] = "5", "1"
	u.transferDefaults = map[string]string{"freeReturnAmount": "5"} // Submitted amount remains managed until edited.
	calls := []string{}
	backend.handler = func(_ uint64, method string, body, out any) error {
		calls = append(calls, method)
		switch method {
		case "exchangeReconcile":
			if freeRequestFields(t, body)["id"] != "pending-return" {
				t.Error("return reconcile replaced identity")
			}
			return answer(out, wizardResult{ID: "pending-return", Kind: "transfer", State: "CONFIRMED"})
		case "exchangeFundingBalances":
			return answer(out, map[string]any{"balances": []wizardBalance{{AccountType: "FUND", Coin: "ETH", Available: "5"}, {AccountType: "UNIFIED", Coin: "ETH", Available: "0"}}})
		default:
			t.Error("return tracker issued an economic request", method)
			return errors.New("unexpected tracker method")
		}
	}
	if !a.nextFreeExchangeCheck() {
		t.Fatal("pending return was not tracked")
	}
	ui.apply(t)
	if strings.Join(calls, ",") != "exchangeReconcile,exchangeFundingBalances" || u.operations[0].State != "CONFIRMED" || a.fields["freeReturnAmount"] != "5" || a.freeTransferSelectionCurrent("UNIFIED") || a.fields["freeWithdrawAmount"] != "1" || a.freeWithdrawalAvailable("ETH") != "5" {
		t.Fatal("return completion failed to refresh source pools", calls, a.fields)
	}
}

func TestFiveStepExchangeHasNoLegacyBybitTradingBypass(t *testing.T) {
	a, ui, backend, _, _ := freeNativeFixture(t)
	backend.handler = func(_ uint64, method string, _, _ any) error {
		t.Error("stale legacy Bybit event reached backend", method)
		return errors.New("unexpected legacy event")
	}
	a.fields["exchangeMode"] = "existing"
	a.event(webui.Event{ID: "wizardAdvanced"})
	page := a.exchangePage()
	if a.wizard.viewStep != 3 {
		t.Fatal("old navigation did not select the safe swap view")
	}
	for _, id := range []string{"wizardAdvanced", "exchangeQuote", "exchangeSwap", "exchangeWithdraw"} {
		if _, exists := findNode(page, id); exists {
			t.Fatal("legacy Bybit controls still reachable", id)
		}
	}
	for _, id := range []string{"exchangeQuote", "exchangeDeposit", "exchangeSwap", "exchangeWithdraw"} {
		a.event(webui.Event{ID: id})
		if a.busy || len(ui.queue) != 0 {
			t.Fatal("stale legacy Bybit event acquired authority", id)
		}
	}
	for _, value := range []string{"-1", "1e3", "0", "NaN"} {
		a.fields["freeTradeAmount"] = value
		field, _ := findNode(a.exchangePage(), "field/freeTradeAmount")
		if !strings.Contains(field.Error, "positive decimal amount") {
			t.Fatal("disconnected swap lost numeric feedback", value, field)
		}
	}
	a.fields["freeTradeAmount"], a.fields["slippage"] = "1", "2"
	field, _ := findNode(a.exchangePage(), "field/slippage")
	if !strings.Contains(field.Error, "0.01% to 1%") {
		t.Fatal("disconnected swap lost slippage bounds", field)
	}
}

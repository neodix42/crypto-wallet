package nativewallet

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"localwallet/internal/webui"
)

func TestGRAMReturnDefaultFollowsUntouchedZeroToAvailableFive(t *testing.T) {
	a, _ := gramSwapGateFixture(t, "Sell")
	a.wizard.viewStep = 4
	a.freeData().balances = []wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "5.99998566"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "0"}}
	seedTransferFunds(t, a, "UNIFIED", map[string]string{"GRAM": "0"})
	a.exchangePage()
	if a.fields["freeReturnAmount"] != "" || a.fields["freeReturnAsset"] != "" {
		t.Fatal("zero source became a selectable transfer suggestion")
	}
	a.freeData().balances = []wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "0.99998566"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "5"}}
	seedTransferFunds(t, a, "UNIFIED", map[string]string{"GRAM": "5"})
	page := a.exchangePage()
	if a.fields["freeReturnAmount"] != "5" {
		t.Fatal("old zero suggestion did not follow fresh Unified funds", a.fields)
	}
	if button, _ := findNode(page, "freeReturn"); button.Disabled {
		t.Fatal("fresh five-GRAM return stayed disabled", viewText(page))
	}
}

func TestGRAMReturnBalanceRefreshPreservesUserAmountOrClearedDraft(t *testing.T) {
	for _, value := range []string{"3", "", "6"} {
		t.Run(value, func(t *testing.T) {
			a, _ := gramSwapGateFixture(t, "Sell")
			a.wizard.viewStep = 4
			a.freeData().balances = []wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "1"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "5"}}
			seedTransferFunds(t, a, "UNIFIED", map[string]string{"GRAM": "5"})
			a.exchangePage()
			a.event(webui.Event{ID: "field/freeReturnAmount", Value: value})
			a.freeData().balances = []wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "1"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "4"}}
			seedTransferFunds(t, a, "UNIFIED", map[string]string{"GRAM": "4"})
			page := a.exchangePage()
			if a.fields["freeReturnAmount"] != value {
				t.Fatal("refresh overwrote the entered or cleared draft", value, a.fields)
			}
			button, _ := findNode(page, "freeReturn")
			if button.Disabled != (value != "3") {
				t.Fatal("draft was not checked against actual Unified balance", value, button)
			}
		})
	}
}

func TestExchangeExpiredQuoteExplainsDisabledSwapAndHasNoManualStatusButtons(t *testing.T) {
	a, account := gramSwapGateFixture(t, "Sell")
	quote := *a.freeSpotState().quote
	quote.ObservedAt = time.Now().Add(-3 * time.Minute).Format(time.RFC3339Nano)
	a.freeSpotState().quote = &quote
	a.exchange, _ = json.Marshal(map[string]any{"provider": "bybit", "connected": true, "operations": []map[string]string{{"provider": "bybit", "id": "restored-transfer", "kind": "transfer", "state": "PENDING", "accountId": account.ID, "assetId": "ton-mainnet:TON"}}})
	page := a.exchangePage()
	button, _ := findNode(page, "freeSwap")
	if !button.Disabled || !strings.Contains(button.Tooltip, "refresh its current trading limits") {
		t.Fatal("expired quote silently enabled an order or lost its refresh reason", button)
	}
	gear, exists := findNode(page, "observationStatus/spotMarket")
	if !exists || gear.Kind != "label" || gear.Tooltip == "" {
		t.Fatal("expired market lost the stable explanatory observation", gear)
	}
	var text []string
	var collect func([]webui.Node)
	collect = func(nodes []webui.Node) {
		for _, n := range nodes {
			text = append(text, n.Text)
			collect(n.Children)
		}
	}
	collect(page)
	if strings.Contains(strings.Join(text, " "), "checking automatically") || strings.Contains(strings.Join(text, " "), "Original deposit status") {
		t.Fatal("hidden bookkeeping was rendered as a workflow gate")
	}
	for _, id := range []string{"exchangeReconcile/restored-transfer", "freeCheck/restored-transfer"} {
		if _, exists := findNode(page, id); exists {
			t.Fatal("manual original-transfer check still shown", id)
		}
	}
}

func TestFreshTransferBalanceUpdatesQuoteFundsWithoutRenewingMarketRules(t *testing.T) {
	a, _ := gramSwapGateFixture(t, "Sell")
	var quote map[string]any
	if json.Unmarshal(a.freeData().quote, &quote) != nil {
		t.Fatal("quote")
	}
	observed := quote["observedAt"]
	quote["balances"] = []wizardBalance{{AccountType: "UNIFIED", Coin: "GRAM", Available: "0"}, {AccountType: "UNIFIED", Coin: "USDT", Available: "2"}}
	a.freeData().quote, _ = json.Marshal(quote)
	if a.freeTradeValidation().SwapValid {
		t.Fatal("unfunded trade started enabled")
	}
	a.setFreeBalances([]wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "0.99998566"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "5"}})
	if !a.freeTradeValidation().SwapValid {
		t.Fatal("fresh five-GRAM observation did not update available funds", a.freeTradeValidation())
	}
	if json.Unmarshal(a.freeData().quote, &quote) != nil || quote["observedAt"] != observed {
		t.Fatal("balance observation renewed market freshness")
	}
	quote["observedAt"] = nowToExchangeMilliseconds(time.Now().Add(-3 * time.Minute))
	a.freeData().quote, _ = json.Marshal(quote)
	a.setFreeBalances([]wizardBalance{{AccountType: "UNIFIED", Coin: "GRAM", Available: "5"}})
	if a.freeTradeValidation().SwapValid {
		t.Fatal("balance refresh revived expired market rules")
	}
}

func TestFailedPostTransferRefreshCannotRetainQuoteSpendability(t *testing.T) {
	a, _ := gramSwapGateFixture(t, "Sell")
	if !a.freeTradeValidation().SwapValid {
		t.Fatal("fixture")
	}
	a.setFreeBalances([]wizardBalance{})
	if a.freeTradeValidation().SwapValid {
		t.Fatal("failed balance observation preserved available quote funds")
	}
}

func TestPartialTransferObservationCannotRetainUnobservedUnifiedFunds(t *testing.T) {
	a, _ := gramSwapGateFixture(t, "Sell")
	a.setFreeBalances([]wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "1"}})
	if a.freeTradeValidation().SwapValid {
		t.Fatal("partial refresh retained unobserved Unified funds")
	}
}

func TestRestoredGRAMTransferRefreshesSpotAndRequiresExplicitReturnSelection(t *testing.T) {
	a, account := gramSwapGateFixture(t, "Sell")
	ui := a.ui.(*testFrontend)
	backend := a.core.(*testBackend)
	original := strings.Repeat("c", 32)
	a.active = "exchange"
	a.exchange, _ = json.Marshal(map[string]any{"provider": "bybit", "connected": true, "endpoint": "https://api.bybit.com", "keySuffix": "test", "operations": []map[string]string{{"provider": "bybit", "id": original, "kind": "transfer", "state": "PENDING", "accountId": account.ID, "assetId": "ton-mainnet:TON"}}})
	a.freeSpotState().connection, _, _ = a.freeTrackingStatus()
	a.freeData().balances = []wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "5.99998566"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "0"}}
	a.wizard.viewStep = 4
	page := a.exchangePage()
	button, _ := findNode(page, "freeReturn")
	if _, found := findNode(page, "field/freeReturnAsset"); found || !button.Disabled || a.fields["freeReturnAmount"] != "" {
		t.Fatal("zero or unverified funds became a transferable default")
	}
	a.wizard.viewStep = 3
	if button, _ := findNode(a.exchangePage(), "freeSwap"); button.Disabled {
		t.Fatal("older unresolved original blocked independently verified current venue quote")
	}
	var calls []string
	backend.handler = func(_ uint64, method string, body, out any) error {
		calls = append(calls, method)
		switch method {
		case "exchangeReconcile":
			if f := freeRequestFields(t, body); len(f) != 2 || f["id"] != original || f["provider"] != "bybit" {
				t.Error("reconciliation replaced its original identity", f)
			}
			return answer(out, wizardResult{ID: original, Kind: "transfer", State: "CONFIRMED"})
		case "exchangeFundingBalances":
			return answer(out, map[string]any{"balances": []wizardBalance{{AccountType: "FUND", Coin: "GRAM", Available: "0.99998566"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "5"}}})
		case "exchangeTransferOptions":
			if f := freeRequestFields(t, body); (len(f) != 2 && len(f) != 3) || f["fromAccountType"] != "UNIFIED" || f["cursor"] != "" || f["coin"] != nil && f["coin"] != "GRAM" {
				t.Error("available-funds read acquired wallet/payment authority", f)
			}
			page := nativeTransferPage("UNIFIED", "GRAM")
			page.Coins[0].Available = "5"
			return answer(out, page)
		case "exchangeSpotQuote":
			if f := freeRequestFields(t, body); len(f) != 2 || f["symbol"] != "GRAMUSDT" || f["side"] != "Sell" {
				t.Error("post-transfer market observation changed exact venue identity", f)
			}
			m := freeSpotMarket{Symbol: "GRAMUSDT", BaseCoin: "GRAM", QuoteCoin: "USDT", Status: "Trading", Tradable: true}
			quote := nativeSpotQuote(m, "Sell", "5")
			quote.LastPrice, quote.BidPrice, quote.AskPrice = "1.176", "1.175", "1.177"
			quote.BasePrecision, quote.QuotePrecision, quote.MinOrderAmount, quote.MaxOrderQty = "0.01", "0.00001", "5", "100200"
			return answer(out, quote)
		default:
			t.Error("automatic tracker requested financial authority", method)
			return nil
		}
	}
	if !a.nextFreeExchangeCheck() {
		t.Fatal("persisted transfer was not resumed automatically")
	}
	ui.apply(t)
	if strings.Join(calls, ",") != "exchangeReconcile,exchangeFundingBalances" {
		t.Fatal("automatic tracker did not use its exact original readonly lookup", calls)
	}
	if button, _ := findNode(a.exchangePage(), "freeSwap"); !button.Disabled {
		t.Fatal("pre-transfer quote retained spendability after venue funds changed")
	}
	if !a.nextFreeSpotRead() {
		t.Fatal("current market/funds were not automatically rechecked after transfer")
	}
	ui.apply(t)
	if button, _ := findNode(a.exchangePage(), "freeSwap"); button.Disabled {
		t.Fatal("fresh independent five-GRAM market quote remained gated by original bookkeeping")
	}
	a.wizard.viewStep = 4
	if !a.nextFreeTransferOptions() {
		t.Fatal("current positive-safe Unified funds did not refresh automatically")
	}
	ui.apply(t)
	page = a.exchangePage()
	if a.fields["freeReturnAsset"] != "" || a.fields["freeReturnAmount"] != "" {
		t.Fatal("automatic observation selected a return asset")
	}
	seedTransferLedger(t, a, "UNIFIED", map[string]string{"GRAM": "5"})
	a.event(webui.Event{ID: "freeSelectTransfer/UNIFIED/GRAM"})
	ui.apply(t)
	page = a.exchangePage()
	if a.fields["freeReturnAsset"] != "GRAM" || a.fields["freeReturnAmount"] != "5" {
		t.Fatal("fresh exact five-GRAM venue funds did not replace the absent return option", a.fields)
	}
	if button, _ := findNode(page, "freeReturn"); button.Disabled {
		t.Fatal("fresh five-GRAM return remained disabled")
	}
	if strings.Join(calls, ",") != "exchangeReconcile,exchangeFundingBalances,exchangeSpotQuote,exchangeTransferOptions,exchangeTransferOptions" {
		t.Fatal("read-only recovery acquired extra authority", calls)
	}
	if strings.Contains(viewText(page), "Check original") || strings.Contains(viewText(page), "Refresh original operation") {
		t.Fatal("manual original-status check still rendered")
	}
}

package nativewallet

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func stablecoinFreeFixture(t *testing.T) (*App, *testFrontend, *testBackend, model.Account) {
	t.Helper()
	a, ui, backend, _, _ := freeNativeFixture(t)
	for _, account := range a.state.Accounts {
		if account.Network == "ton-mainnet" {
			a.fields["freeAccount"], a.fields["freeAsset"] = account.ID, "ton-mainnet:TON"
			a.freeData().balances = []wizardBalance{
				{AccountType: "FUND", Coin: "GRAM", Available: "0.99998566"}, {AccountType: "UNIFIED", Coin: "GRAM", Available: "5"},
				{AccountType: "FUND", Coin: "USDT", Available: "0"}, {AccountType: "UNIFIED", Coin: "USDT", Available: "12.5"},
				{AccountType: "FUND", Coin: "USDC", Available: "8.125"}, {AccountType: "UNIFIED", Coin: "USDC", Available: "9.5"},
			}
			return a, ui, backend, account
		}
	}
	t.Fatal("public fixture lacks TON")
	return nil, nil, nil, model.Account{}
}

func freeChoiceForCoin(t *testing.T, a *App, coin string) freeOwnedAsset {
	t.Helper()
	for _, choice := range a.freeOwnedAssets() {
		if choice.asset.Symbol == coin {
			return choice
		}
	}
	t.Fatal("owned reviewed coin choice missing", coin)
	return freeOwnedAsset{}
}

func TestFreeAllReportedAssetsRemainVisibleOnAllFiveIndependentPages(t *testing.T) {
	a, _, backend, source := stablecoinFreeFixture(t)
	autoStatus(t, a)
	connection, _, _ := a.freeTrackingStatus()
	observed := nativeInventoryPage("USDT", "USDC", "ZEN", "BTC", "VENUECOIN")
	observed.Rows[0].Funding.WalletBalance = "0"
	observed.Rows[0].Funding.Available = "0"
	observed.Rows[0].Unified = freeInventoryPool{State: "observed", WalletBalance: "12.5"}
	observed.Rows[1].Funding.WalletBalance = "8.125"
	observed.Rows[1].Unified = freeInventoryPool{State: "observed", WalletBalance: "9.5"}
	observed.Rows = append(observed.Rows,
		freeInventoryRow{Coin: "FUNDONLY", Funding: freeInventoryPool{State: "observed", WalletBalance: "4.5"}, Unified: freeInventoryPool{State: "observed", WalletBalance: "0"}},
		freeInventoryRow{Coin: "ALLZERO", Funding: freeInventoryPool{State: "observed", WalletBalance: "0.000"}, Unified: freeInventoryPool{State: "observed", WalletBalance: "0"}},
	)
	observed.Total = len(observed.Rows)
	a.freeData().inventory = &freeExchangeInventory{page: &observed, connection: connection}
	backend.handler = func(_ uint64, method string, _, _ any) error {
		t.Error("navigation acquired backend authority", method)
		return errors.New("unexpected navigation call")
	}
	for _, step := range []string{"1", "2", "3", "4", "5"} {
		a.event(webui.Event{ID: "wizardStep/" + step})
		page := a.exchangePage()
		summary, ok := findNode(page, "freeExchangeBalancesTable")
		columns, rows := 3, 7
		if step == "3" {
			columns, rows = 2, 6
		} else if step == "5" {
			columns, rows = 2, 6
		}
		if !ok || summary.Kind != "column" || len(summary.Children) != rows {
			t.Fatal("complete reported-asset balances missing", step, summary)
		}
		expectedValues := []string{"USDC", "ZEN", "BTC", "VENUECOIN"}
		if step == "5" {
			expectedValues = append(expectedValues, "Funding balance", "8.125", "FUNDONLY", "4.5")
		} else {
			expectedValues = append(expectedValues, "Unified balance", "USDT", "12.5", "9.5")
		}
		for _, expected := range expectedValues {
			if !strings.Contains(viewText(summary), expected) {
				t.Fatal("reported asset balance missing", step, expected)
			}
		}
		usdt, usdtVisible := findNode(summary.Children, "freeBalance/USDT")
		if step == "3" {
			if summary.Children[0].Children[1].Text != "Unified balance" || usdt.Children[1].Text != "12.5" || strings.Contains(viewText(summary), "Funding balance") || strings.Contains(viewText(summary), "8.125") {
				t.Fatal("Swap projected Funding amounts into its Unified-only table", summary)
			}
		} else if step == "5" {
			if usdtVisible || summary.Children[0].Children[1].Text != "Funding balance" || strings.Contains(viewText(summary), "Unified balance") || strings.Contains(viewText(summary), "12.5") || strings.Contains(viewText(summary), "9.5") {
				t.Fatal("Withdraw projected Unified holdings or a verified zero Funding row", summary)
			}
		} else if summary.Children[0].Children[1].Text != "Funding balance" || usdt.Children[1].Text != "0" || !strings.Contains(viewText(summary), "8.125") {
			t.Fatal("Funding/Unified observations or explicit zero were lost", summary)
		}
		for _, line := range summary.Children {
			if line.Kind != "row" || len(line.Children) != columns {
				t.Fatal("compact balances repeated network rows", step, line)
			}
			if step == "3" {
				for _, cell := range line.Children {
					if cell.Kind != "label" {
						t.Fatal("Unified-only observations acquired row-selection authority", cell)
					}
				}
			}
		}
		if _, found := findNode(summary.Children, "freeBalance/ALLZERO"); found {
			t.Fatal("known zero in both pools was visible by default", step)
		}
		_, fundingOnly := findNode(summary.Children, "freeBalance/FUNDONLY")
		if fundingOnly == (step == "3") {
			t.Fatal("zero filtering did not follow the visible balance columns", step)
		}
		checkbox, found := findNode(page, "field/freeShowZeroBalances")
		if !found || checkbox.Kind != "check" || checkbox.Value != "false" {
			t.Fatal("zero-balance visibility is not explicitly default-off", checkbox)
		}
		a.event(webui.Event{ID: "field/freeShowZeroBalances", Value: "true"})
		shown, _ := findNode(a.exchangePage(), "freeExchangeBalancesTable")
		if len(shown.Children) != 8 {
			t.Fatal("showing zero balances failed to restore each reported row", step, shown)
		}
		a.event(webui.Event{ID: "field/freeShowZeroBalances", Value: "false"})
		_, catalogue := findNode(page, "freeExchangeInventoryTable")
		if catalogue {
			t.Fatal("network catalogue appeared before explicitly loading it", step)
		}
		_, load := findNode(page, "freeLoadInventory")
		if load != (step == "1" || step == "5") {
			t.Fatal("optional network catalogue loading is unavailable on Deposit/Withdraw", step)
		}
		if _, found := findNode(page, "freeStablecoinBalances"); found {
			t.Fatal("superseded two-coin table remains visible")
		}
		if _, ok := findNode(page, "freeRefreshBalances"); !ok {
			t.Fatal("current pools cannot be refreshed on this page", step)
		}
		if a.fields["freeAccount"] != source.ID || a.fields["freeAsset"] != "ton-mainnet:TON" {
			t.Fatal("visiting a custody page changed the deposit descriptor")
		}
	}
	a.freeData().inventory.page = nil
	if summary, _ := findNode(a.exchangePage(), "freeExchangeBalancesTable"); len(summary.Children) != 1 {
		t.Fatal("unobserved assets were fabricated", summary)
	}
}

func TestFreeMoveSelectorsBindOwnedStablecoinIndependentlyOfGRAMDeposit(t *testing.T) {
	for _, stage := range []int{2, 4} {
		for _, coin := range []string{"USDT", "USDC"} {
			t.Run(string(rune('0'+stage))+"-"+coin, func(t *testing.T) {
				a, ui, backend, source := stablecoinFreeFixture(t)
				a.wizard.viewStep = stage
				key, amountField, action := "freeMoveAsset", "freeMoveAmount", "freeMove"
				if stage == 4 {
					key, amountField, action = "freeReturnAsset", "freeReturnAmount", "freeReturn"
				}
				choice := freeChoiceForCoin(t, a, coin)
				if coin == "USDC" && choice.account.Network == source.Network {
					t.Fatal("USDC fabricated on TON")
				}
				from := "FUND"
				if stage == 4 {
					from = "UNIFIED"
				}
				seedTransferFunds(t, a, from, map[string]string{coin: "9.5"})
				a.event(webui.Event{ID: "field/" + key, Value: coin})
				a.freeData().balances = []wizardBalance{{AccountType: "FUND", Coin: coin, Available: "8.125"}, {AccountType: "UNIFIED", Coin: coin, Available: "9.5"}}
				a.event(webui.Event{ID: "field/" + amountField, Value: "1.25"})
				a.freeData().operations = []freeExchangeOperation{{Stage: stage, wizardResult: wizardResult{ID: "old-uncertain-transfer", Kind: "transfer", State: "UNKNOWN"}}}
				a.freeData().balanceScope = choice.id() + "|" + string(rune('0'+stage))
				a.freeData().balanceCheckedAt = time.Now()
				writes := 0
				backend.handler = func(_ uint64, got string, body, out any) error {
					switch got {
					case "exchangeVenueTransfer":
						if a.freeData().balanceScope != "" {
							t.Error("a new action retained the previous custody refresh throttle")
						}
						f := freeRequestFields(t, body)
						if len(f) != 3 || f["fromAccountType"] != from || f["amount"] != "1.25" || f["coin"] != coin {
							t.Error("transfer did not bind the selected positive venue coin", f)
						}
						writes++
						return answer(out, wizardResult{ID: "new-distinct-" + coin, Kind: "transfer", State: "CONFIRMED"})
					case "exchangeFundingBalances":
						f := freeRequestFields(t, body)
						if f["accountId"] != choice.account.ID || f["assetId"] != choice.asset.ID {
							t.Error("post-transfer read selected the deposit asset", f)
						}
						return answer(out, map[string]any{"balances": a.freeData().balances})
					case "exchangeWizardLoad":
						return answer(out, map[string]any{"operations": []any{}})
					default:
						t.Error("independent transfer requested unrelated authority", got)
						return errors.New("unexpected method")
					}
				}
				if button, _ := findNode(a.exchangePage(), action); button.Disabled {
					t.Fatal("selected affordable stablecoin stayed disabled")
				}
				a.freeExchangeAction(action)
				ui.apply(t)
				if writes != 1 || a.fields["freeAccount"] != source.ID || a.fields["freeAsset"] != "ton-mainnet:TON" || a.freeData().operations[0].State != "UNKNOWN" {
					t.Fatal("transfer changed the deposit asset or older request")
				}
			})
		}
	}
}

func TestFreeStablecoinSelectionPreservesIndependentDraftsAndRejectsForeignDescriptor(t *testing.T) {
	a, _, backend, _ := stablecoinFreeFixture(t)
	a.wizard.viewStep = 4
	usdc := freeChoiceForCoin(t, a, "USDC")
	seedTransferFunds(t, a, "UNIFIED", map[string]string{"USDC": "5"})
	a.event(webui.Event{ID: "field/freeReturnAsset", Value: "USDC"})
	a.event(webui.Event{ID: "field/freeReturnAmount", Value: "3"})
	a.setFreeBalances([]wizardBalance{{AccountType: "UNIFIED", Coin: "USDC", Available: "5"}})
	a.freeRefreshTransferDrafts()
	if a.fields["freeReturnAmount"] != "3" {
		t.Fatal("fresh stablecoin balance replaced the entered amount")
	}
	a.freeData().outputCoin, a.freeData().outputAccount = "USDT", usdc.account.ID
	a.freeSelectOutput()
	if a.fields["freeReturnAsset"] != "USDC" || a.fields["freeReturnAmount"] != "3" {
		t.Fatal("late swap output replaced an independently selected return asset")
	}
	backend.handler = func(_ uint64, method string, _, _ any) error {
		t.Error("forged descriptor requested backend authority", method)
		return errors.New("unexpected authority")
	}
	a.event(webui.Event{ID: "field/freeReturnAsset", Value: "not-owned|USDC"})
	a.fields["freeReturnAmount"] = "1"
	if button, _ := findNode(a.exchangePage(), "freeReturn"); !button.Disabled {
		t.Fatal("forged descriptor enabled a transfer")
	}
	a.freeExchangeAction("freeReturn")
	if a.busy || a.view().ErrorNotice == nil {
		t.Fatal("forged descriptor did not fail before preparation")
	}
}

func TestFreeWithdrawalSelectsUSDCAndUSDTWithExactOwnedNetworkRoutes(t *testing.T) {
	for _, coin := range []string{"USDT", "USDC"} {
		t.Run(coin, func(t *testing.T) {
			a, ui, backend, source := stablecoinFreeFixture(t)
			autoStatus(t, a)
			a.wizard.viewStep = 5
			choice := freeChoiceForCoin(t, a, coin)
			d := wizardDestination{AccountID: choice.account.ID, AssetID: choice.asset.ID, Network: choice.account.Network, Chain: "ETH", Coin: coin, Address: choice.account.Address, NetworkName: a.network(choice.account.Network).Name, Index: choice.account.GroupIndex(), Precision: "6", Minimum: "1", Fee: "0.1", PercentageFee: "0"}
			wrong := d
			wrong.Coin = "GRAM"
			wrongAddress := d
			wrongAddress.Address = "foreign-receiving-address"
			withdrawals := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				switch method {
				case "exchangeInventory":
					page := nativeInventoryPage(coin)
					page.Rows[0].Funding = freeInventoryPool{State: "observed", WalletBalance: "8.125"}
					page.Rows[0].Unified = freeInventoryPool{State: "observed", WalletBalance: "100"}
					return answer(out, page)
				case "exchangeWithdrawOptions":
					assertCoinWithdrawalRead(t, method, body, source, coin)
					response := readyRegisteredWithdrawalReply(d, choice.asset.Contract, "8.125")
					response["destinations"] = []wizardDestination{wrong, wrongAddress, d}
					return answer(out, response)
				case "exchangeWithdraw":
					f := freeRequestFields(t, body)
					if f["accountId"] != d.AccountID || f["assetId"] != d.AssetID || f["amount"] != "5.125" || f["fundingOnly"] != true || f["existingFunds"] != true || f["address"] != nil {
						t.Error("withdrawal changed the owned asset/address or funding-only policy", f)
					}
					withdrawals++
					return answer(out, wizardResult{ID: "new-stable-withdrawal", Kind: "withdraw", State: "SUBMITTED"})
				case "exchangeWizardLoad":
					return answer(out, map[string]any{"operations": []any{}})
				default:
					t.Error("withdrawal made an implicit transfer or unrelated call", method)
					return errors.New("unexpected withdrawal method")
				}
			}
			a.nextFreeInventory()
			ui.apply(t)
			a.event(webui.Event{ID: "freeSelectWithdrawal/" + coin})
			ui.apply(t)
			a.event(webui.Event{ID: "field/freeWithdrawalNetwork", Value: d.AccountID + "|ETH|" + choice.asset.Contract})
			if len(a.freeData().destinations) != 1 || a.fields["freeWithdrawAmount"] != "8.125" {
				t.Fatal("wrong coin/foreign address retained or Funding default lost", a.freeData().destinations, a.fields)
			}
			a.event(webui.Event{ID: "field/freeWithdrawAmount", Value: "5.125"})
			if button, _ := findNode(a.exchangePage(), "freeWithdraw"); button.Disabled {
				t.Fatal("stablecoin withdrawal stayed disabled")
			}
			a.freeExchangeAction("freeWithdraw")
			ui.apply(t)
			if withdrawals != 1 || a.fields["freeAsset"] != "ton-mainnet:TON" {
				t.Fatal("stablecoin withdrawal replaced the GRAM deposit selection")
			}
		})
	}
}

func TestFreeStablecoinOptionalTransferReadIsReadOnlyAndDiscardsStaleObservations(t *testing.T) {
	for _, change := range []string{"none", "view", "provider", "generation", "newer-funds", "error"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, _ := stablecoinFreeFixture(t)
			a.wizard.viewStep = 4
			u := a.freeData()
			lastActivity := a.lastActivity
			backend.handler = func(_ uint64, method string, body, out any) error {
				if method != "exchangeTransferOptions" {
					t.Error("automatic overview requested economic authority", method)
				}
				if change == "error" {
					return errors.New("PRIVATE_PROVIDER_CANARY")
				}
				page := nativeTransferPage("UNIFIED", "USDC")
				page.Coins[0].Available = "7"
				return answer(out, page)
			}
			if !a.nextFreeTransferOptions() || a.busy || a.background || a.nextFreeTransferOptions() || a.lastActivity != lastActivity {
				t.Fatal("overview read blocked navigation, extended activity or duplicated its request")
			}
			switch change {
			case "view":
				a.event(webui.Event{ID: "wizardStep/2"})
			case "provider":
				a.fields["exchangeProvider"] = "binance"
			case "generation":
				backend.generation.Add(1)
			case "newer-funds":
				a.invalidateFreeVenueObservations()
				seedTransferFunds(t, a, "UNIFIED", map[string]string{"USDC": "3"})
			}
			ui.apply(t)
			if u.balanceChecking || a.busy || a.background || a.view().ErrorNotice != nil || len(a.errorQueue) != 0 || strings.Contains(viewText(a.exchangePage()), "PRIVATE_PROVIDER_CANARY") {
				t.Fatal("read-only refresh retained work or exposed an error dialog")
			}
			choices := a.freeTransferChoices("freeReturnAsset")
			if change == "none" && (len(choices) != 1 || choices[0].Coin != "USDC" || choices[0].Available != "7" || a.nextFreeTransferOptions()) {
				t.Fatal("fresh stablecoin pools missing or polling throttle lost")
			}
			if change == "newer-funds" && (len(choices) != 1 || choices[0].Available != "3") {
				t.Fatal("old background observation replaced newer funds")
			}
			if change == "view" && wizardAvailable(u.balances, "UNIFIED", "USDC") != "9.5" {
				t.Fatal("old page read changed the new page")
			}
			if change == "generation" && !a.state.Locked {
				t.Fatal("generation change did not invalidate the session")
			}
			if change == "error" && len(choices) != 0 {
				t.Fatal("failed overview retained spendable or zero balance")
			}
		})
	}
}

func TestFreeStablecoinOptionalTransferReadKeepsTypedTransferAndQuoteAge(t *testing.T) {
	a, ui, backend, _ := stablecoinFreeFixture(t)
	a.wizard.viewStep = 4
	seedTransferFunds(t, a, "UNIFIED", map[string]string{"USDC": "9.5"})
	a.event(webui.Event{ID: "field/freeReturnAsset", Value: "USDC"})
	a.event(webui.Event{ID: "field/freeReturnAmount", Value: "3"})
	at := time.Now().Add(-30 * time.Second).UnixMilli()
	a.freeData().quote, _ = json.Marshal(map[string]any{"observedAt": at, "balances": []wizardBalance{{AccountType: "UNIFIED", Coin: "USDC", Available: "9.5"}}})
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method != "exchangeTransferOptions" {
			t.Error("balance read requested another method", method)
		}
		page := nativeTransferPage("UNIFIED", "USDC")
		page.Coins[0].Available = "5"
		return answer(out, page)
	}
	a.freeData().transferOptions["UNIFIED"].checkedAt = time.Now().Add(-time.Minute)
	if !a.nextFreeTransferOptions() {
		t.Fatal("automatic stablecoin overview did not start")
	}
	ui.apply(t)
	var quote struct{ ObservedAt int64 }
	if json.Unmarshal(a.freeData().quote, &quote) != nil || quote.ObservedAt != at || a.fields["freeReturnAmount"] != "3" {
		t.Fatal("balance read renewed market authority or overwrote the entered draft")
	}
}

package nativewallet

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func freeBitcoinSource(t *testing.T, a *App) (model.Account, model.Asset) {
	t.Helper()
	for _, account := range a.state.Accounts {
		if account.Network == "bitcoin-mainnet" && account.Family == "bitcoin" {
			for _, asset := range a.network(account.Network).Assets {
				if asset.ID == "bitcoin-mainnet:BTC" {
					return account, asset
				}
			}
		}
	}
	t.Fatal("fixture lacks the canonical Bitcoin descriptor")
	return model.Account{}, model.Asset{}
}

func TestFreeBitcoinSelectionSurvivesRenderingAndRejectsUnreviewedAssets(t *testing.T) {
	a, _, _, _, saved := freeNativeFixture(t)
	account, asset := freeBitcoinSource(t, a)
	a.event(webui.Event{ID: "wizardStep/1"})
	a.event(webui.Event{ID: "field/freeAccount", Value: account.ID})
	for range 3 {
		page := a.exchangePage()
		selected, ok := findNode(page, "field/freeAccount")
		currency, assetOK := findNode(page, "field/freeAsset")
		if !ok || !assetOK || selected.Value != account.ID || currency.Value != asset.ID || a.fields["freeAccount"] == saved.SourceAccount {
			t.Fatal("Bitcoin source reverted to an old Ethereum workflow", selected, currency)
		}
	}
	if !exchangeAssetAllowed(account, asset) {
		t.Fatal("canonical native BTC was rejected")
	}
	for _, change := range []func(*model.Account, *model.Asset){
		func(a *model.Account, _ *model.Asset) { a.Network = "bitcoin-testnet3" },
		func(_ *model.Account, a *model.Asset) { a.ID = "bitcoin-mainnet:native" },
		func(_ *model.Account, a *model.Asset) { a.Symbol = "WBTC" },
		func(_ *model.Account, a *model.Asset) { a.Decimals = 18 },
		func(_ *model.Account, a *model.Asset) { a.Contract = "unreviewed" },
	} {
		copyAccount, copyAsset := account, asset
		change(&copyAccount, &copyAsset)
		if exchangeAssetAllowed(copyAccount, copyAsset) {
			t.Fatal("an unreviewed Bitcoin asset acquired an Exchange route")
		}
	}
	// An unsupported asset is honest unavailable state on the chosen wallet,
	// rather than permission to select the first unrelated network.
	a.fields["freeAsset"] = "bitcoin-mainnet:unreviewed"
	page := a.exchangePage()
	selected, _ := findNode(page, "field/freeAccount")
	button, _ := findNode(page, "freeDeposit")
	reason, _ := findNode(page, "freeSourceUnavailable")
	if selected.Value != account.ID || !button.Disabled || !strings.Contains(reason.Text, "no reviewed Exchange route") {
		t.Fatal("unsupported Bitcoin selection silently switched network or enabled a deposit")
	}
}

func TestFreeAutomaticDepositObservationPreservesTypedAndClearedDrafts(t *testing.T) {
	for _, value := range []string{"2.5", ""} {
		t.Run("draft-"+value, func(t *testing.T) {
			a, ui, backend, source, saved := automaticNativeFixture(t)
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeDepositPreview" {
					return errors.New("unexpected authority")
				}
				return answer(out, freePreview(source, saved.SourceAsset))
			}
			if !a.nextFreeAutomaticRead() {
				t.Fatal("deposit observation did not start")
			}
			callback := depositPollCallback(t, ui)
			a.event(webui.Event{ID: "field/freeDepositAmount", Value: value})
			callback()
			if !a.freePreviewCurrent() || a.fields["freeDepositAmount"] != value || len(a.freeData().operations) != 0 || a.busy || a.background {
				t.Fatal("read-only destination observation discarded the fresh address or changed a draft")
			}
		})
	}
}

func TestFreeNewSourceStartsImmediatelyAndOldCallbackCannotClearItsRead(t *testing.T) {
	a, ui, backend, old, saved := automaticNativeFixture(t)
	bitcoin, btc := freeBitcoinSource(t, a)
	backend.handler = func(_ uint64, method string, body, out any) error {
		if method != "exchangeDepositPreview" {
			return errors.New("unexpected authority")
		}
		fields := freeRequestFields(t, body)
		preview := freePreview(old, saved.SourceAsset)
		if fields["accountId"] == bitcoin.ID {
			if fields["assetId"] != btc.ID {
				t.Error("Bitcoin preview used another asset")
			}
			preview = freePreview(bitcoin, btc.ID)
			preview.Coin, preview.Chain, preview.Address = "BTC", "BTC", bitcoin.Address
		}
		return answer(out, preview)
	}
	a.nextFreeAutomaticRead()
	oldCallback := depositPollCallback(t, ui)
	a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
	if !a.nextFreeAutomaticRead() {
		t.Fatal("new selection waited for an obsolete request")
	}
	newCallback := depositPollCallback(t, ui)
	oldCallback()
	if !a.freeData().automatic.checking || a.freeData().preview != nil || a.fields["freeAccount"] != bitcoin.ID {
		t.Fatal("obsolete Ethereum callback replaced the Bitcoin selection or cleared its progress")
	}
	newCallback()
	if !a.freePreviewCurrent() || a.freeData().preview.AccountID != bitcoin.ID || a.freeData().preview.Coin != "BTC" {
		t.Fatal("current Bitcoin destination was not adopted")
	}
}

func TestFreeBalanceReadUpdatesOnlyObservationsWhileAmountIsEdited(t *testing.T) {
	for _, value := range []string{"3", ""} {
		t.Run("draft-"+value, func(t *testing.T) {
			a, ui, backend := transferNativeFixture(t, 4)
			seedTransferFunds(t, a, "UNIFIED", map[string]string{"USDC": "4"})
			a.event(webui.Event{ID: "field/freeReturnAsset", Value: "USDC"})
			for _, key := range []string{"freeDepositAmount", "freeMoveAmount", "freeTradeAmount", "freeWithdrawAmount"} {
				a.event(webui.Event{ID: "field/" + key, Value: "1.25"})
			}
			at := time.Now().Add(-30 * time.Second).UnixMilli()
			a.freeData().quote, _ = json.Marshal(map[string]any{"observedAt": at, "balances": []wizardBalance{}})
			backend.handler = func(_ uint64, method string, body, out any) error {
				assertTransferRead(t, method, body, "UNIFIED")
				page := nativeTransferPage("UNIFIED", "USDC")
				page.Coins[0].Available = "5"
				return answer(out, page)
			}
			if !a.startFreeTransferOptions("UNIFIED", true) {
				t.Fatal("balance observation did not start")
			}
			callback := depositPollCallback(t, ui)
			a.event(webui.Event{ID: "field/freeReturnAmount", Value: value})
			before := map[string]string{}
			for k, v := range a.fields {
				before[k] = v
			}
			callback()
			selected, ok := a.freeTransferSelected("freeReturnAsset")
			if !ok || selected.Available != "4" || !reflect.DeepEqual(before, a.fields) {
				t.Fatal("separate safe-options callback changed the selected ledger candidate or form state")
			}
			var quote struct{ ObservedAt int64 }
			if json.Unmarshal(a.freeData().quote, &quote) != nil || quote.ObservedAt != at {
				t.Fatal("balance observation renewed market pricing authority")
			}
		})
	}
}

func TestFreeBalanceReadRejectsChangedIdentityWithoutRelyingOnEditRevision(t *testing.T) {
	for _, change := range []string{"source", "asset"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend, _ := stablecoinFreeFixture(t)
			a.wizard.viewStep = 5
			usdc, usdt := freeChoiceForCoin(t, a, "USDC"), freeChoiceForCoin(t, a, "USDT")
			a.fields["freeWithdrawAsset"] = usdc.id()
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeFundingBalances" {
					return errors.New("unexpected authority")
				}
				return answer(out, map[string]any{"balances": []wizardBalance{{AccountType: "UNIFIED", Coin: "USDC", Available: "8"}}})
			}
			if !a.nextFreeBalanceRefresh() {
				t.Fatal("balance observation did not start")
			}
			callback := depositPollCallback(t, ui)
			if change == "source" {
				bitcoin, asset := freeBitcoinSource(t, a)
				a.fields["freeAccount"], a.fields["freeAsset"] = bitcoin.ID, asset.ID
			} else {
				a.fields["freeWithdrawAsset"] = usdt.id()
			}
			callback()
			if wizardAvailable(a.freeData().balances, "UNIFIED", "USDC") == "8" || a.freeData().balanceScope != "" {
				t.Fatal("an observation from another selection was adopted")
			}
		})
	}
}

func TestFreeBalanceSourceChangeStartsImmediatelyAndOldReadCannotClearNewProgress(t *testing.T) {
	a, ui, backend, _ := stablecoinFreeFixture(t)
	a.wizard.viewStep = 1
	bitcoin, btc := freeBitcoinSource(t, a)
	backend.handler = func(_ uint64, method string, body, out any) error {
		if method != "exchangeFundingBalances" {
			return errors.New("unexpected authority")
		}
		coin := "ETH"
		if freeRequestFields(t, body)["assetId"] == btc.ID {
			coin = "BTC"
		}
		return answer(out, map[string]any{"balances": []wizardBalance{{AccountType: "FUND", Coin: coin, Available: "3"}}})
	}
	if !a.nextFreeBalanceRefresh() {
		t.Fatal("old source observation did not start")
	}
	old := depositPollCallback(t, ui)
	a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
	if !a.nextFreeBalanceRefresh() {
		t.Fatal("new source waited for an obsolete balance read")
	}
	current := depositPollCallback(t, ui)
	old()
	if !a.freeData().balanceChecking || len(a.freeData().balances) != 0 {
		t.Fatal("old balance callback changed the current read")
	}
	current()
	if a.freeData().balanceChecking || wizardAvailable(a.freeData().balances, "FUND", "BTC") != "3" || a.fields["freeAccount"] != bitcoin.ID {
		t.Fatal("current Bitcoin observation or selection was lost")
	}
}

// The frontend uses node IDs, otherwise sibling positions, as component keys.
// Observation updates must not move the owning path of either source selector
// or the editable amount when error/status/address groups gain their content.
func TestFreeObservationUpdatesKeepEditableControlPathsStable(t *testing.T) {
	a, _, _, source, saved := automaticNativeFixture(t)
	paths := func(nodes []webui.Node) map[string]string {
		out := map[string]string{}
		var visit func([]webui.Node, string)
		visit = func(nodes []webui.Node, prefix string) {
			for index, n := range nodes {
				key := n.ID
				if key == "" {
					key = fmt.Sprintf("%s-%d", n.Kind, index)
				}
				path := prefix + "/" + key
				if n.ID == "field/freeAccount" || n.ID == "field/freeAsset" || n.ID == "field/freeDepositAmount" {
					out[n.ID] = path
				}
				visit(n.Children, path)
			}
		}
		visit(nodes, "")
		return out
	}
	a.fields["freeDepositAmount"] = "1.234"
	before := paths(a.freeExchangePage(1, false))
	if len(before) != 3 {
		t.Fatal("expected source and amount controls were missing")
	}
	u := a.freeData()
	u.automatic = &freeExchangeAutomatic{depositScope: a.freeAutomaticIdentity(), depositReason: "READ_UNAVAILABLE", depositFailed: true}
	for _, preview := range []*wizardDepositPreview{nil, pointerFreePreview(source, saved.SourceAsset)} {
		u.preview = preview
		page := a.freeExchangePage(1, false)
		group, ok := findNode(page, "freeAutomaticObservations")
		if !ok || len(group.Children) != 2 || group.Children[0].ID != "observationStatus/exchangeConnection" || group.Children[1].ID != "observationStatus/exchangeDeposit" || !reflect.DeepEqual(before, paths(page)) || a.fields["freeDepositAmount"] != "1.234" {
			t.Fatal("changing observations remounted an editable control or changed a draft")
		}
		status := group.Children[1]
		if status.Text != "Deposit address" || status.Value != "error" || !strings.Contains(status.Tooltip, "READ_UNAVAILABLE") {
			t.Fatal("deposit error expanded inline instead of staying in the fixed status tooltip", status)
		}
	}
	u.automatic.depositReason = ""
	u.automatic.checking, u.automatic.kind = true, "deposit"
	group, _ := findNode(a.freeExchangePage(1, false), "freeAutomaticObservations")
	if group.Children[1].Text != "Deposit address" || group.Children[1].Value != "loading" || !strings.Contains(group.Children[1].Tooltip, "Reading the selected") || !reflect.DeepEqual(before, paths(a.freeExchangePage(1, false))) {
		t.Fatal("loading changed the deposit control layout", group)
	}
}

func pointerFreePreview(account model.Account, asset string) *wizardDepositPreview {
	preview := freePreview(account, asset)
	return &preview
}

func TestFreeOriginalDepositProgressPreservesVisibleStepSourceAndAllDrafts(t *testing.T) {
	a, ui, backend, original := depositPollFixture(t)
	a.freeNavigateStep("wizardStep/4")
	bitcoin, btc := freeBitcoinSource(t, a)
	a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
	for _, field := range []string{"freeDepositAmount", "freeMoveAmount", "freeTradeAmount", "freeReturnAmount", "freeWithdrawAmount", "wizardTransferAmount", "wizardTradeAmount", "wizardWithdrawAmount"} {
		a.fields[field] = "0.123"
	}
	// The ordinary quote and legacy drafts must also survive a historical read.
	a.quote = json.RawMessage(`{"observedAt":123}`)
	next := original
	next.Step = 2
	backend.handler = func(_ uint64, method string, _, out any) error {
		switch method {
		case "exchangeDepositCheck":
			return answer(out, wizardDepositCredit{Ready: true, ChainConfirmed: true, ReportedAmount: "6", TransferBudget: "5"})
		case "exchangeWizardLoad":
			return answer(out, map[string]any{"wizard": next, "wizardDepositState": "CONFIRMED"})
		default:
			return errors.New("unexpected authority")
		}
	}
	if !a.nextWizardDepositCheck() {
		t.Fatal("original deposit observation did not start")
	}
	callback := depositPollCallback(t, ui)
	before := map[string]string{}
	for k, v := range a.fields {
		before[k] = v
	}
	callback()
	if !reflect.DeepEqual(before, a.fields) || a.wizard.viewStep != 4 || a.fields["freeAccount"] != bitcoin.ID || a.fields["freeAsset"] != btc.ID || string(a.quote) != `{"observedAt":123}` || a.wizard.state.Step != 2 {
		t.Fatal("original deposit observation restored an old page/source or overwrote current drafts")
	}
}

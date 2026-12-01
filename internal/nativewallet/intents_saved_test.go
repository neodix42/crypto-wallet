package nativewallet

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func savedIntentsFixture(t *testing.T) (*App, *testFrontend, *testBackend, intentsFlow, journal.Operation) {
	a, ui, core, flow := nativeIntentsFixture(t)
	op := pendingFixture(t, a, "SUBMITTED")
	flow.State, flow.SourceState, flow.DepositOperationID = "SOURCE_PENDING", "SUBMITTED", op.Plan.ID
	a.active = "intents"
	a.intents.result = &flow
	a.intents.saved = []intentsFlow{copyIntentsFlow(flow)}
	a.intents.savedIDs = map[string]bool{flow.ID: true}
	return a, ui, core, flow, op
}

func confirmedIntentsFixture(flow intentsFlow) intentsFlow {
	flow.State, flow.SourceState, flow.ProviderStatus = "CONFIRMED", "CONFIRMED", "SUCCESS"
	flow.DeliveryTransaction = "original-verified-delivery"
	flow.SourceObservedAt, flow.ProviderObservedAt = time.Now().Unix(), time.Now().Unix()
	return flow
}

func TestIntentsOriginalStatusAndOpenRefreshSavedRowWithoutStaleRegression(t *testing.T) {
	for _, action := range []string{"status", "managed-open"} {
		t.Run(action, func(t *testing.T) {
			a, ui, core, original, op := savedIntentsFixture(t)
			confirmed := confirmedIntentsFixture(original)
			methods := []string{}
			core.handler = func(_ uint64, method string, body, out any) error {
				methods = append(methods, method)
				switch method {
				case "intentsStatus":
					assertIntentsMethod(t, method, body, original.ID)
					return answer(out, confirmed)
				case "intentsList":
					return answer(out, map[string]any{"swaps": []intentsFlow{original}, "nextCursor": ""})
				default:
					return errors.New("no write or payment allowed")
				}
			}
			if action == "status" {
				a.event(webui.Event{ID: "intentsStatus"})
			} else {
				a.openManagedIntents(original.ID, op)
			}
			ui.apply(t)
			if a.intents.saved[0].State != "CONFIRMED" || !a.intents.savedChecked.IsZero() {
				t.Fatal("checked original did not update and refresh its saved row")
			}
			a.nextIntentsRead()
			ui.apply(t)
			if a.intents.saved[0].State != "CONFIRMED" || a.intents.saved[0].SourceState != "CONFIRMED" || a.intents.saved[0].DeliveryTransaction != confirmed.DeliveryTransaction {
				t.Fatal("older saved response replaced verified progress")
			}
			a.openSavedIntents(original.ID)
			if a.intents.result.State != "CONFIRMED" || a.intents.result.DepositOperationID != original.DepositOperationID || !reflect.DeepEqual(methods, []string{"intentsStatus", "intentsList"}) {
				t.Fatal("saved reopen regressed or replayed the original", methods)
			}
		})
	}
}

func TestIntentsStaleAsyncListAndIncompatibleSavedBindingCannotOverwriteCheckedFlow(t *testing.T) {
	for _, mode := range []string{"old-snapshot", "wrong-binding"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, original, _ := savedIntentsFixture(t)
			started, release := make(chan struct{}), make(chan struct{})
			core.handler = func(_ uint64, method string, _, out any) error {
				if method != "intentsList" {
					return errors.New("unexpected write")
				}
				close(started)
				<-release
				returned := original
				if mode == "wrong-binding" {
					returned.Amount = "2"
				}
				return answer(out, map[string]any{"swaps": []intentsFlow{returned}, "nextCursor": ""})
			}
			a.startIntentsRead("list", true)
			<-started
			confirmed := confirmedIntentsFixture(original)
			if !a.rememberIntentsFlow(a.intents, confirmed) {
				t.Fatal("valid original observation rejected")
			}
			a.intents.result = &confirmed
			close(release)
			ui.apply(t)
			if a.intents.saved[0].State != "CONFIRMED" || a.intents.result.State != "CONFIRMED" {
				t.Fatal("asynchronous old list replaced known original")
			}
			if (a.intents.readReasons["list"] != "") != (mode == "wrong-binding") {
				t.Fatal("incompatible row was not rejected independently")
			}
		})
	}
}

func TestIntentsSavedListMayAdvanceToNewVerifiedObservation(t *testing.T) {
	a, ui, core, original, _ := savedIntentsFixture(t)
	if !a.rememberIntentsFlow(a.intents, original) {
		t.Fatal("original rejected")
	}
	confirmed := confirmedIntentsFixture(original)
	current := confirmed
	core.handler = func(_ uint64, method string, _, out any) error {
		if method != "intentsList" {
			return errors.New("unexpected")
		}
		return answer(out, map[string]any{"swaps": []intentsFlow{current}, "nextCursor": ""})
	}
	a.startIntentsRead("list", true)
	ui.apply(t)
	current = original
	a.startIntentsRead("list", true)
	ui.apply(t)
	a.openSavedIntents(original.ID)
	if a.intents.saved[0].State != "CONFIRMED" || a.intents.result.State != "CONFIRMED" {
		t.Fatal("newer verified list observation was subsequently regressed")
	}
}

func TestIntentsListCannotChangeAnAlreadyKnownSavedBinding(t *testing.T) {
	a, ui, core, original, _ := savedIntentsFixture(t)
	changed := original
	changed.Amount = "2"
	core.handler = func(_ uint64, method string, _, out any) error {
		if method != "intentsList" {
			return errors.New("unexpected")
		}
		return answer(out, map[string]any{"swaps": []intentsFlow{changed}, "nextCursor": ""})
	}
	a.startIntentsRead("list", true)
	ui.apply(t)
	if a.intents.saved[0].Amount != original.Amount || a.intents.readReasons["list"] == "" {
		t.Fatal("a list refresh replaced an existing workflow's exact policy")
	}
}

func intentsNearHistoryFixture(t *testing.T) (*App, *testFrontend, *testBackend, intentsFlow, model.Account, model.HistoryPage) {
	a, ui, core, flow, _ := savedIntentsFixture(t)
	var target model.Account
	for _, account := range a.state.Accounts {
		if account.Network == "near-mainnet" {
			target = account
			break
		}
	}
	asset := a.network(target.Network).Assets[0]
	flow.TargetAccountID, flow.TargetAssetID, flow.TargetCoin, flow.RecipientAddress = target.ID, asset.ID, asset.Symbol, target.Address
	flow.ExpectedOutput, flow.MinimumOutput = "1.1", "1"
	a.intents.result = &flow
	a.intents.saved = []intentsFlow{copyIntentsFlow(flow)}
	a.fields["intentsTargetAccount"], a.fields["intentsTargetAsset"] = target.ID, asset.ID
	page := model.HistoryPage{Complete: true, Scope: "Modeled checked chain RPC history; no balance inference", Entries: []model.Receipt{{Identity: "old-receipt", State: "CONFIRMED", Timestamp: time.Now().Add(-time.Hour).Unix(), Transfers: []model.HistoryTransfer{{ID: "old-credit", Source: "bridge.near", Destination: target.Address, Asset: asset, Atomic: "1000000000000000000000"}}}}}
	a.walletHistory = map[string]walletHistoryState{target.ID: {Loaded: true, Local: journalPage{Revision: "old", Complete: true}, Chain: page}}
	return a, ui, core, flow, target, page
}

func TestIntentsVerifiedReceiptRefreshesOwnedHistoryWithoutInjectingReceiptOrBalance(t *testing.T) {
	for _, outcome := range []string{"CONFIRMED", "REFUNDED"} {
		t.Run(outcome, func(t *testing.T) {
			a, ui, core, flow, target, old := intentsNearHistoryFixture(t)
			if outcome == "REFUNDED" {
				flow.SourceAccountID, flow.SourceAssetID, flow.SourceCoin, flow.RefundAddress = target.ID, flow.TargetAssetID, flow.TargetCoin, target.Address
				flow.TargetAccountID, flow.TargetAssetID, flow.TargetCoin, flow.RecipientAddress = ethAccount(t, a).ID, a.network(ethAccount(t, a).Network).Assets[0].ID, "ETH", ethAccount(t, a).Address
			}
			flow.State = outcome
			if outcome == "CONFIRMED" {
				flow.DeliveryTransaction = "new-chain-receipt"
			} else {
				flow.RefundTransaction = "new-chain-receipt"
			}
			r := a.intents
			r.result = nil
			r.saved = nil
			other := ethAccount(t, a).ID
			a.walletHistory[other] = walletHistoryState{Loaded: true, Chain: model.HistoryPage{NextCursor: "unrelated-cursor", Scope: "other"}}
			a.fields["historyRows/"+other] = "128"
			before, _ := json.Marshal(a.balances)
			if !a.rememberIntentsFlow(r, flow) {
				t.Fatal("verified flow rejected")
			}
			if a.walletHistory[target.ID].Request != "refresh" || len(a.walletHistory[target.ID].Chain.Entries) != len(old.Entries) {
				t.Fatal("verified outcome did not queue a genuine history refresh")
			}
			if a.walletHistory[other].Chain.NextCursor != "unrelated-cursor" || a.fields["historyRows/"+other] != "128" {
				t.Fatal("unrelated history/paging changed")
			}
			page := old
			asset := a.network(target.Network).Assets[0]
			page.Entries = append([]model.Receipt{{Identity: "new-chain-receipt", State: "CONFIRMED", Timestamp: time.Now().Unix(), Transfers: []model.HistoryTransfer{{ID: "new-chain-credit", Source: "bridge.near", Destination: target.Address, Asset: asset, Atomic: "1050000000000000000000000"}}}}, old.Entries...)
			methods := []string{}
			core.handler = func(_ uint64, method string, _, out any) error {
				methods = append(methods, method)
				switch method {
				case "history":
					return answer(out, journalPage{Revision: "new", Complete: true})
				case "chainHistory":
					return answer(out, page)
				default:
					return errors.New("no write allowed")
				}
			}
			a.event(webui.Event{ID: "open/" + target.ID})
			if !a.nextWalletHistory() {
				t.Fatal("returning owned wallet reused stale loaded history")
			}
			ui.apply(t)
			if a.walletHistory[target.ID].Chain.Entries[0].Identity != "new-chain-receipt" || !reflect.DeepEqual(methods, []string{"history", "chainHistory"}) {
				t.Fatal("actual history read did not supply new row", methods)
			}
			after, _ := json.Marshal(a.balances)
			if string(before) != string(after) {
				t.Fatal("receipt history update inferred or injected a wallet balance")
			}
			if !a.rememberIntentsFlow(r, flow) || a.walletHistory[target.ID].Request != "" {
				t.Fatal("same receipt queued an endless history reload")
			}
		})
	}
}

func TestIntentsReceiptDuringHistoryReadQueuesOneSafeFollowup(t *testing.T) {
	a, ui, core, flow, target, old := intentsNearHistoryFixture(t)
	flow = confirmedIntentsFixture(flow)
	state := a.walletHistory[target.ID]
	state.Request = "refresh"
	a.walletHistory[target.ID] = state
	a.active = "wallet/" + target.ID
	started, release := make(chan struct{}), make(chan struct{})
	reads := 0
	core.handler = func(_ uint64, method string, _, out any) error {
		switch method {
		case "history":
			return answer(out, journalPage{Revision: "test", Complete: true})
		case "chainHistory":
			reads++
			if reads == 1 {
				close(started)
				<-release
			}
			return answer(out, old)
		default:
			return errors.New("forbidden")
		}
	}
	a.nextWalletHistory()
	<-started
	a.intents.saved = []intentsFlow{flow}
	a.event(webui.Event{ID: "nearIntents"})
	a.openSavedIntents(flow.ID)
	if !a.walletHistory[target.ID].DirtyChain {
		t.Fatal("active history request lost verified receipt invalidation")
	}
	close(release)
	ui.apply(t)
	if a.walletHistory[target.ID].Request != "refresh" || a.walletHistory[target.ID].Loading {
		t.Fatal("finished old read did not schedule safe followup")
	}
	a.event(webui.Event{ID: "open/" + target.ID})
	a.nextWalletHistory()
	ui.apply(t)
	if reads != 2 || a.walletHistory[target.ID].Request != "" {
		t.Fatal("receipt followup was lost or repeated")
	}
	a.openNearIntents()
	a.openSavedIntents(flow.ID)
	if a.walletHistory[target.ID].Request != "" {
		t.Fatal("opening same confirmed receipt repeatedly reloaded history")
	}
}

func TestProviderSuccessAloneDoesNotInvalidateWalletHistory(t *testing.T) {
	a, _, _, flow, target, _ := intentsNearHistoryFixture(t)
	flow.State = "PROVIDER_SUCCESS"
	flow.ProviderStatus = "SUCCESS"
	if !a.rememberIntentsFlow(a.intents, flow) || a.walletHistory[target.ID].Request != "" {
		t.Fatal("unverified provider report was treated as wallet receipt")
	}
	if strings.Contains(viewText(a.walletHistory[target.ID].Chain), "original-verified-delivery") {
		t.Fatal("provider report was injected into chain history")
	}
}

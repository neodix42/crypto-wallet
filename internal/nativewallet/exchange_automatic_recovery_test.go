package nativewallet

import (
	"strings"
	"testing"

	"localwallet/internal/webui"
)

func TestBybitAutomaticSavedSwapsLoadWithoutRestoringAuthorityAndResumeOnlyOnClick(t *testing.T) {
	a, ui, backend, _, result := automaticSwapNativeFixture(t)
	result.State, result.Progress = "STOPPED", 1
	result.Steps[0].State, result.Steps[0].OperationID = "completed", "original-deposit"
	methods := []string{}
	backend.handler = func(_ uint64, method string, body, out any) error {
		methods = append(methods, method)
		if method == "exchangeAutomaticSwapList" {
			if len(freeRequestFields(t, body)) != 0 {
				t.Error("listing saved swaps selected mutation authority")
			}
			return answer(out, map[string]any{"swaps": []bybitAutomaticSwapResult{result}, "deposits": []automaticSwapOriginalDeposit{}})
		}
		request := freeRequestFields(t, body)
		if len(request) != 1 || request["id"] != result.ID {
			t.Error("saved operation was replaced or gained a new amount", request)
		}
		if method == "exchangeAutomaticSwapResume" {
			result.State = "WAITING"
		}
		return answer(out, result)
	}
	if !a.nextBybitAutomaticSwap() {
		t.Fatal("restart did not read saved swaps")
	}
	ui.apply(t)
	r := a.bybitAutomaticData()
	if r.result != nil || r.driving || len(r.saved.swaps) != 1 || len(methods) != 1 {
		t.Fatal("reading saved workflows resumed or lost original state", methods)
	}
	open, found := findNode(a.exchangePage(), "autoSwapOpen/"+result.ID)
	if !found || open.Disabled {
		t.Fatal("saved workflow has no open action")
	}
	a.bybitAutomaticSwapAction(open.ID)
	ui.apply(t)
	if r.driving || r.uncertain || r.result.ID != result.ID || r.result.Steps[0].OperationID != "original-deposit" || len(methods) != 2 || methods[1] != "exchangeAutomaticSwapStatus" {
		t.Fatal("opening a saved swap changed its original identity or resumed it", methods)
	}
	if resume, found := findNode(a.exchangePage(), "autoSwapResume"); !found || resume.Disabled {
		t.Fatal("stopped saved swap has no explicit Resume action")
	}
	a.bybitAutomaticSwapAction("autoSwapResume")
	ui.apply(t)
	if !r.driving || r.starting || r.checking || len(methods) != 3 || methods[2] != "exchangeAutomaticSwapResume" || r.result.Steps[0].OperationID != "original-deposit" {
		t.Fatal("explicit resume failed or replayed deposit", methods)
	}
}

func TestBybitAutomaticLegacyDepositSelectionKeepsOriginalSourceAndAmount(t *testing.T) {
	a, ui, backend, account, result := automaticSwapNativeFixture(t)
	deposit := automaticSwapOriginalDeposit{ID: strings.Repeat("d", 32), SourceAccountID: account.ID, SourceAssetID: result.SourceAssetID, Amount: "0.1", SourceCoin: "ETH"}
	a.bybitAutomaticData().saved.deposits = []automaticSwapOriginalDeposit{deposit}
	a.event(webui.Event{ID: "field/autoSwapOriginalDeposit", Value: deposit.ID})
	if a.fields["autoSwapOriginalDeposit"] != deposit.ID || a.fields["autoSwapAmount"] != deposit.Amount {
		t.Fatal("selected original deposit did not preserve exact identity")
	}
	for _, field := range []string{"autoSwapAccount", "autoSwapSourceAsset", "autoSwapAmount"} {
		prior := a.fields[field]
		a.event(webui.Event{ID: "field/" + field, Value: "replacement"})
		if a.fields[field] != prior {
			t.Fatal("original deposit source or amount was editable", field)
		}
		control, _ := findNode(a.exchangePage(), "field/"+field)
		if !control.Disabled {
			t.Fatal("original deposit source control was enabled", field)
		}
	}
	// Choosing the old deposit changes no target/market by inference. The user
	// selects its reviewed withdrawal route before requesting the new estimate.
	seedAutomaticDestination(t, a, account, "USDT", "ETH")
	result.OriginalDepositID = deposit.ID
	calls := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		calls++
		request := freeRequestFields(t, body)
		if method != "exchangeAutomaticSwapQuote" || request["originalDepositId"] != deposit.ID || request["sourceAccountId"] != account.ID || request["amount"] != deposit.Amount {
			t.Error("recovery estimate replaced or omitted the original deposit", method, request)
		}
		return answer(out, result)
	}
	a.bybitAutomaticSwapAction("autoSwapQuote")
	ui.apply(t)
	if calls != 1 || a.autoSwap.result == nil || a.autoSwap.result.OriginalDepositID != deposit.ID || a.autoSwap.driving {
		t.Fatal("recovery estimate lost deposit identity or began progression")
	}
	a.event(webui.Event{ID: "field/autoSwapOriginalDeposit", Value: "new"})
	if a.autoSwap.result != nil || a.fields["autoSwapOriginalDeposit"] != "" || a.fields["autoSwapAmount"] != "" {
		t.Fatal("choosing a new deposit retained an old recovery estimate")
	}
}

func TestBybitAutomaticStablecoinOriginalDepositDefaultsToBuyAndSavedViewOmitsUnknownEstimates(t *testing.T) {
	a, _, _, account, result := automaticSwapNativeFixture(t)
	deposit := automaticSwapOriginalDeposit{ID: strings.Repeat("d", 32), SourceAccountID: account.ID, SourceAssetID: result.TargetAssetID, Amount: "10", SourceCoin: "USDT"}
	a.bybitAutomaticData().saved.deposits = []automaticSwapOriginalDeposit{deposit}
	a.selectAutomaticOriginalDeposit(deposit.ID)
	if a.fields["autoSwapSide"] != "Buy" || a.fields["autoSwapSourceAsset"] != deposit.SourceAssetID {
		t.Fatal("stablecoin recovery retained a base-spending Sell default")
	}
	result.State, result.EstimatedOutput, result.DepositFee, result.TradeFee = "STOPPED", "", "", ""
	a.autoSwap.result = &result
	text := viewText(a.exchangePage())
	for _, absent := range []string{"Estimated received:", "Deposit network fee:", "Estimated trading fee:"} {
		if strings.Contains(text, absent) {
			t.Fatal("restored workflow fabricated an unavailable estimate", absent)
		}
	}
	if !strings.Contains(text, "Minimum received:") || !strings.Contains(text, "Maximum withdrawal fee:") {
		t.Fatal("restored workflow hid its frozen approval bounds")
	}
}

func TestBybitAutomaticSavedSwapReadCannotCrossLockOrAdmitForeignDestination(t *testing.T) {
	for _, scenario := range []string{"lock", "foreign destination"} {
		t.Run(scenario, func(t *testing.T) {
			a, ui, backend, _, result := automaticSwapNativeFixture(t)
			result.State = "STOPPED"
			ready, release := make(chan struct{}), make(chan struct{})
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeAutomaticSwapList" {
					t.Error("saved read gained mutation authority", method)
				}
				close(ready)
				<-release
				if scenario == "foreign destination" {
					result.ReturnAddress = "foreign-address"
				}
				return answer(out, map[string]any{"swaps": []bybitAutomaticSwapResult{result}})
			}
			a.startAutomaticSwapSavedRead(false)
			waitAutomaticRequest(t, ready)
			if scenario == "lock" {
				a.lock()
			}
			close(release)
			ui.apply(t)
			if scenario == "lock" {
				if a.autoSwap != nil {
					t.Fatal("late saved callback revived locked state")
				}
			} else if len(a.autoSwap.saved.swaps) != 0 || a.autoSwap.saved.reason == "" || a.autoSwap.driving {
				t.Fatal("foreign saved workflow acquired visible or execution authority")
			}
		})
	}
}

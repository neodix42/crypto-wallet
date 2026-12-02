package nativewallet

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func automaticSwapNativeFixture(t *testing.T) (*App, *testFrontend, *testBackend, model.Account, bybitAutomaticSwapResult) {
	t.Helper()
	a, ui, backend, account, _ := freeNativeFixture(t)
	a.fields["bybitScreen"] = "Automatic Swap"
	a.fields["autoSwapAccount"], a.fields["autoSwapSourceAsset"] = account.ID, account.Network+":native"
	for _, asset := range a.network(account.Network).Assets {
		if asset.Symbol == "USDT" {
			a.fields["autoSwapTargetAsset"] = asset.ID
		}
	}
	a.fields["autoSwapAmount"], a.fields["autoSwapSlippage"] = "0.1", "0.50"
	a.bybitAutomaticData().connection, _, _ = a.freeTrackingStatus()
	a.autoSwap.endpoint = a.exchangeEndpoint()
	a.fields["autoSwapMarket"], a.fields["autoSwapSide"] = "ETHUSDT", "Sell"
	a.autoSwap.markets = &freeSpotUI{connection: a.autoSwap.connection, endpoint: a.exchangeEndpoint(), catalogueAt: time.Now(), markets: []freeSpotMarket{{Symbol: "ETHUSDT", BaseCoin: "ETH", QuoteCoin: "USDT", Status: "Trading", Tradable: true}}}
	seedAutomaticDestination(t, a, account, "USDT", "ETH")
	result := bybitAutomaticSwapResult{ID: "synthetic-automatic-flow", State: "QUOTED", Symbol: "ETHUSDT", Side: "Sell", Stage: 1, SourceAccountID: account.ID, SourceAssetID: a.fields["autoSwapSourceAsset"], TargetAccountID: account.ID, TargetAssetID: a.fields["autoSwapTargetAsset"], WithdrawalNetwork: account.Network, WithdrawalChain: "ETH", SourceCoin: "ETH", TargetCoin: "USDT", Amount: "0.1", ReturnAddress: account.Address, EstimatedOutput: "98.5", MinimumOutput: "97", DepositFee: "0.0001 ETH", TradeFee: "0.1 USDT", MaximumWithdrawalFee: "1", ExpiresAt: time.Now().Add(time.Minute).UTC().Format(time.RFC3339)}
	for index, title := range []string{"Deposit to Funding", "Move Funding to Unified", "Swap on Spot", "Move Unified to Funding", "Withdraw to original wallet"} {
		result.Steps = append(result.Steps, bybitAutomaticSwapStep{Number: index + 1, Label: title, State: "pending"})
	}
	return a, ui, backend, account, result
}

func waitAutomaticRequest(t *testing.T, ready <-chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Fatal("automatic request did not start")
	}
}

func TestBybitAutomaticScreenNavigationIsBybitOnlyAndHasNoEconomicAuthority(t *testing.T) {
	a, _, backend, account, _ := automaticSwapNativeFixture(t)
	backend.handler = func(_ uint64, method string, _, _ any) error {
		t.Error("screen navigation acquired backend authority", method)
		return errors.New("unexpected request")
	}
	a.event(webui.Event{ID: "bybitScreen/step-by-step"})
	if steps, found := findNode(a.exchangePage(), "exchangeSteps"); !found || len(steps.Children) != 5 {
		t.Fatal("Step-by-Step lost existing five-stage navigation", steps)
	}
	a.event(webui.Event{ID: "bybitScreen/automatic"})
	page := a.exchangePage()
	if _, found := findNode(page, "exchangeSteps"); found {
		t.Fatal("automatic screen retained manual stage controls")
	}
	if nav, found := findNode(page, "bybitScreens"); !found || nav.Value != "Automatic Swap" || len(nav.Children) != 2 {
		t.Fatal("automatic subtab selection missing", nav)
	}
	if address, found := findNode(page, "autoSwapReturnAddress"); !found || address.Value != account.Address {
		t.Fatal("automatic return address is not the original owned address", address)
	}
	if !strings.Contains(viewText(page), "Inactivity locking is paused") || !strings.Contains(viewText(page), "Manual Lock") {
		t.Fatal("automatic screen omitted unlock/session limit")
	}
	a.fields["exchangeProvider"] = "binance"
	if _, found := findNode(a.exchangePage(), "bybitScreens"); found {
		t.Fatal("Bybit-only screens appeared on another provider")
	}
}

func TestBybitAutomaticQuoteBindsSelectionAndEditingInvalidatesExecute(t *testing.T) {
	a, ui, backend, account, quote := automaticSwapNativeFixture(t)
	calls := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		calls++
		request := body.(map[string]string)
		if method != "exchangeAutomaticSwapQuote" || len(request) != 9 || request["sourceAccountId"] != account.ID || request["sourceAssetId"] != quote.SourceAssetID || request["targetAccountId"] != account.ID || request["targetAssetId"] != quote.TargetAssetID || request["withdrawalChain"] != "ETH" || request["amount"] != "0.1" || request["slippage"] != "0.50" || request["symbol"] != "ETHUSDT" || request["side"] != "Sell" {
			t.Error("quote changed the exact source, target or spending draft", method, request)
		}
		return answer(out, quote)
	}
	a.event(webui.Event{ID: "autoSwapQuote"})
	ui.apply(t)
	page := a.exchangePage()
	if execute, found := findNode(page, "autoSwapExecute"); !found || execute.Disabled || calls != 1 || a.autoSwap.driving {
		t.Fatal("read-only estimate failed or started automation", execute, calls)
	}
	if !strings.Contains(viewText(page), "98.5 USDT") || !strings.Contains(viewText(page), "97 USDT") {
		t.Fatal("estimated and minimum received amounts not displayed", viewText(page))
	}
	a.event(webui.Event{ID: "field/autoSwapAmount", Value: "0.2"})
	a.event(webui.Event{ID: "autoSwapExecute"})
	if a.autoSwap.result != nil || calls != 1 || a.fields["autoSwapAmount"] != "0.2" {
		t.Fatal("edited estimate retained execution authority")
	}
	a.autoSwap.result = &quote
	a.autoSwap.result.ExpiresAt = time.Now().Add(-time.Second).UTC().Format(time.RFC3339)
	if execute, _ := findNode(a.exchangePage(), "autoSwapExecute"); !execute.Disabled {
		t.Fatal("expired estimate enabled execution")
	}
}

func TestBybitAutomaticProgressUsesOnlyBackendOriginalIDAndSurvivesViewNavigation(t *testing.T) {
	a, ui, backend, _, quote := automaticSwapNativeFixture(t)
	r := a.bybitAutomaticData()
	r.result = &quote
	calls, ticks := []string{}, 0
	activity := a.lastActivity
	backend.handler = func(_ uint64, method string, body, out any) error {
		calls = append(calls, method)
		request := body.(map[string]string)
		if len(request) != 1 || request["id"] != quote.ID {
			t.Error("UI calculated a new stage amount or replaced the original flow", request)
		}
		result := quote
		result.Steps = append([]bybitAutomaticSwapStep(nil), quote.Steps...)
		result.State = "RUNNING"
		if method == "exchangeAutomaticSwapTick" {
			ticks++
			result.Progress = ticks - 1 // First poll waits for exact original proof.
			if ticks == 1 {
				result.State = "WAITING"
			}
			if result.Progress == 5 {
				result.State = "COMPLETED"
			}
			for index := range result.Steps {
				if index < result.Progress {
					result.Steps[index].State = "completed"
					result.Steps[index].OperationID = fmt.Sprint("original-stage-", index+1)
				}
			}
		}
		return answer(out, result)
	}
	a.bybitAutomaticSwapAction("autoSwapExecute")
	ui.apply(t)
	if !r.driving || r.starting || r.checking || len(calls) != 1 {
		t.Fatal("approved execute did not start bounded progression", r, calls)
	}
	a.event(webui.Event{ID: "field/autoSwapAmount", Value: "999"})
	if a.fields["autoSwapAmount"] != "0.1" || r.result.ID != quote.ID {
		t.Fatal("active flow was edited or discarded")
	}
	a.active = "settings" // Same-session navigation cannot create another flow.
	activity = a.lastActivity
	for index := 0; index < 6; index++ {
		r.lastTick = time.Now().Add(-6 * time.Second)
		if !a.nextBybitAutomaticSwap() {
			t.Fatal("active flow stopped on ordinary view navigation", index)
		}
		ui.apply(t)
		if !a.lastActivity.Equal(activity) {
			t.Fatal("background progression renewed the inactivity timer")
		}
		if index == 0 && (r.result.Progress != 0 || r.result.State != "WAITING") {
			t.Fatal("missing original status proof invented a completed stage", r.result)
		}
	}
	if r.driving || r.result.Progress != 5 || r.result.State != "COMPLETED" || a.nextBybitAutomaticSwap() || len(calls) != 7 {
		t.Fatal("completed flow restarted or did not retain exact progress", r, calls)
	}
	if progress, _ := findNode(a.bybitAutomaticSwapPage(), "bybitAutomaticProgress"); progress.Value != "5" || len(progress.Children) != 5 || len(progress.Children[0].Children) != 2 {
		t.Fatal("five-stage frontend progress contract changed", progress)
	}
}

func TestBybitAutomaticReadFailureStopsAndStatusCannotResumeThenCancelRetainsID(t *testing.T) {
	a, ui, backend, _, result := automaticSwapNativeFixture(t)
	result.State = "WAITING"
	r := a.bybitAutomaticData()
	r.result, r.driving = &result, true
	calls := []string{}
	backend.handler = func(_ uint64, method string, body, out any) error {
		calls = append(calls, method)
		if body.(map[string]string)["id"] != result.ID {
			t.Error("failure/status/cancel replaced original identity")
		}
		if method == "exchangeAutomaticSwapTick" {
			return ipc.NewRequestError("NETWORK_TIMEOUT")
		}
		if method == "exchangeAutomaticSwapCancel" {
			result.State = "CANCELLED"
		}
		return answer(out, result)
	}
	a.nextBybitAutomaticSwap()
	ui.apply(t)
	if r.driving || !r.uncertain || a.nextBybitAutomaticSwap() || len(a.errorQueue) != 1 || len(calls) != 1 {
		t.Fatal("unavailable result restarted or hid its uncertainty", r, calls)
	}
	a.bybitAutomaticSwapAction("autoSwapStatus")
	ui.apply(t)
	if r.driving || a.nextBybitAutomaticSwap() || !strings.Contains(r.reason, "does not restart") || len(calls) != 2 {
		t.Fatal("read-only status check resumed automation", r, calls)
	}
	a.bybitAutomaticSwapAction("autoSwapCancel")
	ui.apply(t)
	if r.driving || r.uncertain || r.result.State != "CANCELLED" || r.result.ID != result.ID || a.nextBybitAutomaticSwap() || len(calls) != 3 {
		t.Fatal("stopping discarded or restarted the original flow", r, calls)
	}
}

func TestBybitAutomaticQuoteAndContinuationCannotReviveEndedSession(t *testing.T) {
	for _, operation := range []string{"quote", "tick"} {
		t.Run(operation, func(t *testing.T) {
			a, ui, backend, _, result := automaticSwapNativeFixture(t)
			ready, release := make(chan struct{}), make(chan struct{})
			backend.handler = func(_ uint64, _ string, _, out any) error {
				close(ready)
				<-release
				return answer(out, result)
			}
			if operation == "quote" {
				a.bybitAutomaticSwapAction("autoSwapQuote")
			} else {
				result.State = "WAITING"
				r := a.bybitAutomaticData()
				r.result, r.driving = &result, true
				a.nextBybitAutomaticSwap()
			}
			waitAutomaticRequest(t, ready)
			a.lock()
			close(release)
			ui.apply(t)
			if !a.state.Locked || a.autoSwap != nil || a.busy || backend.killed.Load() != 1 || a.nextBybitAutomaticSwap() || a.fields["autoSwapAccount"] != "" || a.fields["bybitScreen"] != "" {
				t.Fatal("late automatic result revived locked state")
			}
		})
	}
}

func TestBybitAutomaticQuoteRefusesForeignIdentityAndStaleDraft(t *testing.T) {
	for _, failure := range []string{"return-address", "target-account", "withdrawal-network", "withdrawal-chain", "asset", "amount", "state", "progress", "symbol", "side", "draft"} {
		t.Run(failure, func(t *testing.T) {
			a, ui, backend, _, result := automaticSwapNativeFixture(t)
			ready, release := make(chan struct{}), make(chan struct{})
			backend.handler = func(_ uint64, _ string, _, out any) error {
				close(ready)
				<-release
				switch failure {
				case "return-address":
					result.ReturnAddress = "another-wallet"
				case "target-account":
					result.TargetAccountID = "another-wallet"
				case "withdrawal-network":
					result.WithdrawalNetwork = "ton-mainnet"
				case "withdrawal-chain":
					result.WithdrawalChain = "TON"
				case "asset":
					result.TargetAssetID = "foreign-asset"
				case "amount":
					result.Amount = "10"
				case "state":
					result.State = "RUNNING"
				case "progress":
					result.Progress = 1
				case "symbol":
					result.Symbol = "ETHUSDC"
				case "side":
					result.Side = "Buy"
				}
				return answer(out, result)
			}
			a.bybitAutomaticSwapAction("autoSwapQuote")
			waitAutomaticRequest(t, ready)
			if failure == "draft" {
				a.event(webui.Event{ID: "field/autoSwapAmount", Value: "0.2"})
			}
			close(release)
			ui.apply(t)
			if a.autoSwap.result != nil || a.autoSwap.driving {
				t.Fatal("foreign or stale estimate enabled execution", a.autoSwap)
			}
		})
	}
}

func TestBybitAutomaticQuoteCannotExecuteAfterConnectionOrEndpointChanges(t *testing.T) {
	for _, change := range []string{"endpoint", "connection", "generation"} {
		t.Run(change, func(t *testing.T) {
			a, _, backend, _, quote := automaticSwapNativeFixture(t)
			a.autoSwap.result = &quote
			backend.handler = func(_ uint64, method string, _, _ any) error {
				t.Error("changed connection acquired execution authority", method)
				return errors.New("unexpected call")
			}
			switch change {
			case "endpoint":
				a.fields["region"] = "https://api.bybit.ae"
			case "connection":
				a.exchange = []byte(`{"provider":"bybit","connected":true,"keySuffix":"different"}`)
			case "generation":
				backend.generation.Add(1)
			}
			a.bybitAutomaticSwapAction("autoSwapExecute")
			if a.busy || a.autoSwap.driving {
				t.Fatal("stale estimate acquired flow authority")
			}
			if execute, _ := findNode(a.exchangePage(), "autoSwapExecute"); !execute.Disabled {
				t.Fatal("stale estimate still enabled Execute")
			}
		})
	}
}

func TestBybitAutomaticScreenCancelsOldManualObservationWithoutLosingActiveFlow(t *testing.T) {
	a, ui, backend, source, _ := freeNativeFixture(t)
	a.wizard.viewStep = 1
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method != "exchangeDepositPreview" && method != "exchangeStatus" {
			t.Error("old manual observation gained unrelated authority", method)
		}
		if method == "exchangeStatus" {
			return answer(out, map[string]any{"provider": "bybit", "connected": true, "endpoint": "https://api.bybit.com"})
		}
		return answer(out, freePreview(source, source.Network+":native"))
	}
	if !a.nextFreeAutomaticRead() {
		t.Fatal("old manual destination read did not begin")
	}
	a.bybitScreenAction("bybitScreen/automatic")
	r := a.bybitAutomaticData()
	r.result = &bybitAutomaticSwapResult{ID: "current-auto-original", State: "WAITING"}
	r.driving = true
	ui.apply(t)
	if a.freeData().preview != nil || !r.driving || r.result.ID != "current-auto-original" || a.fields["bybitScreen"] != "Automatic Swap" {
		t.Fatal("old observation changed the selected screen or current automatic flow")
	}
}

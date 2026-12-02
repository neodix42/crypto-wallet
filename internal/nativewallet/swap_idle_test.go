package nativewallet

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/webui"
)

func TestActiveBybitWorkflowPausesIdleAcrossNavigationAndResumesFreshAfterStop(t *testing.T) {
	a, _, core, _, flow := automaticSwapNativeFixture(t)
	flow.State = "WAITING"
	flow.Steps[0].OperationID = "original-deposit"
	r := a.autoSwap
	r.result = &flow
	a.trackAutomaticIdle(r)
	a.active = "settings"
	before := time.Now().Add(-time.Hour)
	a.lastActivity = before
	if !a.pauseSwapIdle(time.Now()) || a.lastActivity != before {
		t.Fatal("active swap did not pause idle or forged input")
	}
	a.background = true // Exercise the real timer without starting unrelated observations.
	a.tick()
	a.background = false
	if a.state.Locked || core.killed.Load() != 0 {
		t.Fatal("real native timer locked active workflow across navigation")
	}
	r.idleStopped = true
	a.trackAutomaticIdle(r)
	now := time.Now()
	if !a.pauseSwapIdle(now) || a.lastActivity != now {
		t.Fatal("stopping did not start fresh idle interval")
	}
	if a.pauseSwapIdle(now.Add(5 * time.Minute)) {
		t.Fatal("stopped flow continued idle hold")
	}
	a.lastActivity = now.Add(-6 * time.Minute)
	a.tick()
	if !a.state.Locked || core.killed.Load() != 1 {
		t.Fatal("ordinary inactivity did not return after Stop")
	}
}
func TestNearTrackingSelectionReplacesPriorHoldAndStopResumesIdle(t *testing.T) {
	a, _, _, flow := nativeIntentsFixture(t)
	flow.State, flow.SourceState, flow.DepositOperationID = "PROCESSING", "CONFIRMED", "original-1"
	r := a.intentsData()
	if !a.rememberIntentsFlow(r, flow) {
		t.Fatal("fixture rejected")
	}
	second := flow
	second.ID = strings.Repeat("b", 32)
	second.DepositOperationID = "original-2"
	a.trackIntentsIdle(r, second)
	a.active = "group/0"
	a.lastActivity = time.Now().Add(-time.Hour)
	old := a.lastActivity
	if !a.pauseSwapIdle(time.Now()) || a.lastActivity != old {
		t.Fatal("funded swap lost hold on navigation")
	}
	flow.State = "CONFIRMED"
	a.trackIntentsIdle(r, flow)
	if a.swapIdleHolds["intents/"+flow.ID] {
		t.Fatal("selecting another workflow retained invisible prior hold")
	}
	if !a.pauseSwapIdle(time.Now()) {
		t.Fatal("active current workflow did not retain idle hold")
	}
	second.State = "CONFIRMED"
	second.SourceState = "SUBMITTED"
	a.trackIntentsIdle(r, second)
	if !a.pauseSwapIdle(time.Now()) {
		t.Fatal("provider payout released unfinished source finality")
	}
	second.SourceState = "CONFIRMED"
	a.trackIntentsIdle(r, second)
	now := time.Now()
	if !a.pauseSwapIdle(now) || a.lastActivity != now || a.pauseSwapIdle(now.Add(time.Second)) {
		t.Fatal("last completion did not restore ordinary idle")
	}
}
func TestIdleExchangePagesAndUnsignedQuotesDoNotPauseIdle(t *testing.T) {
	for _, page := range []string{"exchange", "intents"} {
		t.Run(page, func(t *testing.T) {
			a, _, core, flow := nativeIntentsFixture(t)
			a.active = page
			flow.State = "PREVIEW"
			a.trackIntentsIdle(a.intentsData(), flow)
			a.lastActivity = time.Now().Add(-6 * time.Minute)
			a.tick()
			if !a.state.Locked || core.killed.Load() != 1 {
				t.Fatal("idle page/quote bypassed ordinary lock")
			}
		})
	}
}
func TestManualLockStillRevokesActiveExchangeAndReviewHolds(t *testing.T) {
	a, _, core, flow := nativeIntentsFixture(t)
	a.intents.reviewing = true
	flow.State, flow.SourceState, flow.DepositOperationID = "WAITING", "SUBMITTED", "original"
	a.trackIntentsIdle(a.intents, flow)
	a.event(webui.Event{ID: "lock"})
	if !a.state.Locked || a.intents != nil || len(a.swapIdleHolds) != 0 || core.killed.Load() != 1 {
		t.Fatal("manual lock was suppressed by workflow hold")
	}
}
func TestNearStopTrackingIsReadOnlyExactAndStatusCanResume(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	flow.State, flow.SourceState, flow.DepositOperationID = "WAITING", "SUBMITTED", "original"
	a.intents.result = &flow
	a.trackIntentsIdle(a.intents, flow)
	methods := []string{}
	core.handler = func(_ uint64, method string, body, out any) error {
		methods = append(methods, method)
		if !reflect.DeepEqual(body, map[string]string{"id": flow.ID}) {
			t.Error("changed original workflow", body)
		}
		switch method {
		case "intentsStopTracking":
			return answer(out, map[string]any{"id": flow.ID, "stopped": true})
		case "intentsStatus":
			return answer(out, flow)
		default:
			return errors.New("unexpected authority")
		}
	}
	a.event(webui.Event{ID: "intentsStopTracking"})
	ui.apply(t)
	if a.intents.trackingStopped != flow.ID || len(a.swapIdleHolds) != 0 || a.active != "intents" || len(a.errorQueue) != 0 {
		t.Fatal("Stop tracking changed page/authority or retained idle hold")
	}
	a.intents.savedChecked = time.Now()
	a.intents.statusChecked = time.Time{}
	a.nextIntentsRead()
	if len(methods) != 1 {
		t.Fatal("stopped tracking automatically restarted")
	}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if a.intents.trackingStopped != "" || !a.swapIdleHolds["intents/"+flow.ID] || strings.Join(methods, ",") != "intentsStopTracking,intentsStatus" {
		t.Fatal("explicit status could not resume safe tracking")
	}
}
func TestConfiguredUnverifiedBybitDoesNotClaimKeysMissingOrDiscardProgress(t *testing.T) {
	a, _, _, _, flow := automaticSwapNativeFixture(t)
	flow.State, flow.Stage, flow.Progress = "WAITING", 5, 4
	flow.Steps[4].OperationID = "original-withdrawal"
	a.autoSwap.result = &flow
	a.exchange = json.RawMessage(`{"provider":"bybit","configured":true,"connected":false,"endpoint":"https://api.bybit.com","message":"Status read is temporarily unavailable."}`)
	text := viewText(a.bybitAutomaticSwapPage())
	if strings.Contains(text, "Connect your Bybit account") || !strings.Contains(text, "credentials are saved") || !strings.Contains(text, "Connection is unverified") || a.autoSwap.result.Steps[4].OperationID != "original-withdrawal" || a.autoSwap.result.Progress != 4 {
		t.Fatal("unavailable verification hid credentials/original progress")
	}
}

func TestNearStopTrackingFailureRetainsCoherentHoldAndCurrentFlow(t *testing.T) {
	for _, mode := range []string{"transport", "wrong-id", "false-stop"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			flow.State, flow.SourceState, flow.DepositOperationID = "WAITING", "SUBMITTED", "original"
			r := a.intents
			r.result = &flow
			a.trackIntentsIdle(r, flow)
			core.handler = func(_ uint64, method string, body, out any) error {
				if method != "intentsStopTracking" {
					t.Error("stop requested another authority", method)
				}
				if mode == "transport" {
					return errors.New("PRIVATE_STOP_CANARY")
				}
				id := flow.ID
				if mode == "wrong-id" {
					id = strings.Repeat("f", 32)
				}
				return answer(out, map[string]any{"id": id, "stopped": mode != "false-stop"})
			}
			a.event(webui.Event{ID: "intentsStopTracking"})
			ui.apply(t)
			if r.trackingStopped != "" || !a.swapIdleHolds["intents/"+flow.ID] || r.result.ID != flow.ID || len(a.errorQueue) != 0 || strings.Contains(r.reason, "PRIVATE_STOP_CANARY") {
				t.Fatal("unconfirmed Stop dropped one side of active tracking")
			}
		})
	}
}
func TestNearNewSwapAcknowledgesTrackingStopBeforeClearingFundedView(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	flow.State, flow.SourceState, flow.DepositOperationID = "PROCESSING", "CONFIRMED", "original"
	a.intents.result = &flow
	a.trackIntentsIdle(a.intents, flow)
	core.handler = func(_ uint64, method string, body, out any) error {
		if method != "intentsStopTracking" || !reflect.DeepEqual(body, map[string]string{"id": flow.ID}) {
			t.Error("New swap canceled or replaced an original", method, body)
		}
		return answer(out, map[string]any{"id": flow.ID, "stopped": true})
	}
	a.event(webui.Event{ID: "intentsNew"})
	if a.intents.result == nil {
		t.Fatal("funded view discarded before tracking stop acknowledged")
	}
	ui.apply(t)
	if a.intents.result != nil || len(a.swapIdleHolds) != 0 || a.active != "intents" {
		t.Fatal("New swap retained invisible old tracking hold")
	}
}

func TestUnavailableBybitConnectionWithOriginalDoesNotImplyMissingKeys(t *testing.T) {
	a, _, _, _, flow := automaticSwapNativeFixture(t)
	flow.State, flow.Stage, flow.Progress = "WAITING", 5, 4
	flow.Steps[4].OperationID = "original-withdrawal"
	a.autoSwap.result = &flow
	a.exchange = nil
	text := viewText(a.bybitAutomaticSwapPage())
	estimate, ok := findNode(a.bybitAutomaticSwapPage(), "autoSwapQuote")
	if strings.Contains(text, "Connect your Bybit account") || !strings.Contains(text, "connection verification is unavailable") || !strings.Contains(text, "original swap and operation IDs remain recorded") || !ok || !estimate.Disabled || a.autoSwap.result.Steps[4].OperationID != "original-withdrawal" {
		t.Fatal("missing live verification replaced original progress or enabled a new estimate")
	}
}

func TestBybitStopReleasesIdleOnlyAfterAcknowledgedExactStop(t *testing.T) {
	for _, failed := range []bool{false, true} {
		t.Run(map[bool]string{false: "acknowledged", true: "lost-ack"}[failed], func(t *testing.T) {
			a, ui, backend, _, flow := automaticSwapNativeFixture(t)
			flow.State = "WAITING"
			flow.Steps[0].OperationID = "original"
			r := a.autoSwap
			r.result = &flow
			a.trackAutomaticIdle(r)
			backend.handler = func(_ uint64, method string, body, out any) error {
				if method != "exchangeAutomaticSwapCancel" || !reflect.DeepEqual(body, map[string]string{"id": flow.ID}) {
					t.Error("stop gained authority or changed workflow", method, body)
				}
				if !a.swapIdleHolds["bybit/"+flow.ID] {
					t.Error("native dropped hold before backend acknowledged stop")
				}
				if failed {
					return errors.New("STOP_ACK_CANARY")
				}
				flow.State = "CANCELLED"
				return answer(out, flow)
			}
			a.event(webui.Event{ID: "autoSwapCancel"})
			ui.apply(t)
			if failed {
				if r.idleStopped || !a.swapIdleHolds["bybit/"+flow.ID] || !r.uncertain {
					t.Fatal("lost Stop acknowledgment dropped active hold")
				}
			} else if !r.idleStopped || a.swapIdleHolds["bybit/"+flow.ID] {
				t.Fatal("acknowledged Stop retained idle hold")
			}
		})
	}
}

func TestMalformedIntentsReviewKeepsUncertainOriginalAliveUntilStatus(t *testing.T) {
	a, ui, backend, flow := nativeIntentsFixture(t)
	a.intents.result = &flow
	backend.handler = func(_ uint64, method string, _, out any) error {
		switch method {
		case "intentsReview":
			wrong := flow
			wrong.State = "SOURCE_PENDING"
			wrong.DepositOperationID = "original"
			wrong.Amount = "2"
			return answer(out, wrong)
		case "intentsStatus":
			flow.State, flow.SourceState, flow.DepositOperationID = "FAILED", "CANCELLED", "original"
			return answer(out, flow)
		}
		return errors.New("unexpected authority")
	}
	a.event(webui.Event{ID: "intentsReview"})
	ui.apply(t)
	if !a.intents.idleUncertain || !a.pauseSwapIdle(time.Now().Add(time.Hour)) {
		t.Fatal("unverified review could let native lock a funded backend")
	}
	a.errorQueue = nil
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if a.intents.idleUncertain || len(a.swapIdleHolds) != 0 {
		t.Fatal("verified terminal status retained uncertainty hold")
	}
}

func TestOpeningTerminalNearSwapRetiresPriorActiveTracking(t *testing.T) {
	a, _, _, active := nativeIntentsFixture(t)
	active.State, active.SourceState, active.DepositOperationID = "PROCESSING", "CONFIRMED", "original-active"
	r := a.intents
	r.result = &active
	if !a.rememberIntentsFlow(r, active) || !a.swapIdleHolds["intents/"+active.ID] {
		t.Fatal("fixture did not track active A")
	}
	terminal := active
	terminal.ID = strings.Repeat("b", 32)
	terminal.State = "FAILED"
	terminal.DepositOperationID = "original-terminal"
	r.saved = []intentsFlow{terminal}
	a.openSavedIntents(terminal.ID)
	// Open first selects its checked local view before the cancellable status read.
	if r.result == nil || r.result.ID != terminal.ID || len(a.swapIdleHolds) != 0 {
		t.Fatal("terminal B left invisible active A hold")
	}
	a.lastActivity = time.Now().Add(-time.Hour)
	if !a.pauseSwapIdle(time.Now()) || a.pauseSwapIdle(time.Now().Add(time.Second)) {
		t.Fatal("terminal selection did not restore fresh ordinary inactivity")
	}
	// An unrelated malformed observation cannot retire a different valid hold.
	a.setSwapIdleHold("intents/"+active.ID, true)
	a.selectIntentsIdle(r, intentsFlow{})
	if !a.swapIdleHolds["intents/"+active.ID] {
		t.Fatal("invalid empty response retired valid tracking")
	}
	a.stopIntentsReads()
}

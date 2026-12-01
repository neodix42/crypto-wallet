package nativewallet

import (
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func TestAutomaticStageThreeFailureIsReportedOnceAndStatusRemainsReadOnly(t *testing.T) {
	a, ui, backend, _, _, state := automaticCrossNetworkFixture(t)
	r := a.autoSwap
	r.result = &state
	deposits, transfers, orders, approvals, statusReads := 0, 0, 0, 0, 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		if fields := freeRequestFields(t, body); len(fields) != 1 || fields["id"] != state.ID {
			t.Error("failure recovery changed the original workflow identity", method, fields)
		}
		switch method {
		case "exchangeAutomaticSwapExecute":
			deposits++
			state.State, state.Steps[0].State, state.Steps[0].OperationID = "WAITING", "waiting", strings.Repeat("d", 64)
		case "exchangeAutomaticSwapTick":
			switch state.Stage {
			case 1:
				state.State, state.Stage, state.Progress, state.Steps[0].State = "RUNNING", 2, 1, "completed"
			case 2:
				transfers++
				state.State, state.Stage, state.Progress, state.Steps[1].State, state.Steps[1].OperationID = "RUNNING", 3, 2, "completed", strings.Repeat("e", 32)
			case 3:
				if orders == 0 {
					orders++
					state.State, state.Code, state.Steps[2].State, state.Steps[2].OperationID = "STOPPED", "REQUEST_FAILED_STATE_UNKNOWN", "stopped", strings.Repeat("f", 32)
				} else {
					state.State = "WAITING" // Reconcile that same ambiguous order; never post another.
				}
			}
		case "exchangeAutomaticSwapCancel":
			state.State = "CANCELLED"
		case "exchangeAutomaticSwapResume":
			approvals++
			state.State, state.Code = "WAITING", ""
		case "exchangeAutomaticSwapStatus":
			statusReads++
		default:
			t.Error("recovery requested another operation", method)
		}
		return answer(out, state)
	}
	a.bybitAutomaticSwapAction("autoSwapExecute")
	ui.apply(t)
	for range 2 {
		r.lastTick = time.Now().Add(-6 * time.Second)
		if !a.nextBybitAutomaticSwap() {
			t.Fatal("approved stages did not advance")
		}
		ui.apply(t)
	}
	if r.result.Stage != 3 || r.result.Progress != 2 || deposits != 1 || transfers != 1 || orders != 0 {
		t.Fatal("fixture did not complete exactly the original first two stages")
	}
	a.bybitAutomaticSwapAction("autoSwapCancel")
	ui.apply(t)
	r.saved.swaps = []bybitAutomaticSwapResult{*r.result}
	a.openSavedAutomaticSwap(state.ID)
	ui.apply(t)
	a.bybitAutomaticSwapAction("autoSwapResume")
	ui.apply(t)
	if !r.driving || approvals != 1 {
		t.Fatal("explicit fresh approval did not resume stage three")
	}
	r.lastTick = time.Now().Add(-6 * time.Second)
	if !a.nextBybitAutomaticSwap() {
		t.Fatal("resumed stage three did not run")
	}
	ui.apply(t)
	if r.driving || r.starting || r.checking || r.uncertain || r.result.Code != "REQUEST_FAILED_STATE_UNKNOWN" || len(a.errorQueue) != 1 || a.errorQueue[0].Operation != "Continue automatic Bybit swap" || orders != 1 {
		t.Fatal("genuine stage-three failure did not stop and report exactly once")
	}
	a.event(webui.Event{ID: "ackError", Value: a.errorQueue[0].ID})
	sequence := a.errorSequence
	r.saved.swaps = []bybitAutomaticSwapResult{*r.result}
	for _, action := range []string{"autoSwapStatus", "autoSwapOpen/" + state.ID, "autoSwapStatus", "autoSwapOpen/" + state.ID} {
		a.bybitAutomaticSwapAction(action)
		ui.apply(t)
		if len(a.errorQueue) != 0 || a.errorSequence != sequence || r.driving || r.uncertain || r.starting || r.checking || r.result.Code != "REQUEST_FAILED_STATE_UNKNOWN" || r.result.Steps[2].OperationID != strings.Repeat("f", 32) || a.nextBybitAutomaticSwap() {
			t.Fatal("read-only status/open replayed the stored failure or restarted its order", action)
		}
	}
	if deposits != 1 || transfers != 1 || orders != 1 || approvals != 1 || statusReads != 5 {
		t.Fatal("status/open acquired approval or repeated a completed write")
	}
	resume, found := findNode(a.exchangePage(), "autoSwapResume")
	if !found || resume.Disabled {
		t.Fatal("stored failure made a fresh explicit Resume unusable")
	}
	a.bybitAutomaticSwapAction("autoSwapResume")
	ui.apply(t)
	if !r.driving || approvals != 2 || len(a.errorQueue) != 0 {
		t.Fatal("fresh Resume replayed an old failure or lost fresh approval")
	}
	r.lastTick = time.Now().Add(-6 * time.Second)
	if !a.nextBybitAutomaticSwap() {
		t.Fatal("fresh Resume could not reconcile its original order")
	}
	ui.apply(t)
	if orders != 1 || deposits != 1 || transfers != 1 || r.result.Steps[2].OperationID != strings.Repeat("f", 32) || r.result.State != "WAITING" {
		t.Fatal("recovery reposted or replaced an ambiguous original order")
	}
}

func TestAutomaticStoredErrorNeverDrivesRunningOrWaitingResponse(t *testing.T) {
	for _, state := range []string{"RUNNING", "WAITING"} {
		t.Run(state, func(t *testing.T) {
			a, ui, backend, _, result := automaticSwapNativeFixture(t)
			result.State, result.Code = state, "REQUEST_FAILED_STATE_UNKNOWN"
			r := a.autoSwap
			r.result = &result
			calls := 0
			backend.handler = func(_ uint64, method string, _, out any) error {
				calls++
				return answer(out, result)
			}
			a.bybitAutomaticSwapAction("autoSwapStatus")
			ui.apply(t)
			r.driving, r.lastTick = true, time.Now().Add(-6*time.Second) // Defensive scheduler guard if stale driving survives.
			queued := a.nextBybitAutomaticSwap()
			if queued {
				ui.apply(t)
			}
			if queued || r.driving || calls != 1 || len(a.errorQueue) != 0 {
				t.Fatal("nonempty stored error enabled an automatic tick")
			}
		})
	}
}

func TestAutomaticUnknownTransportOutcomeRequiresStatusBeforeFreshResume(t *testing.T) {
	a, ui, backend, _, result := automaticSwapNativeFixture(t)
	result.State, result.Stage, result.Progress = "WAITING", 3, 2
	r := a.autoSwap
	r.result, r.driving = &result, true
	resumes := 0
	backend.handler = func(_ uint64, method string, _, out any) error {
		switch method {
		case "exchangeAutomaticSwapTick":
			return ipc.NewRequestError("REQUEST_FAILED_STATE_UNKNOWN")
		case "exchangeAutomaticSwapStatus":
			result.State, result.Code = "STOPPED", "REQUEST_FAILED_STATE_UNKNOWN"
		case "exchangeAutomaticSwapResume":
			resumes++
			result.State, result.Code = "WAITING", ""
		default:
			t.Error("unknown outcome gained another method", method)
		}
		return answer(out, result)
	}
	if !a.nextBybitAutomaticSwap() {
		t.Fatal("original continuation did not start")
	}
	ui.apply(t)
	if !r.uncertain || r.driving || len(a.errorQueue) != 1 {
		t.Fatal("lost response did not preserve uncertainty")
	}
	a.event(webui.Event{ID: "ackError", Value: a.errorQueue[0].ID})
	a.bybitAutomaticSwapAction("autoSwapResume")
	if resumes != 0 {
		t.Fatal("unknown transport outcome bypassed original-status refresh")
	}
	a.bybitAutomaticSwapAction("autoSwapStatus")
	ui.apply(t)
	if r.uncertain || r.driving || len(a.errorQueue) != 0 || !automaticSwapResumable(r) {
		t.Fatal("successful original status replayed a stale dialog or prevented fresh Resume")
	}
	a.bybitAutomaticSwapAction("autoSwapResume")
	ui.apply(t)
	if resumes != 1 || !r.driving || r.uncertain {
		t.Fatal("explicit Resume after original status could not proceed")
	}
}

func TestAutomaticFreshResumeFailureStillReportsEachNewAttempt(t *testing.T) {
	a, ui, backend, _, _, result := automaticCrossNetworkFixture(t)
	result.State, result.Stage, result.Progress, result.Code = "STOPPED", 3, 2, "REQUEST_FAILED_STATE_UNKNOWN"
	r := a.autoSwap
	r.result = &result
	resumes := 0
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method == "exchangeAutomaticSwapResume" {
			resumes++ // A new explicit approval attempt fails with the same public code.
		} else if method != "exchangeAutomaticSwapStatus" {
			t.Error("stopped workflow requested another operation", method)
		}
		return answer(out, result)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		a.bybitAutomaticSwapAction("autoSwapResume")
		ui.apply(t)
		if resumes != attempt || len(a.errorQueue) != 1 || a.errorQueue[0].Operation != "Resume automatic Bybit swap" || r.starting || r.checking || r.driving || r.uncertain || !automaticSwapResumable(r) {
			t.Fatal("fresh failed Resume was suppressed or blocked the next explicit approval")
		}
		a.event(webui.Event{ID: "ackError", Value: a.errorQueue[0].ID})
		sequence := a.errorSequence
		a.bybitAutomaticSwapAction("autoSwapStatus")
		ui.apply(t)
		if len(a.errorQueue) != 0 || a.errorSequence != sequence || resumes != attempt {
			t.Fatal("historical failure was reported again without a new approval")
		}
	}
}

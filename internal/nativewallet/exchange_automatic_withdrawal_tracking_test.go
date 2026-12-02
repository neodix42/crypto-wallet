package nativewallet

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func nativeFinalWithdrawalFixture(t *testing.T) (*App, *testFrontend, *testBackend, bybitAutomaticSwapResult) {
	t.Helper()
	a, ui, backend, _, flow := automaticSwapNativeFixture(t)
	flow.State, flow.Stage, flow.Progress = "WAITING", 5, 4
	for i := range flow.Steps {
		flow.Steps[i].State = "completed"
		flow.Steps[i].OperationID = "original-stage-" + string(rune('1'+i))
	}
	flow.Steps[4].State = "waiting"
	a.autoSwap.result = &flow
	a.autoSwap.generation = backend.Generation()
	a.autoSwap.lastTick = time.Now().Add(-6 * time.Second)
	return a, ui, backend, flow
}

func TestFinalWithdrawalReadFailureBootstrapsOnceThenOnlyPollsAcknowledgedOriginal(t *testing.T) {
	a, ui, backend, flow := nativeFinalWithdrawalFixture(t)
	r := a.autoSwap
	r.driving = true
	methods := []string{}
	statusReads := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		methods = append(methods, method)
		if !reflect.DeepEqual(body, map[string]string{"id": flow.ID}) {
			t.Error("read changed original flow", body)
		}
		switch method {
		case "exchangeAutomaticSwapTick":
			return ipc.NewRequestError("NETWORK_TIMEOUT")
		case "exchangeAutomaticSwapStatus":
			statusReads++
			if statusReads == 2 {
				return errors.New("PRIVATE_STATUS_CANARY")
			}
			flow.WithdrawalState = "PENDING"
			if statusReads == 3 {
				flow.State, flow.Progress, flow.WithdrawalState = "COMPLETED", 5, "CONFIRMED"
				flow.Steps[4].State = "completed"
			}
			return answer(out, flow)
		default:
			t.Error("read recovery gained other authority", method)
			return errors.New("forbidden")
		}
	}
	if !a.nextBybitAutomaticSwap() {
		t.Fatal("initial active tick missing")
	}
	ui.apply(t)
	if r.driving || !r.withdrawalBootstrap || len(a.errorQueue) != 1 {
		t.Fatal("failed tick retained progression or lost one-time recovery")
	}
	r.lastTick = time.Now().Add(-6 * time.Second)
	if a.nextBybitAutomaticSwap() {
		t.Fatal("background read crossed current error notice")
	}
	a.errorQueue = nil
	for i := 0; i < 3; i++ {
		r.lastTick = time.Now().Add(-6 * time.Second)
		if !a.nextBybitAutomaticSwap() {
			t.Fatal("read-only original status did not continue", i)
		}
		ui.apply(t)
		if r.driving || r.withdrawalBootstrap || len(a.errorQueue) != 0 || strings.Contains(r.reason, "PRIVATE_STATUS_CANARY") {
			t.Fatal("status recovery restarted writes/repeated notice/leaked raw error", i, r)
		}
		if i < 2 && !a.swapIdleHolds["bybit/"+flow.ID] {
			t.Fatal("acknowledged pending withdrawal lost inactivity protection")
		}
	}
	if r.result.State != "COMPLETED" || a.swapIdleHolds["bybit/"+flow.ID] || a.nextBybitAutomaticSwap() || strings.Join(methods, ",") != "exchangeAutomaticSwapTick,exchangeAutomaticSwapStatus,exchangeAutomaticSwapStatus,exchangeAutomaticSwapStatus" {
		t.Fatal("completion retained polling/hold or gained a second economic call", methods)
	}
}

func TestFinalWithdrawalBootstrapCannotLoopWithoutVerifiedAcknowledgment(t *testing.T) {
	for _, state := range []string{"", "UNSIGNED", "UNACKNOWLEDGED", "FAILED"} {
		t.Run(state, func(t *testing.T) {
			a, ui, backend, flow := nativeFinalWithdrawalFixture(t)
			r := a.autoSwap
			r.withdrawalBootstrap = true
			calls := 0
			backend.handler = func(_ uint64, method string, _, out any) error {
				calls++
				if method != "exchangeAutomaticSwapStatus" {
					t.Error("bootstrap gained authority", method)
				}
				if state == "" {
					return ipc.NewRequestError("NETWORK_TIMEOUT")
				}
				flow.State = "STOPPED"
				flow.WithdrawalState = state
				return answer(out, flow)
			}
			if !a.nextBybitAutomaticSwap() {
				t.Fatal("single original bootstrap missing")
			}
			ui.apply(t)
			r.lastTick = time.Now().Add(-6 * time.Second)
			if a.nextBybitAutomaticSwap() || calls != 1 || r.withdrawalBootstrap || len(a.errorQueue) != 0 {
				t.Fatal("unacknowledged original looped or raised repeated notice")
			}
			if state != "" && a.swapIdleHolds["bybit/"+flow.ID] {
				t.Fatal("nonpending withdrawal held idle forever")
			}
		})
	}
}

func TestExplicitStopDisablesFinalWithdrawalReadOnlyPolling(t *testing.T) {
	a, ui, backend, flow := nativeFinalWithdrawalFixture(t)
	flow.WithdrawalState = "PENDING"
	a.autoSwap.result = &flow
	a.trackAutomaticIdle(a.autoSwap)
	calls := 0
	backend.handler = func(_ uint64, method string, _, out any) error {
		calls++
		if method != "exchangeAutomaticSwapCancel" {
			t.Error("Stop read or replayed original", method)
		}
		flow.State = "CANCELLED"
		return answer(out, flow)
	}
	a.event(webui.Event{ID: "autoSwapCancel"})
	ui.apply(t)
	a.autoSwap.lastTick = time.Now().Add(-6 * time.Second)
	if a.nextBybitAutomaticSwap() || calls != 1 || !a.autoSwap.idleStopped || a.swapIdleHolds["bybit/"+flow.ID] {
		t.Fatal("explicit Stop retained read-only tracking or idle hold")
	}
}

func TestWithdrawalObservationHintRequiresClosedEnumAndFinalOriginal(t *testing.T) {
	a, _, _, flow := nativeFinalWithdrawalFixture(t)
	destination := wizardDestination{AccountID: flow.TargetAccountID, AssetID: flow.TargetAssetID, Address: flow.ReturnAddress, Network: flow.WithdrawalNetwork, Chain: flow.WithdrawalChain}
	valid := func(f bybitAutomaticSwapResult) bool {
		return validAutomaticSwapResult(f, f.SourceAccountID, f.SourceAssetID, f.TargetAssetID, destination)
	}
	for _, state := range []string{"PENDING", "FAILED", "UNACKNOWLEDGED", "UNSIGNED"} {
		flow.WithdrawalState = state
		if !valid(flow) {
			t.Fatal("closed observation rejected", state)
		}
	}
	for _, mutate := range []func(*bybitAutomaticSwapResult){func(f *bybitAutomaticSwapResult) { f.WithdrawalState = "private-provider-detail" }, func(f *bybitAutomaticSwapResult) { f.WithdrawalState = "CONFIRMED" }, func(f *bybitAutomaticSwapResult) { f.Stage = 4 }, func(f *bybitAutomaticSwapResult) { f.Steps[4].OperationID = "" }, func(f *bybitAutomaticSwapResult) { f.State = "QUOTED" }} {
		wrong := flow
		wrong.Steps = append([]bybitAutomaticSwapStep(nil), flow.Steps...)
		mutate(&wrong)
		if valid(wrong) {
			t.Fatal("malformed hint granted tracking")
		}
	}
	flow.State, flow.Progress, flow.WithdrawalState = "COMPLETED", 5, "CONFIRMED"
	if !valid(flow) {
		t.Fatal("verified final observation rejected")
	}
	_ = a
}

func TestPendingFinalWithdrawalCannotBeReplacedUntilExplicitStop(t *testing.T) {
	a, ui, backend, flow := nativeFinalWithdrawalFixture(t)
	flow.State, flow.WithdrawalState = "STOPPED", "PENDING"
	r := a.autoSwap
	r.result = &flow
	a.trackAutomaticIdle(r)
	priorAmount := a.fields["autoSwapAmount"]
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method != "exchangeAutomaticSwapCancel" {
			t.Error("tracked pending view allowed quote/replacement", method)
			return errors.New("forbidden")
		}
		flow.State = "CANCELLED"
		return answer(out, flow)
	}
	a.bybitAutomaticSwapField("autoSwapAmount", "2")
	a.event(webui.Event{ID: "autoSwapQuote"})
	stop, exists := findNode(a.bybitAutomaticSwapPage(), "autoSwapCancel")
	if a.fields["autoSwapAmount"] != priorAmount || r.result == nil || r.result.ID != flow.ID || !exists || stop.Disabled || automaticSwapResumable(r) {
		t.Fatal("pending final original lost locked presentation/Stop or requested new consent")
	}
	a.event(webui.Event{ID: "autoSwapCancel"})
	ui.apply(t)
	if a.swapIdleHolds["bybit/"+flow.ID] {
		t.Fatal("Stop retained hidden hold")
	}
	a.bybitAutomaticSwapField("autoSwapAmount", "2")
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method != "exchangeAutomaticSwapQuote" {
			t.Error("new estimate gained authority", method)
			return errors.New("forbidden")
		}
		fresh := flow
		fresh.ID = "fresh-read-only-quote"
		fresh.Amount = "2"
		fresh.State, fresh.Stage, fresh.Progress, fresh.WithdrawalState = "QUOTED", 1, 0, ""
		fresh.Steps = append([]bybitAutomaticSwapStep(nil), flow.Steps...)
		for i := range fresh.Steps {
			fresh.Steps[i].State = "pending"
			fresh.Steps[i].OperationID = ""
		}
		return answer(out, fresh)
	}
	a.event(webui.Event{ID: "autoSwapQuote"})
	ui.apply(t)
	if r.result == nil || r.result.ID != "fresh-read-only-quote" || r.result.State != "QUOTED" || len(a.swapIdleHolds) != 0 {
		t.Fatal("explicit Stop did not permit separate new estimate")
	}
}

func TestDrivingAcknowledgedWithdrawalUsesQuietOriginalStatusThroughReadFailure(t *testing.T) {
	a, ui, backend, flow := nativeFinalWithdrawalFixture(t)
	flow.WithdrawalState = "PENDING"
	r := a.autoSwap
	r.result = &flow
	r.driving = true
	a.trackAutomaticIdle(r)
	reads := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		if method != "exchangeAutomaticSwapStatus" || !reflect.DeepEqual(body, map[string]string{"id": flow.ID}) {
			t.Error("acknowledged final tracking ticked/replayed/requested new authority", method, body)
			return errors.New("forbidden")
		}
		reads++
		if reads == 1 {
			return ipc.NewRequestError("NETWORK_TIMEOUT")
		}
		flow.State, flow.Progress, flow.WithdrawalState = "COMPLETED", 5, "CONFIRMED"
		flow.Steps[4].State = "completed"
		return answer(out, flow)
	}
	if !a.nextBybitAutomaticSwap() {
		t.Fatal("acknowledged driving final withdrawal did not read status")
	}
	ui.apply(t)
	if reads != 1 || len(a.errorQueue) != 0 || r.result.ID != flow.ID || r.result.Steps[4].OperationID != flow.Steps[4].OperationID || !a.swapIdleHolds["bybit/"+flow.ID] {
		t.Fatal("temporary original read failure blocked tracking/erased identity/released active hold")
	}
	r.lastTick = time.Now().Add(-6 * time.Second)
	if !a.nextBybitAutomaticSwap() {
		t.Fatal("quiet final status failure could not recover automatically")
	}
	ui.apply(t)
	if reads != 2 || len(a.errorQueue) != 0 || r.driving || r.result.State != "COMPLETED" || len(a.swapIdleHolds) != 0 || a.nextBybitAutomaticSwap() {
		t.Fatal("verified original completion retained polling/authority/notice")
	}
}

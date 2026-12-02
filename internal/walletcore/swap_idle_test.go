package walletcore

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/supervisor"
)

func TestWorkflowIdleHoldProtectsCoordinatorAndPrivateSignerLifecycle(t *testing.T) {
	c := &core{active: true, epoch: 4, last: time.Now().Add(-time.Hour), child: &supervisor.Child{}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c.sessionCtx, c.sessionCancel = ctx, cancel
	old := c.last
	c.setSwapIdleHold(4, "intents/original", true)
	if c.lockIfIdle(time.Now().Add(time.Hour)) || !c.active || ctx.Err() != nil || c.last != old {
		t.Fatal("active workflow idle timer ended signer or forged input")
	}
	c.setSwapIdleHold(4, "intents/original", false)
	now := time.Now().Add(2 * time.Hour)
	if c.lockIfIdle(now) || c.last != now || c.lockIfIdle(now.Add(5*time.Minute-time.Nanosecond)) {
		t.Fatal("completion did not restore full idle grace")
	}
	if !c.lockIfIdle(now.Add(5*time.Minute)) || ctx.Err() != context.Canceled || c.active {
		t.Fatal("normal idle no longer revoked signer after completion")
	}
}
func TestManualLockAndStaleEpochCannotRetainWorkflowHold(t *testing.T) {
	c := &core{active: true, epoch: 2, child: &supervisor.Child{}}
	finish := c.beginSwapIdleRequest(2)
	c.setSwapIdleHold(2, "intents/original", true)
	c.lock()
	c.setSwapIdleHold(2, "intents/stale", true)
	finish()
	if c.active || len(c.swapIdleHolds) != 0 || c.swapIdleRequests != 0 || c.swapIdlePaused {
		t.Fatal("manual lock/stale callback preserved session hold")
	}
}
func TestOnlyWorkflowResultsAndActiveExecutionPauseCoordinatorIdle(t *testing.T) {
	for _, method := range []string{"intentsQuote", "intentsList", "intentsAssets"} {
		t.Run(method, func(t *testing.T) {
			c := &core{active: true, epoch: 1, last: time.Now().Add(-time.Hour), child: &supervisor.Child{}}
			c.observeSwapIdleResult(1, method, intentsFlow{ID: strings.Repeat("a", 32), State: "WAITING", SourceState: "SUBMITTED", DepositOperationID: "original"})
			if !c.lockIfIdle(time.Now()) {
				t.Fatal("idle page/list/quote acquired an active hold")
			}
		})
	}
	c := &core{active: true, epoch: 1, last: time.Now().Add(-time.Hour), child: &supervisor.Child{}}
	flow := &automaticSwapFlow{epoch: 1}
	flow.active.Store(true)
	c.automaticSwap = flow
	if c.lockIfIdle(time.Now()) {
		t.Fatal("in-flight automatic execution was not protected")
	}
	flow.cancelled.Store(true)
	if c.lockIfIdle(time.Now()) {
		t.Fatal("Stop lacked fresh idle grace")
	}
	if !c.lockIfIdle(c.last.Add(5 * time.Minute)) {
		t.Fatal("stopped automatic execution held session")
	}
}
func TestFundedIntentsRecoveryStatusEstablishesAndStopsOnlyReadOnlyTracking(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	quote := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
	funded := f.call(t, "intentsReview", quote.ID)
	if funded.DepositOperationID == "" || !f.c.swapIdleHolds["intents/"+quote.ID] {
		t.Fatal("funding did not establish hold")
	}
	f.c.last = time.Now().Add(-time.Hour)
	if f.c.lockIfIdle(time.Now()) {
		t.Fatal("funded swap locked before completion")
	}
	before := readPublicState(t, f.path)
	if _, err := f.c.handle(message("intentsStopTracking", map[string]string{"id": strings.Repeat("f", 32)})); err == nil {
		t.Fatal("wrong workflow stopped tracking")
	}
	if _, err := f.c.handle(message("intentsStopTracking", map[string]string{"id": quote.ID, "keepUnlocked": "true"})); err == nil {
		t.Fatal("public keep-auth flag accepted")
	}
	if _, err := f.c.handle(message("intentsStopTracking", map[string]string{"id": quote.ID})); err != nil {
		t.Fatal(err)
	}
	if len(f.c.swapIdleHolds) != 0 {
		t.Fatal("explicit tracking stop retained hold")
	}
	after := readPublicState(t, f.path)
	if !reflect.DeepEqual(before["ops"], after["ops"]) || !reflect.DeepEqual(before["intents"], after["intents"]) || f.adapter.submits != 1 {
		t.Fatal("stopping tracking changed payment authority")
	}
	f.api.status = "PROCESSING"
	f.call(t, "intentsStatus", quote.ID)
	if !f.c.swapIdleHolds["intents/"+quote.ID] {
		t.Fatal("opening funded original did not restore read-only tracking")
	}
}

func TestSelectingAnotherNearWorkflowThenStoppingDoesNotRetainInvisibleHold(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	a := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
	f.call(t, "intentsReview", a.ID)
	f.adapter.beforeSubmit = nil // This test deliberately creates two distinct owned source workflows.
	b := f.quote(t, "aptos-mainnet:native", "ethereum-mainnet:native")
	f.call(t, "intentsReview", b.ID)
	if f.c.swapIdleHolds["intents/"+a.ID] || !f.c.swapIdleHolds["intents/"+b.ID] {
		t.Fatal("explicit selection retained old invisible tracking hold")
	}
	before := readPublicState(t, f.path)
	if _, err := f.c.handle(message("intentsStopTracking", map[string]string{"id": a.ID})); err == nil {
		t.Fatal("stale prior workflow stopped current tracking")
	}
	if _, err := f.c.handle(message("intentsStopTracking", map[string]string{"id": b.ID})); err != nil {
		t.Fatal(err)
	}
	after := readPublicState(t, f.path)
	if len(f.c.swapIdleHolds) != 0 || f.adapter.submits != 2 || !reflect.DeepEqual(before["ops"], after["ops"]) || !reflect.DeepEqual(before["intents"], after["intents"]) {
		t.Fatal("Stop mutated originals or left invisible old tracking hold")
	}
}

func TestFinalWithdrawalHintsHoldOnlyAcknowledgedOriginalTracking(t *testing.T) {
	for _, state := range []string{"PENDING", "CONFIRMED", "FAILED", "UNSIGNED", "UNACKNOWLEDGED"} {
		t.Run(state, func(t *testing.T) {
			c := &core{active: true, epoch: 1, last: time.Now().Add(-time.Hour), child: &supervisor.Child{}}
			view := automaticSwapView{ID: strings.Repeat("a", 32), State: "STOPPED", WithdrawalState: state}
			c.observeSwapIdleResult(1, "exchangeAutomaticSwapStatus", view)
			if c.swapIdleHolds["bybit/"+view.ID] != (state == "PENDING") {
				t.Fatal("withdrawal observation kept incorrect inactivity state", state)
			}
			view.State = "CANCELLED"
			c.observeSwapIdleResult(1, "exchangeAutomaticSwapStatus", view)
			if len(c.swapIdleHolds) != 0 {
				t.Fatal("explicit Stop retained withdrawal tracking")
			}
		})
	}
}

func TestTerminalNearSelectionRetiresPriorHoldAndRejectsLateOrEmptyObservations(t *testing.T) {
	c := &core{active: true, epoch: 3, last: time.Now().Add(-time.Hour), child: &supervisor.Child{}}
	active := intentsFlow{ID: strings.Repeat("a", 32), State: "PROCESSING", SourceState: "CONFIRMED", DepositOperationID: "original-active"}
	terminal := intentsFlow{ID: strings.Repeat("b", 32), State: "FAILED", SourceState: "CONFIRMED", DepositOperationID: "original-terminal"}
	c.selectIntentsIdle(3, active)
	c.selectIntentsIdle(3, terminal)
	if len(c.swapIdleHolds) != 0 || c.swapIdleIntents != terminal.ID {
		t.Fatal("terminal B left invisible active A")
	}
	c.observeSwapIdleResult(3, "intentsStatus", active)
	if len(c.swapIdleHolds) != 0 {
		t.Fatal("late A completion resurrected retired tracking")
	}
	c.selectIntentsIdle(3, active)
	c.observeSwapIdleResult(3, "intentsStatus", intentsFlow{})
	c.selectIntentsIdle(3, intentsFlow{})
	if !c.swapIdleHolds["intents/"+active.ID] {
		t.Fatal("typed zero/error response cleared current valid tracking")
	}
	c.selectIntentsIdle(3, terminal)
	now := time.Now()
	if c.lockIfIdle(now) || c.last != now || !c.lockIfIdle(now.Add(5*time.Minute)) {
		t.Fatal("retired active tracking did not restore normal inactivity")
	}
}

func TestTrackedPendingFinalWithdrawalBlocksNewQuoteUntilExplicitStop(t *testing.T) {
	c, api, adapter, _ := automaticCoordinator(t)
	original := automaticQuote(t, c)
	flow := c.automaticSwap
	flow.view.State, flow.view.Stage, flow.view.Progress, flow.view.WithdrawalState = "STOPPED", 5, 4, "PENDING"
	flow.view.Steps[4].OperationID = "original-acknowledged-withdrawal"
	c.observeSwapIdleResult(c.epoch, "exchangeAutomaticSwapStatus", flow.view)
	request := message("exchangeAutomaticSwapQuote", map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": "ethereum-mainnet:usdt", "targetAssetId": "ethereum-mainnet:native", "amount": "200", "slippage": "0.5"})
	if _, err := c.handle(request); err == nil || c.automaticSwap != flow || !c.swapIdleHolds["bybit/"+original.ID] {
		t.Fatal("pending read-only tracking was replaced by new estimate")
	}
	automaticCall(t, c, "exchangeAutomaticSwapCancel", original.ID)
	if c.swapIdleHolds["bybit/"+original.ID] {
		t.Fatal("Stop did not release read-only tracking")
	}
	fresh := automaticQuote(t, c)
	if fresh.ID == original.ID || fresh.State != "QUOTED" || api.posts != 0 || adapter.submits != 0 {
		t.Fatal("new quote after Stop replaced/sent original request")
	}
}

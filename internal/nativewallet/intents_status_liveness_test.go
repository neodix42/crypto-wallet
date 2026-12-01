package nativewallet

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/webui"
)

func TestIntentsTONStatusCancelReleasesReadAndCannotOverwriteVerifiedOriginal(t *testing.T) {
	a, ui, backend, flow := nativeIntentsFixture(t)
	for _, account := range a.state.Accounts {
		if account.Network == "ton-mainnet" {
			flow.SourceAccountID, flow.RefundAddress = account.ID, account.Address
			break
		}
	}
	flow.SourceAssetID, flow.SourceCoin, flow.Amount, flow.GasFee = "ton-mainnet:USDT", "USDT", "60", "0.1 GRAM"
	flow.State, flow.SourceState, flow.ProviderStatus = "WAITING", "SUBMITTED", "PENDING_DEPOSIT"
	flow.DepositOperationID, flow.DepositTransaction = strings.Repeat("b", 64), strings.Repeat("c", 64)
	flow.ProviderObservedAt = time.Now().Add(-time.Minute).Unix()
	if !a.validIntentsFlow(flow) {
		t.Fatal("synthetic TON USDT to APT original invalid")
	}
	r := a.intentsData()
	r.result = &flow
	r.saved = []intentsFlow{flow}
	ready := make(chan context.Context, 1)
	release := make(chan struct{})
	var reads atomic.Int32
	fresh := copyIntentsFlow(flow)
	fresh.State, fresh.ProviderStatus = "CONFIRMED", "SUCCESS"
	fresh.ProviderObservedAt, fresh.DeliveryTransaction = time.Now().Unix(), strings.Repeat("d", 64)
	a.core = &intentsContextTestBackend{testBackend: backend, read: func(ctx context.Context, _ uint64, method string, body, out any) error {
		if method != "intentsStatus" {
			t.Errorf("read-only progress acquired another method: %s", method)
			return context.Canceled
		}
		assertIntentsMethod(t, method, body, flow.ID)
		switch reads.Add(1) {
		case 1:
			ready <- ctx
			<-release // Deliberately ignores cancellation to test stale-callback isolation.
			return answer(out, flow)
		case 2:
			return answer(out, fresh)
		case 3:
			final := copyIntentsFlow(fresh)
			final.SourceState, final.SourceObservedAt = "CONFIRMED", time.Now().Unix()
			return answer(out, final)
		default:
			t.Error("duplicate original status read")
			return context.Canceled
		}
	}}
	a.event(webui.Event{ID: "intentsStatus"})
	ctx := <-ready
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 91*time.Second {
		t.Fatal("observation has no bounded context")
	}
	a.nextIntentsRead()
	if reads.Load() != 1 || !r.loading || a.busy {
		t.Fatal("in-flight status blocked navigation or started a second read")
	}
	a.event(webui.Event{ID: "intentsCancelRead"})
	if ctx.Err() != context.Canceled || r.loading {
		t.Fatal("Cancel read did not immediately release its observation slot")
	}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if r.loading || r.result.State != "CONFIRMED" || r.result.ProviderStatus != "SUCCESS" || r.result.SourceState != "SUBMITTED" || r.result.SourceObservedAt != 0 || r.saved[0].State != "CONFIRMED" || r.result.DepositOperationID != flow.DepositOperationID || r.result.DepositTransaction != flow.DepositTransaction {
		t.Fatal("healthy retry did not preserve independently verified payout and unresolved source", r.result)
	}
	close(release)
	ui.apply(t)
	if r.loading || r.result.State != "CONFIRMED" || r.result.DeliveryTransaction != fresh.DeliveryTransaction || len(a.errorQueue) != 0 {
		t.Fatal("cancelled old callback regressed verified payout or reopened an error")
	}
	r.savedChecked, r.statusChecked = time.Now(), time.Now().Add(-time.Minute)
	a.nextIntentsRead()
	ui.apply(t)
	if reads.Load() != 3 || r.loading || r.result.SourceState != "CONFIRMED" || r.result.SourceObservedAt == 0 || intentsProgress(*r.result).Value != "5" {
		t.Fatal("verified delivery hid unfinished original source finality", r.result)
	}
}

func TestIntentsStatusTimeoutStaysInlineAndAllowsOriginalReadRetry(t *testing.T) {
	a, ui, backend, flow := nativeIntentsFixture(t)
	flow.State, flow.SourceState, flow.DepositOperationID = "SOURCE_PENDING", "SUBMITTED", strings.Repeat("e", 64)
	a.intents.result = &flow
	var reads atomic.Int32
	a.core = &intentsContextTestBackend{testBackend: backend, read: func(_ context.Context, _ uint64, method string, body, out any) error {
		if method != "intentsStatus" {
			t.Errorf("status retry requested new authority: %s", method)
		}
		assertIntentsMethod(t, method, body, flow.ID)
		if reads.Add(1) == 1 {
			return context.DeadlineExceeded
		}
		return answer(out, flow)
	}}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if a.intents.loading || a.intents.readReasons["status"] == "" || len(a.errorQueue) != 0 || a.intents.result.DepositOperationID != flow.DepositOperationID {
		t.Fatal("read timeout lost original progress or opened a repeated operation dialog")
	}
	a.event(webui.Event{ID: "intentsStatus"})
	ui.apply(t)
	if reads.Load() != 2 || a.intents.loading || a.intents.readReasons["status"] != "" || len(a.errorQueue) != 0 || a.intents.uncertain {
		t.Fatal("read-only original retry remained blocked or created new authority")
	}
}

package walletcore

import (
	"context"
	"errors"
	"testing"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/model"
)

type intentsBlockedSourceRead struct {
	*intentsChainFixture
	reads    int
	timeout  error
	deadline time.Time
}

func (a *intentsBlockedSourceRead) Reconcile(ctx context.Context, _ model.Plan, signed model.Signed) (model.Receipt, error) {
	a.reads++
	a.deadline, _ = ctx.Deadline()
	<-ctx.Done()
	a.timeout = ctx.Err()
	return model.Receipt{Identity: signed.Identity, State: "UNKNOWN"}, ctx.Err()
}

func TestIntentsSourceReadTimeoutCannotHideVerifiedProviderDelivery(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	quote := f.quote(t, "ethereum-mainnet:native", "near-mainnet:native")
	// Model a lost source submission acknowledgement. The signed original is
	// durable, but source-chain availability cannot establish its outcome yet.
	f.adapter.submitError = true
	initial := f.call(t, "intentsReview", quote.ID)
	if initial.State != "SOURCE_PENDING" || initial.SourceState != "UNKNOWN" || initial.DepositTransaction == "" {
		t.Fatal("ambiguous original source did not retain its identity", initial)
	}
	asset := f.api.assets[f.api.live.QuoteRequest.DestinationAsset]
	output, err := amount.Parse("2", asset.Decimals)
	if err != nil {
		t.Fatal(err)
	}
	f.adapter.incoming = f.proof(f.accounts["near-mainnet"], asset, output, "CONFIRMED")
	f.api.status = "SUCCESS"
	blocked := &intentsBlockedSourceRead{intentsChainFixture: f.adapter}
	f.c.mu.Lock()
	f.c.adapters = []model.Adapter{blocked}
	f.c.mu.Unlock()

	started := time.Now()
	delivered := f.call(t, "intentsStatus", quote.ID)
	elapsed := time.Since(started)
	if elapsed >= 12*time.Second || blocked.deadline.IsZero() || blocked.deadline.Sub(started) > 10*time.Second || blocked.reads != 1 || !errors.Is(blocked.timeout, context.DeadlineExceeded) {
		t.Fatal("source read was not independently bounded before provider observation", elapsed, blocked.deadline.Sub(started), blocked.reads, blocked.timeout)
	}
	if delivered.State != "CONFIRMED" || delivered.SourceState != "UNKNOWN" || delivered.SourceObservedAt != 0 || delivered.ProviderStatus != "SUCCESS" || delivered.ProviderObservedAt != f.clock.Load() || delivered.DeliveryTransaction != intentsFixtureHash("near-mainnet") || delivered.DepositOperationID != initial.DepositOperationID || delivered.DepositTransaction != initial.DepositTransaction {
		t.Fatal("source timeout hid or fabricated the independently checked payout", delivered)
	}
	f.api.mu.Lock()
	statusReads, quotes := f.api.statusReads, len(f.api.requests)
	f.api.mu.Unlock()
	if statusReads != 1 || quotes != 2 || f.adapter.prepares != 1 || f.adapter.submits != 1 {
		t.Fatal("timeout retried funding, requoted or skipped the healthy provider", statusReads, quotes, f.adapter.prepares, f.adapter.submits)
	}
	op, err := f.c.intentsOperation(f.c.epoch, initial.DepositOperationID)
	if err != nil || op.State != "UNKNOWN" || op.Signed == nil || op.Signed.Identity != initial.DepositTransaction {
		t.Fatal("destination proof promoted or replaced the unresolved source transaction", op, err)
	}
	reservation, err := f.c.accountPaymentReservationAt(f.c.epoch, f.accounts["ethereum-mainnet"])
	if err != nil || reservation == nil || reservation.Plan.ID != initial.DepositOperationID {
		t.Fatal("destination proof prematurely released the original source reservation", reservation, err)
	}
	state := readPublicState(t, f.path)
	signs, prepares := 0, 0
	for _, call := range state["calls"].([]any) {
		if call == "signIntents" {
			signs++
		}
		if call == "intentsPrepare" {
			prepares++
		}
	}
	if signs != 1 || prepares != 1 {
		t.Fatal("read-only timeout recovery created new authority or a second payment", signs, prepares)
	}
}

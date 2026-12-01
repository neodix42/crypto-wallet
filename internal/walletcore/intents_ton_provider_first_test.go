package walletcore

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

type intentsProviderFirstAPI struct {
	*intentsHTTPFixture
	order           *[]string
	mode            string
	providerBudgets []time.Duration
}

func (a *intentsProviderFirstAPI) Status(ctx context.Context, address, memo string) (oneclick.StatusResponse, error) {
	*a.order = append(*a.order, "provider")
	deadline, ok := ctx.Deadline()
	if ok {
		a.providerBudgets = append(a.providerBudgets, time.Until(deadline))
	} else {
		a.providerBudgets = append(a.providerBudgets, 0)
	}
	if a.mode == "unavailable" {
		return oneclick.StatusResponse{}, oneclick.ErrUnavailable
	}
	status, err := a.intentsHTTPFixture.Status(ctx, address, memo)
	if a.mode == "mismatched-quote" && err == nil {
		status.QuoteResponse.QuoteRequest.Recipient = "foreign-recipient"
	}
	return status, err
}

type intentsProviderFirstTON struct {
	*intentsChainFixture
	order         *[]string
	mode          string
	sourceBudgets []time.Duration
}

func (a *intentsProviderFirstTON) VerifyIncoming(ctx context.Context, account model.Account, asset model.Asset, hash string) (model.Receipt, error) {
	*a.order = append(*a.order, "receipt")
	return a.intentsChainFixture.VerifyIncoming(ctx, account, asset, hash)
}

func (a *intentsProviderFirstTON) Reconcile(ctx context.Context, _ model.Plan, signed model.Signed) (model.Receipt, error) {
	*a.order = append(*a.order, "source")
	deadline, ok := ctx.Deadline()
	if ok {
		a.sourceBudgets = append(a.sourceBudgets, time.Until(deadline))
	} else {
		a.sourceBudgets = append(a.sourceBudgets, 0)
	}
	receipt := model.Receipt{Identity: signed.Identity, State: "UNKNOWN"}
	switch a.mode {
	case "timeout":
		// Controlled timeout outcome: inspect the real child deadline without
		// spending25seconds asleep on each synthetic regression.
		return receipt, context.DeadlineExceeded
	case "error":
		return receipt, errors.New("synthetic source RPC outage")
	case "confirmed":
		receipt.State = "CONFIRMED"
		receipt.SourceTransaction = strings.Repeat("6", 64)
		return receipt, nil
	default:
		return receipt, nil
	}
}

func TestIntentsTONProviderAndOwnedPayoutPrecedeSourceReadAndPreserveOriginalPayment(t *testing.T) {
	for _, failure := range []string{"timeout", "error"} {
		t.Run(failure, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			quote := f.quote(t, "ton-mainnet:USDT", "aptos-mainnet:native")
			f.adapter.submitError = true
			initial := f.call(t, "intentsReview", quote.ID)
			if initial.State != "SOURCE_PENDING" || initial.SourceState != "UNKNOWN" || initial.DepositTransaction == "" {
				t.Fatal("lost acknowledgement did not retain the original TON payment", initial)
			}
			asset := f.api.assets[f.api.live.QuoteRequest.DestinationAsset]
			atomic, err := amount.Parse("2", asset.Decimals)
			if err != nil {
				t.Fatal(err)
			}
			f.adapter.incoming = f.proof(f.accounts["aptos-mainnet"], asset, atomic, "CONFIRMED")
			order := []string{}
			api := &intentsProviderFirstAPI{intentsHTTPFixture: f.api, order: &order}
			adapter := &intentsProviderFirstTON{intentsChainFixture: f.adapter, order: &order, mode: failure}
			f.c.newIntents = func() intentsAPI { return api }
			f.c.mu.Lock()
			f.c.adapters = []model.Adapter{adapter}
			f.c.mu.Unlock()

			delivered := f.call(t, "intentsStatus", quote.ID)
			if !reflect.DeepEqual(order, []string{"provider", "receipt", "source"}) || len(adapter.sourceBudgets) != 1 || adapter.sourceBudgets[0] < 24*time.Second || adapter.sourceBudgets[0] > 25*time.Second {
				t.Fatal("provider/delivery was queued behind source tracing or TON lost its independent25s budget", order, adapter.sourceBudgets)
			}
			if len(api.providerBudgets) != 1 || api.providerBudgets[0] < 19*time.Second || api.providerBudgets[0] > 20*time.Second {
				t.Fatal("provider observation did not reserve its separate20s budget", api.providerBudgets)
			}
			if delivered.State != "CONFIRMED" || delivered.SourceState != "UNKNOWN" || delivered.SourceObservedAt != 0 || delivered.ProviderStatus != "SUCCESS" || delivered.DeliveryTransaction != intentsFixtureHash("aptos-mainnet") || delivered.DepositOperationID != initial.DepositOperationID || delivered.DepositTransaction != initial.DepositTransaction {
				t.Fatal("source failure hid the exact independently verified Aptos payout", delivered)
			}
			reservation, err := f.c.accountPaymentReservationAt(f.c.epoch, f.accounts["ton-mainnet"])
			if err != nil || reservation == nil || reservation.Plan.ID != initial.DepositOperationID {
				t.Fatal("payout proof released an unresolved TON source reservation", reservation, err)
			}

			// Terminal delivery still checks the original source. It no longer
			// needs the provider, and must not resend or reprice the deposit.
			adapter.mode = "confirmed"
			api.mode = "unavailable"
			order = nil
			f.clock.Add(120)
			final := f.call(t, "intentsStatus", quote.ID)
			if !reflect.DeepEqual(order, []string{"source"}) || len(api.providerBudgets) != 1 || final.State != "CONFIRMED" || final.SourceState != "CONFIRMED" || final.SourceObservedAt != f.clock.Load() || final.DeliveryTransaction != delivered.DeliveryTransaction || final.DepositTransaction != strings.Repeat("6", 64) {
				t.Fatal("terminal payout skipped source finality or required another provider observation", order, final)
			}
			reservation, err = f.c.accountPaymentReservationAt(f.c.epoch, f.accounts["ton-mainnet"])
			if err != nil || reservation != nil {
				t.Fatal("confirmed original TON source reservation was not retired", reservation, err)
			}
			op, err := f.c.intentsOperation(f.c.epoch, initial.DepositOperationID)
			if err != nil || op.State != "CONFIRMED" || op.Signed == nil || op.Signed.Identity != initial.DepositTransaction {
				t.Fatal("source transaction metadata replaced the original signed identity", op, err)
			}
			f.api.mu.Lock()
			reads, quotes := f.api.statusReads, len(f.api.requests)
			f.api.mu.Unlock()
			if reads != 1 || quotes != 2 || f.adapter.prepares != 1 || f.adapter.submits != 1 {
				t.Fatal("source recovery queried provider again or repeated payment/quote", reads, quotes, f.adapter.prepares, f.adapter.submits)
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
				t.Fatal("read-only source recovery created new signing authority", signs, prepares)
			}
		})
	}
}

func TestIntentsTONSourceStillReconcilesAfterProviderFailureOrQuoteMismatch(t *testing.T) {
	for _, failure := range []string{"unavailable", "mismatched-quote"} {
		t.Run(failure, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			quote := f.quote(t, "ton-mainnet:USDT", "aptos-mainnet:native")
			initial := f.call(t, "intentsReview", quote.ID)
			order := []string{}
			api := &intentsProviderFirstAPI{intentsHTTPFixture: f.api, order: &order, mode: failure}
			adapter := &intentsProviderFirstTON{intentsChainFixture: f.adapter, order: &order, mode: "confirmed"}
			f.c.newIntents = func() intentsAPI { return api }
			f.c.mu.Lock()
			f.c.adapters = []model.Adapter{adapter}
			f.c.mu.Unlock()
			out, err := f.c.handle(message("intentsStatus", map[string]string{"id": quote.ID}))
			if failure == "mismatched-quote" {
				if ipc.PublicErrorCode(err) != "INTENTS_STATE_INVALID" {
					t.Fatal("mismatched original quote was not rejected", err)
				}
			} else if err != nil || out.(intentsFlow).State != "UNKNOWN" || out.(intentsFlow).SourceState != "CONFIRMED" {
				t.Fatal("provider outage hid independently confirmed source progress", out, err)
			}
			if !reflect.DeepEqual(order, []string{"provider", "source"}) || len(adapter.sourceBudgets) != 1 || adapter.sourceBudgets[0] < 24*time.Second || adapter.sourceBudgets[0] > 25*time.Second {
				t.Fatal("provider failure starved original TON reconciliation", order, adapter.sourceBudgets)
			}
			if len(api.providerBudgets) != 1 || api.providerBudgets[0] < 19*time.Second || api.providerBudgets[0] > 20*time.Second {
				t.Fatal("provider failure did not preserve its separate20s budget", api.providerBudgets)
			}
			op, err := f.c.intentsOperation(f.c.epoch, initial.DepositOperationID)
			if err != nil || op.State != "CONFIRMED" || f.adapter.submits != 1 || f.adapter.prepares != 1 {
				t.Fatal("provider failure blocked or replayed the original source", op, err)
			}
			reservation, err := f.c.accountPaymentReservationAt(f.c.epoch, f.accounts["ton-mainnet"])
			if err != nil || reservation != nil {
				t.Fatal("confirmed source stayed reserved after provider failure", reservation, err)
			}
		})
	}
}

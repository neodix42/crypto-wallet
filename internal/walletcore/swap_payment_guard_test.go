package walletcore

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func swapGuardOriginal(account model.Account, state string) journal.Operation {
	p := model.Plan{ID: "original-account-reservation", Account: account, Asset: account.Network + ":other-token", Recipient: account.Address, Amount: "1", MaxFee: "1", FeeAsset: account.Network + ":native", Nonce: "42", Expires: time.Now().Add(time.Minute).Unix()}
	op := journal.Operation{Plan: p, Digest: journal.Digest(p), State: state}
	if state != "PREPARED" && state != "AWAITING_CONFIRMATION" {
		op.Signed = &model.Signed{Identity: "public-original-identity", Bytes: []byte("public-original-bytes")}
	}
	return op
}

func TestIntentsKnownAccountReservationKeepsDryPreviewAndNeverAllocatesExecutableQuote(t *testing.T) {
	for _, state := range []string{"PREPARED", "AWAITING_CONFIRMATION", "SIGNED_NOT_SUBMITTED", "SUBMITTING", "SUBMITTED", "UNKNOWN", "REORGED"} {
		t.Run(state, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			quote := f.quote(t, "near-mainnet:native", "ethereum-mainnet:native")
			original := swapGuardOriginal(f.accounts["near-mainnet"], state)
			stored := readPublicState(t, f.path)
			stored["ops"] = []journal.Operation{original}
			writePublicState(t, f.path, stored)
			code, reads := "PAYMENT_PENDING", 0
			if swapReconciliationEligible(original) {
				// Execute now authorizes one exact earlier submitted-payment
				// read. An unavailable provider must retain this dry preview.
				f.adapter.reconcileError = true
				code, reads = "PAYMENT_PENDING_UNAVAILABLE", 1
			}
			before, _ := json.Marshal(readPublicState(t, f.path)["ops"])
			_, err := f.c.handle(message("intentsReview", map[string]string{"id": quote.ID}))
			after, _ := json.Marshal(readPublicState(t, f.path)["ops"])
			if publicRequestErrorCode(err) != code || !bytes.Equal(before, after) || len(f.api.requests) != 1 || !f.api.requests[0].Dry || f.adapter.prepares != 0 || f.adapter.submits != 0 || f.adapter.reconciles != reads || f.c.intents.drafts[quote.ID].started {
				t.Fatal("unresolved original was changed, re-sent, or consumed a dry preview", err)
			}
			// A separate explicit resolution can release the original. Only a
			// later explicit Review may allocate fresh executable terms and send.
			stored = readPublicState(t, f.path)
			original.State = "CANCELLED"
			if original.Signed != nil {
				original.State = "CONFIRMED"
				original.Receipt = &model.Receipt{Identity: original.Signed.Identity, State: "CONFIRMED"}
			}
			stored["ops"] = []journal.Operation{original}
			writePublicState(t, f.path, stored)
			f.adapter.beforeSubmit = func(p model.Plan, signed model.Signed) {
				raw, _ := json.Marshal(readPublicState(t, f.path)["ops"])
				var ops []journal.Operation
				_ = json.Unmarshal(raw, &ops)
				if len(ops) != 2 || ops[0].Plan.ID != original.Plan.ID || ops[0].State != original.State || ops[1].Plan.ID != p.ID || ops[1].State != "SUBMITTING" || ops[1].Signed == nil || ops[1].Signed.Identity != signed.Identity {
					t.Error("fresh explicitly approved payment replaced its resolved original or lacked durable submission")
				}
			}
			view := f.call(t, "intentsReview", quote.ID)
			if view.DepositOperationID == "" || view.DepositOperationID == original.Plan.ID || len(f.api.requests) != 2 || f.api.requests[1].Dry || f.adapter.prepares != 1 || f.adapter.submits != 1 || f.adapter.reconciles != reads {
				t.Fatal("explicit fresh review could not continue after original resolution, or replayed it", view)
			}
		})
	}
}

func TestSwapReservationLookupFailureIsUnavailableAndNeverAClaimOfPendingFunds(t *testing.T) {
	for _, kind := range []string{"private-read", "invalid-page"} {
		t.Run("intents/"+kind, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			quote := f.quote(t, "ethereum-mainnet:native", "near-mainnet:native")
			stored := readPublicState(t, f.path)
			if kind == "private-read" {
				stored["reject"] = []string{"journalPage"}
			} else {
				stored["journalOverride"] = map[string]any{"revision": ""}
			}
			writePublicState(t, f.path, stored)
			_, err := f.c.handle(message("intentsReview", map[string]string{"id": quote.ID}))
			if publicRequestErrorCode(err) != "PAYMENT_PENDING_UNAVAILABLE" || len(f.api.requests) != 1 || f.c.intents.drafts[quote.ID].started || f.adapter.prepares != 0 || f.adapter.submits != 0 || f.adapter.reconciles != 0 {
				t.Fatal("unavailable reservation lookup fabricated an earlier payment or allocated a quote", err)
			}
		})
		t.Run("automatic/"+kind, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			quote := automaticQuote(t, c)
			beforePrepares := adapter.prepares
			stored := readPublicState(t, path)
			if kind == "private-read" {
				stored["reject"] = []string{"journalPage"}
			} else {
				stored["journalOverride"] = map[string]any{"revision": ""}
			}
			writePublicState(t, path, stored)
			view := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			if view.Code != "PAYMENT_PENDING_UNAVAILABLE" || view.Steps[0].OperationID != "" || adapter.prepares != beforePrepares || adapter.submits != 0 || adapter.reconciles != 0 || api.posts != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("failed reservation lookup prepared, signed or submitted an automatic deposit", view)
			}
		})
	}
}

func TestIntentsRechecksOriginalReservationAfterExecutableQuoteBeforePreparing(t *testing.T) {
	for _, unavailable := range []bool{false, true} {
		name := "new-original"
		if unavailable {
			name = "unavailable"
		}
		t.Run(name, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			quote := f.quote(t, "ethereum-mainnet:native", "near-mainnet:native")
			f.api.liveStarted, f.api.liveRelease = make(chan struct{}), make(chan struct{})
			released := false
			defer func() {
				if !released {
					close(f.api.liveRelease)
				}
			}()
			done := make(chan error, 1)
			go func() {
				_, err := f.c.handle(message("intentsReview", map[string]string{"id": quote.ID}))
				done <- err
			}()
			select {
			case <-f.api.liveStarted:
			case <-time.After(3 * time.Second):
				t.Fatal("executable quote did not enter its bounded fixture")
			}
			stored := readPublicState(t, f.path)
			code := "PAYMENT_PENDING"
			if unavailable {
				stored["reject"] = []string{"journalPage"}
				code = "PAYMENT_PENDING_UNAVAILABLE"
			} else {
				stored["ops"] = []journal.Operation{swapGuardOriginal(f.accounts["ethereum-mainnet"], "UNKNOWN")}
			}
			writePublicState(t, f.path, stored)
			before, _ := json.Marshal(readPublicState(t, f.path)["ops"])
			close(f.api.liveRelease)
			released = true
			select {
			case err := <-done:
				if publicRequestErrorCode(err) != code {
					t.Fatal("late original reservation lost its classification", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("reservation guard did not complete")
			}
			after, _ := json.Marshal(readPublicState(t, f.path)["ops"])
			if !bytes.Equal(before, after) || len(f.api.requests) != 2 || f.api.requests[1].Dry || !f.c.intents.drafts[quote.ID].started || f.adapter.prepares != 0 || f.adapter.submits != 0 || f.adapter.reconciles != 0 {
				t.Fatal("executable quote bypassed a newer blocker or caused a chain action")
			}
		})
	}
}

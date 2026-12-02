package walletcore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"localwallet/internal/journal"
	"localwallet/internal/model"
)

// These fixtures exercise real coordinator/private framing and a trusted
// synthetic chain reader; they never access a public endpoint or a user vault.
type swapPreflightReader struct {
	model.Adapter
	reads    int
	deadline time.Time
	receipt  model.Receipt
	readErr  error
	before   func(model.Plan, model.Signed)
}

func (a *swapPreflightReader) Reconcile(ctx context.Context, p model.Plan, signed model.Signed) (model.Receipt, error) {
	a.reads++
	a.deadline, _ = ctx.Deadline()
	if a.before != nil {
		a.before(p, signed)
	}
	r := a.receipt
	if r.Identity == "" {
		r.Identity = signed.Identity
	}
	return r, a.readErr
}

type swapPreflightFixture struct {
	c       *core
	path    string
	account model.Account
	reader  *swapPreflightReader
	base    *publicAdapter
	api     *automaticFixtureAPI
	review  func() (string, string)
}

func newSwapPreflightFixture(t *testing.T, kind string) *swapPreflightFixture {
	t.Helper()
	h := &swapPreflightFixture{}
	if kind == "intents" {
		f := newIntentsCoordinatorFixture(t)
		quote := f.quote(t, "ton-mainnet:USDT", "aptos-mainnet:native")
		h.c, h.path, h.account, h.base = f.c, f.path, f.accounts["ton-mainnet"], f.adapter.publicAdapter
		h.reader = &swapPreflightReader{Adapter: f.adapter}
		f.adapter.beforeSubmit = func(p model.Plan, signed model.Signed) {
			ops := swapStoredOperations(t, f.path)
			var saved []struct {
				Binding struct {
					PaymentID  string `json:"paymentId"`
					PlanDigest string `json:"planDigest"`
				} `json:"binding"`
			}
			raw, _ := json.Marshal(readPublicState(t, f.path)["intents"])
			_ = json.Unmarshal(raw, &saved)
			if len(ops) != 2 || len(saved) != 1 || ops[1].State != "SUBMITTING" || ops[1].Signed == nil || ops[1].Signed.Identity != signed.Identity || saved[0].Binding.PaymentID != p.ID || saved[0].Binding.PlanDigest != journal.Digest(p) {
				t.Error("fresh submit preceded its own durable exact binding/signature/SUBMITTING evidence")
			}
		}
		h.review = func() (string, string) {
			out, err := f.c.handle(message("intentsReview", map[string]string{"id": quote.ID}))
			if err != nil {
				return "", publicRequestErrorCode(err)
			}
			return out.(intentsFlow).DepositOperationID, ""
		}
	} else {
		c, api, adapter, path := automaticCoordinator(t)
		quote := automaticQuote(t, c)
		h.c, h.path, h.account, h.base, h.api = c, path, c.automaticSwap.plan.Account, adapter, api
		h.reader = &swapPreflightReader{Adapter: adapter}
		h.review = func() (string, string) {
			out, err := c.handle(message("exchangeAutomaticSwapExecute", map[string]string{"id": quote.ID}))
			if err != nil {
				return "", publicRequestErrorCode(err)
			}
			v := out.(automaticSwapView)
			return v.Steps[0].OperationID, v.Code
		}
	}
	h.c.adapters = []model.Adapter{h.reader}
	return h
}

func (h *swapPreflightFixture) store(t *testing.T, op journal.Operation) journal.Operation {
	t.Helper()
	state := readPublicState(t, h.path)
	state["ops"] = []journal.Operation{op}
	state["strictTransitions"] = true
	state["transitionPolicy"] = map[string][]string{
		"SIGNED_NOT_SUBMITTED": {"SUBMITTING"},
		"SUBMITTING":           {"SUBMITTED", "UNKNOWN", "CONFIRMED", "FAILED"},
		"SUBMITTED":            {"UNKNOWN", "CONFIRMED", "FAILED", "REPLACED", "REORGED"},
		"UNKNOWN":              {"SUBMITTED", "CONFIRMED", "FAILED", "REPLACED"},
		"REORGED":              {"SUBMITTED", "UNKNOWN", "CONFIRMED", "FAILED"},
	}
	writePublicState(t, h.path, state)
	var current journal.Operation
	if err := h.c.childCallAt(h.c.epoch, "operation", map[string]string{"id": op.Plan.ID}, &current); err != nil {
		t.Fatal(err)
	}
	return current
}

func swapStoredOperations(t *testing.T, path string) []journal.Operation {
	t.Helper()
	raw, _ := json.Marshal(readPublicState(t, path)["ops"])
	var ops []journal.Operation
	if err := json.Unmarshal(raw, &ops); err != nil {
		t.Fatal(err)
	}
	return ops
}

func TestSwapExplicitReviewChecksExactSubmittedOriginalBeforeNewPayment(t *testing.T) {
	for _, kind := range []string{"intents", "automatic"} {
		for _, state := range []string{"SUBMITTING", "SUBMITTED", "UNKNOWN", "REORGED"} {
			t.Run(kind+"/"+state, func(t *testing.T) {
				h := newSwapPreflightFixture(t, kind)
				original := swapGuardOriginal(h.account, state)
				original = h.store(t, original)
				h.reader.receipt.State = "CONFIRMED"
				h.reader.before = func(plan model.Plan, signed model.Signed) {
					if !reflect.DeepEqual(plan, original.Plan) || !reflect.DeepEqual(signed, *original.Signed) || h.base.submits != 0 || len(swapStoredOperations(t, h.path)) != 1 {
						t.Error("preflight queried a different nonce, source, signed transaction or created a new payment first")
					}
				}
				started := time.Now()
				id, code := h.review()
				ops := swapStoredOperations(t, h.path)
				if code != "" || id == "" || id == original.Plan.ID || h.reader.reads != 1 || h.reader.deadline.Before(started) || h.reader.deadline.After(started.Add(26*time.Second)) || h.base.submits != 1 || len(ops) != 2 {
					t.Fatal("terminal original proof did not allow exactly one fresh approved payment", code, id, h.reader.reads)
				}
				current := ops[0]
				current.State, current.Receipt = original.State, original.Receipt
				if !reflect.DeepEqual(original, current) || ops[0].State != "CONFIRMED" || ops[0].Receipt == nil || ops[0].Receipt.Identity != original.Signed.Identity {
					t.Fatal("preflight replaced original bytes, plan or original-identity finality")
				}
				calls := readPublicState(t, h.path)["calls"].([]any)
				prepares, signs, retries := 0, 0, 0
				for _, call := range calls {
					switch call {
					case "intentsPrepare", "prepareBybitDeposit":
						prepares++
					case "signIntents", "signAutomaticDeposit":
						signs++
					case "retry", "cancelPrepared":
						retries++
					}
				}
				if prepares != 1 || signs != 1 || retries != 0 || h.api != nil && h.api.posts != 0 {
					t.Fatal("preflight replayed or cancelled an original or created duplicate authority", prepares, signs, retries)
				}
			})
		}
	}
}

func TestSwapOriginalUnknownUnavailableAndUnsignedStayBlockedWithoutNewWrites(t *testing.T) {
	for _, kind := range []string{"intents", "automatic"} {
		for _, scenario := range []string{"unknown", "unavailable", "private-update-denied", "foreign-receipt", "invalid-receipt-state", "prepared", "awaiting", "signed-not-submitted", "missing-signed-bytes"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				h := newSwapPreflightFixture(t, kind)
				state, code, reads := "SUBMITTED", "PAYMENT_PENDING", 1
				h.reader.receipt.State = "UNKNOWN"
				switch scenario {
				case "unavailable":
					h.reader.readErr, code = errors.New("public synthetic unavailable"), "PAYMENT_PENDING_UNAVAILABLE"
				case "private-update-denied":
					h.reader.receipt.State, code = "CONFIRMED", "PAYMENT_PENDING_UNAVAILABLE"
				case "foreign-receipt":
					h.reader.receipt = model.Receipt{Identity: "foreign-transaction", State: "CONFIRMED"}
					code = "PAYMENT_PENDING_UNAVAILABLE"
				case "invalid-receipt-state":
					h.reader.receipt.State, code = "CANCELLED", "PAYMENT_PENDING_UNAVAILABLE"
				case "prepared":
					state, reads = "PREPARED", 0
				case "awaiting":
					state, reads = "AWAITING_CONFIRMATION", 0
				case "signed-not-submitted":
					state, reads = "SIGNED_NOT_SUBMITTED", 0
				case "missing-signed-bytes":
					reads = 0
				}
				original := swapGuardOriginal(h.account, state)
				if scenario == "missing-signed-bytes" {
					original.Signed.Bytes = nil
				}
				original = h.store(t, original)
				if scenario == "private-update-denied" {
					stored := readPublicState(t, h.path)
					stored["reject"] = []string{"update"}
					writePublicState(t, h.path, stored)
				}
				before, _ := json.Marshal(original)
				beforePrepares := h.base.prepares
				id, got := h.review()
				ops := swapStoredOperations(t, h.path)
				if got != code || id != "" || h.reader.reads != reads || h.base.prepares != beforePrepares || h.base.submits != 0 || len(ops) != 1 || h.api != nil && h.api.posts != 0 {
					t.Fatal("unresolved original caused a new payment or lost its safe classification", got, code, id)
				}
				if scenario == "unknown" {
					if ops[0].State != "UNKNOWN" || ops[0].Receipt == nil || ops[0].Receipt.Identity != original.Signed.Identity {
						t.Fatal("unknown read lost the original reservation")
					}
					ops[0].State, ops[0].Receipt = original.State, original.Receipt
				}
				after, _ := json.Marshal(ops[0])
				if !bytes.Equal(before, after) {
					t.Fatal("blocked preflight altered original signed bytes or durable evidence")
				}
			})
		}
	}
}

func TestSwapPreflightRefetchRejectsChangedOriginalBeforeAnyChainRead(t *testing.T) {
	for _, scenario := range []string{"state", "nonce", "bytes", "send", "retry", "automatic-capability"} {
		t.Run(scenario, func(t *testing.T) {
			h := newSwapPreflightFixture(t, "intents")
			original := h.store(t, swapGuardOriginal(h.account, "SUBMITTED"))
			current := original
			method, workflow := "reconcile", ""
			switch scenario {
			case "state":
				current.State = "UNKNOWN"
			case "nonce":
				current.Plan.Nonce = "43"
				current.Digest = journal.Digest(current.Plan)
			case "bytes":
				copy := *current.Signed
				current.Signed = &copy
				current.Signed.Bytes = []byte("public-replaced-signed-bytes")
			case "send", "retry":
				method = scenario
			case "automatic-capability":
				workflow = "public-foreign-workflow"
			}
			h.store(t, current)
			before, _ := json.Marshal(swapStoredOperations(t, h.path))
			if _, err := h.c.paymentAtOriginal(method, original.Plan.ID, h.c.epoch, workflow, &original); err == nil {
				t.Fatal("preflight accepted changed original or authority outside literal read-only reconciliation")
			}
			after, _ := json.Marshal(swapStoredOperations(t, h.path))
			if h.reader.reads != 0 || h.base.submits != 0 || !bytes.Equal(before, after) {
				t.Fatal("rejected preflight queried, submitted or rewrote a different original")
			}
		})
	}
}

func TestSwapOriginalChangesDuringReadCannotWriteOrReleaseReservation(t *testing.T) {
	for _, kind := range []string{"intents", "automatic"} {
		for _, scenario := range []string{"state", "plan-nonce", "signed-bytes", "source-account", "epoch", "journal-unavailable"} {
			t.Run(kind+"/"+scenario, func(t *testing.T) {
				h := newSwapPreflightFixture(t, kind)
				original := swapGuardOriginal(h.account, "SUBMITTED")
				original = h.store(t, original)
				h.reader.receipt.State = "CONFIRMED"
				var changed []byte
				h.reader.before = func(model.Plan, model.Signed) {
					stored := readPublicState(t, h.path)
					ops := swapStoredOperations(t, h.path)
					switch scenario {
					case "state":
						ops[0].State = "UNKNOWN"
					case "plan-nonce":
						ops[0].Plan.Nonce = "43"
						ops[0].Digest = journal.Digest(ops[0].Plan)
					case "signed-bytes":
						ops[0].Signed.Bytes = []byte("public-different-signed-original")
					case "source-account":
						for _, item := range stored["accounts"].([]any) {
							account := item.(map[string]any)
							if account["id"] == original.Plan.Account.ID {
								account["publicKey"] = "public-changed-owner"
							}
						}
					case "epoch":
						h.c.mu.Lock()
						h.c.epoch++
						h.c.mu.Unlock()
					case "journal-unavailable":
						stored["reject"] = []string{"journalPage"}
					}
					stored["ops"] = ops
					writePublicState(t, h.path, stored)
					changed, _ = json.Marshal(ops)
				}
				beforePrepares := h.base.prepares
				id, code := h.review()
				ops := swapStoredOperations(t, h.path)
				after, _ := json.Marshal(ops)
				if code == "" || id != "" || h.reader.reads != 1 || h.base.prepares != beforePrepares || h.base.submits != 0 || h.api != nil && h.api.posts != 0 {
					t.Fatal("changed original permitted a new payment", code, id)
				}
				// A later journal read failure can occur after a valid finality
				// update; it still cannot permit any new economic request.
				if scenario != "journal-unavailable" && !bytes.Equal(changed, after) {
					t.Fatal("preflight overwrote an original or ownership changed during the read")
				}
			})
		}
	}
}

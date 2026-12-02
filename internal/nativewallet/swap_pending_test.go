package nativewallet

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/uiprompt"
	"localwallet/internal/webui"
)

func TestNearSwapPendingGuardShowsOriginalWithoutModalOrReusingPreview(t *testing.T) {
	for _, mode := range []string{"ordinary", "managed", "unavailable", "foreign", "unknown-review"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			op := pendingFixture(t, a, "PREPARED")
			a.active = "intents"
			a.intents.result = &flow
			methods := []string{}
			core.handler = func(_ uint64, method string, body, out any) error {
				methods = append(methods, method)
				switch method {
				case "intentsReview":
					if mode == "unknown-review" {
						return ipc.NewRequestError("REQUEST_FAILED_STATE_UNKNOWN")
					}
					return ipc.NewRequestError("PAYMENT_PENDING")
				case "pendingPayment":
					if !reflect.DeepEqual(body, map[string]string{"accountId": op.Plan.Account.ID}) {
						t.Error("queried another wallet", body)
					}
					if mode == "unavailable" {
						return ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
					}
					response := pendingPaymentResponse{Operation: &op}
					if mode == "managed" {
						response.ManagedIntents = strings.Repeat("b", 32)
					}
					if mode == "foreign" {
						copy := op
						copy.Plan.Account.ID = "foreign"
						response.Operation = &copy
					}
					return answer(out, response)
				default:
					t.Error("pending guard requested authority", method)
					return errors.New("forbidden")
				}
			}
			ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
				t.Error("blocker opened approval")
				return uiprompt.Reply{}, errors.New("forbidden")
			}
			a.event(webui.Event{ID: "intentsReview"})
			ui.apply(t)
			if mode == "unknown-review" {
				if !a.intents.uncertain || len(a.errorQueue) != 1 || a.intents.pending != nil || len(methods) != 1 {
					t.Fatal("genuine unknown lost uncertainty", methods)
				}
				return
			}
			if a.intents.result != nil || a.intents.uncertain || len(a.errorQueue) != 0 || a.intents.pending == nil || strings.Join(methods, ",") != "intentsReview,pendingPayment" {
				t.Fatal("known no-new-payment guard became a generic error/reusable review", methods)
			}
			text := viewText(a.intentsPage())
			if !strings.Contains(text, op.Plan.Account.Address) {
				t.Fatal("blocker omitted exact source wallet")
			}
			_, resolvable := findNode(a.intentsPage(), "swapPendingResolve/intents")
			if mode == "unavailable" || mode == "foreign" {
				if resolvable || a.intents.pending.response.Operation != nil {
					t.Fatal("unverified blocker granted original action")
				}
			} else if !resolvable || !strings.Contains(text, op.Plan.ID) || !strings.Contains(text, "PREPARED") || !strings.Contains(text, op.Plan.Recipient) {
				t.Fatal("original details or explicit resolution missing")
			}
			a.event(webui.Event{ID: "intentsReview"})
			if len(methods) != 2 {
				t.Fatal("consumed preview could be reviewed again")
			}
		})
	}
}

func TestAutomaticSwapPendingGuardIsOnlyForValidatedUnstartedDeposit(t *testing.T) {
	for _, mode := range []string{"response", "transport", "foreign-result", "original-present", "unavailable"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, _, quote := automaticSwapNativeFixture(t)
			op := pendingFixture(t, a, "SUBMITTED")
			a.active = "exchange"
			a.autoSwap.result = &quote
			a.autoSwap.saved.checked = time.Now()
			methods := []string{}
			core.handler = func(_ uint64, method string, body, out any) error {
				methods = append(methods, method)
				switch method {
				case "exchangeAutomaticSwapExecute":
					if mode == "transport" {
						return ipc.NewRequestError("PAYMENT_PENDING")
					}
					result := quote
					result.State, result.Code = "STOPPED", "PAYMENT_PENDING"
					if mode == "foreign-result" {
						result.SourceAccountID = "foreign"
					}
					if mode == "original-present" {
						result.Steps = append([]bybitAutomaticSwapStep(nil), quote.Steps...)
						result.Steps[0].OperationID = "already-prepared"
					}
					return answer(out, result)
				case "pendingPayment":
					if !reflect.DeepEqual(body, map[string]string{"accountId": op.Plan.Account.ID}) {
						t.Error("pending lookup crossed source", body)
					}
					if mode == "unavailable" {
						return ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
					}
					return answer(out, pendingPaymentResponse{Operation: &op})
				default:
					t.Error("pending attempted additional authority", method)
					return errors.New("forbidden")
				}
			}
			a.event(webui.Event{ID: "autoSwapExecute"})
			ui.apply(t)
			if mode == "foreign-result" || mode == "original-present" {
				if a.autoSwap.pending != nil || len(a.errorQueue) != 1 || len(methods) != 1 {
					t.Fatal("malformed/already-prepared response misclassified as no-new-payment", methods)
				}
				return
			}
			if a.autoSwap.pending == nil || a.autoSwap.uncertain || a.autoSwap.driving || a.autoSwap.checking || a.autoSwap.starting || len(a.errorQueue) != 0 || strings.Join(methods, ",") != "exchangeAutomaticSwapExecute,pendingPayment" {
				t.Fatal("unstarted deposit did not expose original safely", methods)
			}
			if a.nextBybitAutomaticSwap() {
				t.Fatal("blocked workflow automatically resumed")
			}
			if _, exists := findNode(a.bybitAutomaticSwapPage(), "autoSwapExecute"); exists {
				t.Fatal("known no-new-payment refusal left old estimate executable")
			}
			a.event(webui.Event{ID: "autoSwapExecute"})
			if len(methods) != 2 {
				t.Fatal("blocked estimate could be executed again", methods)
			}
			if mode != "unavailable" {
				text := viewText(a.bybitAutomaticSwapPage())
				if !strings.Contains(text, op.Plan.ID) || !strings.Contains(text, op.Receipt.Identity) || !strings.Contains(text, op.Plan.Account.Address) {
					t.Fatal("Bybit original details missing")
				}
			}
		})
	}
}

func TestExplicitPendingPaymentEventIncludesManagedOriginalWithoutCachedHistory(t *testing.T) {
	for _, state := range []string{"PREPARED", "SIGNED_NOT_SUBMITTED", "SUBMITTED", "AWAITING_CONFIRMATION"} {
		for _, action := range []string{"later", "open", "cancel"} {
			t.Run(state+"/"+action, func(t *testing.T) {
				a, ui, core, flow := nativeIntentsFixture(t)
				op := pendingFixture(t, a, state)
				a.walletHistory = nil // Explicit discovery must not depend on visible history.
				if _, ok := findNode(a.walletPage(op.Plan.Account).Nodes, "pendingPayment/"+op.Plan.Account.ID); !ok {
					t.Fatal("explicit pending check hidden until history loads")
				}
				flow.State, flow.SourceState, flow.DepositOperationID = "SOURCE_PENDING", state, op.Plan.ID
				methods := []string{}
				core.handler = func(_ uint64, method string, body, out any) error {
					methods = append(methods, method)
					switch method {
					case "pendingPayment":
						return answer(out, pendingPaymentResponse{Operation: &op, ManagedIntents: flow.ID})
					case "history":
						return answer(out, journalPage{Operations: []journal.Operation{op}, ManagedIntents: map[string]string{op.Plan.ID: flow.ID}, Total: 1, Revision: "managed-original", Complete: true})
					case "cancelPrepared":
						if state != "PREPARED" && state != "AWAITING_CONFIRMATION" || !reflect.DeepEqual(body, map[string]string{"id": op.Plan.ID}) {
							t.Error("cancel exceeded original unsigned binding", body)
						}
						return nil
					case "intentsStatus":
						return answer(out, flow)
					default:
						t.Error("explicit managed check entered generic signing/retry", method)
						return errors.New("forbidden")
					}
				}
				prompts := 0
				ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
					prompts++
					if p.Kind != "pending" || !strings.Contains(p.Summary, flow.ID) || !strings.Contains(p.Summary, op.Plan.ID) || !strings.Contains(p.Summary, state) {
						t.Fatal("missing exact managed original")
					}
					r := uiprompt.Reply{PromptID: p.ID}
					for _, choice := range p.Choices {
						if strings.Contains(choice.Label, "Review original payment") || strings.Contains(choice.Label, "Broadcast") {
							t.Fatal("managed payment entered generic authority")
						}
						if strings.HasPrefix(choice.Label, "Cancel unsigned") && state != "PREPARED" && state != "AWAITING_CONFIRMATION" {
							t.Fatal("signed/awaiting cancellation offered")
						}
						if action == "open" && choice.Label == "Open original Near intents swap" || action == "cancel" && strings.HasPrefix(choice.Label, "Cancel unsigned") {
							r.Accepted = true
							r.Values = []string{choice.ID}
						}
					}
					return r, nil
				}
				a.event(webui.Event{ID: "pendingPayment/" + op.Plan.Account.ID})
				ui.apply(t)
				if prompts != 1 {
					t.Fatal("explicit pending check did not expose the managed original")
				}
				extra := action == "open" || action == "cancel" && (state == "PREPARED" || state == "AWAITING_CONFIRMATION")
				if extra {
					ui.apply(t)
				}
				want := "pendingPayment"
				if action == "open" {
					want += ",intentsStatus"
				}
				if action == "cancel" && (state == "PREPARED" || state == "AWAITING_CONFIRMATION") {
					want += ",cancelPrepared"
				}
				if prompts != 1 || strings.Join(methods, ",") != want || len(a.errorQueue) != 0 {
					t.Fatal("explicit managed original discovery failed", methods, prompts)
				}
			})
		}
	}
}

func TestSwapPendingRefreshCannotSubstituteAnotherOriginalAndRejectsForgedNavigation(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	op := pendingFixture(t, a, "SUBMITTED")
	a.active = "intents"
	a.intents.pending = a.applySwapPending(op.Plan.Account.ID, pendingPaymentResponse{Operation: &op, ManagedIntents: flow.ID}, nil)
	methods := []string{}
	core.handler = func(_ uint64, method string, body, out any) error {
		methods = append(methods, method)
		if method != "pendingPayment" {
			t.Error("readonly refresh requested authority", method)
			return errors.New("forbidden")
		}
		other := op
		other.Plan.ID = "another-original"
		return answer(out, pendingPaymentResponse{Operation: &other})
	}
	for _, e := range []webui.Event{{ID: "swapPendingResolve/foreign"}, {ID: "swapPendingResolve/bybit"}, {ID: "swapPendingResolve/intents", Value: "forged"}} {
		a.event(e)
	}
	if len(methods) != 0 {
		t.Fatal("foreign action accepted")
	}
	a.event(webui.Event{ID: "swapPendingRefresh/intents"})
	ui.apply(t)
	if strings.Join(methods, ",") != "pendingPayment" || a.intents.pending.response.Operation != nil || a.intents.pending.reason == "" {
		t.Fatal("refresh substituted a different original", methods)
	}
	a.event(webui.Event{ID: "swapPendingResolve/intents"})
	if len(methods) != 1 {
		t.Fatal("invalid original opened")
	}
	a.event(webui.Event{ID: "swapPendingRefresh/intents"})
	ui.apply(t)
	if a.intents.pending.response.Operation != nil || a.intents.pending.expectedID != op.Plan.ID {
		t.Fatal("unavailable refresh forgot selected original and allowed substitution")
	}
}

func TestExplicitOriginalPendingRejectsChangedIdentityBeforeAnyAction(t *testing.T) {
	a, ui, core := fixture(t)
	op := pendingFixture(t, a, "PREPARED")
	core.handler = func(_ uint64, method string, _, out any) error {
		if method != "pendingPayment" {
			t.Error("changed original requested authority", method)
		}
		return answer(out, pendingPaymentResponse{Operation: &op})
	}
	a.openOriginalPendingPayment(op.Plan.Account.ID, "selected-different-original")
	ui.apply(t)
	if a.plan != nil || len(a.errorQueue) != 1 {
		t.Fatal("changed selected original did not fail closed")
	}
	// Exact PREPARED cancellation is separately authorized through the explicit
	// pending choice, and cannot be inferred from the history row or swap failure.
	if journal.Terminal(op.State) {
		t.Fatal("read changed original state")
	}
}

func TestFreshIntentsQuoteClearsResolvedPendingBlocker(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	op := pendingFixture(t, a, "PREPARED")
	a.active = "intents"
	a.intents.pending = a.applySwapPending(op.Plan.Account.ID, pendingPaymentResponse{Operation: &op}, nil)
	a.intents.reason = "An earlier payment reserves this source wallet."
	core.handler = func(_ uint64, method string, _, out any) error {
		if method != "intentsQuote" {
			t.Error("fresh quote requested authority", method)
			return errors.New("forbidden")
		}
		return answer(out, flow)
	}
	a.event(webui.Event{ID: "intentsQuote"})
	ui.apply(t)
	if a.intents.pending != nil || a.intents.reason != "" || a.intents.result == nil || a.intents.result.ID != flow.ID || len(a.errorQueue) != 0 {
		t.Fatal("fresh preview retained obsolete original blocker")
	}
}

func TestPendingOriginalReadCannotReopenAfterLockOrReplaceSelectedOriginal(t *testing.T) {
	for _, mode := range []string{"lock", "generation", "changed-original"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core := fixture(t)
			op := pendingFixture(t, a, "PREPARED")
			started, release := make(chan struct{}), make(chan struct{})
			core.handler = func(_ uint64, method string, _, out any) error {
				if method != "pendingPayment" {
					t.Error("stale read requested authority", method)
					return errors.New("forbidden")
				}
				close(started)
				<-release
				copy := op
				if mode == "changed-original" {
					copy.Plan.ID = "other-original"
				}
				return answer(out, pendingPaymentResponse{Operation: &copy, ManagedIntents: strings.Repeat("a", 32)})
			}
			prompts := 0
			ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
				prompts++
				return uiprompt.Reply{}, errors.New("forbidden")
			}
			a.openOriginalPendingPayment(op.Plan.Account.ID, op.Plan.ID)
			<-started
			if mode == "lock" {
				a.event(webui.Event{ID: "lock"})
			}
			if mode == "generation" {
				core.generation.Add(1)
			}
			close(release)
			ui.apply(t)
			if prompts != 0 || a.plan != nil {
				t.Fatal("stale or changed original reopened authority")
			}
			if mode != "changed-original" && !a.state.Locked {
				t.Fatal("stale generation did not remain locked")
			}
		})
	}
}

func TestExplicitPendingLaterDoesNotReopenAmbientDialog(t *testing.T) {
	a, ui, core := fixture(t)
	op := pendingFixture(t, a, "PREPARED")
	methods := []string{}
	core.handler = func(_ uint64, method string, _, out any) error {
		methods = append(methods, method)
		switch method {
		case "pendingPayment":
			return answer(out, pendingPaymentResponse{Operation: &op})
		case "history":
			return answer(out, journalPage{Operations: []journal.Operation{op}, Total: 1, Revision: "original-only", Complete: true})
		default:
			t.Error("readonly pending observation requested authority", method)
			return errors.New("forbidden")
		}
	}
	prompts := 0
	ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) { prompts++; return uiprompt.Reply{PromptID: p.ID}, nil }
	a.openOriginalPendingPayment(op.Plan.Account.ID, op.Plan.ID)
	ui.apply(t)
	if prompts != 1 {
		t.Fatal("explicit original not shown")
	}
	if !a.nextPendingPayments() {
		t.Fatal("owned-wallet inbox read not queued")
	}
	ui.apply(t)
	if prompts != 1 || strings.Join(methods, ",") != "pendingPayment,history" {
		t.Fatal("unchanged explicit original reopened ambient dialog", methods, prompts)
	}
	a.event(webui.Event{ID: "pendingPayment/" + op.Plan.Account.ID})
	ui.apply(t)
	if prompts != 2 {
		t.Fatal("explicit Check could not reopen acknowledged original")
	}
}

func TestKnownManagedPendingCannotDowngradeIntoGenericSendOrAnotherWorkflow(t *testing.T) {
	for _, marker := range []string{"", strings.Repeat("b", 32)} {
		t.Run("marker-"+marker, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			op := pendingFixture(t, a, "PREPARED")
			a.active = "intents"
			a.intents.pending = a.applySwapPending(op.Plan.Account.ID, pendingPaymentResponse{Operation: &op, ManagedIntents: flow.ID}, nil)
			core.handler = func(_ uint64, method string, _, out any) error {
				if method != "pendingPayment" {
					t.Error("changed managed binding requested authority", method)
					return errors.New("forbidden")
				}
				return answer(out, pendingPaymentResponse{Operation: &op, ManagedIntents: marker})
			}
			prompts := 0
			ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
				prompts++
				return uiprompt.Reply{}, errors.New("forbidden")
			}
			a.event(webui.Event{ID: "swapPendingResolve/intents"})
			ui.apply(t)
			if prompts != 0 || a.plan != nil || len(a.errorQueue) != 1 {
				t.Fatal("missing/foreign immutable workflow marker entered generic resolver")
			}
		})
	}
}

func TestOpenedManagedOriginalRetainsWorkflowBindingAfterPanelOrHistoryReplacement(t *testing.T) {
	for _, cache := range []string{"opened", "saved", "checked"} {
		t.Run(cache, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			op := pendingFixture(t, a, "PREPARED")
			flow.State, flow.SourceState, flow.DepositOperationID = "PREPARED", "PREPARED", op.Plan.ID
			a.walletHistory = nil
			methods := []string{}
			core.handler = func(_ uint64, method string, _, out any) error {
				methods = append(methods, method)
				if method == "intentsStatus" {
					return answer(out, flow)
				}
				if method != "pendingPayment" {
					t.Error("missing immutable workflow marker requested authority", method)
					return errors.New("forbidden")
				}
				return answer(out, pendingPaymentResponse{Operation: &op})
			}
			if cache == "opened" {
				a.openManagedIntents(flow.ID, op)
				ui.apply(t)
				if a.intents.result == nil || a.intents.result.DepositOperationID != op.Plan.ID || a.intents.pending != nil {
					t.Fatal("original workflow was not opened before marker downgrade")
				}
				a.intents.checkedFlows = nil // Verify the current accepted result independently.
			} else if cache == "saved" {
				a.intents.saved = []intentsFlow{flow}
			} else {
				a.intents.checkedFlows = map[string]intentsFlow{flow.ID: flow}
			}
			a.active = "wallet/" + op.Plan.Account.ID
			prompts := 0
			ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
				prompts++
				return uiprompt.Reply{}, errors.New("forbidden")
			}
			a.event(webui.Event{ID: "pendingPayment/" + op.Plan.Account.ID})
			ui.apply(t)
			if prompts != 0 || a.plan != nil || len(a.errorQueue) != 1 {
				t.Fatal("accepted workflow ownership was forgotten after replacing its panel/history", methods)
			}
		})
	}
}

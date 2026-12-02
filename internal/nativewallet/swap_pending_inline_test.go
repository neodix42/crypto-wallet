package nativewallet

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/uiprompt"
	"localwallet/internal/webui"
)

func inlineSwapPendingFixture(t *testing.T, kind, state string) (*App, *testFrontend, *testBackend, journal.Operation) {
	t.Helper()
	var a *App
	var ui *testFrontend
	var core *testBackend
	if kind == "intents" {
		a, ui, core, _ = nativeIntentsFixture(t)
	} else {
		a, ui, core, _, _ = automaticSwapNativeFixture(t)
	}
	op := pendingFixture(t, a, state)
	pending := a.applySwapPending(op.Plan.Account.ID, pendingPaymentResponse{Operation: &op, ManagedIntents: strings.Repeat("a", 32)}, nil)
	if kind == "intents" {
		a.active = "intents"
		a.intents.pending = pending
	} else {
		a.active = "exchange"
		a.autoSwap.pending = pending
	}
	return a, ui, core, op
}
func inlinePending(a *App, kind string) *swapPendingUI {
	if kind == "intents" {
		return a.intents.pending
	}
	return a.autoSwap.pending
}
func inlinePendingNodes(a *App, kind string) []webui.Node {
	if kind == "intents" {
		return a.intentsPage()
	}
	return a.bybitAutomaticSwapPage()
}

func TestSwapSubmittedOriginalStatusStaysInlineWithoutApprovalOrReplay(t *testing.T) {
	for _, kind := range []string{"intents", "bybit"} {
		for _, action := range []string{"swapPendingCheck/", "swapPendingResolve/"} {
			for _, outcome := range []string{"SUBMITTED", "UNKNOWN", "REORGED", "CONFIRMED", "FAILED", "REPLACED"} {
				t.Run(kind+"/"+action+outcome, func(t *testing.T) {
					a, ui, core, op := inlineSwapPendingFixture(t, kind, "SUBMITTED")
					page := a.active
					methods := []string{}
					core.handler = func(_ uint64, method string, body, out any) error {
						methods = append(methods, method)
						switch method {
						case "reconcile":
							if !reflect.DeepEqual(body, map[string]string{"id": op.Plan.ID}) {
								t.Error("status check changed original identity", body)
							}
							return answer(out, model.Receipt{Identity: op.Receipt.Identity, State: outcome})
						case "pendingPayment":
							if !reflect.DeepEqual(body, map[string]string{"accountId": op.Plan.Account.ID}) {
								t.Error("reservation reread crossed wallet", body)
							}
							if journal.Terminal(outcome) {
								return answer(out, pendingPaymentResponse{})
							}
							copy := op
							copy.State = outcome
							return answer(out, pendingPaymentResponse{Operation: &copy, ManagedIntents: strings.Repeat("a", 32)})
						default:
							t.Error("read-only original check requested authority", method)
							return errors.New("forbidden")
						}
					}
					ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
						t.Error("submitted original requested another confirmation")
						return uiprompt.Reply{}, errors.New("forbidden")
					}
					if _, ok := findNode(inlinePendingNodes(a, kind), "swapPendingCheck/"+kind); !ok {
						t.Fatal("inline original check unavailable")
					}
					if _, ok := findNode(inlinePendingNodes(a, kind), "swapPendingResolve/"+kind); ok {
						t.Fatal("signed original exposed source-wallet redirect")
					}
					a.event(webui.Event{ID: action + kind})
					ui.apply(t)
					p := inlinePending(a, kind)
					if a.active != page || a.busy || len(a.errorQueue) != 0 || strings.Join(methods, ",") != "reconcile,pendingPayment" || p == nil || p.expectedID != op.Plan.ID || p.expectedManaged != strings.Repeat("a", 32) {
						t.Fatal("original status moved page, opened approval/error or requested replacement", methods)
					}
					text := viewText(inlinePendingNodes(a, kind))
					if !strings.Contains(text, op.Plan.ID) || !strings.Contains(text, op.Receipt.Identity) || !strings.Contains(text, outcome) {
						t.Fatal("inline check lost original identity/status")
					}
					if journal.Terminal(outcome) {
						if p.response.Operation != nil || !strings.Contains(p.reason, "reservation is released") {
							t.Fatal("verified terminal original did not clear observed reservation")
						}
					} else if p.response.Operation == nil || !strings.Contains(p.reason, "remains unresolved") {
						t.Fatal("uncertain original was cleared")
					}
					a.event(webui.Event{ID: "swapPendingCheck/" + kind})
					wantCalls := 2
					if !journal.Terminal(outcome) {
						ui.apply(t)
						wantCalls = 4
					}
					if len(methods) != wantCalls || a.active != page || len(a.errorQueue) != 0 {
						t.Fatal("repeated check reopened a dialog, switched page or selected another payment", methods)
					}
				})
			}
		}
	}
}

func TestSwapOriginalCheckErrorsStayInlineAndPreserveExactSelection(t *testing.T) {
	for _, mode := range []string{"rpc-error", "wrong-hash", "unknown-state", "foreign-reload", "missing-managed-marker", "unavailable-reload", "nil-operation-with-marker"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, op := inlineSwapPendingFixture(t, "intents", "SUBMITTED")
			methods := []string{}
			core.handler = func(_ uint64, method string, _, out any) error {
				methods = append(methods, method)
				switch method {
				case "reconcile":
					if mode == "rpc-error" {
						return errors.New("private-error-canary")
					}
					receipt := model.Receipt{Identity: op.Receipt.Identity, State: "UNKNOWN"}
					if mode == "nil-operation-with-marker" {
						receipt.State = "CONFIRMED"
					}
					if mode == "wrong-hash" {
						receipt.Identity = "foreign-transaction"
					}
					if mode == "unknown-state" {
						receipt.State = "UNTRUSTED"
					}
					return answer(out, receipt)
				case "pendingPayment":
					if mode == "unavailable-reload" {
						return ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
					}
					if mode == "nil-operation-with-marker" {
						return answer(out, pendingPaymentResponse{ManagedIntents: strings.Repeat("a", 32)})
					}
					copy := op
					workflow := strings.Repeat("a", 32)
					if mode == "foreign-reload" {
						copy.Plan.ID = "foreign-original"
					}
					if mode == "missing-managed-marker" {
						workflow = ""
					}
					return answer(out, pendingPaymentResponse{Operation: &copy, ManagedIntents: workflow})
				default:
					t.Error("uncertain check requested authority", method)
					return errors.New("forbidden")
				}
			}
			ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
				t.Error("read error reopened approval")
				return uiprompt.Reply{}, errors.New("forbidden")
			}
			a.event(webui.Event{ID: "swapPendingCheck/intents"})
			ui.apply(t)
			p := a.intents.pending
			if a.active != "intents" || len(a.errorQueue) != 0 || p.expectedID != op.Plan.ID || p.expectedManaged != strings.Repeat("a", 32) || p.reason == "" || strings.Contains(viewText(a.intentsPage()), "private-error-canary") || strings.Contains(p.reason, "reservation is released") {
				t.Fatal("read error moved page, leaked error or cleared original")
			}
			if (mode == "foreign-reload" || mode == "missing-managed-marker" || mode == "unavailable-reload" || mode == "nil-operation-with-marker") && p.response.Operation != nil {
				t.Fatal("unverified reloaded original accepted")
			}
		})
	}
}

func TestSwapOriginalCheckIsUnavailableForUnsignedOrUnsubmittedStates(t *testing.T) {
	for _, state := range []string{"PREPARED", "AWAITING_CONFIRMATION", "SIGNED_NOT_SUBMITTED"} {
		t.Run(state, func(t *testing.T) {
			a, _, core, _ := inlineSwapPendingFixture(t, "intents", state)
			calls := 0
			core.handler = func(_ uint64, method string, _, _ any) error {
				calls++
				t.Error("ineligible original attempted status or authority", method)
				return errors.New("forbidden")
			}
			a.event(webui.Event{ID: "swapPendingCheck/intents"})
			if calls != 0 || a.busy || a.active != "intents" {
				t.Fatal("ineligible unsigned or unsubmitted check started")
			}
			if _, ok := findNode(a.intentsPage(), "swapPendingCheck/intents"); ok {
				t.Fatal("unsupported check exposed")
			}
			if state == "SIGNED_NOT_SUBMITTED" {
				a.event(webui.Event{ID: "swapPendingResolve/intents"})
				if calls != 0 || a.active != "intents" {
					t.Fatal("signed unsubmitted original entered generic resolver")
				}
			}
		})
	}
}

func TestInlineOriginalStatusReadCannotSurviveLockOrReplacePanel(t *testing.T) {
	for _, mode := range []string{"lock", "generation", "replacement"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, op := inlineSwapPendingFixture(t, "intents", "SUBMITTED")
			start, release := make(chan struct{}), make(chan struct{})
			core.handler = func(_ uint64, method string, _, out any) error {
				if method == "reconcile" {
					close(start)
					<-release
					return answer(out, model.Receipt{Identity: op.Receipt.Identity, State: "CONFIRMED"})
				}
				if method == "pendingPayment" {
					return answer(out, pendingPaymentResponse{})
				}
				t.Error("readonly check requested authority", method)
				return errors.New("forbidden")
			}
			a.event(webui.Event{ID: "swapPendingCheck/intents"})
			<-start
			var replacement *swapPendingUI
			if mode == "lock" {
				a.event(webui.Event{ID: "lock"})
			} else if mode == "generation" {
				core.generation.Add(1)
			} else {
				replacement = &swapPendingUI{accountID: "different-wallet"}
				a.intents.pending = replacement
			}
			close(release)
			ui.apply(t)
			if mode == "replacement" {
				if a.intents.pending != replacement {
					t.Fatal("stale status replaced another panel")
				}
			} else if !a.state.Locked || a.intents != nil {
				t.Fatal("stale status reopened locked UI")
			}
		})
	}
}

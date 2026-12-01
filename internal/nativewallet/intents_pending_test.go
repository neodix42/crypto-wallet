package nativewallet

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"localwallet/internal/journal"
	"localwallet/internal/uiprompt"
	"localwallet/internal/webui"
)

func TestIntentsManagedPaymentsStayInHistoryWithoutGenericNavigationDialogs(t *testing.T) {
	for _, scope := range []string{"global", "account"} {
		t.Run(scope, func(t *testing.T) {
			a, ui, core := fixture(t)
			op := pendingFixture(t, a, "SUBMITTED")
			workflow := strings.Repeat("a", 32)
			page := journalPage{Operations: []journal.Operation{op}, ManagedIntents: map[string]string{op.Plan.ID: workflow}, Total: 1, Revision: "managed-1", Complete: true}
			core.handler = func(_ uint64, method string, _, out any) error {
				if method != "history" {
					t.Error("managed navigation requested authority", method)
					return errors.New("forbidden")
				}
				return answer(out, page)
			}
			prompts := 0
			ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
				prompts++
				return uiprompt.Reply{}, errors.New("no navigation prompt")
			}
			query := ""
			if scope == "account" {
				query = op.Plan.Account.ID
			}
			for i := 0; i < 2; i++ {
				a.queuePendingPayments(query)
				if a.nextPendingPayments() {
					ui.apply(t)
				}
			}
			if prompts != 0 || a.busy || a.background {
				t.Fatal("original swap opened another generic pending/approval dialog")
			}
			if len(page.Operations) != 1 || page.Operations[0].Plan.ID != op.Plan.ID {
				t.Fatal("managed original was removed from history")
			}
			a.walletHistory = map[string]walletHistoryState{op.Plan.Account.ID: {Loaded: true, Local: page}}
			if _, ok := findNode(a.walletPage(op.Plan.Account).Nodes, "intentsOpen/"+workflow); !ok {
				t.Fatal("original workflow cannot be reopened from source wallet")
			}
		})
	}
}

func TestIntentsPendingMarkersPreserveUnmanagedSiblingsAndRejectForeignBindings(t *testing.T) {
	a, _, core := fixture(t)
	op := pendingFixture(t, a, "SUBMITTED")
	ordinary := op
	ordinary.Plan.ID = "ordinary-original"
	workflow := strings.Repeat("a", 32)
	core.handler = func(_ uint64, method string, body, out any) error {
		if method != "history" {
			return errors.New("forbidden")
		}
		if body.(map[string]string)["cursor"] == "" {
			return answer(out, journalPage{Operations: []journal.Operation{op}, ManagedIntents: map[string]string{op.Plan.ID: workflow}, Revision: "pages", Total: 2, NextCursor: strings.Repeat("b", 32)})
		}
		return answer(out, journalPage{Operations: []journal.Operation{ordinary}, Revision: "pages", Total: 2, Complete: true})
	}
	for _, account := range []string{"", op.Plan.Account.ID} {
		got, err := readPendingOperations(context.Background(), core, core.Generation(), account)
		if err != nil || len(got) != 1 || got[0].Plan.ID != ordinary.Plan.ID {
			t.Fatal("unmanaged sibling hidden or managed operation leaked", got, err)
		}
	}
	for _, markers := range []map[string]string{{"foreign-payment": workflow}, {op.Plan.ID: "foreign-workflow"}, {op.Plan.ID: workflow, ordinary.Plan.ID: workflow}} {
		page := journalPage{Operations: []journal.Operation{op, ordinary}, ManagedIntents: markers}
		if normalizePublicPlans(&page) == nil {
			t.Fatal("foreign or duplicate managed binding accepted", markers)
		}
	}
}

func TestManagedPendingPaymentOpensOnlyExactOriginalWorkflowReadOnly(t *testing.T) {
	for _, mode := range []string{"pending-response", "wallet-link", "wrong-operation", "wrong-amount", "stale-lock"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, flow := nativeIntentsFixture(t)
			op := pendingFixture(t, a, "SUBMITTED")
			flow.State, flow.SourceState, flow.DepositOperationID = "SOURCE_PENDING", "SUBMITTED", op.Plan.ID
			methods := []string{}
			started, release := make(chan struct{}), make(chan struct{})
			core.handler = func(_ uint64, method string, body, out any) error {
				methods = append(methods, method)
				switch method {
				case "pendingPayment":
					return answer(out, pendingPaymentResponse{Operation: &op, ManagedIntents: flow.ID})
				case "intentsStatus":
					assertIntentsMethod(t, method, body, flow.ID)
					copy := flow
					if mode == "wrong-operation" {
						copy.DepositOperationID = "foreign-original"
					}
					if mode == "wrong-amount" {
						copy.Amount = "2"
					}
					if mode == "stale-lock" {
						close(started)
						<-release
					}
					return answer(out, copy)
				default:
					t.Error("managed original requested payment authority", method)
					return errors.New("forbidden")
				}
			}
			prompts := 0
			ui.prompt = func(uiprompt.Prompt) (uiprompt.Reply, error) {
				prompts++
				return uiprompt.Reply{}, errors.New("no second approval")
			}
			if mode == "wallet-link" {
				a.walletHistory = map[string]walletHistoryState{op.Plan.Account.ID: {Loaded: true, Local: journalPage{Operations: []journal.Operation{op}, ManagedIntents: map[string]string{op.Plan.ID: flow.ID}}}}
				a.event(webui.Event{ID: "intentsOpen/" + strings.Repeat("f", 32)})
				if len(methods) != 0 || a.active != "wallet/"+op.Plan.Account.ID {
					t.Fatal("forged workflow navigation accepted")
				}
				a.event(webui.Event{ID: "intentsOpen/" + flow.ID})
			} else {
				a.resolvePendingPayment(op.Plan.Account, nil, a.planRevision)
				ui.apply(t)
			}
			if mode == "stale-lock" {
				<-started
				a.event(webui.Event{ID: "lock"})
				close(release)
			}
			ui.apply(t)
			if prompts != 0 {
				t.Fatal("read-only original reopened approval")
			}
			if mode == "wrong-operation" || mode == "wrong-amount" {
				if a.intents.result != nil || a.intents.readReasons["open"] == "" {
					t.Fatal("foreign workflow response replaced original")
				}
				return
			}
			if mode == "stale-lock" {
				if !a.state.Locked || a.intents != nil && (a.intents.result != nil || a.intents.loading) {
					t.Fatal("stale workflow read survived lock")
				}
				return
			}
			want := []string{"pendingPayment", "intentsStatus"}
			if mode == "wallet-link" {
				want = []string{"intentsStatus"}
			}
			if a.active != "intents" || a.intents.result == nil || a.intents.result.DepositOperationID != op.Plan.ID || !reflect.DeepEqual(methods, want) {
				t.Fatal("managed original did not open through exact read-only status", methods)
			}
		})
	}
}

func TestIntentsHistoryPaginationRetainsEarlierManagedWorkflowBindings(t *testing.T) {
	a, ui, core := fixture(t)
	first := pendingFixture(t, a, "CONFIRMED")
	second := first
	second.Plan.ID = "second-original"
	second.State = "SUBMITTED"
	second.Digest = journal.Digest(second.Plan)
	firstFlow, secondFlow := strings.Repeat("a", 32), strings.Repeat("b", 32)
	a.walletHistory = map[string]walletHistoryState{first.Plan.Account.ID: {Loaded: true, Request: "localMore", Local: journalPage{Operations: []journal.Operation{first}, ManagedIntents: map[string]string{first.Plan.ID: firstFlow}, Revision: "pages", Total: 2, NextCursor: strings.Repeat("c", 32)}}}
	core.handler = func(_ uint64, method string, _, out any) error {
		if method != "history" {
			t.Error("local history requested authority", method)
		}
		return answer(out, journalPage{Operations: []journal.Operation{second}, ManagedIntents: map[string]string{second.Plan.ID: secondFlow}, Revision: "pages", Total: 2, Complete: true})
	}
	if !a.nextWalletHistory() {
		t.Fatal("older history not read")
	}
	ui.apply(t)
	page := a.walletHistory[first.Plan.Account.ID].Local
	if len(page.Operations) != 2 || page.ManagedIntents[first.Plan.ID] != firstFlow || page.ManagedIntents[second.Plan.ID] != secondFlow {
		t.Fatal("earlier workflow association lost on pagination", page.ManagedIntents)
	}
}

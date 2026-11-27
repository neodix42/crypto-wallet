package nativewallet

import (
	"strings"
	"testing"

	"localwallet/internal/ipc"
	"localwallet/internal/uiprompt"
)

func TestOwnTransferShowsOnlyReturnedResultNoticeForBothDirections(t *testing.T) {
	for _, stage := range []int{2, 4} {
		for _, state := range []string{"CONFIRMED", "PENDING", "UNKNOWN"} {
			t.Run(string(rune('0'+stage))+"/"+state, func(t *testing.T) {
				a, ui, backend, _, _ := freeNativeFixture(t)
				writes, notices := 0, 0
				backend.handler = func(_ uint64, method string, _, out any) error {
					if method != "exchangeWizardLoad" {
						t.Error("result notice acquired backend authority", method)
					}
					return answer(out, map[string]any{"operations": []any{}})
				}
				ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
					notices++
					if writes != 1 || p.Kind != "notice" || !a.busy || len(p.Labels) != 0 || strings.Contains(p.Summary, "{") {
						t.Error("transfer requested prior confirmation or exposed serialized result", p.Kind)
					}
					if state == "CONFIRMED" && p.Title != "Transfer completed" || state != "CONFIRMED" && (p.Title != "Transfer status" || !strings.Contains(p.Summary, "status is being checked")) {
						t.Error("result notice misstated completion", p.Title, p.Summary)
					}
					return uiprompt.Reply{}, uiprompt.ErrCancelled
				}
				a.freeWork("Move own Bybit funds", true, func(uint64) (freeExchangeUpdate, error) {
					writes++
					return freeExchangeUpdate{result: &freeExchangeOperation{Stage: stage, wizardResult: wizardResult{ID: strings.Repeat("a", 32), Kind: "transfer", State: state, RemoteID: "original-request"}}}, nil
				})
				ui.apply(t)
				if writes != 1 || notices != 1 || a.busy || len(a.errorQueue) != 0 || len(a.freeData().operations) != 1 {
					t.Fatal("closing transfer result changed the operation or produced an error", writes, notices, a.errorQueue)
				}
			})
		}
	}
}

func TestOwnTransferFailureKeepsSafeErrorDialogWithoutSuccessNotice(t *testing.T) {
	for _, state := range []string{"rejected", "FAILED", "UNKNOWN"} {
		t.Run(state, func(t *testing.T) {
			a, ui, backend, _, _ := freeNativeFixture(t)
			backend.handler = func(_ uint64, _ string, _, out any) error { return answer(out, map[string]any{"operations": []any{}}) }
			ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
				t.Error("failed transfer opened a success/confirmation prompt", p.Kind)
				return uiprompt.Reply{}, nil
			}
			a.freeWork("Move own Bybit funds", true, func(uint64) (freeExchangeUpdate, error) {
				if state == "rejected" {
					return freeExchangeUpdate{}, ipc.NewRequestError("PROVIDER_REQUEST_REJECTED")
				}
				return freeExchangeUpdate{result: &freeExchangeOperation{Stage: 2, wizardResult: wizardResult{ID: strings.Repeat("b", 32), Kind: "transfer", State: state, Code: "PROVIDER_UNAVAILABLE", Message: "Original transfer outcome is unavailable."}}}, nil
			})
			ui.apply(t)
			if len(a.errorQueue) != 1 || !a.statusIsError || a.busy {
				t.Fatal("failed/unknown transfer did not retain its safe error dialog", a.errorQueue)
			}
		})
	}
}

func TestOwnTransferResultCannotReviveEndedSession(t *testing.T) {
	a, ui, backend, _, _ := freeNativeFixture(t)
	backend.handler = func(_ uint64, _ string, _, out any) error { return answer(out, map[string]any{"operations": []any{}}) }
	ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
		backend.generation.Add(1)
		return uiprompt.Reply{}, uiprompt.ErrCancelled
	}
	a.freeWork("Move own Bybit funds", true, func(uint64) (freeExchangeUpdate, error) {
		return freeExchangeUpdate{result: &freeExchangeOperation{Stage: 4, wizardResult: wizardResult{ID: strings.Repeat("c", 32), Kind: "transfer", State: "CONFIRMED"}}}, nil
	})
	ui.apply(t)
	if !a.state.Locked || a.busy {
		t.Fatal("closing a result notice revived an ended session")
	}
}

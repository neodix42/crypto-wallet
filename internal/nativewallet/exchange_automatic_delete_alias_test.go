package nativewallet

import (
	"strings"
	"testing"
)

func TestAutomaticDeleteRemovesCurrentQuoteAndDurableSavedAliasesOnly(t *testing.T) {
	for _, selected := range []string{"current", "saved"} {
		t.Run(selected, func(t *testing.T) {
			a, ui, backend, _, saved := automaticSwapNativeFixture(t)
			saved.ID, saved.State, saved.Stage, saved.Progress = strings.Repeat("d", 32), "STOPPED", 3, 2
			saved.OriginalDepositID = strings.Repeat("e", 64)
			saved.Steps[0].OperationID = saved.OriginalDepositID
			current := saved
			current.ID, current.OriginalDepositID, current.Amount = strings.Repeat("a", 32), "", "0.100000000000000000"
			other := saved
			other.ID, other.OriginalDepositID = strings.Repeat("b", 32), strings.Repeat("f", 64)
			other.Steps = append([]bybitAutomaticSwapStep(nil), saved.Steps...)
			other.Steps[0].OperationID = other.OriginalDepositID
			r := a.autoSwap
			r.saved.swaps = []bybitAutomaticSwapResult{saved, other}
			r.result, r.generation = &current, backend.Generation()
			id := saved.ID
			if selected == "current" {
				id = current.ID
				current.State = "WAITING"
				r.driving = true
			}
			calls := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				calls++
				if method != "exchangeAutomaticSwapDelete" || freeRequestFields(t, body)["id"] != id || r.driving {
					t.Error("alias deletion changed identity or retained automatic authority", method, body)
				}
				return answer(out, map[string]any{"id": id, "workflowId": saved.ID, "deleted": true})
			}
			a.bybitAutomaticSwapAction("autoSwapDelete/" + id)
			ui.apply(t)
			if calls != 1 || r.result != nil || r.driving || len(r.saved.swaps) != 1 || r.saved.swaps[0].ID != other.ID || r.saved.swaps[0].OriginalDepositID != other.OriginalDepositID {
				t.Fatal("delete left a stale alias or removed another original workflow")
			}
			for _, alias := range []string{saved.ID, current.ID} {
				a.bybitAutomaticSwapAction("autoSwapOpen/" + alias)
				a.bybitAutomaticSwapAction("autoSwapDelete/" + alias)
			}
			if calls != 1 || a.busy {
				t.Fatal("deleted cached alias remained actionable")
			}
		})
	}
}

func TestAutomaticDeleteRejectsMissingUnsafeOrForeignDurableAcknowledgement(t *testing.T) {
	for _, durable := range []string{"", "unsafe/id", strings.Repeat("x", 129), "another-saved-workflow"} {
		t.Run(durable, func(t *testing.T) {
			a, ui, backend, _, selected := automaticSwapNativeFixture(t)
			selected.State, selected.Progress = "STOPPED", 2
			selected.OriginalDepositID = strings.Repeat("a", 64)
			selected.Steps[0].OperationID = selected.OriginalDepositID
			other := selected
			other.ID, other.OriginalDepositID = "another-saved-workflow", strings.Repeat("b", 64)
			other.Steps = append([]bybitAutomaticSwapStep(nil), selected.Steps...)
			other.Steps[0].OperationID = other.OriginalDepositID
			r := a.autoSwap
			r.result, r.generation = &selected, backend.Generation()
			r.saved.swaps = []bybitAutomaticSwapResult{selected, other}
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeAutomaticSwapDelete" {
					t.Error("malformed delete acknowledgement gained another operation", method)
				}
				return answer(out, map[string]any{"id": selected.ID, "workflowId": durable, "deleted": true})
			}
			a.bybitAutomaticSwapAction("autoSwapDelete/" + selected.ID)
			ui.apply(t)
			if r.result == nil || len(r.saved.swaps) != 2 || len(a.errorQueue) != 1 || a.errorQueue[0].Code != "PROVIDER_INVALID_RESPONSE" {
				t.Fatal("invalid acknowledgement removed local original tracking", durable)
			}
		})
	}
}

package nativewallet

import (
	"testing"

	"localwallet/internal/ipc"
)

func TestDeletePendingAutomaticSwapRemovesOnlyConfirmedSelectedWorkflow(t *testing.T) {
	for _, source := range []string{"saved", "current-waiting", "current-stopped"} {
		t.Run(source, func(t *testing.T) {
			a, ui, backend, _, selected := automaticSwapNativeFixture(t)
			selected.State, selected.Progress, selected.Stage = "STOPPED", 2, 3
			selected.Steps[0].State, selected.Steps[0].OperationID = "completed", "original-payment"
			selected.Steps[1].State, selected.Steps[1].OperationID = "completed", "original-transfer"
			other := selected
			other.ID = "another-saved-workflow"
			r := a.bybitAutomaticData()
			r.saved.swaps = []bybitAutomaticSwapResult{selected, other}
			if source != "saved" {
				if source == "current-waiting" {
					selected.State = "WAITING"
					r.driving = true
				}
				r.result, r.generation = &selected, backend.Generation()
				a.fields["autoSwapOriginalDeposit"] = "original-payment"
			}
			if r.result != nil {
				a.setSwapIdleHold("bybit/"+r.result.ID, true)
			}
			calls := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				calls++
				fields := freeRequestFields(t, body)
				if method != "exchangeAutomaticSwapDelete" || len(fields) != 1 || fields["id"] != selected.ID || r.driving {
					t.Error("delete changed identity, retained progression or gained economic authority", method, fields)
				}
				return answer(out, map[string]any{"id": selected.ID, "workflowId": selected.ID, "deleted": true})
			}
			button, found := findNode(a.exchangePage(), "autoSwapDelete/"+selected.ID)
			if !found || button.Disabled {
				t.Fatal("pending workflow lacks an enabled Delete button")
			}
			a.bybitAutomaticSwapAction(button.ID)
			ui.apply(t)
			if calls != 1 || len(r.saved.swaps) != 1 || r.saved.swaps[0].ID != other.ID || r.saved.swaps[0].Steps[0].OperationID != "original-payment" || r.result != nil || r.driving || !r.saved.checked.IsZero() || a.fields["autoSwapOriginalDeposit"] != "" {
				t.Fatal("deletion changed another workflow, retained deleted selection or resumed stages", r)
			}
			if a.swapIdleHolds["bybit/"+selected.ID] {
				t.Fatal("deleted current workflow retained idle hold")
			}
			// A stale button cannot delete it again or dispatch another action.
			a.bybitAutomaticSwapAction(button.ID)
			if calls != 1 {
				t.Fatal("stale Delete action reached the backend")
			}
		})
	}
}

func TestDeleteAutomaticSwapFailurePreservesOriginalAndRequiresVerifiedResponse(t *testing.T) {
	for _, failure := range []string{"cancelled", "wrong-id", "false-deleted"} {
		t.Run(failure, func(t *testing.T) {
			a, ui, backend, _, selected := automaticSwapNativeFixture(t)
			selected.State, selected.Progress = "STOPPED", 2
			selected.Steps[2].OperationID = "accepted-original-order"
			r := a.bybitAutomaticData()
			r.result, r.generation = &selected, backend.Generation()
			r.saved.swaps = []bybitAutomaticSwapResult{selected}
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeAutomaticSwapDelete" {
					t.Error("deletion failure gained another backend action", method)
				}
				if failure == "cancelled" {
					return ipc.NewRequestError("USER_CANCELLED")
				}
				id := selected.ID
				if failure == "wrong-id" {
					id = "another-workflow"
				}
				return answer(out, map[string]any{"id": id, "workflowId": selected.ID, "deleted": failure != "false-deleted"})
			}
			a.bybitAutomaticSwapAction("autoSwapDelete/" + selected.ID)
			ui.apply(t)
			if len(r.saved.swaps) != 1 || r.result == nil || r.result.Steps[2].OperationID != "accepted-original-order" || r.driving {
				t.Fatal("unsuccessful deletion removed original identity or restarted it")
			}
		})
	}
}

func TestDeleteAutomaticSwapCannotTargetUnlistedCompletedPreviewOrLockedWorkflow(t *testing.T) {
	for _, state := range []string{"unlisted", "COMPLETED", "QUOTED", "locked"} {
		t.Run(state, func(t *testing.T) {
			a, _, backend, _, selected := automaticSwapNativeFixture(t)
			selected.State = "STOPPED"
			if state != "unlisted" {
				a.bybitAutomaticData().saved.swaps = []bybitAutomaticSwapResult{selected}
			}
			if state == "COMPLETED" || state == "QUOTED" {
				a.autoSwap.saved.swaps[0].State = state
			}
			if state == "locked" {
				a.state.Locked = true
			}
			backend.handler = func(_ uint64, method string, _, _ any) error {
				t.Error("ineligible deletion reached backend", method)
				return nil
			}
			a.bybitAutomaticSwapAction("autoSwapDelete/" + selected.ID)
			if a.busy {
				t.Fatal("ineligible Delete started foreground work")
			}
		})
	}
}

package nativewallet

import (
	"strings"
	"testing"
	"time"
)

func TestAutomaticDeleteUnstartedBlockedAttemptDropsOnlyCurrentPresentation(t *testing.T) {
	for _, state := range []string{"STOPPED", "CANCELLED"} {
		t.Run(state, func(t *testing.T) {
			a, ui, backend, _, selected := automaticSwapNativeFixture(t)
			selected.ID, selected.State, selected.Code = strings.Repeat("a", 32), state, "PAYMENT_PENDING"
			selected.Steps[0].State = "stopped"
			if state == "CANCELLED" {
				selected.Code = "" // Stop clears the prior preflight code.
			}
			other := selected
			other.ID, other.State, other.Stage, other.Progress = strings.Repeat("b", 32), "STOPPED", 2, 1
			other.OriginalDepositID = strings.Repeat("c", 64)
			other.Steps = append([]bybitAutomaticSwapStep(nil), selected.Steps...)
			other.Steps[0].State, other.Steps[0].OperationID = "completed", other.OriginalDepositID
			r := a.autoSwap
			r.result, r.generation = &selected, backend.Generation()
			r.saved.swaps = []bybitAutomaticSwapResult{other}
			calls := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				calls++
				fields := freeRequestFields(t, body)
				if method != "exchangeAutomaticSwapDelete" || len(fields) != 1 || fields["id"] != selected.ID || r.driving {
					t.Error("discard requested economic authority or changed its exact identity", method, fields)
				}
				return answer(out, map[string]any{"id": selected.ID, "workflowId": selected.ID, "deleted": true})
			}
			page := a.exchangePage()
			button, found := findNode(page, "autoSwapDelete/"+selected.ID)
			if !found || button.Disabled {
				t.Fatal("blocked attempt lacks enabled Delete")
			}
			if _, found := findNode(page, "autoSwapResume"); found || automaticSwapResumable(r) {
				t.Fatal("operation-free preflight failure misleadingly offers Resume")
			}
			a.bybitAutomaticSwapAction(button.ID)
			ui.apply(t)
			if calls != 1 || r.result != nil || r.driving || r.uncertain || len(r.saved.swaps) != 1 || r.saved.swaps[0].ID != other.ID || r.saved.swaps[0].Steps[0].OperationID != other.OriginalDepositID || len(a.errorQueue) != 0 {
				t.Fatal("discard removed another saved original or retained failed presentation")
			}
			// The independent saved-list refresh is read-only and tested
			// separately. Keep that observation current for the stale controls.
			r.saved.checked = time.Now()
			for _, action := range []string{button.ID, "autoSwapResume", "autoSwapExecute", "autoSwapStatus"} {
				a.bybitAutomaticSwapAction(action)
			}
			if a.nextBybitAutomaticSwap() || calls != 1 || a.busy || a.fields["autoSwapAmount"] != selected.Amount {
				t.Fatal("stale deleted controls restarted or cleared the spending draft")
			}
		})
	}
}

func TestAutomaticResumeRetainsUnsentOriginalDepositIdentity(t *testing.T) {
	for _, identity := range []string{"prepared-original", "recovered-original"} {
		t.Run(identity, func(t *testing.T) {
			a, ui, backend, _, selected := automaticSwapNativeFixture(t)
			selected.State, selected.Code, selected.Steps[0].State = "STOPPED", "PAYMENT_PENDING", "stopped"
			original := strings.Repeat("d", 64)
			if identity == "prepared-original" {
				selected.Steps[0].OperationID = original
			} else {
				selected.OriginalDepositID = original
			}
			r := a.autoSwap
			r.result, r.generation = &selected, backend.Generation()
			resume, found := findNode(a.exchangePage(), "autoSwapResume")
			if !automaticSwapResumable(r) || !found || resume.Disabled {
				t.Fatal("unsent durable or recovered original lost fresh Resume")
			}
			calls := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				calls++
				if fields := freeRequestFields(t, body); method != "exchangeAutomaticSwapResume" || len(fields) != 1 || fields["id"] != selected.ID {
					t.Error("Resume changed original identity or requested a new deposit", method, fields)
				}
				selected.State, selected.Code = "WAITING", ""
				return answer(out, selected)
			}
			a.bybitAutomaticSwapAction("autoSwapResume")
			ui.apply(t)
			if calls != 1 || r.result == nil || !r.driving || len(a.errorQueue) != 0 || r.result.Steps[0].OperationID != selected.Steps[0].OperationID || r.result.OriginalDepositID != selected.OriginalDepositID {
				t.Fatal("fresh Resume lost exact original or failed to continue")
			}
		})
	}
}

package nativewallet

import (
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
)

func automaticSwapDeletable(result bybitAutomaticSwapResult) bool {
	return result.Progress < 5 && (result.State == "STOPPED" || result.State == "CANCELLED" || result.State == "RUNNING" || result.State == "WAITING")
}

func (a *App) deletableAutomaticSwap(result bybitAutomaticSwapResult) bool {
	if !automaticSwapDeletable(result) {
		return false
	}
	if a.validSavedAutomaticSwap(result) {
		return true
	}
	_, sourceOwned := a.account(result.SourceAccountID)
	_, targetOwned := a.account(result.TargetAccountID)
	return sourceOwned && targetOwned && a.unavailableSavedAutomaticSwap(result)
}

func sameAutomaticSwapOriginal(left, right bybitAutomaticSwapResult) bool {
	deposit := func(result bybitAutomaticSwapResult) string {
		if result.OriginalDepositID != "" {
			return result.OriginalDepositID
		}
		if len(result.Steps) == 5 {
			return result.Steps[0].OperationID
		}
		return ""
	}
	leftAmount, leftErr := amount.Parse(left.Amount, 36)
	rightAmount, rightErr := amount.Parse(right.Amount, 36)
	return deposit(left) != "" && deposit(left) == deposit(right) && leftErr == nil && rightErr == nil && leftAmount == rightAmount && left.SourceAccountID == right.SourceAccountID && left.SourceAssetID == right.SourceAssetID && left.TargetAccountID == right.TargetAccountID && left.TargetAssetID == right.TargetAssetID && left.ReturnAddress == right.ReturnAddress && left.WithdrawalNetwork == right.WithdrawalNetwork && left.WithdrawalChain == right.WithdrawalChain && left.Symbol == right.Symbol && left.Side == right.Side
}

func safeAutomaticWorkflowID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '-' || c == '_' || c == ':') {
			return false
		}
	}
	return true
}

func (a *App) deletePendingAutomaticSwap(id string) {
	r := a.bybitAutomaticData()
	if r.checking || r.starting || a.background {
		return
	}
	var selected *bybitAutomaticSwapResult
	if r.result != nil && r.result.ID == id {
		selected = r.result
	} else if !automaticSwapActive(r) {
		for i := range r.saved.swaps {
			if r.saved.swaps[i].ID == id {
				selected = &r.saved.swaps[i]
				break
			}
		}
		if selected == nil {
			for i := range r.saved.unavailableSwaps {
				if r.saved.unavailableSwaps[i].ID == id {
					selected = &r.saved.unavailableSwaps[i]
					break
				}
			}
		}
	}
	if selected == nil || !a.deletableAutomaticSwap(*selected) {
		return
	}
	selectedCopy := *selected
	selectedCopy.Steps = append([]bybitAutomaticSwapStep(nil), selected.Steps...)
	knownAliases := map[string]bool{}
	for _, saved := range r.saved.swaps {
		knownAliases[saved.ID] = sameAutomaticSwapOriginal(selectedCopy, saved)
	}
	for _, saved := range r.saved.unavailableSwaps {
		knownAliases[saved.ID] = sameAutomaticSwapOriginal(selectedCopy, saved)
	}
	// The backend confirms removal and retains every original operation. Stop
	// scheduling stages while that exact workflow's deletion is being reviewed.
	if r.result != nil && r.result.ID == id {
		r.driving = false
	}
	a.workWithFeedback("Delete pending automatic swap", func(g uint64) (func(), error) {
		var result struct {
			ID         string
			WorkflowID string
			Deleted    bool
		}
		err := a.callAt(g, "exchangeAutomaticSwapDelete", map[string]string{"id": id}, &result)
		if err == nil && (result.ID != id || !result.Deleted || !safeAutomaticWorkflowID(result.WorkflowID)) {
			err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		if compatible, known := knownAliases[result.WorkflowID]; err == nil && known && !compatible {
			err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		return func() {
			if a.autoSwap != r {
				return
			}
			r.saved.serial++
			r.saved.loading, r.saved.checked = false, time.Time{}
			kept := r.saved.swaps[:0]
			for _, saved := range r.saved.swaps {
				if saved.ID != id && saved.ID != result.WorkflowID {
					kept = append(kept, saved)
				}
			}
			r.saved.swaps = kept
			unavailable := r.saved.unavailableSwaps[:0]
			for _, saved := range r.saved.unavailableSwaps {
				if saved.ID != id && saved.ID != result.WorkflowID {
					unavailable = append(unavailable, saved)
				}
			}
			r.saved.unavailableSwaps = unavailable
			r.saved.updateUnavailableReason()
			if r.result != nil && (r.result.ID == id || r.result.ID == result.WorkflowID || sameAutomaticSwapOriginal(selectedCopy, *r.result)) {
				a.setSwapIdleHold("bybit/"+r.result.ID, false)
				r.idleStopped = true
				r.result, r.driving, r.uncertain, r.reason = nil, false, false, ""
				r.pending = nil
				delete(a.fields, "autoSwapOriginalDeposit")
			}
			r.revision++
		}, err
	}, func(err error) {
		if err == nil {
			a.notice("Pending automatic swap deleted. Original submitted operations remain in history and may still complete.")
		}
	})
}

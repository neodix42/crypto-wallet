package walletcore

import "localwallet/internal/ipc"

type automaticSwapDeleteResult struct {
	ID         string `json:"id"`
	WorkflowID string `json:"workflowId"`
	Deleted    bool   `json:"deleted"`
}

// A failed preflight can stop before the signer creates a workflow or payment.
// Discarding that session-local attempt must never cancel the older operation
// that blocked it, or stand in for archiving an operation-bearing workflow.
func automaticSwapUnstartedAttempt(flow *automaticSwapFlow) bool {
	if flow.workflowID != "" || flow.active.Load() || !flow.grantExpiry.IsZero() || flow.recoverDeposit || flow.view.OriginalDepositID != "" || flow.view.Stage != 1 || flow.view.Progress != 0 || flow.view.State != "STOPPED" && flow.view.State != "CANCELLED" || len(flow.view.Steps) != 5 || len(flow.view.BalanceChecks) != 0 || flow.inputBudget != "" || flow.outputBudget != "" {
		return false
	}
	for i, step := range flow.view.Steps {
		if step.Number != i+1 || step.OperationID != "" || i == 0 && step.State != "stopped" || i > 0 && step.State != "pending" {
			return false
		}
	}
	return true
}

func (c *core) deleteAutomaticSwapAt(epoch uint64, id string) (automaticSwapDeleteResult, error) {
	result := automaticSwapDeleteResult{ID: id}
	c.mu.Lock()
	if !c.active || c.epoch != epoch {
		c.mu.Unlock()
		return result, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	flow := c.automaticSwap
	// The current view ID is immutable, including while a stage is blocked.
	// Signal its stop before waiting for that stage's serialized completion.
	if flow != nil && flow.epoch == epoch && flow.view.ID == id && flow.active.Load() {
		flow.cancelSequence.Add(1)
		flow.cancelled.Store(true)
	}
	c.mu.Unlock()
	workflowID := id
	matched := false
	if flow != nil {
		flow.mu.Lock()
		defer flow.mu.Unlock()
		matched = flow.epoch == epoch && (flow.view.ID == id || flow.workflowID == id)
		if matched {
			if flow.deleted || flow.view.State == "QUOTED" || flow.view.State == "COMPLETED" {
				return result, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
			}
			if flow.workflowID == "" {
				if !automaticSwapUnstartedAttempt(flow) {
					return result, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
				}
				c.mu.Lock()
				if !c.active || c.epoch != epoch || c.automaticSwap != flow {
					c.mu.Unlock()
					return result, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
				}
				flow.cancelSequence.Add(1)
				flow.cancelled.Store(true)
				flow.deleted = true
				delete(c.swapIdleHolds, "bybit/"+flow.view.ID)
				c.automaticSwap = nil
				c.mu.Unlock()
				result.WorkflowID, result.Deleted = id, true
				return result, nil
			}
			workflowID = flow.workflowID
			flow.cancelSequence.Add(1)
			flow.cancelled.Store(true)
			flow.active.Store(false)
		}
	}
	// Confirmation, immutable identity checks and the durable archive are all
	// signer-owned. No exchange connection, status read or chain action occurs.
	if err := c.childCallAt(epoch, "exchangeAutomaticDelete", struct {
		ID string `json:"id"`
	}{workflowID}, nil); err != nil {
		if matched {
			// The UI has already stopped driving this flow. A declined Delete
			// keeps its saved policy but must not strand a live old capability
			// that prevents a later, freshly approved Resume.
			_ = c.childCallAt(epoch, "exchangeAutomaticCancel", struct {
				WorkflowID string `json:"workflowId"`
			}{workflowID}, nil)
			c.setSwapIdleHold(epoch, "bybit/"+flow.view.ID, false)
			flow.view.State, flow.view.Code = "CANCELLED", ""
			flow.view.Message = "Automatic swap stopped. Its saved workflow and all original operations remain in history."
		}
		return result, err
	}
	if matched {
		c.setSwapIdleHold(epoch, "bybit/"+flow.view.ID, false)
		flow.deleted = true
		c.mu.Lock()
		if c.epoch == epoch && c.automaticSwap == flow {
			c.automaticSwap = nil
		}
		c.mu.Unlock()
	}
	result.WorkflowID, result.Deleted = workflowID, true
	return result, nil
}

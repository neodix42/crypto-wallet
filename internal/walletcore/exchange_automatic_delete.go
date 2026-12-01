package walletcore

import "localwallet/internal/ipc"

type automaticSwapDeleteResult struct {
	ID         string `json:"id"`
	WorkflowID string `json:"workflowId"`
	Deleted    bool   `json:"deleted"`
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
			if flow.workflowID == "" || flow.view.State == "QUOTED" || flow.view.State == "COMPLETED" {
				return result, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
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
			flow.view.State, flow.view.Code = "CANCELLED", ""
			flow.view.Message = "Automatic swap stopped. Its saved workflow and all original operations remain in history."
		}
		return result, err
	}
	if matched {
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

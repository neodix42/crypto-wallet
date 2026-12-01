package signer

import "fmt"

// DeleteAutomaticSwap archives only the workflow's presentation/resume policy.
// Original chain/exchange requests, signatures, outcomes and consumed-deposit
// attribution remain encrypted and unchanged. This method performs no network
// operation, cancellation, payment authorization or replacement request.
func (e *Engine) DeleteAutomaticSwap(id string) error {
	if !e.canAuthorize() || e.data.Exchange == nil {
		return ErrDenied
	}
	for _, record := range e.data.Exchange.AutomaticSwaps {
		if record.ID != id {
			continue
		}
		if record.NextStage >= 6 {
			return ErrDenied
		}
		if record.Archived {
			return nil
		}
		owner, generation, exchange := e.data, e.data.Generation, e.data.Exchange
		summary := fmt.Sprintf("Delete this pending automatic swap from Saved automatic swaps?\n\nWorkflow: %s\nSpot market and side: %s %s\nSource wallet/network/address: %s / %s / %s\nWithdrawal wallet/network/address: %s / %s / %s\nOriginal deposit: %s\nCurrent stage: %d\nOriginal stage IDs: %v\n\nThis stops the workflow and removes its Resume option. It does not reverse or cancel any payment, exchange order, transfer or withdrawal. Every original operation remains in encrypted history, and the original deposit cannot be adopted again.", record.ID, record.Policy.Symbol, record.Policy.Side, record.SourceAccount.ID, record.SourceAccount.Network, record.SourceAccount.Address, record.TargetAccount.ID, record.TargetAccount.Network, record.TargetAccount.Address, record.Policy.DepositID, record.NextStage, record.StageIDs)
		if !e.UI.Confirm("Delete pending automatic swap", summary) || !e.canAuthorize() || e.data != owner || e.data.Generation != generation || e.data.Exchange != exchange || record.Archived || record.NextStage >= 6 {
			return ErrDenied
		}
		// Only in-memory capabilities are revoked. Even a prepared original
		// keeps its immutable persisted ID, payload, digest and state.
		for _, operationID := range record.StageIDs {
			delete(e.exchangeAuthorizations, operationID)
		}
		deposit := e.bybitDepositPreparations[record.Policy.DepositID]
		delete(e.bybitDepositPreparations, record.Policy.DepositID)
		if deposit != nil && e.bybitDepositSigning == deposit {
			e.bybitDepositSigning = nil
		}
		if e.automaticSwap != nil && e.automaticSwap.id == id {
			e.automaticSwap = nil
		}
		if e.automaticDepositSigning != nil && e.automaticDepositSigning.id == id {
			e.automaticDepositSigning = nil
		}
		if e.automaticPreparing != nil && e.automaticPreparing.id == id {
			e.automaticPreparing = nil
		}
		record.Archived = true
		// A persistence error locks the entire signer and never restores the
		// revoked authority or reports successful deletion.
		return e.persist()
	}
	return ErrDenied
}

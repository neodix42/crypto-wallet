package nativewallet

import (
	"localwallet/internal/amount"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/uiprompt"
	"localwallet/internal/webui"
)

func (a *App) openManagedIntents(workflow string, operation journal.Operation) {
	account, owned := a.account(operation.Plan.Account.ID)
	if !owned || !uiprompt.ValidID(workflow) || !a.walletHistoryOperation(account, operation) || a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed {
		return
	}
	a.openNearIntents()
	a.stopIntentsReads()
	r := a.intentsData()
	copy := operation
	r.openingWorkflow, r.openingOperation = workflow, &copy
	r.revision++
	a.startIntentsRead("open", true)
}

func (a *App) intentsFlowMatchesOperation(flow intentsFlow, operation journal.Operation) bool {
	asset, ok := a.intentsAsset(flow.SourceAccountID, flow.SourceAssetID)
	if !ok || flow.DepositOperationID != operation.Plan.ID || flow.SourceAccountID != operation.Plan.Account.ID || flow.SourceAssetID != operation.Plan.Asset {
		return false
	}
	atomic, err := amount.Parse(flow.Amount, asset.Decimals)
	return err == nil && atomic == operation.Plan.Amount
}

func (a *App) intentsPendingNodes(account model.Account) []webui.Node {
	state := a.walletHistory[account.ID]
	if !state.Loaded || state.LocalFailed {
		return nil
	}
	var nodes []webui.Node
	for _, operation := range state.Local.Operations {
		if workflow := state.Local.ManagedIntents[operation.Plan.ID]; workflow != "" && uiprompt.ValidID(workflow) && !journal.Terminal(operation.State) && a.walletHistoryOperation(account, operation) {
			nodes = append(nodes, a.button("intentsOpen/"+workflow, "Open original Near intents swap", !a.state.RecoveryConfirmed))
		}
	}
	return nodes
}

// Managed originals never enter the generic Send/Retry resolver. Cancellation
// is offered only for unsigned preparation/approval states; the signer also
// refuses any original whose approval is still active or whose bytes are signed.
func (a *App) resolveManagedIntentsPending(workflow string, operation journal.Operation, revision uint64) {
	account, owned := a.account(operation.Plan.Account.ID)
	if !owned || account.Hidden || !a.validPendingOriginal(account, pendingPaymentResponse{Operation: &operation, ManagedIntents: workflow}, operation.Plan.ID) {
		return
	}
	open, err := newPendingChoice("Open original Near intents swap", "Read this original workflow's status. No payment is signed, broadcast or replaced.")
	if err != nil {
		return
	}
	choices := []uiprompt.PendingChoice{open}
	cancelID := ""
	if (operation.State == "PREPARED" || operation.State == "AWAITING_CONFIRMATION") && operation.Signed == nil {
		label := "Cancel unsigned preview"
		summary := "Cancel only this original unsigned payment. Keep its saved record; no replacement payment is prepared."
		if operation.State == "AWAITING_CONFIRMATION" {
			label = "Cancel unsigned approval"
			summary = "Cancel only this original unsigned approval. The signer refuses cancellation while an approval is still active or signed bytes exist."
		}
		cancel, err := newPendingChoice(label, summary)
		if err != nil {
			return
		}
		choices, cancelID = append(choices, cancel), cancel.ID
	}
	selected, accepted, _ := a.pendingChoiceDialog("Original Near intents payment", a.pendingSummary(operation)+"\nNear intents workflow: "+workflow, choices)
	if !accepted || a.active != "wallet/"+account.ID {
		return
	}
	if selected == open.ID {
		a.openManagedIntents(workflow, operation)
		return
	}
	if cancelID != "" && selected == cancelID {
		a.cancelPendingPayment(account, operation.Plan.ID, nil, revision)
	}
}

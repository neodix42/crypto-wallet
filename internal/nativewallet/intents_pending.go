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

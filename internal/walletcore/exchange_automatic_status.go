package walletcore

import (
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

func automaticStageOperationMatches(flow *automaticSwapFlow, operation vault.ExchangeOperation, stage int) bool {
	if stage < 2 || stage > 5 || len(flow.view.Steps) != 5 || operation.ID != flow.view.Steps[stage-1].OperationID || operation.Endpoint != flow.status.Endpoint || operation.CredentialID != flow.status.CredentialID || operation.Venue != nil {
		return false
	}
	kind := map[int]string{2: "transfer", 3: "swap", 4: "transfer", 5: "withdraw"}[stage]
	accountID, assetID := flow.view.TargetAccountID, flow.target.ID
	if stage == 2 || stage == 3 && flow.side == "Sell" {
		accountID, assetID = flow.view.SourceAccountID, flow.source.ID
	}
	return operation.Kind == kind && operation.AccountID == accountID && operation.AssetID == assetID
}

func automaticWithdrawalState(original vault.ExchangeOperation) string {
	switch original.State {
	case "CONFIRMED":
		return "CONFIRMED"
	case "FAILED", "CANCELLED":
		return "FAILED"
	case "PREPARED", "AUTHORIZED":
		return "UNSIGNED"
	case "SUBMITTING", "PENDING", "UNKNOWN":
		if original.ExternalID == "" {
			return "UNACKNOWLEDGED"
		}
		return "PENDING"
	}
	return ""
}

func (c *core) observeAutomaticWithdrawalAt(epoch uint64, flow *automaticSwapFlow, original vault.ExchangeOperation) {
	observed := automaticWithdrawalState(original)
	flow.view.WithdrawalState = observed
	if observed == "CONFIRMED" {
		// Publish CONFIRMED only after the final durable checkpoint validates.
		// A new Stop during the read may still return the prior workflow view.
		flow.view.WithdrawalState = ""
	}
	if observed != "PENDING" {
		flow.active.Store(false)
	}
	// The exact durable acknowledgement, not UI input or account balances,
	// establishes this read-only tracking hold even if the provider is offline.
	c.setSwapIdleHold(epoch, "bybit/"+flow.view.ID, flow.view.WithdrawalState == "PENDING" && !flow.cancelled.Load())
}

// Status checks an already recorded original; it never obtains a new grant,
// prepares a request, or starts another stage. Final withdrawal metadata can be
// completed after a stop, restart or expiry because there is no later spend.
func (c *core) statusAutomaticSwapAt(epoch uint64, flow *automaticSwapFlow) (automaticSwapView, error) {
	stage := flow.view.Stage
	if flow.view.State == "COMPLETED" || stage < 1 || stage > 5 || len(flow.view.Steps) != 5 || flow.view.Steps[stage-1].OperationID == "" {
		return cloneAutomaticSwapView(flow.view), nil
	}
	sequence := flow.cancelSequence.Load()
	if stage == 1 {
		client, _, err := c.exchangeClientAt(epoch)
		if err != nil {
			return automaticSwapView{}, err
		}
		defer client.Close()
		ctx, cancel := c.networkContextAt(90*time.Second, epoch)
		defer cancel()
		if client.Endpoint() != flow.status.Endpoint {
			return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WIZARD_STALE")
		}
		if err := c.exchangeInventoryScopeAt(ctx, epoch, flow.status); err != nil {
			return automaticSwapView{}, err
		}
		check, err := c.automaticDepositObservationAt(epoch, ctx, client, flow)
		if err != nil {
			return automaticSwapView{}, err
		}
		if flow.cancelSequence.Load() == sequence {
			flow.view.Steps[0].Detail = check.Message
		}
		return cloneAutomaticSwapView(flow.view), nil
	}
	var original vault.ExchangeOperation
	if err := c.childCallAt(epoch, "exchangeOperation", map[string]string{"id": flow.view.Steps[stage-1].OperationID}, &original); err != nil {
		return automaticSwapView{}, err
	}
	if !automaticStageOperationMatches(flow, original, stage) {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
	}
	if stage == 5 {
		c.observeAutomaticWithdrawalAt(epoch, flow, original)
		if flow.view.WithdrawalState == "FAILED" {
			c.stopAutomaticSwapAt(epoch, flow, "STOPPED", "EXCHANGE_WITHDRAWAL_FAILED", "The original withdrawal is terminal and did not complete. No replacement was created or sent.")
			return cloneAutomaticSwapView(flow.view), nil
		}
		if flow.view.WithdrawalState == "UNSIGNED" || flow.view.WithdrawalState == "UNACKNOWLEDGED" {
			code, reason := "EXCHANGE_STATE_INVALID", "The original withdrawal is unsigned. It was not sent by this status check."
			if flow.view.WithdrawalState == "UNACKNOWLEDGED" {
				code, reason = "REQUEST_FAILED_STATE_UNKNOWN", "The original withdrawal has no recorded acknowledgement. Its outcome is uncertain; no replacement or repeat withdrawal is authorized."
			}
			c.stopAutomaticSwapAt(epoch, flow, "STOPPED", code, reason)
			return cloneAutomaticSwapView(flow.view), nil
		}
	}
	if original.State != "CONFIRMED" && original.State != "FAILED" && original.State != "CANCELLED" && original.State != "PENDING" && original.State != "UNKNOWN" && original.State != "SUBMITTING" {
		return cloneAutomaticSwapView(flow.view), nil // No authority for unsigned requests.
	}
	result := exchangeResult{ID: original.ID, State: original.State}
	if original.Kind == "withdraw" && original.State == "CONFIRMED" {
		result.State = "EXCHANGE_COMPLETED" // This exact durable result needs no new API authority.
	} else {
		client, current, err := c.exchangeClientAt(epoch)
		if err != nil {
			return automaticSwapView{}, err
		}
		defer client.Close()
		if current.Provider == "" {
			current.Provider = "bybit" // Legacy saved Bybit selection.
		}
		if current.Provider != "bybit" || current.Endpoint != flow.status.Endpoint || current.CredentialID != flow.status.CredentialID || client.Endpoint() != flow.status.Endpoint {
			return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WIZARD_STALE")
		}
		result, err = c.reconcileExchangeAt(epoch, client, original)
		if err != nil {
			return automaticSwapView{}, err
		}
	}
	// A newly requested Stop wins the UI race; a later explicit Status can still
	// observe the original's finality. No cancelled authority is reinstated.
	if flow.cancelSequence.Load() != sequence {
		return cloneAutomaticSwapView(flow.view), nil
	}
	if stage == 5 {
		// Reconciliation may have durably changed the exact original state.
		var current vault.ExchangeOperation
		if err := c.childCallAt(epoch, "exchangeOperation", map[string]string{"id": original.ID}, &current); err != nil {
			return automaticSwapView{}, err
		}
		if !automaticStageOperationMatches(flow, current, 5) {
			return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
		}
		c.observeAutomaticWithdrawalAt(epoch, flow, current)
		if flow.view.WithdrawalState == "FAILED" {
			code := result.Code
			if code == "" {
				code = "EXCHANGE_WITHDRAWAL_FAILED"
			}
			c.stopAutomaticSwapAt(epoch, flow, "STOPPED", code, "The original withdrawal is terminal and did not complete. No replacement was created or sent.")
			return cloneAutomaticSwapView(flow.view), nil
		}
	}
	if stage == 5 && result.State == "EXCHANGE_COMPLETED" && result.Code == "" {
		if err := c.completeAutomaticWithdrawalAt(epoch, flow); err != nil {
			return automaticSwapView{}, err
		}
		return cloneAutomaticSwapView(flow.view), nil
	}
	if result.Message != "" {
		flow.view.Steps[stage-1].Detail, flow.view.Message = result.Message, result.Message
	}
	if result.Code != "" {
		flow.view.Code = result.Code
	}
	return cloneAutomaticSwapView(flow.view), nil
}

func (c *core) completeAutomaticWithdrawalAt(epoch uint64, flow *automaticSwapFlow) error {
	if len(flow.view.Steps) != 5 || flow.view.Stage != 5 || flow.workflowID == "" || flow.view.Steps[4].OperationID == "" {
		return ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
	}
	var original vault.ExchangeOperation
	if err := c.childCallAt(epoch, "exchangeOperation", map[string]string{"id": flow.view.Steps[4].OperationID}, &original); err != nil {
		return err
	}
	var withdrawal bybit.WithdrawalRequest
	if !automaticStageOperationMatches(flow, original, 5) || original.State != "CONFIRMED" || original.ExternalID == "" || strictjson.Decode([]byte(original.Payload), &withdrawal) != nil {
		return ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
	}
	var record vault.AutomaticSwapRecord
	if err := c.childCallAt(epoch, "exchangeAutomaticCompleteWithdrawal", map[string]string{"id": flow.workflowID, "operationId": original.ID}, &record); err != nil {
		return err
	}
	if record.ID != flow.workflowID || record.Archived || record.NextStage != 6 || record.Policy != automaticPolicy(flow) || record.DepositDigest != journal.Digest(flow.plan) || journal.Digest(record.DepositPlan) != record.DepositDigest || !sameSwapAccount(record.SourceAccount, flow.plan.Account) || record.TargetAccount.ID != flow.view.TargetAccountID || record.TargetAccount.Address != flow.view.ReturnAddress || record.TargetAccount.Network != flow.view.WithdrawalNetwork || record.SourceAsset != flow.source || record.TargetAsset != flow.target || record.Endpoint != flow.status.Endpoint || record.CredentialID != flow.status.CredentialID || record.PendingStage != 0 || record.PendingID != "" || record.PendingAmount != "" || record.PreparedStage != 0 || record.PreparedID != "" || !sameExchangeAmount(record.Budget, withdrawal.Amount) || !sameExchangeAmount(record.StageAmounts[4], withdrawal.Amount) {
		return ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
	}
	for i, step := range flow.view.Steps {
		if step.OperationID == "" || record.StageIDs[i] != step.OperationID {
			return ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
		}
	}
	// Preserve the public quote ID for a live workflow; the durable ID is a
	// separate identity. No approval, original payload or received bound changes.
	saved := automaticViewFromRecord(record)
	flow.view.Stage, flow.view.Progress, flow.view.Steps = saved.Stage, saved.Progress, saved.Steps
	flow.view.BalanceChecks = saved.BalanceChecks
	flow.view.State, flow.view.Code = "COMPLETED", ""
	flow.view.WithdrawalState = "CONFIRMED"
	flow.view.Message = "Bybit confirms the original withdrawal to the selected wallet address and network. Exchange completion is separate from the wallet's independent chain confirmation."
	flow.active.Store(false)
	c.setSwapIdleHold(epoch, "bybit/"+flow.view.ID, false)
	return nil
}

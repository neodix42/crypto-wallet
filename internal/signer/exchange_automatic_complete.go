package signer

import (
	"bytes"
	"reflect"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

// CompleteAutomaticWithdrawal records only the terminal result of a withdrawal
// already submitted by this saved workflow. It needs no unexpired spending
// grant and cannot prepare, authorize, sign or advance an earlier stage.
func (e *Engine) CompleteAutomaticWithdrawal(id, operationID string) (vault.AutomaticSwapRecord, error) {
	if !e.canAuthorize() || e.data.Environment != "mainnet" || e.data.Exchange == nil || id == "" || operationID == "" || e.data.Validate() != nil {
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	var record *vault.AutomaticSwapRecord
	for _, saved := range e.data.Exchange.AutomaticSwaps {
		if saved.ID == id {
			record = saved
			break
		}
	}
	if record == nil || record.Archived || record.NextStage != 5 && record.NextStage != 6 || record.StageIDs[4] != operationID {
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	op, err := e.ExchangeOperation(operationID)
	if err != nil || op.State != "CONFIRMED" || op.ExternalID == "" || op.Endpoint != record.Endpoint || op.CredentialID != record.CredentialID || !op.CurrentFunds || op.Venue != nil || op.ReceivingAsset != nil || op.Kind != "withdraw" || op.Digest != vault.ExchangeDigest(op) || op.AccountID != record.Policy.TargetAccountID || op.AssetID != record.Policy.TargetAssetID {
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	source, input, sourceErr := e.exchangeAsset(record.SourceAccount.ID, record.SourceAsset.ID)
	target, output, targetErr := e.exchangeAsset(record.TargetAccount.ID, record.TargetAsset.ID)
	savedSource, savedTarget := record.SourceAccount, record.TargetAccount
	source.Hidden, savedSource.Hidden, target.Hidden, savedTarget.Hidden = false, false, false, false
	if sourceErr != nil || targetErr != nil || !reflect.DeepEqual(source, savedSource) || !reflect.DeepEqual(target, savedTarget) || input != record.SourceAsset || output != record.TargetAsset {
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	var request bybit.WithdrawalRequest
	if strictjson.Decode([]byte(op.Payload), &request) != nil || bybit.ValidateWithdrawal(request) != nil || request.RequestID != op.ID || request.Address != record.TargetAccount.Address || request.Coin != output.Symbol || request.AccountType != "FUND" || request.FeeType != 1 || request.ForceChain != 1 || op.FeeCoin != "" && op.FeeCoin != output.Symbol || !exchangeWithinBudget(request.Amount, record.Budget) || !automaticFeeWithin(op.Fee, record.Policy.MaxWithdrawalFee) || !exchangeWithdrawalNetwork(target, output, request, op.ChainType, op.ContractAddress, "bybit") {
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	if record.Policy.WithdrawalChain != "" && (request.Chain != record.Policy.WithdrawalChain || op.ChainType != record.Policy.WithdrawalChainType || op.ContractAddress != record.Policy.WithdrawalContract) {
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	if record.NextStage == 6 {
		if !exchangeWithinBudget(request.Amount, record.StageAmounts[4]) || !exchangeWithinBudget(record.StageAmounts[4], request.Amount) {
			return vault.AutomaticSwapRecord{}, ErrDenied
		}
		return automaticCompletionCopy(record), nil
	}
	if record.PendingStage != 5 || record.PendingID != operationID || !exchangeWithinBudget(request.Amount, record.PendingAmount) || !exchangeWithinBudget(record.PendingAmount, request.Amount) {
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	if cap := e.automaticSwap; cap != nil && cap.id != id {
		// Defer this metadata commit while a different workflow owns the
		// session, preserving its exact generation-bound signing preparation.
		return vault.AutomaticSwapRecord{}, ErrDenied
	}
	// An old capability must never checkpoint stage 5 back over the terminal
	// record. Revoke only this workflow; another active workflow is untouched.
	if cap := e.automaticSwap; cap != nil && cap.id == id {
		if cap.record != record || cap.owner != e.data || cap.exchange != e.data.Exchange {
			return vault.AutomaticSwapRecord{}, ErrDenied
		}
		e.automaticSwap = nil
	}
	delete(e.exchangeAuthorizations, operationID)
	record.StageAmounts[4], record.Budget = request.Amount, request.Amount
	record.NextStage, record.PendingStage, record.PreparedStage = 6, 0, 0
	record.PendingID, record.PreparedID, record.PendingAmount = "", "", ""
	if err := e.persist(); err != nil {
		return vault.AutomaticSwapRecord{}, err
	}
	return automaticCompletionCopy(record), nil
}

func automaticCompletionCopy(record *vault.AutomaticSwapRecord) vault.AutomaticSwapRecord {
	copy := *record
	copy.DepositPlan.Payload = bytes.Clone(record.DepositPlan.Payload)
	copy.BalanceChecks = append([]vault.AutomaticBalanceCheck(nil), record.BalanceChecks...)
	copy.Beneficiary = nil
	return copy
}

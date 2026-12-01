package walletcore

import (
	"strconv"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/vault"
)

type automaticDepositCandidate struct {
	ID              string `json:"id"`
	SourceAccountID string `json:"sourceAccountId"`
	SourceAssetID   string `json:"sourceAssetId"`
	Amount          string `json:"amount"`
	SourceCoin      string `json:"sourceCoin"`
}
type automaticSwapList struct {
	Swaps    []automaticSwapView         `json:"swaps"`
	Deposits []automaticDepositCandidate `json:"deposits"`
}

func (c *core) savedAutomaticSwapsAt(epoch uint64) ([]vault.AutomaticSwapRecord, error) {
	var records []vault.AutomaticSwapRecord
	if err := c.childCallAt(epoch, "exchangeAutomaticSaved", struct{}{}, &records); err != nil {
		return nil, err
	}
	if len(records) > 100 {
		return nil, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	return records, nil
}

func automaticViewFromRecord(record vault.AutomaticSwapRecord) automaticSwapView {
	value, _ := amount.Format(record.DepositPlan.Amount, record.SourceAsset.Decimals)
	minimum, _ := automaticSwapSubtract(record.Policy.MinimumReceive, record.Policy.MaxWithdrawalFee)
	stage := record.NextStage
	state := "STOPPED"
	if stage > 5 {
		stage, state = 5, "COMPLETED"
	}
	view := automaticSwapView{ID: record.ID, State: state, Stage: stage, Progress: record.NextStage - 1,
		SourceAccountID: record.SourceAccount.ID, SourceAssetID: record.SourceAsset.ID, TargetAccountID: record.TargetAccount.ID, TargetAssetID: record.TargetAsset.ID,
		WithdrawalNetwork: record.TargetAccount.Network, WithdrawalChain: record.Policy.WithdrawalChain, SourceCoin: record.SourceAsset.Symbol, TargetCoin: record.TargetAsset.Symbol,
		Symbol: record.Policy.Symbol, Side: record.Policy.Side, QuotePrice: record.Policy.QuotePrice, Amount: value, ReturnAddress: record.TargetAccount.Address, MinimumOutput: minimum, MaximumWithdrawalFee: record.Policy.MaxWithdrawalFee,
		OriginalDepositID: record.Policy.DepositID, Message: "Saved automatic swap. Check its original operations, then Resume with fresh approval. The original deposit and submitted stages will never be sent again."}
	view.BalanceChecks = append([]vault.AutomaticBalanceCheck(nil), record.BalanceChecks...)
	for index, label := range []string{"Deposit to Bybit", "Funding → Unified", "Swap", "Unified → Funding", "Withdraw to selected wallet"} {
		stepState := "pending"
		if index < view.Progress {
			stepState = "completed"
		} else if index+1 == stage {
			stepState = "stopped"
		}
		view.Steps = append(view.Steps, automaticSwapStep{Number: index + 1, Label: label, State: stepState, OperationID: record.StageIDs[index]})
	}
	return view
}

func (c *core) listAutomaticSwapsAt(epoch uint64) (automaticSwapList, error) {
	result := automaticSwapList{Swaps: []automaticSwapView{}, Deposits: []automaticDepositCandidate{}}
	records, err := c.savedAutomaticSwapsAt(epoch)
	if err != nil {
		return result, err
	}
	used := map[string]bool{}
	for _, record := range records {
		used[record.Policy.DepositID] = true
		if record.Archived {
			continue
		}
		result.Swaps = append(result.Swaps, automaticViewFromRecord(record))
	}
	// Older releases retained every payment but no automatic policy. Offer
	// bounded original-payment candidates; the recovery quote independently
	// verifies the exact authenticated Bybit destination, asset and memo.
	cursor := ""
	for pageNumber := 0; pageNumber < 10 && len(result.Deposits) < 64; pageNumber++ {
		var page journalPage
		if err := c.childCallAt(epoch, "journalPage", struct {
			AccountID string `json:"accountId"`
			Asset     string `json:"asset"`
			Cursor    string `json:"cursor"`
		}{"", "", cursor}, &page); err != nil {
			return result, err
		}
		if len(page.Operations) > 128 || page.NextCursor != "" && page.NextCursor == cursor {
			return result, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
		}
		for _, op := range page.Operations {
			if used[op.Plan.ID] || op.State != "CONFIRMED" && op.State != "SUBMITTED" && op.State != "UNKNOWN" {
				continue
			}
			account, asset, _, err := c.exchangeAsset(op.Plan.Account.ID, op.Plan.Asset)
			if err != nil || account.Hidden || op.Plan.Recipient == "" {
				continue
			}
			atomicValue, err := amount.Atomic(op.Plan.Amount)
			if err != nil || atomicValue.Sign() <= 0 {
				continue
			}
			value, err := amount.Format(op.Plan.Amount, asset.Decimals)
			if err != nil {
				continue
			}
			used[op.Plan.ID] = true
			result.Deposits = append(result.Deposits, automaticDepositCandidate{op.Plan.ID, account.ID, asset.ID, value, asset.Symbol})
			if len(result.Deposits) == 64 {
				break
			}
		}
		if page.NextCursor == "" {
			break
		}
		cursor = page.NextCursor
	}
	return result, nil
}

func (c *core) restoreAutomaticSwapAt(epoch uint64, id string) (*automaticSwapFlow, error) {
	records, err := c.savedAutomaticSwapsAt(epoch)
	if err != nil {
		return nil, err
	}
	for _, record := range records {
		if record.ID != id || record.Archived {
			continue
		}
		flow := &automaticSwapFlow{epoch: epoch, plan: record.DepositPlan, source: record.SourceAsset, target: record.TargetAsset, side: record.Policy.Side, slippage: record.Policy.Slippage,
			minimumTradeOutput: record.Policy.MinimumReceive, workflowID: record.ID, view: automaticViewFromRecord(record)}
		flow.status = exchangePrivateStatus{Provider: "bybit", Connected: true, Endpoint: record.Endpoint, CredentialID: record.CredentialID}
		flow.withdrawChain.Chain, flow.withdrawChain.ChainType, flow.withdrawChain.ContractAddress = record.Policy.WithdrawalChain, record.Policy.WithdrawalChainType, record.Policy.WithdrawalContract
		if record.Policy.Side == "Buy" {
			flow.quoteCoin = record.SourceAsset.Symbol
		} else {
			flow.quoteCoin = record.TargetAsset.Symbol
		}
		if record.StageAmounts[0] != "" {
			flow.inputBudget = record.StageAmounts[0]
		}
		if record.StageAmounts[2] != "" {
			flow.outputBudget = record.StageAmounts[2]
		}
		if record.NextStage >= 4 && flow.outputBudget == "" {
			flow.outputBudget = record.Budget
		}
		c.mu.Lock()
		if !c.active || c.epoch != epoch || c.automaticSwap != nil && c.automaticSwap.active.Load() {
			c.mu.Unlock()
			return nil, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
		}
		c.automaticSwap = flow
		c.mu.Unlock()
		return flow, nil
	}
	return nil, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
}

func automaticPolicy(flow *automaticSwapFlow) vault.AutomaticSwapPolicy {
	return vault.AutomaticSwapPolicy{DepositID: flow.plan.ID, TargetAccountID: flow.view.TargetAccountID, TargetAssetID: flow.target.ID,
		WithdrawalChain: flow.withdrawChain.Chain, WithdrawalChainType: flow.withdrawChain.ChainType, WithdrawalContract: flow.withdrawChain.ContractAddress,
		Symbol: flow.view.Symbol, Side: flow.side, Slippage: flow.slippage, QuotePrice: flow.view.QuotePrice, MaxWithdrawalFee: flow.view.MaximumWithdrawalFee, MinimumReceive: flow.minimumTradeOutput}
}

// Fresh approval restores only authority for future stages. Original pending
// IDs remain attached and the ordinary tick path reconciles them before moving.
func (c *core) resumeAutomaticSwapAt(epoch uint64, flow *automaticSwapFlow, cancelSequence uint64) (automaticSwapView, error) {
	if flow.view.State == "COMPLETED" || flow.view.State == "QUOTED" || flow.active.Load() {
		return cloneAutomaticSwapView(flow.view), nil
	}
	if flow.cancelSequence.Load() != cancelSequence {
		c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped before resume approval.")
		return cloneAutomaticSwapView(flow.view), nil
	}
	// Clear only the previous stop, before any blocking work. A new Stop
	// during eligibility reads or consent must remain set and win the race.
	flow.cancelled.Store(false)
	flow.active.Store(true)
	resumed := false
	defer func() {
		if !resumed {
			flow.active.Store(false)
		}
	}()
	records, err := c.savedAutomaticSwapsAt(epoch)
	if err != nil {
		return automaticSwapView{}, err
	}
	found := false
	for _, record := range records {
		if record.ID != flow.workflowID || record.Archived {
			continue
		}
		if record.Policy != automaticPolicy(flow) || record.DepositDigest != journal.Digest(flow.plan) {
			return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
		}
		// The signer may identify an unsigned stage that restart cancelled.
		// Refresh its safe checkpoint before consent; a submitted original ID
		// is never cleared or replaced by this normalization.
		saved := automaticViewFromRecord(record)
		flow.view.Stage, flow.view.Progress, flow.view.Steps = saved.Stage, saved.Progress, saved.Steps
		flow.inputBudget, flow.outputBudget = record.StageAmounts[0], record.StageAmounts[2]
		if record.NextStage >= 4 && flow.outputBudget == "" {
			flow.outputBudget = record.Budget
		}
		if saved.State == "COMPLETED" {
			flow.view.State, flow.view.Message = saved.State, "All original stages are already complete."
			return cloneAutomaticSwapView(flow.view), nil
		}
		found = true
		break
	}
	if !found {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	client, status, err := c.exchangeClientAt(epoch)
	if err != nil {
		return automaticSwapView{}, err
	}
	defer client.Close()
	ctx, cancel := c.networkContextAt(90*time.Second, epoch)
	defer cancel()
	if status.Endpoint != flow.status.Endpoint || status.CredentialID != flow.status.CredentialID {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	quote, chain, _, err := c.exchangeWithdrawalQuoteAt(epoch, client, flow.view.TargetAccountID, flow.target.ID)
	if err != nil || !quote.Route.Supported || chain.Chain != flow.withdrawChain.Chain || chain.ChainType != flow.withdrawChain.ChainType || chain.ContractAddress != flow.withdrawChain.ContractAddress {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	precision, err := strconv.ParseUint(chain.MinAccuracy, 10, 8)
	if err != nil || precision > 36 {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	if precision > uint64(flow.target.Decimals) {
		precision = uint64(flow.target.Decimals)
	}
	flow.withdrawChain, flow.withdrawPrecision = chain, uint8(precision)
	if _, _, err = c.automaticWithdrawalAt(ctx, epoch, client, flow); err != nil {
		return automaticSwapView{}, err
	}
	if err = c.exchangeInventoryScopeAt(ctx, epoch, flow.status); err != nil {
		return automaticSwapView{}, err
	}
	if flow.cancelSequence.Load() != cancelSequence || !c.automaticSwapCurrent(epoch, flow) {
		c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped before resume approval.")
		return cloneAutomaticSwapView(flow.view), nil
	}
	var grant struct {
		ID        string `json:"id"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	err = c.childCallAt(epoch, "exchangeAutomaticResume", struct {
		ID string `json:"id"`
	}{flow.workflowID}, &grant)
	if err != nil {
		flow.active.Store(false)
		return automaticSwapView{}, err
	}
	flow.grantExpiry = time.Unix(grant.ExpiresAt, 0)
	if grant.ID != flow.workflowID || !flow.grantExpiry.After(time.Now()) || flow.cancelSequence.Load() != cancelSequence || !c.automaticSwapCurrent(epoch, flow) {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_STATE_INVALID"))
		return cloneAutomaticSwapView(flow.view), nil
	}
	flow.view.State, flow.view.Code, flow.view.Message = "WAITING", "", "Resumed after fresh approval. Checking the original stage before any later operation."
	flow.view.Steps[flow.view.Stage-1].State = "waiting"
	resumed = true
	return cloneAutomaticSwapView(flow.view), nil
}

func (c *core) recoverAutomaticSwapAt(epoch uint64, flow *automaticSwapFlow) {
	var original journal.Operation
	if err := c.childCallAt(epoch, "operation", struct {
		ID string `json:"id"`
	}{flow.plan.ID}, &original); err != nil || original.Signed == nil || original.Digest != journal.Digest(flow.plan) {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_STATE_INVALID"))
		return
	}
	// Quote established this exact current service destination. Recheck it
	// immediately before the fresh recovery approval, without creating a plan.
	client, _, err := c.exchangeClientAt(epoch)
	if err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	defer client.Close()
	ctx, cancel := c.networkContextAt(90*time.Second, epoch)
	defer cancel()
	target, err := c.exchangeDepositTargetContextAt(ctx, epoch, client, flow.view.SourceAccountID, flow.source.ID)
	if err != nil || target.deposit.Address != flow.plan.Recipient || target.deposit.Tag != flow.plan.Memo {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_STATE_INVALID"))
		return
	}
	if _, _, err = c.automaticWithdrawalAt(ctx, epoch, client, flow); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	if !c.automaticSwapCurrent(epoch, flow) {
		c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped before recovery approval.")
		return
	}
	var grant struct {
		ID        string `json:"id"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	if err = c.childCallAt(epoch, "exchangeAutomaticRecover", struct {
		Policy vault.AutomaticSwapPolicy `json:"policy"`
	}{automaticPolicy(flow)}, &grant); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	flow.workflowID, flow.grantExpiry = grant.ID, time.Unix(grant.ExpiresAt, 0)
	if grant.ID == "" || !flow.grantExpiry.After(time.Now()) || !c.automaticSwapCurrent(epoch, flow) {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_STATE_INVALID"))
		return
	}
	flow.recoverDeposit = false
	flow.view.State, flow.view.Steps[0].State, flow.view.Steps[0].OperationID = "WAITING", "waiting", flow.plan.ID
	flow.view.Message = "Recovery approved. Checking the selected original deposit and Bybit credit; no deposit is sent again."
}

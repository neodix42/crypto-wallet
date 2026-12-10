package walletcore

import (
	"context"
	"math/big"
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func (c *core) stopAutomaticSwapAt(epoch uint64, flow *automaticSwapFlow, state, code, message string) {
	if flow.workflowID != "" {
		_ = c.childCallAt(epoch, "exchangeAutomaticCancel", struct {
			WorkflowID string `json:"workflowId"`
		}{flow.workflowID}, nil)
	}
	c.cancelUnsignedAutomaticDepositAt(epoch, flow)
	flow.view.State, flow.view.Code, flow.view.Message = state, code, message
	flow.active.Store(false)
	if flow.view.Stage >= 1 && flow.view.Stage <= len(flow.view.Steps) && flow.view.Steps[flow.view.Stage-1].State != "completed" {
		flow.view.Steps[flow.view.Stage-1].State = "stopped"
	}
}

// Only this workflow's exact, still-unsigned original may release a payment
// reservation. A signed or possibly submitted operation is always retained.
func (c *core) cancelUnsignedAutomaticDepositAt(epoch uint64, flow *automaticSwapFlow) {
	if len(flow.view.Steps) == 0 || flow.view.Steps[0].OperationID != flow.plan.ID {
		return
	}
	var operation journal.Operation
	if c.childCallAt(epoch, "operation", struct {
		ID string `json:"id"`
	}{flow.plan.ID}, &operation) != nil || operation.Plan.ID != flow.plan.ID || operation.State != "PREPARED" || operation.Signed != nil || operation.Digest != journal.Digest(flow.plan) || journal.Digest(operation.Plan) != operation.Digest {
		return
	}
	_ = c.childCallAt(epoch, "cancelPrepared", struct {
		ID string `json:"id"`
	}{flow.plan.ID}, nil)
}

func (c *core) automaticSwapFailure(epoch uint64, flow *automaticSwapFlow, err error) {
	code := publicRequestErrorCode(err)
	c.stopAutomaticSwapAt(epoch, flow, "STOPPED", code, "Automatic swap stopped: "+code+". Original submitted operations remain in history; no request will be sent again.")
}

// The withdrawal selection is a frozen owned wallet/asset/network route. Its
// eligibility is checked before any deposit and again before the withdrawal;
// an existing Funding balance never establishes eligibility or its budget.
func (c *core) automaticWithdrawalAt(ctx context.Context, epoch uint64, client exchangeAPI, flow *automaticSwapFlow) (exchangeQuote, bybit.Chain, error) {
	var quote exchangeQuote
	var chain bybit.Chain
	source, err := c.account(flow.view.SourceAccountID)
	if err != nil || source.Hidden || source.Address != flow.plan.Account.Address || source.Network != flow.plan.Account.Network || source.GroupIndex() != flow.plan.Account.GroupIndex() {
		return quote, chain, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	target, asset, _, err := c.exchangeWithdrawalAsset(flow.view.TargetAccountID, flow.target.ID)
	if err != nil || target.Hidden || target.GroupIndex() != source.GroupIndex() || target.Address != flow.view.ReturnAddress || target.Network != flow.view.WithdrawalNetwork || asset.Symbol != flow.target.Symbol || asset.Contract != flow.target.Contract || asset.Decimals != flow.target.Decimals {
		return quote, chain, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	quote, chain, _, err = c.exchangeWithdrawalQuoteAt(epoch, client, target.ID, asset.ID)
	if err != nil {
		return quote, chain, err
	}
	if !quote.Route.Supported || !quote.Route.WithdrawEnabled || chain.Chain != flow.view.WithdrawalChain || chain.Chain != flow.withdrawChain.Chain || chain.ChainType != flow.withdrawChain.ChainType || chain.ContractAddress != flow.withdrawChain.ContractAddress || chain.MinAccuracy != flow.withdrawChain.MinAccuracy {
		return quote, chain, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	address, err := c.exchangeWithdrawalAddressStatusAt(epoch, ctx, client, target.ID, asset.ID)
	if err != nil {
		return quote, chain, err
	}
	if address.ReadError != "" || address.State != "listed" || address.Verified == nil || !*address.Verified || address.Address != flow.view.ReturnAddress || address.Chain != flow.view.WithdrawalChain {
		return quote, chain, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	debit := flow.outputBudget
	if debit == "" {
		if flow.view.EstimatedOutput == "" {
			// Restored records retain the approved lower bound, not a stale
			// indicative price. Validate the route against that saved bound.
			debit = flow.minimumTradeOutput
		} else {
			received, receivedErr := exchangeAtomic(flow.view.EstimatedOutput)
			fee, feeErr := exchangeAtomic(flow.view.MaximumWithdrawalFee)
			if receivedErr != nil || feeErr != nil {
				return quote, chain, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
			}
			debit, err = exchangeDecimal(new(big.Int).Add(received, fee))
			if err != nil {
				return quote, chain, err
			}
		}
	}
	if !exchangeAtLeast(debit, chain.WithdrawMin) || chain.WithdrawMax != "-1" && !exchangeAtLeast(chain.WithdrawMax, debit) {
		return quote, chain, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	fee, err := exchangeWithdrawalFee(debit, chain.WithdrawFee, chain.WithdrawPercentageFee, flow.withdrawPrecision)
	if err != nil || !exchangeAtLeast(flow.view.MaximumWithdrawalFee, fee) {
		return quote, chain, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	net, err := automaticSwapSubtract(debit, fee)
	if err != nil || !exchangeAtLeast(net, flow.view.MinimumOutput) {
		return quote, chain, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	return quote, chain, nil
}

func (c *core) beginAutomaticSwapAt(epoch uint64, flow *automaticSwapFlow) {
	client, _, err := c.exchangeClientAt(epoch)
	if err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	defer client.Close()
	ctx, cancel := c.networkContextAt(90*time.Second, epoch)
	defer cancel()
	if err = c.exchangeInventoryScopeAt(ctx, epoch, flow.status); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	if !c.automaticSwapCurrent(epoch, flow) {
		c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped before submission.")
		return
	}
	// Recheck both exact routes and address-book eligibility before consent or
	// any economic request. A changed deposit destination invalidates the plan.
	target, err := c.exchangeDepositTargetContextAt(ctx, epoch, client, flow.view.SourceAccountID, flow.view.SourceAssetID)
	if err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	_, _, err = c.automaticWithdrawalAt(ctx, epoch, client, flow)
	if err != nil || target.deposit.Address != flow.plan.Recipient || target.deposit.Tag != flow.plan.Memo {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE"))
		return
	}
	reservation, err := c.swapPaymentReservationAt(epoch, flow.plan.Account)
	if err != nil {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE"))
		return
	}
	if reservation != nil {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("PAYMENT_PENDING"))
		return
	}
	if !time.Now().Before(flow.quoteExpiry) || !c.automaticSwapCurrent(epoch, flow) {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_STATE_INVALID"))
		return
	}
	if err = c.exchangeInventoryScopeAt(ctx, epoch, flow.status); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	flow.view.Steps[0].OperationID = flow.plan.ID
	if err = c.childCallAt(epoch, "prepareBybitDeposit", flow.plan, nil); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	if err = c.exchangeInventoryScopeAt(ctx, epoch, flow.status); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	var grant struct {
		ID        string `json:"id"`
		ExpiresAt int64  `json:"expiresAt"`
	}
	base := flow.source.Symbol
	if flow.side == "Buy" {
		base = flow.target.Symbol
	}
	policy := struct {
		DepositID           string `json:"depositId"`
		TargetAccountID     string `json:"targetAccountId"`
		TargetAssetID       string `json:"targetAssetId"`
		WithdrawalChain     string `json:"withdrawalChain"`
		WithdrawalChainType string `json:"withdrawalChainType"`
		WithdrawalContract  string `json:"withdrawalContract"`
		Symbol              string `json:"symbol"`
		Side                string `json:"side"`
		Slippage            string `json:"slippage"`
		MaxWithdrawalFee    string `json:"maxWithdrawalFee"`
		MinimumReceive      string `json:"minimumReceive"`
		QuotePrice          string `json:"quotePrice,omitempty"`
	}{flow.plan.ID, flow.view.TargetAccountID, flow.target.ID, flow.withdrawChain.Chain, flow.withdrawChain.ChainType, flow.withdrawChain.ContractAddress, base + flow.quoteCoin, flow.side, flow.slippage, flow.view.MaximumWithdrawalFee, flow.minimumTradeOutput, flow.view.QuotePrice}
	if err = c.childCallAt(epoch, "exchangeAutomaticBegin", policy, &grant); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	flow.workflowID, flow.grantExpiry = grant.ID, time.Unix(grant.ExpiresAt, 0)
	if grant.ID == "" || !flow.grantExpiry.After(time.Now()) || !c.automaticSwapCurrent(epoch, flow) {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_STATE_INVALID"))
		return
	}
	if err = c.exchangeInventoryScopeAt(ctx, epoch, flow.status); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	flow.view.Steps[0].State = "running"
	if err = c.captureAutomaticBalanceBeforeAt(ctx, epoch, client, flow, 1); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	flow.view.Message = "Sending the single approved deposit; its original identity will be checked until chain confirmation and exact Bybit credit."
	result, err := c.paymentAtAutomatic("sendAutomaticDeposit", flow.plan.ID, epoch, flow.workflowID)
	if err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	receipt, ok := result.(model.Receipt)
	if !ok {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("CHAIN_DATA_INVALID"))
		return
	}
	if receipt.State != "SUBMITTED" && receipt.State != "CONFIRMED" {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("REQUEST_FAILED_STATE_UNKNOWN"))
		return
	}
	flow.view.State, flow.view.Steps[0].State = "WAITING", "waiting"
	flow.view.Steps[0].Detail = "Original deposit: " + receipt.State + ". Waiting for chain confirmation and exact credited record."
}

func (c *core) advanceAutomaticSwapAt(epoch uint64, flow *automaticSwapFlow) {
	if !c.automaticSwapCurrent(epoch, flow) || flow.workflowID == "" {
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_STATE_INVALID"))
		return
	}
	if !flow.grantExpiry.After(time.Now()) {
		if flow.view.Stage == 5 && len(flow.view.Steps) == 5 && flow.view.Steps[4].OperationID != "" {
			if _, err := c.statusAutomaticSwapAt(epoch, flow); err != nil {
				c.automaticSwapFailure(epoch, flow, err)
			}
			return
		}
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("EXCHANGE_AUTOMATIC_APPROVAL_EXPIRED"))
		return
	}
	client, _, err := c.exchangeClientAt(epoch)
	if err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	defer client.Close()
	ctx, cancel := c.networkContextAt(90*time.Second, epoch)
	defer cancel()
	if err = c.exchangeInventoryScopeAt(ctx, epoch, flow.status); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	if flow.view.Stage == 1 {
		check, err := c.automaticDepositObservationAt(epoch, ctx, client, flow)
		if err != nil {
			c.automaticSwapFailure(epoch, flow, err)
			return
		}
		flow.view.Steps[0].Detail, flow.view.Message = check.Message, check.Message
		expected := check.TransferBudget
		if expected == "" {
			expected = flow.view.Amount
		}
		// Denied balance telemetry is not a deposit result. The signer still
		// independently authorizes advancement after exact credit is verified.
		if err = c.observeAutomaticBalanceAfterAt(ctx, epoch, client, flow, 1, expected, check.Ready); err != nil && ipc.PublicErrorCode(err) != "REQUEST_DENIED" {
			c.automaticSwapFailure(epoch, flow, err)
			return
		}
		if check.ReadError != "" || check.ChainState == "UNKNOWN" || check.ChainState == "FAILED" || check.ChainState == "REPLACED" || check.ChainState == "REORGED" {
			code := check.ReadError
			if code == "" {
				code = "REQUEST_FAILED_STATE_UNKNOWN"
			}
			c.automaticSwapFailure(epoch, flow, ipc.NewRequestError(code))
			return
		}
		if !check.Ready {
			flow.view.State = "WAITING"
			return
		}
		if !exchangeAtLeast(flow.view.Amount, check.TransferBudget) {
			c.automaticSwapFailure(epoch, flow, ipc.NewRequestError("CHAIN_DATA_INVALID"))
			return
		}
		flow.inputBudget = check.TransferBudget
		c.completeAutomaticStageAt(epoch, flow, check.TransferBudget)
		return
	}
	step := &flow.view.Steps[flow.view.Stage-1]
	var result exchangeResult
	if step.OperationID != "" {
		var operation vault.ExchangeOperation
		err = c.childCallAt(epoch, "exchangeOperation", struct {
			ID string `json:"id"`
		}{step.OperationID}, &operation)
		if err == nil && (operation.ID != step.OperationID || operation.Endpoint != flow.status.Endpoint || operation.CredentialID != flow.status.CredentialID) {
			err = ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
		}
		if err == nil {
			result, err = c.reconcileExchangeAt(epoch, client, operation)
		}
	} else {
		if !c.automaticSwapCurrent(epoch, flow) {
			c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped before the next stage.")
			return
		}
		step.State, flow.view.State = "running", "RUNNING"
		if err = c.captureAutomaticBalanceBeforeAt(ctx, epoch, client, flow, flow.view.Stage); err != nil {
			c.automaticSwapFailure(epoch, flow, err)
			return
		}
		switch flow.view.Stage {
		case 2:
			result, err = c.automaticTransferAt(ctx, epoch, client, flow, "FUND", flow.source, flow.inputBudget, 2)
		case 3:
			result, err = c.automaticTradeAt(epoch, client, flow)
		case 4:
			result, err = c.automaticTransferAt(ctx, epoch, client, flow, "UNIFIED", flow.target, flow.outputBudget, 4)
		case 5:
			_, _, err = c.automaticWithdrawalAt(ctx, epoch, client, flow)
			if err == nil {
				result, err = c.exchangeWithdrawWithPolicyModeAt(epoch, client, flow.view.TargetAccountID, flow.target.ID, flow.outputBudget, "", true, true, flow.workflowID)
			}
		default:
			err = ipc.NewRequestError("EXCHANGE_STATE_INVALID")
		}
		// Retain every durable ID even when a following read reports an error.
		if result.ID != "" {
			step.OperationID = result.ID
		}
	}
	if flow.view.Stage == 5 && step.OperationID != "" {
		var original vault.ExchangeOperation
		if readErr := c.childCallAt(epoch, "exchangeOperation", map[string]string{"id": step.OperationID}, &original); readErr == nil && automaticStageOperationMatches(flow, original, 5) {
			c.observeAutomaticWithdrawalAt(epoch, flow, original)
		}
	}
	if err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	if !c.automaticSwapCurrent(epoch, flow) {
		c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped. Original submitted operations remain in history.")
		return
	}
	step.Detail, flow.view.Message = result.Message, result.Message
	if result.Code != "" || result.State == "UNKNOWN" || result.State == "FAILED" || result.ID == "" {
		code := result.Code
		if code == "" {
			code = "REQUEST_FAILED_STATE_UNKNOWN"
		}
		c.automaticSwapFailure(epoch, flow, ipc.NewRequestError(code))
		return
	}
	if result.State != "CONFIRMED" && result.State != "EXCHANGE_COMPLETED" {
		step.State, flow.view.State = "waiting", "WAITING"
		return
	}
	value := flow.inputBudget
	if flow.view.Stage == 3 {
		value, err = automaticSwapNetResult(result, flow.side, flow.target.Symbol, flow.withdrawPrecision)
		if err == nil && !exchangeAtLeast(value, flow.minimumTradeOutput) {
			err = ipc.NewRequestError("EXCHANGE_AUTOMATIC_FILL_BELOW_MINIMUM")
		}
		if err != nil {
			c.automaticSwapFailure(epoch, flow, err)
			return
		}
		flow.outputBudget = value
	} else if flow.view.Stage >= 4 {
		value = flow.outputBudget
	}
	if flow.view.Stage == 5 {
		// Balance comparisons only corroborate the exact terminal withdrawal.
		// A missing read or expired telemetry grant cannot hide its completion.
		_ = c.observeAutomaticBalanceAfterAt(ctx, epoch, client, flow, 5, value, true)
		if err := c.completeAutomaticWithdrawalAt(epoch, flow); err != nil {
			c.automaticSwapFailure(epoch, flow, err)
		}
		return
	}
	if err = c.observeAutomaticBalanceAfterAt(ctx, epoch, client, flow, flow.view.Stage, value, true); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	c.completeAutomaticStageAt(epoch, flow, value)
}

func (c *core) automaticDepositObservationAt(epoch uint64, ctx context.Context, client exchangeAPI, flow *automaticSwapFlow) (exchangeDepositCheck, error) {
	if len(flow.view.Steps) != 5 || flow.plan.ID == "" || flow.plan.ID != flow.view.Steps[0].OperationID {
		return exchangeDepositCheck{}, ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH")
	}
	wizard := exchange.WizardState{ID: flow.view.ID, SourceAccount: flow.view.SourceAccountID, SourceAsset: flow.source.ID, DepositAmount: flow.view.Amount, DepositOperation: flow.plan.ID}
	return c.exchangeDepositCheckModeAt(epoch, ctx, client, wizard, false)
}

func (c *core) completeAutomaticStageAt(epoch uint64, flow *automaticSwapFlow, value string) {
	if !c.automaticSwapCurrent(epoch, flow) {
		c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped before advancing.")
		return
	}
	stage := flow.view.Stage
	request := struct {
		WorkflowID string `json:"workflowId"`
		Stage      int    `json:"stage"`
		ID         string `json:"id"`
		Amount     string `json:"amount"`
	}{flow.workflowID, stage, flow.view.Steps[stage-1].OperationID, value}
	if err := c.childCallAt(epoch, "exchangeAutomaticAdvance", request, nil); err != nil {
		c.automaticSwapFailure(epoch, flow, err)
		return
	}
	flow.view.Steps[stage-1].State = "completed"
	flow.view.Progress = stage
	if stage == 5 {
		flow.view.State, flow.view.Message = "COMPLETED", "Bybit confirms the original withdrawal to the selected wallet address and network. Exchange completion is separate from the wallet's independent chain confirmation."
		flow.active.Store(false)
	} else {
		flow.view.Stage++
		flow.view.State = "RUNNING"
		flow.view.Message = "Original stage confirmed. The next stage uses only this workflow's verified funds."
	}
}

func (c *core) automaticTransferAt(ctx context.Context, epoch uint64, client exchangeAPI, flow *automaticSwapFlow, from string, asset model.Asset, value string, stage int) (exchangeResult, error) {
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return exchangeResult{}, exchangeReadFailure("KEY", err)
	}
	balances, err := exchangeOwnTransferBalances(ctx, client, asset.Symbol)
	if err != nil {
		return exchangeResult{}, exchangeReadFailure("BALANCE", err)
	}
	if !exchangeAtLeast(exchangeAvailable(balances, from, asset.Symbol), value) {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_FUNDING_INSUFFICIENT")
	}
	to := "UNIFIED"
	if from == "UNIFIED" {
		to = "FUND"
	}
	request := bybit.TransferRequest{Coin: asset.Symbol, Amount: value, FromAccountType: from, ToAccountType: to}
	accountID := flow.view.SourceAccountID
	if stage == 4 {
		accountID = flow.view.TargetAccountID
	}
	return c.executeExchangeCurrentFundsAt(epoch, client, exchangeIntent{automaticID: flow.workflowID, automaticStage: stage, Kind: "transfer", AccountID: accountID, AssetID: asset.ID, Transfer: &request, Fee: "0", FeeCoin: asset.Symbol, transferObservation: ownTransferObservation(epoch, client, info, balances)})
}

func (c *core) automaticTradeAt(epoch uint64, client exchangeAPI, flow *automaticSwapFlow) (exchangeResult, error) {
	assetID := flow.source.ID
	accountID := flow.view.SourceAccountID
	if flow.side == "Buy" {
		assetID = flow.target.ID
		accountID = flow.view.TargetAccountID
	}
	quote, _, info, err := c.exchangeQuoteModeAt(epoch, client, accountID, assetID, flow.side, true, flow.quoteCoin)
	if err != nil {
		return exchangeResult{}, err
	}
	if quote.Symbol != flow.view.Symbol || quote.Side != flow.view.Side || quote.TradingUnavailable != "" {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_AUTOMATIC_MARKET_UNAVAILABLE")
	}
	if info.UTA != 1 {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_UNIFIED_REQUIRED")
	}
	if !exchangePermission(info, "SpotTrade") {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_AUTOMATIC_PERMISSIONS")
	}
	if !exchangeAtLeast(exchangeAvailable(quote.Balances, "UNIFIED", flow.source.Symbol), flow.inputBudget) {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_UNIFIED_INSUFFICIENT")
	}
	orderAmount, err := automaticSwapOrderAmount(quote, flow.inputBudget)
	if err != nil {
		return exchangeResult{}, err
	}
	if validateExchangeOrder(quote, orderAmount, "0.01") != nil {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORDER_LIMIT")
	}
	executionSlippage, err := automaticSwapExecutionSlippage(quote, orderAmount, flow.slippage, flow.minimumTradeOutput, flow.withdrawPrecision, flow.view.QuotePrice)
	if err != nil {
		return exchangeResult{}, err
	}
	if validateExchangeOrder(quote, orderAmount, executionSlippage) != nil {
		return exchangeResult{}, ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORDER_LIMIT")
	}
	fee, coin, err := exchangeFeeEstimate(quote, orderAmount, flow.side)
	if err != nil {
		return exchangeResult{}, err
	}
	unit := "baseCoin"
	if flow.side == "Buy" {
		unit = "quoteCoin"
	}
	order := bybit.SpotOrder{Category: "spot", Symbol: quote.Symbol, Side: flow.side, OrderType: "Market", Qty: orderAmount, MarketUnit: unit, IsLeverage: 0, SlippageToleranceType: "Percent", SlippageTolerance: executionSlippage}
	price := quote.LastPrice
	if flow.view.QuotePrice != "" {
		price = quote.BidPrice
		if flow.side == "Buy" {
			price = quote.AskPrice
		}
	}
	return c.executeExchangeCurrentFundsAt(epoch, client, exchangeIntent{automaticID: flow.workflowID, automaticStage: 3, Kind: "swap", AccountID: accountID, AssetID: assetID, Order: &order, LastPrice: price, Fee: fee, FeeCoin: coin})
}

func automaticSwapNetResult(result exchangeResult, side, target string, precision uint8) (string, error) {
	gross := result.FilledQuote
	if side == "Buy" {
		gross = result.FilledBase
	}
	if !exchangeAtLeast(gross, "0") {
		return "", ipc.NewRequestError("CHAIN_DATA_INVALID")
	}
	if fee := result.Fees[target]; fee != "" && fee != "0" {
		var err error
		gross, err = automaticSwapSubtract(gross, fee)
		if err != nil {
			return "", err
		}
	}
	return automaticSwapFloor(gross, precision)
}

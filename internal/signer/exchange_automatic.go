package signer

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

// AutomaticSwapPolicy is accepted only on the trusted core/signer pipe after
// the exact deposit plan has passed ordinary chain preparation. It grants one
// ordered workflow, never arbitrary no-confirm signing or a reusable POST key.
type AutomaticSwapPolicy = vault.AutomaticSwapPolicy

type AutomaticSwapGrant struct {
	ID        string `json:"id"`
	ExpiresAt int64  `json:"expiresAt"`
}

type automaticSwapAuthorization struct {
	record                                  *vault.AutomaticSwapRecord
	owner                                   *vault.Data
	exchange                                *vault.ExchangeData
	policy                                  AutomaticSwapPolicy
	id, endpoint, credential, depositDigest string
	sourceAccount, sourceAsset              string
	sourceCoin, targetCoin, uid             string
	sourceAddress, sourceNetwork            string
	targetAddress, targetNetwork            string
	sourceDescriptor, targetDescriptor      string
	sourceDefinition, targetDefinition      model.Asset
	group                                   uint32
	beneficiary                             *bybit.UAEBeneficiary
	budget, pendingAmount, pendingID        string
	preparedID                              string
	preparedStage                           int
	nextStage, pendingStage                 int
	expires                                 int64
}

func (e *Engine) automaticSwapCurrent(cap *automaticSwapAuthorization) bool {
	if cap == nil || cap.record != nil && cap.record.Archived || e.automaticSwap != cap || !e.canAuthorize() || e.data != cap.owner || e.data.Exchange != cap.exchange || cap.exchange.Selected() != "bybit" || cap.expires <= time.Now().Unix() {
		return false
	}
	credential := cap.exchange.Credential("bybit")
	if credential == nil || credential.Endpoint != cap.endpoint || vault.ExchangeCredentialID(credential) != cap.credential {
		return false
	}
	source, asset, err := e.exchangeAsset(cap.sourceAccount, cap.sourceAsset)
	target, targetAsset, targetErr := e.exchangeAsset(cap.policy.TargetAccountID, cap.policy.TargetAssetID)
	sourceDescriptor, sourceErr := json.Marshal(source)
	targetDescriptor, descriptorErr := json.Marshal(target)
	return err == nil && targetErr == nil && sourceErr == nil && descriptorErr == nil && !source.Hidden && !target.Hidden && source.GroupIndex() == cap.group && target.GroupIndex() == cap.group && source.Address == cap.sourceAddress && target.Address == cap.targetAddress && source.Network == cap.sourceNetwork && target.Network == cap.targetNetwork && string(sourceDescriptor) == cap.sourceDescriptor && string(targetDescriptor) == cap.targetDescriptor && asset == cap.sourceDefinition && targetAsset == cap.targetDefinition
}

func (e *Engine) BeginAutomaticSwap(policy AutomaticSwapPolicy) (AutomaticSwapGrant, error) {
	return e.beginAutomaticSwap(policy, false)
}

func (e *Engine) RecoverAutomaticSwap(policy AutomaticSwapPolicy) (AutomaticSwapGrant, error) {
	return e.beginAutomaticSwap(policy, true)
}

func (e *Engine) beginAutomaticSwap(policy AutomaticSwapPolicy, recovery bool) (AutomaticSwapGrant, error) {
	if e.automaticSwap != nil || !e.canAuthorize() || !vault.ValidAutomaticQuotePrice(policy.QuotePrice) || !exchangeDecimal(policy.MinimumReceive, true) || !exchangeDecimal(policy.MaxWithdrawalFee, false) || policy.DepositID == "" || policy.TargetAccountID == "" || policy.TargetAssetID == "" {
		return AutomaticSwapGrant{}, ErrDenied
	}
	if e.data.Exchange != nil {
		if len(e.data.Exchange.AutomaticSwaps) >= 100 {
			return AutomaticSwapGrant{}, ErrDenied
		}
		for _, saved := range e.data.Exchange.AutomaticSwaps {
			if saved.Policy.DepositID == policy.DepositID {
				return AutomaticSwapGrant{}, ErrDenied
			}
		}
	}
	deposit := e.bybitDepositPreparations[policy.DepositID]
	var op *journal.Operation
	var err error
	if recovery {
		if e.data.Exchange == nil || e.data.Exchange.Selected() != "bybit" {
			return AutomaticSwapGrant{}, ErrDenied
		}
		credential := e.data.Exchange.Credential("bybit")
		if credential == nil {
			return AutomaticSwapGrant{}, ErrDenied
		}
		op, err = e.automaticOriginalDeposit(policy.DepositID)
		if err != nil {
			return AutomaticSwapGrant{}, err
		}
		if wizard := e.data.Exchange.Wizard; wizard != nil && wizard.DepositOperation == policy.DepositID && (wizard.TransferOperation != "" || wizard.SwapOperation != "" || wizard.WithdrawOperation != "") {
			return AutomaticSwapGrant{}, ErrDenied
		}
		if e.legacyAutomaticDepositMayBeSpent(*op, vault.ExchangeCredentialID(credential)) {
			return AutomaticSwapGrant{}, ErrDenied
		}
		deposit = &bybitDepositAuthorization{endpoint: credential.Endpoint, credential: vault.ExchangeCredentialID(credential)}
	} else {
		if deposit == nil {
			return AutomaticSwapGrant{}, ErrDenied
		}
		op, err = e.bybitDepositOperation(deposit, "PREPARED", deposit.generation)
		if err != nil {
			return AutomaticSwapGrant{}, err
		}
	}
	switch deposit.endpoint {
	case "https://api.bybit.tr", "https://api.bybit.kz", "https://api.bybit.eu", "https://api.bybit.id":
		return AutomaticSwapGrant{}, ErrDenied
	}
	source, sourceAsset, err := e.exchangeAsset(op.Plan.Account.ID, op.Plan.Asset)
	target, targetAsset, targetErr := e.exchangeAsset(policy.TargetAccountID, policy.TargetAssetID)
	base, quote, pair := bybit.SpotPair(policy.Symbol)
	if err != nil || targetErr != nil || source.Hidden || target.Hidden || source.GroupIndex() != target.GroupIndex() || sourceAsset.ID == targetAsset.ID || !pair || policy.Side != "Buy" && policy.Side != "Sell" || policy.Side == "Buy" && (sourceAsset.Symbol != quote || targetAsset.Symbol != base) || policy.Side == "Sell" && (sourceAsset.Symbol != base || targetAsset.Symbol != quote) {
		return AutomaticSwapGrant{}, ErrDenied
	}
	// The selected withdrawal route comes from authenticated venue metadata.
	// Older same-wallet callers supplied no route fields; new destinations must
	// bind the complete chain/token identity before approving a deposit.
	legacyRoute := policy.WithdrawalChain == "" && policy.WithdrawalChainType == "" && policy.WithdrawalContract == ""
	if legacyRoute {
		if source.ID != target.ID || targetAsset.ID == evm.QNTAsset {
			return AutomaticSwapGrant{}, ErrDenied
		}
	} else if policy.WithdrawalChain == "" || policy.WithdrawalChainType == "" || exchange.ValidateProviderRoute("bybit", target, targetAsset, policy.WithdrawalChain, policy.WithdrawalChainType, policy.WithdrawalContract) != nil {
		return AutomaticSwapGrant{}, ErrDenied
	}
	targetAdapter, targetAdapterErr := e.adapter(target.Network)
	if targetAdapterErr != nil || targetAdapter.ValidateAddress(target.Network, target.Address) != nil {
		return AutomaticSwapGrant{}, ErrDenied
	}
	slippage, slippageErr := amount.Parse(policy.Slippage, 2)
	if slippageErr != nil || slippage == "0" || !exchangeWithinBudget(policy.Slippage, "1") {
		return AutomaticSwapGrant{}, ErrDenied
	}
	depositAmount, err := amount.Format(op.Plan.Amount, sourceAsset.Decimals)
	if err != nil || !exchangeDecimal(depositAmount, true) {
		return AutomaticSwapGrant{}, ErrDenied
	}
	sourceDescriptor, sourceErr := json.Marshal(source)
	targetDescriptor, descriptorErr := json.Marshal(target)
	if sourceErr != nil || descriptorErr != nil {
		return AutomaticSwapGrant{}, ErrDenied
	}
	cap := &automaticSwapAuthorization{owner: e.data, exchange: e.data.Exchange, policy: policy, id: ID(), endpoint: deposit.endpoint, credential: deposit.credential, depositDigest: op.Digest, sourceAccount: source.ID, sourceAsset: sourceAsset.ID, sourceCoin: sourceAsset.Symbol, targetCoin: targetAsset.Symbol, budget: depositAmount, nextStage: 1, expires: time.Now().Add(30 * time.Minute).Unix(), sourceAddress: source.Address, sourceNetwork: source.Network, targetAddress: target.Address, targetNetwork: target.Network, sourceDescriptor: string(sourceDescriptor), targetDescriptor: string(targetDescriptor), sourceDefinition: sourceAsset, targetDefinition: targetAsset, group: source.GroupIndex()}
	owner, generation, originalDigest := e.data, e.data.Generation, op.Digest
	if cap.endpoint == "https://api.bybit.ae" {
		cap.beneficiary, err = e.exchangeUAEBeneficiaryFields()
		if err != nil {
			return AutomaticSwapGrant{}, err
		}
	}
	summary := fmt.Sprintf("Service: Bybit\nEndpoint: %s\nSource wallet/network: %s / %s\nSource address: %s\nDeposit asset: %s\nExact deposit: %s %s (%s atomic units)\nBybit deposit destination: %s\nRequired memo: %q\nMaximum network fee/reserve: %s %s atomic units\nNonce/sequence: %s\nDeposit expiry: %d\nExact chain effects:\n%s\n\nExecute these five steps once, in order:\n1. Send this exact deposit to Bybit Funding.\n2. Move only its verified credited amount from FUND to UNIFIED.\n3. %s %s on unleveraged Spot, spending no more than the amount just moved; maximum slippage %s%%.\n4. Move only the verified received amount, after trading fees, from UNIFIED to FUND.\n5. Withdraw only those funds to %s on %s; target asset %s.\nMinimum net trade output before withdrawal fee: %s %s\nMaximum withdrawal fee: %s %s\n\nMarket prices, credit time and received amounts can change. Partial fills use only the checked actual output. A missing, ambiguous or refused result stops this workflow without resending. This consent expires in 30 minutes and ends on lock/restart. Closing a progress view does not undo already submitted operations. Only this workflow is authorized.", cap.endpoint, source.ID, source.Network, source.Address, sourceAsset.ID, depositAmount, sourceAsset.Symbol, op.Plan.Amount, op.Plan.Recipient, op.Plan.Memo, op.Plan.MaxFee, op.Plan.FeeAsset, op.Plan.Nonce, op.Plan.Expires, nativeEffects(op.Plan), policy.Side, policy.Symbol, policy.Slippage, target.Address, target.Network, targetAsset.ID, policy.MinimumReceive, targetAsset.Symbol, policy.MaxWithdrawalFee, targetAsset.Symbol)
	summary += e.tokenApproval(op.Plan)
	if policy.QuotePrice != "" {
		summary += fmt.Sprintf("\nOriginal quote price: %s %s per %s; the approved maximum slippage also bounds movement from this reference.\n", policy.QuotePrice, quote, base)
	}
	summary += fmt.Sprintf("\nSelected withdrawal wallet: %s\nWithdrawal network: %s\nWithdrawal address: %s\n", target.ID, target.Network, target.Address)
	if policy.WithdrawalChain != "" {
		summary += fmt.Sprintf("Bybit withdrawal chain: %s (%s)\nWithdrawal token contract: %s\n", policy.WithdrawalChain, policy.WithdrawalChainType, policy.WithdrawalContract)
	}
	summary += exchangeBeneficiarySummary(cap.beneficiary)
	title := "Execute automatic Bybit swap"
	if recovery {
		title = "Resume existing Bybit deposit"
		summary = "Resume only the existing signed deposit " + op.Plan.ID + ". No new deposit will be signed or sent. Its original transaction must be reconciled and exact credit verified before the remaining stages. These destination and price/fee bounds are being approved now.\n\n" + summary
		summary = strings.Replace(summary, "1. Send this exact deposit to Bybit Funding.", "1. Reconcile only the existing deposit and its exact Bybit credit.", 1)
	}
	if !e.UI.Confirm(title, summary) || !e.canAuthorize() || e.data != owner || owner.Generation != generation || e.data.Exchange != cap.exchange {
		return AutomaticSwapGrant{}, ErrDenied
	}
	var checked *journal.Operation
	if recovery {
		checked, err = e.automaticOriginalDeposit(policy.DepositID)
	} else {
		checked, err = e.bybitDepositOperation(deposit, "PREPARED", deposit.generation)
	}
	if err != nil || checked.Digest != originalDigest {
		return AutomaticSwapGrant{}, ErrDenied
	}
	if recovery {
		cap.pendingStage, cap.pendingID, cap.pendingAmount = 1, policy.DepositID, depositAmount
	}
	cap.record = &vault.AutomaticSwapRecord{ID: cap.id, Policy: policy, DepositPlan: op.Plan, SourceAccount: source, TargetAccount: target, SourceAsset: sourceAsset, TargetAsset: targetAsset, Endpoint: cap.endpoint, CredentialID: cap.credential, DepositDigest: cap.depositDigest, Beneficiary: cap.beneficiary}
	cap.record.StageIDs[0] = policy.DepositID
	e.data.Exchange.AutomaticSwaps = append(e.data.Exchange.AutomaticSwaps, cap.record)
	e.automaticSwap = cap
	if !e.automaticSwapCurrent(cap) {
		e.automaticSwap = nil
		return AutomaticSwapGrant{}, ErrDenied
	}
	if err = e.persist(); err != nil {
		return AutomaticSwapGrant{}, err
	}
	if !recovery {
		deposit.generation = e.data.Generation
	}
	return AutomaticSwapGrant{ID: cap.id, ExpiresAt: cap.expires}, nil
}

func (e *Engine) automaticDepositApproved(cap *automaticSwapAuthorization, plan model.Plan) bool {
	return e.automaticSwapCurrent(cap) && cap.nextStage == 1 && cap.pendingStage == 1 && cap.pendingID == plan.ID && plan.ID == cap.policy.DepositID && journal.Digest(plan) == cap.depositDigest
}

func (e *Engine) SignAutomaticDeposit(workflowID, id string) (model.Signed, error) {
	cap := e.automaticSwap
	if !e.automaticSwapCurrent(cap) || cap.id != workflowID || cap.nextStage != 1 || cap.pendingStage != 0 || id != cap.policy.DepositID || e.automaticDepositSigning != nil {
		return model.Signed{}, ErrDenied
	}
	cap.pendingStage, cap.pendingID, cap.pendingAmount = 1, id, cap.budget
	e.automaticDepositSigning = cap
	defer func() { e.automaticDepositSigning = nil }()
	signed, err := e.SignBybitDeposit(id)
	if err != nil {
		e.automaticSwap = nil
	}
	return signed, err
}

func (e *Engine) automaticExchangeMatches(cap *automaticSwapAuthorization, operation vault.ExchangeOperation, stage int) bool {
	if !e.automaticSwapCurrent(cap) || cap.nextStage != stage || stage < 2 || stage > 5 || operation.Endpoint != cap.endpoint || operation.CredentialID != cap.credential || operation.Digest != vault.ExchangeDigest(operation) || !operation.CurrentFunds {
		return false
	}
	if operation.Venue != nil && cap.uid != "" && operation.Venue.UID != cap.uid {
		return false
	}
	wantAccount, wantAsset := cap.policy.TargetAccountID, cap.policy.TargetAssetID
	if stage == 2 || stage == 3 && cap.policy.Side == "Sell" {
		wantAccount, wantAsset = cap.sourceAccount, cap.sourceAsset
	}
	if operation.AccountID != wantAccount || operation.AssetID != wantAsset || operation.Venue != nil || operation.ReceivingAsset != nil {
		return false
	}
	switch stage {
	case 2, 4:
		var transfer bybit.TransferRequest
		if operation.Kind != "transfer" || strictjson.Decode([]byte(operation.Payload), &transfer) != nil || !exchangeWithinBudget(transfer.Amount, cap.budget) {
			return false
		}
		if stage == 2 {
			return transfer.Coin == cap.sourceCoin && transfer.FromAccountType == "FUND" && transfer.ToAccountType == "UNIFIED"
		}
		return transfer.Coin == cap.targetCoin && transfer.FromAccountType == "UNIFIED" && transfer.ToAccountType == "FUND"
	case 3:
		var order bybit.SpotOrder
		return operation.Kind == "swap" && strictjson.Decode([]byte(operation.Payload), &order) == nil && order.Symbol == cap.policy.Symbol && order.Side == cap.policy.Side && automaticSlippageWithin(order.SlippageTolerance, cap.policy.Slippage) && automaticQuotePriceWithin(operation.LastPrice, cap.policy.QuotePrice, order.Side, order.SlippageTolerance, cap.policy.Slippage) && order.IsLeverage == 0 && exchangeWithinBudget(order.Qty, cap.budget)
	case 5:
		var withdrawal bybit.WithdrawalRequest
		if operation.Kind != "withdraw" || strictjson.Decode([]byte(operation.Payload), &withdrawal) != nil || withdrawal.Address != cap.targetAddress || withdrawal.Coin != cap.targetCoin || withdrawal.AccountType != "FUND" || withdrawal.FeeType != 1 || withdrawal.ForceChain != 1 || !exchangeWithinBudget(withdrawal.Amount, cap.budget) || !automaticFeeWithin(operation.Fee, cap.policy.MaxWithdrawalFee) {
			return false
		}
		if cap.policy.WithdrawalChain != "" && (withdrawal.Chain != cap.policy.WithdrawalChain || operation.ChainType != cap.policy.WithdrawalChainType || operation.ContractAddress != cap.policy.WithdrawalContract) {
			return false
		}
		account, asset, err := e.exchangeAsset(cap.policy.TargetAccountID, cap.policy.TargetAssetID)
		return err == nil && exchangeWithdrawalNetwork(account, asset, withdrawal, operation.ChainType, operation.ContractAddress, "bybit")
	}
	return false
}

// The approved policy keeps its maximum tolerance. A tighter exact order may
// preserve the original output floor after prices move, without widening that
// approval or changing any prepared request's immutable payload and digest.
func automaticSlippageWithin(value, maximum string) bool {
	requested, err := amount.Parse(value, 2)
	approved, otherErr := amount.Parse(maximum, 2)
	if err != nil || otherErr != nil {
		return false
	}
	requestedBPS, _ := amount.Atomic(requested)
	approvedBPS, _ := amount.Atomic(approved)
	return requestedBPS.Sign() > 0 && requestedBPS.Cmp(approvedBPS) <= 0
}

func automaticFeeWithin(value, budget string) bool {
	v, err := amount.Parse(value, 36)
	b, otherErr := amount.Parse(budget, 36)
	if err != nil || otherErr != nil {
		return false
	}
	fee, _ := amount.Atomic(v)
	cap, _ := amount.Atomic(b)
	return fee.Cmp(cap) <= 0
}

func (e *Engine) AuthorizeAutomaticExchange(workflowID string, stage int, id string) (vault.ExchangeOperation, error) {
	cap := e.automaticSwap
	if !e.automaticSwapCurrent(cap) || cap.id != workflowID || cap.pendingStage != 0 || cap.preparedID != id || cap.preparedStage != stage {
		return vault.ExchangeOperation{}, ErrDenied
	}
	operation, err := e.ExchangeOperation(id)
	if err != nil || !e.automaticExchangeMatches(cap, operation, stage) {
		return vault.ExchangeOperation{}, ErrDenied
	}
	cap.pendingStage, cap.pendingID = stage, id
	if operation.Venue != nil && cap.uid == "" {
		cap.uid = operation.Venue.UID
	}
	switch stage {
	case 2, 4:
		var request bybit.TransferRequest
		_ = strictjson.Decode([]byte(operation.Payload), &request)
		cap.pendingAmount = request.Amount
	case 3:
		cap.pendingAmount = "" // The trusted core must prove exact net fills.
	case 5:
		var request bybit.WithdrawalRequest
		_ = strictjson.Decode([]byte(operation.Payload), &request)
		cap.pendingAmount = request.Amount
	}
	authorized, err := e.authorizeExchange(id, cap)
	if err != nil {
		e.automaticSwap = nil
	}
	return authorized, err
}

func (e *Engine) PrepareAutomaticExchange(workflowID string, stage int, intent ExchangeIntent) (vault.ExchangeOperation, error) {
	cap := e.automaticSwap
	if !e.automaticSwapCurrent(cap) || cap.id != workflowID || cap.nextStage != stage || cap.pendingStage != 0 || cap.preparedID != "" || stage < 2 || stage > 5 || e.automaticPreparing != nil || intent.WizardID != "" {
		return vault.ExchangeOperation{}, ErrDenied
	}
	e.automaticPreparing = cap
	defer func() { e.automaticPreparing = nil }()
	operation, err := e.PrepareExchangeCurrentFunds(intent)
	if err != nil {
		return vault.ExchangeOperation{}, err
	}
	cap.preparedID, cap.preparedStage = operation.ID, stage
	if !e.automaticExchangeMatches(cap, operation, stage) {
		_ = e.CancelExchange(operation.ID)
		return vault.ExchangeOperation{}, ErrDenied
	}
	if err = e.persist(); err != nil {
		return vault.ExchangeOperation{}, err
	}
	return operation, nil
}

// AdvanceAutomaticSwap accepts checked observations only from the trusted core.
// State, original identity and budgets are rechecked here; balances never prove
// a step. A caller cannot authorize another request while this one is pending.
func (e *Engine) AdvanceAutomaticSwap(workflowID string, stage int, id, value string) error {
	cap := e.automaticSwap
	if !e.automaticSwapCurrent(cap) || cap.id != workflowID || cap.pendingStage != stage || cap.nextStage != stage || cap.pendingID != id || !exchangeDecimal(value, true) {
		return ErrDenied
	}
	if stage == 1 {
		found := false
		for _, operation := range e.data.Operations {
			found = found || operation.Plan.ID == id && operation.State == "CONFIRMED" && operation.Signed != nil && operation.Digest == cap.depositDigest && journal.Digest(operation.Plan) == cap.depositDigest
		}
		if !found || !exchangeWithinBudget(value, cap.budget) {
			return ErrDenied
		}
	} else {
		operation, err := e.ExchangeOperation(id)
		if err != nil || operation.State != "CONFIRMED" || operation.ExternalID == "" || !e.automaticExchangeMatches(cap, operation, stage) {
			return ErrDenied
		}
		if stage == 3 {
			if !exchangeWithinBudget(cap.policy.MinimumReceive, value) {
				return ErrDenied
			}
		} else if !exchangeWithinBudget(value, cap.pendingAmount) {
			return ErrDenied
		}
	}
	cap.record.StageAmounts[stage-1] = value
	cap.budget, cap.pendingAmount, cap.pendingID = value, "", ""
	cap.preparedID, cap.preparedStage = "", 0
	cap.pendingStage, cap.nextStage = 0, stage+1
	if err := e.persist(); err != nil {
		return err
	}
	if stage == 5 {
		e.automaticSwap = nil
	}
	return nil
}

func (e *Engine) CancelAutomaticSwap(workflowID string) error {
	if e.automaticSwap == nil || e.automaticSwap.id != workflowID {
		return ErrDenied
	}
	delete(e.exchangeAuthorizations, e.automaticSwap.pendingID)
	e.automaticSwap, e.automaticDepositSigning, e.automaticPreparing = nil, nil, nil
	return nil
}

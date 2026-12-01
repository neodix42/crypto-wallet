package signer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/journal"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

// Pre-checkpoint builds retained no proof that a deposit was still unspent.
// A later original debit of this source coin under the same exchange credential
// makes adoption ambiguous, even if its result is still pending or unknown.
// Fresh account balances cannot prove that those are the original deposit funds.
func (e *Engine) legacyAutomaticDepositMayBeSpent(deposit journal.Operation, credential string) bool {
	_, source, err := e.exchangeAsset(deposit.Plan.Account.ID, deposit.Plan.Asset)
	if err != nil {
		return true
	}
	for _, original := range e.data.Exchange.Operations {
		if original.CredentialID != credential {
			continue
		}
		switch original.State {
		case "SUBMITTING", "PENDING", "UNKNOWN", "CONFIRMED":
		default:
			continue
		}
		if deposit.CreatedAt > 0 && original.CreatedAt > 0 && original.CreatedAt < deposit.CreatedAt {
			continue
		}
		account, lookupErr := e.account(original.AccountID)
		if lookupErr != nil || account.GroupIndex() != deposit.Plan.Account.GroupIndex() {
			continue
		}
		switch original.Kind {
		case "transfer":
			var transfer bybit.TransferRequest
			if strictjson.Decode([]byte(original.Payload), &transfer) != nil {
				return true
			}
			if transfer.Coin == source.Symbol && transfer.FromAccountType == "FUND" {
				return true
			}
		case "swap":
			var order bybit.SpotOrder
			if strictjson.Decode([]byte(original.Payload), &order) != nil {
				return true
			}
			base, quote, valid := bybit.SpotPair(order.Symbol)
			if !valid || order.Side == "Sell" && base == source.Symbol || order.Side == "Buy" && quote == source.Symbol {
				return true
			}
		case "withdraw":
			var withdrawal bybit.WithdrawalRequest
			if strictjson.Decode([]byte(original.Payload), &withdrawal) != nil || withdrawal.Coin == source.Symbol {
				return true
			}
		}
	}
	return false
}

// Called before every encrypted commit, including before releasing a payment
// or POST signature. Recovery metadata cannot trail a submitted original ID.
func (e *Engine) checkpointAutomaticSwap() {
	c := e.automaticSwap
	if c == nil || c.record == nil || e.data != c.owner || e.data.Exchange != c.exchange {
		return
	}
	r := c.record
	r.NextStage, r.PendingStage, r.PendingID, r.PendingAmount = c.nextStage, c.pendingStage, c.pendingID, c.pendingAmount
	r.PreparedStage, r.PreparedID, r.Budget = c.preparedStage, c.preparedID, c.budget
	if c.pendingStage >= 1 && c.pendingStage <= 5 {
		r.StageIDs[c.pendingStage-1] = c.pendingID
	}
	if c.preparedStage >= 1 && c.preparedStage <= 5 {
		r.StageIDs[c.preparedStage-1] = c.preparedID
	}
}

func (e *Engine) automaticOriginalDeposit(id string) (*journal.Operation, error) {
	if !e.canAuthorize() || e.data.Environment != "mainnet" {
		return nil, ErrDenied
	}
	for i := range e.data.Operations {
		o := &e.data.Operations[i]
		if o.Plan.ID != id {
			continue
		}
		if o.Signed == nil || o.Signed.Identity == "" || len(o.Signed.Bytes) == 0 || o.Digest != journal.Digest(o.Plan) {
			return nil, ErrDenied
		}
		switch o.State {
		case "SIGNED_NOT_SUBMITTED", "SUBMITTING", "SUBMITTED", "UNKNOWN", "CONFIRMED", "REORGED":
		default:
			return nil, ErrDenied
		}
		current, _, err := e.exchangeAsset(o.Plan.Account.ID, o.Plan.Asset)
		a, _ := json.Marshal(current)
		b, _ := json.Marshal(o.Plan.Account)
		if err != nil || string(a) != string(b) {
			return nil, ErrDenied
		}
		return o, nil
	}
	return nil, ErrDenied
}

func (e *Engine) SavedAutomaticSwaps() ([]vault.AutomaticSwapRecord, error) {
	if !e.canAuthorize() {
		return nil, ErrDenied
	}
	result := []vault.AutomaticSwapRecord{}
	if e.data.Exchange == nil {
		return result, nil
	}
	for _, r := range e.data.Exchange.AutomaticSwaps {
		copy := *r
		copy.DepositPlan.Payload = bytes.Clone(r.DepositPlan.Payload)
		copy.BalanceChecks = append([]vault.AutomaticBalanceCheck(nil), r.BalanceChecks...)
		copy.Beneficiary = nil // Private input is never a public recovery DTO.
		if !copy.Archived {
			e.normalizeUnsignedAutomaticStage(&copy)
		}
		result = append(result, copy)
	}
	return result, nil
}

// A provably unsigned stage cancelled during session recovery can be prepared
// afresh only after the new exact resume approval. Submitted originals retain
// their IDs for read-only reconciliation; they never acquire another POST grant.
func (e *Engine) normalizeUnsignedAutomaticStage(r *vault.AutomaticSwapRecord) string {
	stage, id := r.PendingStage, r.PendingID
	if id == "" {
		stage, id = r.PreparedStage, r.PreparedID
	}
	if stage < 2 || stage > 5 || id == "" || e.data.Exchange == nil {
		return ""
	}
	for _, o := range e.data.Exchange.Operations {
		if o.ID != id {
			continue
		}
		if o.State != "PREPARED" && o.State != "AUTHORIZED" && o.State != "CANCELLED" {
			return ""
		}
		r.StageIDs[stage-1] = ""
		r.PendingStage, r.PreparedStage = 0, 0
		r.PendingID, r.PreparedID, r.PendingAmount = "", "", ""
		return id
	}
	return ""
}

func (e *Engine) ResumeAutomaticSwap(id string) (AutomaticSwapGrant, error) {
	if !e.canAuthorize() || e.automaticSwap != nil || e.data.Exchange == nil || e.data.Exchange.Selected() != "bybit" {
		return AutomaticSwapGrant{}, ErrDenied
	}
	var record *vault.AutomaticSwapRecord
	for _, r := range e.data.Exchange.AutomaticSwaps {
		if r.ID == id {
			record = r
			break
		}
	}
	if record == nil || record.Archived || record.NextStage >= 6 {
		return AutomaticSwapGrant{}, ErrDenied
	}
	op, err := e.automaticOriginalDeposit(record.Policy.DepositID)
	if err != nil || op.Digest != record.DepositDigest {
		return AutomaticSwapGrant{}, ErrDenied
	}
	credential := e.data.Exchange.Credential("bybit")
	if credential == nil || credential.Endpoint != record.Endpoint || vault.ExchangeCredentialID(credential) != record.CredentialID {
		return AutomaticSwapGrant{}, ErrDenied
	}
	copy := *record
	unsigned := e.normalizeUnsignedAutomaticStage(&copy)
	// A saved pre-signing checkpoint cannot authorize another deposit.
	if copy.NextStage == 1 {
		copy.PendingStage, copy.PendingID, copy.PendingAmount = 1, copy.Policy.DepositID, copy.Budget
	}
	sourceJSON, _ := json.Marshal(copy.SourceAccount)
	targetJSON, _ := json.Marshal(copy.TargetAccount)
	c := &automaticSwapAuthorization{record: record, owner: e.data, exchange: e.data.Exchange, policy: copy.Policy, id: copy.ID, endpoint: copy.Endpoint, credential: copy.CredentialID, depositDigest: copy.DepositDigest, sourceAccount: copy.SourceAccount.ID, sourceAsset: copy.SourceAsset.ID, sourceCoin: copy.SourceAsset.Symbol, targetCoin: copy.TargetAsset.Symbol, sourceAddress: copy.SourceAccount.Address, sourceNetwork: copy.SourceAccount.Network, targetAddress: copy.TargetAccount.Address, targetNetwork: copy.TargetAccount.Network, sourceDescriptor: string(sourceJSON), targetDescriptor: string(targetJSON), sourceDefinition: copy.SourceAsset, targetDefinition: copy.TargetAsset, group: copy.SourceAccount.GroupIndex(), beneficiary: record.Beneficiary, budget: copy.Budget, pendingAmount: copy.PendingAmount, pendingID: copy.PendingID, preparedID: copy.PreparedID, preparedStage: copy.PreparedStage, nextStage: copy.NextStage, pendingStage: copy.PendingStage, expires: time.Now().Add(30 * time.Minute).Unix()}
	if copy.Policy.WithdrawalChain != "" && exchange.ValidateProviderRoute("bybit", copy.TargetAccount, copy.TargetAsset, copy.Policy.WithdrawalChain, copy.Policy.WithdrawalChainType, copy.Policy.WithdrawalContract) != nil {
		return AutomaticSwapGrant{}, ErrDenied
	}
	summary := fmt.Sprintf("Resume the saved Bybit workflow %s at stage %d.\nService endpoint: %s\nOriginal deposit: %s\nOriginal deposit transaction: %s\nSource wallet/network/address: %s / %s / %s\nWithdrawal wallet/network/address: %s / %s / %s\nExact assets: %s → %s\nSpot market and side: %s %s\nMaximum slippage: %s%%\nRemaining stage budget: %s\nMinimum net trade output: %s %s\nMaximum withdrawal fee: %s %s\nBybit withdrawal chain/type/contract: %s / %s / %s\nOriginal stage IDs: %v\n\nNo new deposit will be signed or sent. Reconcile original submitted requests before any later stage. Never replay a submitted POST or spend more than the verified original credited/fill proceeds and these saved bounds. Fresh authority expires in 30 minutes and ends on lock/restart.", copy.ID, copy.NextStage, copy.Endpoint, copy.Policy.DepositID, op.Signed.Identity, copy.SourceAccount.ID, copy.SourceAccount.Network, copy.SourceAccount.Address, copy.TargetAccount.ID, copy.TargetAccount.Network, copy.TargetAccount.Address, copy.SourceAsset.ID, copy.TargetAsset.ID, copy.Policy.Side, copy.Policy.Symbol, copy.Policy.Slippage, copy.Budget, copy.Policy.MinimumReceive, copy.TargetAsset.Symbol, copy.Policy.MaxWithdrawalFee, copy.TargetAsset.Symbol, copy.Policy.WithdrawalChain, copy.Policy.WithdrawalChainType, copy.Policy.WithdrawalContract, record.StageIDs)
	if copy.Policy.QuotePrice != "" {
		base, quote, _ := bybit.SpotPair(copy.Policy.Symbol)
		summary += fmt.Sprintf("\nOriginal quote price: %s %s per %s; the approved maximum slippage also bounds movement from this reference.\n", copy.Policy.QuotePrice, quote, base)
	}
	summary += exchangeBeneficiarySummary(record.Beneficiary)
	owner, generation := e.data, e.data.Generation
	if !e.UI.Confirm("Resume automatic Bybit swap", summary) || !e.canAuthorize() || e.data != owner || e.data.Generation != generation || e.data.Exchange != c.exchange {
		return AutomaticSwapGrant{}, ErrDenied
	}
	e.automaticSwap = c
	if !e.automaticSwapCurrent(c) {
		e.automaticSwap = nil
		return AutomaticSwapGrant{}, ErrDenied
	}
	if c.pendingStage > 1 {
		original, err := e.ExchangeOperation(c.pendingID)
		if err != nil || !e.automaticExchangeMatches(c, original, c.pendingStage) {
			e.automaticSwap = nil
			return AutomaticSwapGrant{}, ErrDenied
		}
		switch original.State {
		case "SUBMITTING", "PENDING", "UNKNOWN", "CONFIRMED":
		default:
			e.automaticSwap = nil
			return AutomaticSwapGrant{}, ErrDenied
		}
	}
	// CancelExchange commits before returning. Its commit must already contain
	// the normalized stage reference, including if the process ends before the
	// final resume checkpoint below.
	*record = copy
	if unsigned != "" {
		original, lookupErr := e.ExchangeOperation(unsigned)
		if lookupErr != nil {
			e.automaticSwap = nil
			return AutomaticSwapGrant{}, lookupErr
		}
		if original.State != "CANCELLED" {
			if err = e.CancelExchange(unsigned); err != nil {
				e.automaticSwap = nil
				return AutomaticSwapGrant{}, err
			}
		}
	}
	if err = e.persist(); err != nil {
		return AutomaticSwapGrant{}, err
	}
	return AutomaticSwapGrant{ID: c.id, ExpiresAt: c.expires}, nil
}

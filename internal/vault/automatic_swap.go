package vault

import (
	"bytes"
	"encoding/json"
	"math/big"

	"localwallet/internal/amount"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func automaticDecimal(value string, positive bool) bool {
	n, err := amount.Parse(value, 36)
	return len(value) <= 80 && err == nil && (!positive || n != "0")
}

func automaticAmountAtMost(value, budget string) bool {
	a, err := amount.Parse(value, 36)
	b, other := amount.Parse(budget, 36)
	if err != nil || other != nil {
		return false
	}
	x, _ := amount.Atomic(a)
	y, _ := amount.Atomic(b)
	return x.Cmp(y) <= 0
}

func sameAutomaticDescriptor(a, b model.Account) bool {
	// Hiding a wallet is presentation metadata; it must not make the saved
	// immutable recovery descriptor unreadable or change its address.
	a.Hidden, b.Hidden = false, false
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return bytes.Equal(x, y)
}

type AutomaticSwapPolicy struct {
	DepositID           string `json:"depositId"`
	TargetAccountID     string `json:"targetAccountId"`
	TargetAssetID       string `json:"targetAssetId"`
	WithdrawalChain     string `json:"withdrawalChain,omitempty"`
	WithdrawalChainType string `json:"withdrawalChainType,omitempty"`
	WithdrawalContract  string `json:"withdrawalContract,omitempty"`
	Symbol              string `json:"symbol"`
	Side                string `json:"side"`
	Slippage            string `json:"slippage"`
	QuotePrice          string `json:"quotePrice,omitempty"`
	MaxWithdrawalFee    string `json:"maxWithdrawalFee"`
	MinimumReceive      string `json:"minimumReceive"`
}

// A recovery record is encrypted metadata, never a persistent signing grant.
// Every new session must obtain fresh exact consent before progressing it.
type AutomaticSwapRecord struct {
	Archived      bool                    `json:"archived,omitempty"`
	BalanceChecks []AutomaticBalanceCheck `json:"balanceChecks,omitempty"`
	ID            string                  `json:"id"`
	Policy        AutomaticSwapPolicy     `json:"policy"`
	DepositPlan   model.Plan              `json:"depositPlan"`
	SourceAccount model.Account           `json:"sourceAccount"`
	TargetAccount model.Account           `json:"targetAccount"`
	SourceAsset   model.Asset             `json:"sourceAsset"`
	TargetAsset   model.Asset             `json:"targetAsset"`
	Endpoint      string                  `json:"endpoint"`
	CredentialID  string                  `json:"credentialId"`
	DepositDigest string                  `json:"depositDigest"`
	StageIDs      [5]string               `json:"stageIds"`
	StageAmounts  [5]string               `json:"stageAmounts"`
	NextStage     int                     `json:"nextStage"`
	PendingStage  int                     `json:"pendingStage"`
	PendingID     string                  `json:"pendingId,omitempty"`
	PendingAmount string                  `json:"pendingAmount,omitempty"`
	PreparedStage int                     `json:"preparedStage"`
	PreparedID    string                  `json:"preparedId,omitempty"`
	Budget        string                  `json:"budget"`
	Beneficiary   *bybit.UAEBeneficiary   `json:"beneficiary,omitempty"`
}

func (d *Data) validateAutomaticSwaps() error {
	if d.Exchange == nil {
		return nil
	}
	if len(d.Exchange.AutomaticSwaps) > 100 || len(d.Exchange.AutomaticSwaps) > 0 && d.Environment != "mainnet" {
		return ErrFormat
	}
	seen, deposits := map[string]bool{}, map[string]bool{}
	accounts := map[string]model.Account{}
	for _, a := range d.Accounts {
		accounts[a.ID] = a
	}
	payments := map[string]journal.Operation{}
	for _, o := range d.Operations {
		payments[o.Plan.ID] = o
	}
	operations := map[string]ExchangeOperation{}
	for _, o := range d.Exchange.Operations {
		operations[o.ID] = o
	}
	for _, r := range d.Exchange.AutomaticSwaps {
		if r == nil || !exchangeHex(r.ID, 32) || seen[r.ID] || deposits[r.Policy.DepositID] || r.Policy.DepositID == "" || r.Policy.DepositID != r.DepositPlan.ID || r.DepositDigest != journal.Digest(r.DepositPlan) || r.SourceAccount.ID != r.DepositPlan.Account.ID || r.SourceAsset.ID != r.DepositPlan.Asset || r.TargetAccount.ID != r.Policy.TargetAccountID || r.TargetAsset.ID != r.Policy.TargetAssetID || r.SourceAccount.GroupIndex() != r.TargetAccount.GroupIndex() || !exchangeHex(r.CredentialID, 64) || bybit.ValidateEndpoint(r.Endpoint) != nil || r.NextStage < 1 || r.NextStage > 6 || r.PendingStage != 0 && r.PendingStage != r.NextStage || r.PreparedStage != 0 && r.PreparedStage != r.NextStage || (r.PendingStage == 0) != (r.PendingID == "") || (r.PreparedStage == 0) != (r.PreparedID == "") || !exchangeText(r.Budget, 80, false) || len(r.PendingAmount) > 80 || r.StageIDs[0] != r.Policy.DepositID {
			return ErrFormat
		}
		original, found := payments[r.Policy.DepositID]
		originalPlan, _ := json.Marshal(original.Plan)
		savedPlan, _ := json.Marshal(r.DepositPlan)
		if !found || !bytes.Equal(originalPlan, savedPlan) || original.Digest != r.DepositDigest || !sameAutomaticDescriptor(accounts[r.SourceAccount.ID], r.SourceAccount) || !sameAutomaticDescriptor(accounts[r.TargetAccount.ID], r.TargetAccount) || !sameAutomaticDescriptor(r.SourceAccount, r.DepositPlan.Account) || r.SourceAsset.Decimals > 36 || r.TargetAsset.Decimals > 36 || r.SourceAsset.ID == r.TargetAsset.ID || !automaticDecimal(r.Budget, true) || !automaticDecimal(r.Policy.MinimumReceive, true) || !automaticDecimal(r.Policy.MaxWithdrawalFee, false) || !exchangeText(r.Policy.WithdrawalChain, 80, true) || !exchangeText(r.Policy.WithdrawalChainType, 80, true) || !exchangeText(r.Policy.WithdrawalContract, 256, true) {
			return ErrFormat
		}
		if r.NextStage > 1 {
			last := r.StageAmounts[r.NextStage-2]
			if !automaticAmountAtMost(r.Budget, last) || !automaticAmountAtMost(last, r.Budget) {
				return ErrFormat
			}
		} else {
			deposit, err := amount.Format(r.DepositPlan.Amount, r.SourceAsset.Decimals)
			if err != nil || !automaticAmountAtMost(r.Budget, deposit) || !automaticAmountAtMost(deposit, r.Budget) {
				return ErrFormat
			}
		}
		base, quote, pair := bybit.SpotPair(r.Policy.Symbol)
		if !pair || !ValidAutomaticQuotePrice(r.Policy.QuotePrice) || r.Policy.Side != "Buy" && r.Policy.Side != "Sell" || r.Policy.Side == "Buy" && (r.SourceAsset.Symbol != quote || r.TargetAsset.Symbol != base) || r.Policy.Side == "Sell" && (r.SourceAsset.Symbol != base || r.TargetAsset.Symbol != quote) {
			return ErrFormat
		}
		slip, err := amount.Parse(r.Policy.Slippage, 2)
		if err != nil {
			return ErrFormat
		}
		bps, err := amount.Atomic(slip)
		if err != nil || bps.Sign() <= 0 || bps.Cmp(big.NewInt(100)) > 0 {
			return ErrFormat
		}
		if r.PendingStage > 5 || r.PreparedStage > 5 || r.PendingStage == 0 && r.PendingAmount != "" || r.PendingStage != 0 && r.PendingStage != 3 && !automaticDecimal(r.PendingAmount, true) || r.PendingStage == 3 && r.PendingAmount != "" {
			return ErrFormat
		}
		if r.PendingAmount != "" && !automaticAmountAtMost(r.PendingAmount, r.Budget) {
			return ErrFormat
		}
		if r.PendingStage > 0 && r.StageIDs[r.PendingStage-1] != r.PendingID || r.PreparedStage > 0 && r.StageIDs[r.PreparedStage-1] != r.PreparedID {
			return ErrFormat
		}
		if r.Beneficiary != nil && bybit.ValidateUAEBeneficiary(*r.Beneficiary) != nil {
			return ErrFormat
		}
		if len(r.BalanceChecks) > 4 {
			return ErrFormat
		}
		balanceStages := map[int]bool{}
		for _, check := range r.BalanceChecks {
			coin := r.SourceAsset.Symbol
			if check.Stage >= 4 {
				coin = r.TargetAsset.Symbol
			}
			if !ValidAutomaticBalanceCheck(check) || balanceStages[check.Stage] || check.Stage > r.NextStage || check.Coin != coin || check.Stage == 1 && check.OperationID != r.Policy.DepositID {
				return ErrFormat
			}
			balanceStages[check.Stage] = true
		}
		for i, id := range r.StageIDs {
			if i > 0 && id != "" && !exchangeHex(id, 32) || len(r.StageAmounts[i]) > 80 {
				return ErrFormat
			}
			if i < r.NextStage-1 && (id == "" || !automaticDecimal(r.StageAmounts[i], true)) || i >= r.NextStage-1 && r.StageAmounts[i] != "" || i+1 > r.NextStage && id != "" {
				return ErrFormat
			}
			if i > 0 && id != "" {
				o, exists := operations[id]
				kind := map[int]string{1: "transfer", 2: "swap", 3: "transfer", 4: "withdraw"}[i]
				if !exists || o.Endpoint != r.Endpoint || o.CredentialID != r.CredentialID || o.Kind != kind || o.ReceivingAsset != nil {
					return ErrFormat
				}
			}
			if i == 1 && r.NextStage > 2 || i >= 3 && r.NextStage > i+1 {
				if !automaticAmountAtMost(r.StageAmounts[i], r.StageAmounts[i-1]) {
					return ErrFormat
				}
			}
			if i == 2 && r.NextStage > 3 && !automaticAmountAtMost(r.Policy.MinimumReceive, r.StageAmounts[i]) {
				return ErrFormat
			}
		}
		seen[r.ID], deposits[r.Policy.DepositID] = true, true
	}
	return nil
}

// Older workflows have no captured price. A new reference is a positive exact
// decimal, in quote currency per base coin, and stays in the approved policy.
func ValidAutomaticQuotePrice(value string) bool {
	return value == "" || automaticDecimal(value, true)
}

package vault

import (
	"encoding/json"
	"localwallet/internal/amount"
	"localwallet/internal/intents"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

type IntentsSwap struct {
	Binding        intents.Binding `json:"binding"`
	ProviderStatus string          `json:"providerStatus,omitempty"`
	State          string          `json:"state"`
	DeliveryHash   string          `json:"deliveryHash,omitempty"`
	RefundHash     string          `json:"refundHash,omitempty"`
	Receipt        *model.Receipt  `json:"receipt,omitempty"`
	UpdatedAt      int64           `json:"updatedAt,omitempty"`
}

func (d *Data) validateIntents() error {
	if len(d.Intents) > 1000 {
		return ErrFormat
	}
	operations := map[string]journal.Operation{}
	for _, op := range d.Operations {
		operations[op.Plan.ID] = op
	}
	accounts := map[string]model.Account{}
	for _, a := range d.Accounts {
		accounts[a.ID] = a
	}
	seen := map[string]bool{}
	payments := map[string]bool{}
	for _, swap := range d.Intents {
		b := swap.Binding
		op, found := operations[b.PaymentID]
		if !found || seen[b.ID] || payments[b.PaymentID] || !b.MatchesPlan(op.Plan) || !sameAutomaticDescriptor(accounts[b.Source.ID], b.Source) || !sameAutomaticDescriptor(accounts[b.Target.ID], b.Target) || len(swap.ProviderStatus) > 64 || len(swap.DeliveryHash) > 256 || len(swap.RefundHash) > 256 {
			return ErrFormat
		}
		seen[b.ID] = true
		payments[b.PaymentID] = true
		if swap.State == "CONFIRMED" || swap.State == "REFUNDED" {
			if swap.Receipt == nil {
				return ErrFormat
			}
			var raw map[string]json.RawMessage
			var quote map[string]json.RawMessage
			if json.Unmarshal(b.Quote, &raw) != nil || json.Unmarshal(raw["quote"], &quote) != nil {
				return ErrFormat
			}
			minimum := ""
			account, asset, hash := b.Target, b.TargetAsset, swap.DeliveryHash
			if swap.State == "CONFIRMED" {
				if json.Unmarshal(quote["minAmountOut"], &minimum) != nil {
					return ErrFormat
				}
			} else {
				account, asset, hash, minimum = b.Source, b.SourceAsset, swap.RefundHash, b.Request.Amount
				var feeText string
				if value, ok := quote["refundFee"]; ok && json.Unmarshal(value, &feeText) != nil {
					return ErrFormat
				}
				if feeText != "" {
					input, e := amount.Atomic(minimum)
					fee, other := amount.Atomic(feeText)
					if e != nil || other != nil || input.Cmp(fee) <= 0 {
						return ErrFormat
					}
					minimum = input.Sub(input, fee).String()
				}
			}
			if !intents.ReceiptMatches(*swap.Receipt, hash, account, asset, minimum, b.CreatedAt) {
				return ErrFormat
			}
		}
		switch swap.State {
		case "PREPARED", "SOURCE_PENDING", "WAITING", "PROCESSING", "INCOMPLETE", "PROVIDER_SUCCESS", "PROVIDER_REFUNDED", "CONFIRMED", "REFUNDED", "FAILED", "UNKNOWN":
		default:
			return ErrFormat
		}
	}
	return nil
}

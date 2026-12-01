package signer

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/intents"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/intents/routes"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func (e *Engine) intentsAsset(accountID, assetID string) (model.Account, model.Asset, error) {
	a, err := e.account(accountID)
	if err != nil || a.Hidden {
		return model.Account{}, model.Asset{}, ErrDenied
	}
	adapter, err := e.adapter(a.Network)
	if err != nil {
		return a, model.Asset{}, ErrDenied
	}
	for _, n := range adapter.Networks() {
		if n.ID == a.Network && !n.Testnet {
			for _, asset := range n.Assets {
				if asset.ID == assetID {
					return a, asset, nil
				}
			}
		}
	}
	return a, model.Asset{}, ErrDenied
}

func (e *Engine) intentsClock() time.Time {
	if e.intentsNow != nil {
		return e.intentsNow()
	}
	return time.Now()
}
func (e *Engine) checkedIntentsBinding(b intents.Binding, p model.Plan, fresh bool) (oneclick.QuoteResponse, error) {
	verify := oneclick.VerifyQuote
	if e.intentsVerify != nil {
		verify = e.intentsVerify
	}
	q, err := verify(b.Quote)
	if err != nil || !b.MatchesPlan(p) || q.QuoteRequest != b.Request || q.QuoteRequest.Dry || !intents.FundingAddressMatches(p.Account.Network, q.Quote.DepositAddress, p.Recipient) || q.Quote.DepositMemo != p.Memo || q.Quote.AmountIn != p.Amount || intents.QuoteExpiry(q) != b.ExpiresAt {
		return q, ErrDenied
	}
	source, input, err := e.intentsAsset(b.Source.ID, b.SourceAsset.ID)
	if err != nil || input != b.SourceAsset {
		return q, ErrDenied
	}
	target, output, err := e.intentsAsset(b.Target.ID, b.TargetAsset.ID)
	if err != nil || output != b.TargetAsset || source.Address != b.Source.Address || target.Address != b.Target.Address || source.Network != b.Source.Network || target.Network != b.Target.Network {
		return q, ErrDenied
	}
	catalogue := []oneclick.Token{b.OriginToken, b.DestinationToken}
	from := routes.Resolve(source.Network, input, catalogue)
	to := routes.Resolve(target.Network, output, catalogue)
	if routes.ValidatePair(from, to) != nil || from.Token.AssetID != b.Request.OriginAsset || to.Token.AssetID != b.Request.DestinationAsset || routes.ValidateFunding(from, p.Recipient, p.Memo) != nil {
		return q, ErrDenied
	}
	adapter, err := e.adapter(source.Network)
	if err != nil || adapter.ValidateAddress(source.Network, p.Recipient) != nil {
		return q, ErrDenied
	}
	if fresh {
		now := e.intentsClock()
		stamp, err := time.Parse(time.RFC3339Nano, q.Timestamp)
		if err != nil || stamp.Before(now.Add(-5*time.Minute)) || stamp.After(now.Add(time.Minute)) || !time.Unix(b.ExpiresAt, 0).After(now.Add(intents.FundingMargin(source.Network))) {
			return q, ErrDenied
		}
	}
	return q, nil
}

// PrepareIntents commits the quote binding and reserved payment in the SAME
// encrypted generation. No crash can expose an unbound signable deposit.
func (e *Engine) PrepareIntents(p model.Plan, b intents.Binding) error {
	if !e.canAuthorize() || e.Environment != "mainnet" || len(e.data.Intents) >= 1000 {
		return ErrDenied
	}
	if _, err := e.checkedIntentsBinding(b, p, true); err != nil {
		return err
	}
	for _, old := range e.data.Intents {
		if old.Binding.ID == b.ID || old.Binding.PaymentID == b.PaymentID || old.Binding.QuoteDigest == b.QuoteDigest {
			return ErrDenied
		}
	}
	record := vault.IntentsSwap{Binding: b, State: "PREPARED", UpdatedAt: e.intentsClock().Unix()}
	return e.prepareWithIntents(p, &record)
}

func (e *Engine) IntentsSwaps() ([]vault.IntentsSwap, error) {
	if e.data == nil {
		return nil, ErrDenied
	}
	raw, err := json.Marshal(e.data.Intents)
	if err != nil {
		return nil, ErrDenied
	}
	out := []vault.IntentsSwap{}
	if json.Unmarshal(raw, &out) != nil {
		return nil, ErrDenied
	}
	return out, nil
}

type IntentsSwapPage struct {
	Swaps      []vault.IntentsSwap `json:"swaps"`
	NextCursor string              `json:"nextCursor"`
}

func (e *Engine) IntentsPage(cursor string) (IntentsSwapPage, error) {
	result := IntentsSwapPage{Swaps: []vault.IntentsSwap{}}
	if e.data == nil {
		return result, ErrDenied
	}
	offset := 0
	if cursor != "" {
		var err error
		offset, err = strconv.Atoi(cursor)
		if err != nil || strconv.Itoa(offset) != cursor || offset < 0 || offset > len(e.data.Intents) {
			return result, ErrDenied
		}
	}
	for offset < len(e.data.Intents) && len(result.Swaps) < 4 {
		candidate := append(result.Swaps, e.data.Intents[offset])
		raw, err := json.Marshal(candidate)
		if err != nil {
			return result, ErrDenied
		}
		if len(raw) > 512<<10 {
			if len(result.Swaps) == 0 {
				return result, ErrDenied
			}
			break
		}
		result.Swaps = candidate
		offset++
	}
	if offset < len(e.data.Intents) {
		result.NextCursor = strconv.Itoa(offset)
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return result, err
	}
	var clone IntentsSwapPage
	if json.Unmarshal(raw, &clone) != nil {
		return result, ErrDenied
	}
	return clone, nil
}

func (e *Engine) intentsSigning(id string) (*vault.IntentsSwap, oneclick.QuoteResponse, error) {
	if e.data == nil {
		return nil, oneclick.QuoteResponse{}, ErrDenied
	}
	for i := range e.data.Intents {
		record := &e.data.Intents[i]
		if record.Binding.PaymentID != id {
			continue
		}
		for _, op := range e.data.Operations {
			if op.Plan.ID == id {
				q, err := e.checkedIntentsBinding(record.Binding, op.Plan, true)
				return record, q, err
			}
		}
		return nil, oneclick.QuoteResponse{}, ErrDenied
	}
	return nil, oneclick.QuoteResponse{}, nil
}

func intentsApproval(record *vault.IntentsSwap, q oneclick.QuoteResponse) string {
	b := record.Binding
	expected, _ := amount.Format(q.Quote.AmountOut, b.TargetAsset.Decimals)
	minimum, _ := amount.Format(q.Quote.MinAmountOut, b.TargetAsset.Decimals)
	slippage, _ := amount.Format(strconv.Itoa(b.Request.SlippageTolerance), 2)
	return fmt.Sprintf("\nNEAR Intents public 1Click wallet swap\nPaying wallet: %s / %s\nReceiving wallet: %s / %s\nExact provider assets: %s → %s\nExpected received: %s %s\nMinimum received: %s %s\nMaximum slippage: %s%%\nOwned destination: %s\nOwned origin-chain refund: %s\nOriginal quote expires (UTC): %s\nSigned source refund fee: %s atomic units\nSigned destination withdrawal fee: %s atomic units\nNo app fee or partner credential. The service may include protocol, solver, bridge and unauthenticated infrastructure costs in this quote. Cross-chain execution can fail or refund less due to costs; the originating address is public. The source payment is irreversible and is not proof of destination delivery.\nDeveloper/provider terms: https://docs.near-intents.org/security-compliance/terms-of-service\n", b.Source.ID, b.Source.Network, b.Target.ID, b.Target.Network, b.Request.OriginAsset, b.Request.DestinationAsset, expected, b.TargetAsset.Symbol, minimum, b.TargetAsset.Symbol, slippage, b.Target.Address, b.Source.Address, time.Unix(b.ExpiresAt, 0).UTC().Format(time.RFC3339), q.Quote.RefundFee, q.Quote.WithdrawFee)
}

func (e *Engine) ObserveIntents(id, state, provider, deliveryHash, refundHash string, receipt *model.Receipt) error {
	if e.data == nil || len(provider) > 64 || len(deliveryHash) > 256 || len(refundHash) > 256 {
		return ErrDenied
	}
	switch state {
	case "SOURCE_PENDING", "WAITING", "PROCESSING", "INCOMPLETE", "PROVIDER_SUCCESS", "PROVIDER_REFUNDED", "CONFIRMED", "REFUNDED", "FAILED", "UNKNOWN":
	default:
		return ErrDenied
	}
	for i := range e.data.Intents {
		r := &e.data.Intents[i]
		if r.Binding.ID != id {
			continue
		}
		if r.State == "CONFIRMED" || r.State == "REFUNDED" {
			return nil
		}
		if state == "CONFIRMED" || state == "REFUNDED" {
			verify := oneclick.VerifyQuote
			if e.intentsVerify != nil {
				verify = e.intentsVerify
			}
			q, err := verify(r.Binding.Quote)
			if err != nil || receipt == nil {
				return ErrDenied
			}
			a, asset, hash, minimum := r.Binding.Target, r.Binding.TargetAsset, deliveryHash, q.Quote.MinAmountOut
			if state == "REFUNDED" {
				a, asset, hash, minimum = r.Binding.Source, r.Binding.SourceAsset, refundHash, q.Quote.AmountIn
				if q.Quote.RefundFee != "" {
					input, _ := amount.Atomic(minimum)
					fee, err := amount.Atomic(q.Quote.RefundFee)
					if err != nil || input.Cmp(fee) <= 0 {
						return ErrDenied
					}
					minimum = input.Sub(input, fee).String()
				}
			}
			if !intents.ReceiptMatches(*receipt, hash, a, asset, minimum, r.Binding.CreatedAt) {
				return ErrDenied
			}
		}
		r.State, r.ProviderStatus, r.DeliveryHash, r.RefundHash, r.Receipt, r.UpdatedAt = state, provider, deliveryHash, refundHash, receipt, e.intentsClock().Unix()
		return e.persist()
	}
	return ErrDenied
}

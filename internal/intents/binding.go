// Package intents defines immutable wallet funding policy for public 1Click swaps.
package intents

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math/big"
	"time"

	"localwallet/internal/intents/oneclick"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

var ErrBinding = errors.New("1Click quote does not match the original wallet payment")

// Binding is static transaction evidence, retained encrypted with the original
// payment. Mutable API responses and token/price caches are never saved here.
type Binding struct {
	ID               string                `json:"id"`
	PaymentID        string                `json:"paymentId"`
	Source           model.Account         `json:"source"`
	Target           model.Account         `json:"target"`
	SourceAsset      model.Asset           `json:"sourceAsset"`
	TargetAsset      model.Asset           `json:"targetAsset"`
	OriginToken      oneclick.Token        `json:"originToken"`
	DestinationToken oneclick.Token        `json:"destinationToken"`
	Request          oneclick.QuoteRequest `json:"request"`
	Quote            []byte                `json:"quote"`
	QuoteDigest      string                `json:"quoteDigest"`
	PlanDigest       string                `json:"planDigest"`
	CreatedAt        int64                 `json:"createdAt"`
	ExpiresAt        int64                 `json:"expiresAt"`
}

func Digest(raw []byte) string { sum := sha256.Sum256(raw); return hex.EncodeToString(sum[:]) }

func (b Binding) MatchesPlan(p model.Plan) bool {
	x, _ := json.Marshal(b.Source)
	y, _ := json.Marshal(p.Account)
	return b.ID != "" && len(b.ID) <= 128 && b.PaymentID != "" && b.PaymentID == p.ID && bytes.Equal(x, y) && b.SourceAsset.ID == p.Asset && b.PlanDigest == journal.Digest(p) && b.QuoteDigest == Digest(b.Quote) && len(b.Quote) > 0 && len(b.Quote) <= 128<<10 && !b.Request.Dry && b.Request.Amount == p.Amount && b.Request.RefundTo == b.Source.Address && b.Request.Recipient == b.Target.Address && b.SourceAsset.Decimals <= 36 && b.TargetAsset.Decimals <= 36 && b.CreatedAt > 0 && b.ExpiresAt > b.CreatedAt
}

func FundingMargin(network string) time.Duration {
	if network == "bitcoin-mainnet" {
		return 45 * time.Minute
	}
	return 5 * time.Minute
}

func QuoteExpiry(q oneclick.QuoteResponse) int64 {
	var expiry int64
	for _, value := range []string{q.QuoteRequest.Deadline, q.Quote.Deadline, q.Quote.TimeWhenInactive} {
		if value == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, value)
		if err != nil {
			return 0
		}
		if expiry == 0 || t.Unix() < expiry {
			expiry = t.Unix()
		}
	}
	return expiry
}

// Exact totals use integer atomic units; formatted provider strings never
// authorize a spend or establish a payout.
func AtLeast(value, minimum string) bool {
	x, ok := new(big.Int).SetString(value, 10)
	y, other := new(big.Int).SetString(minimum, 10)
	return ok && other && x.Sign() >= 0 && y.Sign() >= 0 && x.Cmp(y) >= 0
}

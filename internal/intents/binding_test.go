package intents

import (
	"strings"
	"testing"
	"time"

	"localwallet/internal/intents/oneclick"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func bindingFixture() (Binding, model.Plan) {
	source := model.Account{ID: "owned-source", Network: "ethereum-mainnet", Profile: "bip44", Address: "0x0000000000000000000000000000000000000001"}
	target := model.Account{ID: "owned-target", Network: "base-mainnet", Address: "0x0000000000000000000000000000000000000002"}
	p := model.Plan{ID: "evm:canonical-payment-id", Account: source, Asset: "ethereum-mainnet:native", Recipient: "0x0000000000000000000000000000000000000003", Amount: "10000000000000000", MaxFee: "42000000000000", FeeAsset: "ethereum-mainnet:native", Nonce: "7", Expires: 1900000000, Payload: []byte(`{"chainId":1,"nonce":7}`)}
	raw := []byte(`{"quote":"immutable"}`)
	b := Binding{ID: strings.Repeat("a", 32), PaymentID: p.ID, Source: source, Target: target, SourceAsset: model.Asset{ID: p.Asset, Symbol: "ETH", Decimals: 18}, TargetAsset: model.Asset{ID: "base-mainnet:USDC", Symbol: "USDC", Decimals: 6}, Request: oneclick.QuoteRequest{Amount: p.Amount, RefundTo: source.Address, Recipient: target.Address}, Quote: raw, QuoteDigest: "c77aeb8802ba3aa8d87263c67d7bb9dcfd8638d5eb41c95f139494087ea8e108", PlanDigest: journal.Digest(p), CreatedAt: 1800000000, ExpiresAt: 1800007200}
	return b, p
}

// This boundary links an already authenticated quote to the original plan. The
// signer independently verifies its signature, current ownership and route.
func TestBindingRejectsDetachedOriginalPaymentAndChangedFeeBudget(t *testing.T) {
	b, p := bindingFixture()
	if Digest(b.Quote) != b.QuoteDigest || !b.MatchesPlan(p) || b.ID == b.PaymentID {
		t.Fatal("immutable quote did not link its distinct workflow and canonical payment IDs")
	}
	for _, tc := range []struct {
		name string
		edit func(*Binding, *model.Plan)
	}{
		{"workflow-id-used-as-plan-id", func(b *Binding, p *model.Plan) { p.ID = b.ID }},
		{"unlinked-payment", func(b *Binding, _ *model.Plan) { b.PaymentID = "another-original" }},
		{"missing-workflow-id", func(b *Binding, _ *model.Plan) { b.ID = "" }},
		{"oversized-workflow-id", func(b *Binding, _ *model.Plan) { b.ID = strings.Repeat("a", 129) }},
		{"missing-payment-id", func(b *Binding, _ *model.Plan) { b.PaymentID = "" }},
		{"changed-account", func(_ *Binding, p *model.Plan) { p.Account.Index++ }},
		{"changed-profile", func(_ *Binding, p *model.Plan) { p.Account.Profile = "foreign" }},
		{"changed-fee-budget", func(_ *Binding, p *model.Plan) { p.MaxFee = "42000000000001" }},
		{"changed-fee-asset", func(_ *Binding, p *model.Plan) { p.FeeAsset = "base-mainnet:native" }},
		{"changed-source-asset", func(b *Binding, _ *model.Plan) { b.SourceAsset.ID = "ethereum-mainnet:USDC" }},
		{"changed-payment-destination", func(_ *Binding, p *model.Plan) { p.Recipient = "0x0000000000000000000000000000000000000004" }},
		{"changed-nonce", func(_ *Binding, p *model.Plan) { p.Nonce = "8" }},
		{"changed-message", func(_ *Binding, p *model.Plan) { p.Memo = "different-deposit" }},
		{"changed-payment-bytes", func(_ *Binding, p *model.Plan) { p.Payload = []byte(`{"chainId":42161}`) }},
		{"changed-raw-quote", func(b *Binding, _ *model.Plan) { b.Quote = append(b.Quote, ' ') }},
		{"missing-quote", func(b *Binding, _ *model.Plan) { b.Quote = nil; b.QuoteDigest = Digest(nil) }},
		{"unbounded-quote", func(b *Binding, _ *model.Plan) {
			b.Quote = []byte(strings.Repeat("x", (128<<10)+1))
			b.QuoteDigest = Digest(b.Quote)
		}},
		{"dry-quote-replay", func(b *Binding, _ *model.Plan) { b.Request.Dry = true }},
		{"changed-input", func(b *Binding, _ *model.Plan) { b.Request.Amount = "9999999999999999" }},
		{"changed-refund", func(b *Binding, _ *model.Plan) { b.Request.RefundTo = b.Target.Address }},
		{"changed-owned-destination", func(b *Binding, _ *model.Plan) { b.Request.Recipient = b.Source.Address }},
		{"unbounded-source-precision", func(b *Binding, _ *model.Plan) { b.SourceAsset.Decimals = 37 }},
		{"unbounded-target-precision", func(b *Binding, _ *model.Plan) { b.TargetAsset.Decimals = 37 }},
		{"missing-creation-time", func(b *Binding, _ *model.Plan) { b.CreatedAt = 0 }},
		{"no-funding-validity", func(b *Binding, _ *model.Plan) { b.ExpiresAt = b.CreatedAt }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, p := bindingFixture()
			tc.edit(&b, &p)
			if b.MatchesPlan(p) {
				t.Fatal("altered original payment or quote retained its binding")
			}
		})
	}
}

func TestFundingValidityUsesEarliestSignedDeadlineAndChainMargin(t *testing.T) {
	q := oneclick.QuoteResponse{QuoteRequest: oneclick.QuoteRequest{Deadline: "2030-01-01T02:00:00Z"}, Quote: oneclick.Quote{Deadline: "2030-01-01T01:00:00Z", TimeWhenInactive: "2030-01-01T00:30:00Z"}}
	deadline, _ := time.Parse(time.RFC3339, q.Quote.TimeWhenInactive)
	if QuoteExpiry(q) != deadline.Unix() {
		t.Fatal("funding outlived the earliest signed deposit expiration")
	}
	q.Quote.TimeWhenInactive = ""
	deadline, _ = time.Parse(time.RFC3339, q.Quote.Deadline)
	if QuoteExpiry(q) != deadline.Unix() {
		t.Fatal("deposit-address deadline did not constrain funding")
	}
	q.Quote.Deadline = ""
	deadline, _ = time.Parse(time.RFC3339, q.QuoteRequest.Deadline)
	if QuoteExpiry(q) != deadline.Unix() {
		t.Fatal("original requested refund deadline did not constrain funding")
	}
	q.Quote.Deadline = "not-a-time"
	if QuoteExpiry(q) != 0 || QuoteExpiry(oneclick.QuoteResponse{}) != 0 {
		t.Fatal("missing or malformed expiry granted a funding window")
	}
	if FundingMargin("bitcoin-mainnet") != 45*time.Minute {
		t.Fatal("Bitcoin funding lost its confirmation margin")
	}
	for _, network := range []string{"ethereum-mainnet", "ton-mainnet", "near-mainnet", "arbitrum-mainnet", "aptos-mainnet"} {
		if FundingMargin(network) != 5*time.Minute {
			t.Fatal("funding lost its minimum confirmation margin", network)
		}
	}
}

func TestAtomicMinimumComparisonDoesNotUseFloatRounding(t *testing.T) {
	for _, tc := range []struct {
		value, minimum string
		want           bool
	}{
		{"9007199254740993", "9007199254740992", true},
		{"9007199254740992", "9007199254740993", false},
		{"1", "1", true}, {"0", "0", true}, {"-1", "0", false},
		{"0", "-1", false}, {"1.0", "1", false}, {"1", "", false},
	} {
		if AtLeast(tc.value, tc.minimum) != tc.want {
			t.Fatal("atomic comparison changed an exact integer minimum", tc)
		}
	}
}

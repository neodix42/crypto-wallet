package vault

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/derivation"
	"localwallet/internal/intents"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

// Manager cryptography is tested independently by the signer/client tests.
// This fixture exercises format consistency and exact encrypted recovery data.
func intentsVaultFixture(t *testing.T) *Data {
	t.Helper()
	d := synthetic()
	d.Environment = "mainnet"
	seed, e := derivation.Seed(d.Entropy, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(seed)
	source, e := evm.New().Derive(seed, 0, "ethereum-mainnet")
	if e != nil {
		t.Fatal(e)
	}
	target, e := evm.New().Derive(seed, 0, "base-mainnet")
	if e != nil {
		t.Fatal(e)
	}
	d.Accounts = []model.Account{source, target}
	input := model.Asset{ID: "ethereum-mainnet:native", Symbol: "ETH", Decimals: 18}
	output := model.Asset{ID: evm.BaseUSDCAsset, Symbol: "USDC", Decimals: 6, Contract: evm.BaseUSDCContract}
	now := time.Now().UTC().Truncate(time.Second)
	p := model.Plan{ID: "public-intents-payment", Account: source, Asset: input.ID, Amount: "10000000000000000", Recipient: "0x1111111111111111111111111111111111111111", MaxFee: "1000000000000", FeeAsset: input.ID, Nonce: "7", Expires: now.Add(time.Minute).Unix(), Payload: json.RawMessage(`{}`)}
	r := oneclick.QuoteRequest{Dry: false, SwapType: "EXACT_INPUT", SlippageTolerance: 50, OriginAsset: "nep141:eth.omft.near", DepositType: "ORIGIN_CHAIN", DestinationAsset: "nep141:base-0x833589fcd6edb6e08f4c7c32d4f71b54bda02913.omft.near", Amount: p.Amount, RefundTo: source.Address, RefundType: "ORIGIN_CHAIN", Recipient: target.Address, RecipientType: "DESTINATION_CHAIN", Deadline: now.Add(time.Hour).Format(time.RFC3339Nano), Confidentiality: "public", DepositMode: "SIMPLE"}
	q := oneclick.QuoteResponse{CorrelationID: "public-vault-fixture", Timestamp: now.Format(time.RFC3339Nano), Signature: "PUBLIC-TEST-ONLY-static-evidence", QuoteRequest: r, Quote: oneclick.Quote{AmountIn: p.Amount, MinAmountIn: p.Amount, AmountOut: "2500000", MinAmountOut: "2487500", DepositAddress: p.Recipient, Deadline: now.Add(72 * time.Hour).Format(time.RFC3339Nano), RefundFee: "1000", WithdrawFee: "10000"}}
	raw, _ := json.Marshal(q)
	b := intents.Binding{ID: p.ID, PaymentID: p.ID, Source: source, Target: target, SourceAsset: input, TargetAsset: output, OriginToken: oneclick.Token{AssetID: r.OriginAsset, Blockchain: "eth", Symbol: "ETH", Decimals: 18}, DestinationToken: oneclick.Token{AssetID: r.DestinationAsset, Blockchain: "base", Symbol: "USDC", Decimals: 6, ContractAddress: evm.BaseUSDCContract}, Request: r, Quote: raw, QuoteDigest: intents.Digest(raw), PlanDigest: journal.Digest(p), CreatedAt: now.Unix(), ExpiresAt: intents.QuoteExpiry(q)}
	d.Operations = []journal.Operation{{Plan: p, Digest: journal.Digest(p), State: "PREPARED", CreatedAt: now.Unix()}}
	d.Intents = []IntentsSwap{{Binding: b, State: "PREPARED", UpdatedAt: now.Unix()}}
	if e = d.Validate(); e != nil {
		t.Fatal("invalid vault fixture", e)
	}
	return d
}

func TestIntentsEncryptedRoundtripRetainsOriginalBindingAndRecoveryEvidence(t *testing.T) {
	d := intentsVaultFixture(t)
	defer d.Destroy()
	raw, e := d.Encode()
	if e != nil {
		t.Fatal(e)
	}
	defer clear(raw)
	sealed, e := Seal(raw, testPassword, testParams)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(sealed, d.Intents[0].Binding.Quote) || bytes.Contains(sealed, []byte(d.Intents[0].Binding.Request.RefundTo)) {
		t.Fatal("private transaction association appeared outside encryption")
	}
	opened, e := Open(sealed, testPassword)
	if e != nil {
		t.Fatal(e)
	}
	defer clear(opened)
	restored, e := Decode(opened)
	if e != nil {
		t.Fatal(e)
	}
	defer restored.Destroy()
	if len(restored.Intents) != 1 || len(restored.Operations) != 1 || !restored.Intents[0].Binding.MatchesPlan(restored.Operations[0].Plan) || !bytes.Equal(restored.Intents[0].Binding.Quote, d.Intents[0].Binding.Quote) {
		t.Fatal("quote binding did not reopen with original payment")
	}
	if e = VerifyRecovery(d, restored); e != nil {
		t.Fatal("intact intent recovery failed", e)
	}
	restored.Intents[0].ProviderStatus = "PROCESSING"
	if VerifyRecovery(d, restored) == nil {
		t.Fatal("recovery ignored changed static transaction evidence")
	}
	restored.Intents = nil
	if VerifyRecovery(d, restored) == nil {
		t.Fatal("recovery ignored missing intent evidence")
	}
	legacy := synthetic()
	legacyRaw, e := legacy.Encode()
	if e != nil || bytes.Contains(legacyRaw, []byte(`"intents"`)) {
		t.Fatal("old vault gained mandatory intent metadata", e)
	}
	if _, e = Decode(legacyRaw); e != nil {
		t.Fatal("legacy vault no longer opens", e)
	}
}

func TestIntentsVaultRejectsMalformedBindingDuplicateAndUnprovedTerminalState(t *testing.T) {
	for _, kind := range []string{"missing-payment", "duplicate", "plan-digest", "quote-digest", "source-descriptor", "target-descriptor", "asset", "amount", "dry", "expiry", "status", "provider-text", "hash-length", "confirmed-without-receipt", "refunded-without-receipt"} {
		t.Run(kind, func(t *testing.T) {
			d := intentsVaultFixture(t)
			defer d.Destroy()
			b := &d.Intents[0].Binding
			switch kind {
			case "missing-payment":
				d.Operations = nil
			case "duplicate":
				d.Intents = append(d.Intents, d.Intents[0])
			case "plan-digest":
				b.PlanDigest = strings.Repeat("0", 64)
			case "quote-digest":
				b.QuoteDigest = strings.Repeat("0", 64)
			case "source-descriptor":
				b.Source.Address = "0x2222222222222222222222222222222222222222"
			case "target-descriptor":
				b.Target.Address = "0x2222222222222222222222222222222222222222"
				b.Request.Recipient = b.Target.Address
			case "asset":
				b.SourceAsset.ID = evm.USDTAsset
			case "amount":
				b.Request.Amount = "10000000000000001"
			case "dry":
				b.Request.Dry = true
			case "expiry":
				b.ExpiresAt = b.CreatedAt
			case "status":
				d.Intents[0].State = "SUCCESS"
			case "provider-text":
				d.Intents[0].ProviderStatus = strings.Repeat("x", 65)
			case "hash-length":
				d.Intents[0].DeliveryHash = strings.Repeat("x", 257)
			case "confirmed-without-receipt":
				d.Intents[0].State = "CONFIRMED"
			case "refunded-without-receipt":
				d.Intents[0].State = "REFUNDED"
			}
			if _, e := d.Encode(); e == nil {
				t.Fatal("malformed/unsupported intent record accepted", kind)
			}
		})
	}
}

func TestIntentsOriginalPrettyQuoteBytesSurviveVaultSerialization(t *testing.T) {
	d := intentsVaultFixture(t)
	defer d.Destroy()
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, d.Intents[0].Binding.Quote, "", "  "); err != nil {
		t.Fatal(err)
	}
	original := bytes.Clone(pretty.Bytes())
	d.Intents[0].Binding.Quote = original
	d.Intents[0].Binding.QuoteDigest = intents.Digest(original)
	raw, err := d.Encode()
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Decode(raw)
	if err != nil {
		t.Fatal("valid original quote formatting was changed by vault serialization", err)
	}
	defer restored.Destroy()
	if !bytes.Equal(restored.Intents[0].Binding.Quote, original) {
		t.Fatal("exact original quoted evidence bytes were rewritten")
	}
}

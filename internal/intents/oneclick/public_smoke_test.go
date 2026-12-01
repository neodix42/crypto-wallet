package oneclick

import (
	"context"
	"github.com/tyler-smith/go-bip39"
	"localwallet/internal/chains/near"
	"localwallet/internal/chains/ton"
	"os"
	"testing"
	"time"
)

// Explicit opt-in only: public catalogue plus one dry quote for the published
// zero-entropy BIP39 Ethereum fixture. It cannot allocate a live deposit address,
// submit a deposit notification, fund an account, sign, approve or execute.
func TestOneClickPublicReadOnlySmoke(t *testing.T) {
	if os.Getenv("CRYPTOWALLET_ONECLICK_PUBLIC_READ_SMOKE") != "1" {
		t.Skip("explicit public read-only smoke opt-in required")
	}
	c := New()
	defer c.Close()
	var observed QuoteResponse
	c.verify = func(raw []byte) (QuoteResponse, error) {
		quote, err := VerifyQuote(raw)
		if err == nil {
			observed = quote
		}
		return quote, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	tokens, e := c.Tokens(ctx)
	if e != nil {
		t.Fatal("public token read", e)
	}
	origin, destination := "nep141:eth.omft.near", "nep141:base-0x833589fcd6edb6e08f4c7c32d4f71b54bda02913.omft.near"
	const publicFixture = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	refundTo, input := publicFixture, "10000000000000000"
	seed := bip39.NewSeed("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about", "")
	defer clear(seed)
	switch os.Getenv("CRYPTOWALLET_ONECLICK_PUBLIC_READ_CASE") {
	case "", "eth-base-usdc":
	case "ton-usdt-arb-usdc":
		account, err := ton.New().Derive(seed, 0, "ton-mainnet")
		if err != nil {
			t.Fatal(err)
		}
		refundTo = account.Address
		input = "10000000"
		origin = "nep245:v2_1.omni.hot.tg:1117_3tsdfyziyc7EJbP2aULWSKU4toBaAcN4FdTgfm5W1mC4ouR"
		destination = "nep141:arb-0xaf88d065e77c8cc2239327c5edb3a432268e5831.omft.near"
	case "near-arb":
		account, err := near.New().Derive(seed, 0, "near-mainnet")
		if err != nil {
			t.Fatal(err)
		}
		refundTo = account.Address
		input = "10000000000000000000000000"
		origin = "nep141:wrap.near"
		destination = "nep141:arb-0x912ce59144191c1204e64559fe8253a0e49e6548.omft.near"
	default:
		t.Fatal("unknown fixed public read-only smoke case")
	}
	found := map[string]bool{}
	for _, token := range tokens {
		found[token.AssetID] = true
	}
	if !found[origin] || !found[destination] {
		t.Fatal("explicit smoke assets no longer listed")
	}
	r := QuoteRequest{Dry: true, SwapType: "EXACT_INPUT", SlippageTolerance: 100, OriginAsset: origin, DepositType: "ORIGIN_CHAIN", DestinationAsset: destination, Amount: input, RefundTo: refundTo, RefundType: "ORIGIN_CHAIN", Recipient: publicFixture, RecipientType: "DESTINATION_CHAIN", Deadline: time.Now().UTC().Add(2 * time.Hour).Format("2006-01-02T15:04:05.000Z"), Confidentiality: "public", DepositMode: "SIMPLE"}
	quote, e := c.Quote(ctx, r)
	if e != nil {
		if len(observed.Raw) > 0 {
			t.Log("production signature/schema verified; request echo was incompatible")
		}
		t.Fatal("public dry quote and production signature", e)
	}
	if !quote.QuoteRequest.Dry || quote.Quote.DepositAddress != "" || quote.Quote.DepositMemo != "" {
		t.Fatal("read-only smoke received executable funding metadata")
	}
	root, _ := jsonObject(quote.Raw)
	fields, _ := jsonObject(root["quote"])
	if !absentString(fields, "depositAddress") || !absentString(fields, "depositMemo") {
		t.Fatal("provider returned a funding address for a dry request")
	}
	digest, _ := QuoteHash(quote.Raw)
	t.Logf("observedUTC=%s; public tokens=%d; origin=%s destination=%s; production-key dry signature verified; response digest=%s; no funds or live address", time.Now().UTC().Format(time.RFC3339), len(tokens), origin, destination, digest)
}

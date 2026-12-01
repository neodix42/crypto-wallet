package signer

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/decred/base58"
	"github.com/ethereum/go-ethereum/core/types"
	"localwallet/internal/amount"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/intents"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

var intentsPublicSeed = sha256.Sum256([]byte("PUBLIC-TEST-ONLY-intents-signer-fixture-7729"))
var intentsPublicKey = ed25519.NewKeyFromSeed(intentsPublicSeed[:])

func signedIntentsFixture(t *testing.T, q oneclick.QuoteResponse, key ed25519.PrivateKey) []byte {
	t.Helper()
	q.Raw = nil
	q.Signature = ""
	raw, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	hash, e := oneclick.QuoteHash(raw)
	if e != nil {
		t.Fatal(e)
	}
	q.Signature = "ed25519:" + base58.Encode(ed25519.Sign(key, []byte(hash)))
	raw, e = json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}

// This verifier is available only through the signer's unexported Go test seam.
// It requires an actual detached signature from the fixed disposable test key;
// client interoperability/pinning is independently tested with upstream vectors.
func verifyIntentsFixture(raw []byte) (oneclick.QuoteResponse, error) {
	var q oneclick.QuoteResponse
	if json.Unmarshal(raw, &q) != nil {
		return q, oneclick.ErrInvalidResponse
	}
	hash, e := oneclick.QuoteHash(raw)
	if e != nil {
		return q, e
	}
	signature := base58.Decode(strings.TrimPrefix(q.Signature, "ed25519:"))
	if !ed25519.Verify(intentsPublicKey.Public().(ed25519.PublicKey), []byte(hash), signature) {
		return q, oneclick.ErrInvalidSignature
	}
	r := q.QuoteRequest
	if r.Dry || r.SwapType != "EXACT_INPUT" || r.DepositType != "ORIGIN_CHAIN" || r.RecipientType != "DESTINATION_CHAIN" || r.RefundType != "ORIGIN_CHAIN" || r.Confidentiality != "public" {
		return q, oneclick.ErrInvalidResponse
	}
	for _, v := range []string{q.Quote.AmountIn, q.Quote.AmountOut, q.Quote.MinAmountIn, q.Quote.MinAmountOut} {
		n, e := amount.Atomic(v)
		if e != nil || n.Sign() <= 0 {
			return q, oneclick.ErrInvalidResponse
		}
	}
	q.Raw = bytes.Clone(raw)
	return q, nil
}

func intentsSignerFixture(t *testing.T) (*Engine, *testUI, model.Plan, intents.Binding, oneclick.QuoteResponse) {
	t.Helper()
	e, u, _ := newEngine(t, chains.All())
	e.Environment = "mainnet"
	createImported(t, e, u, "mainnet")
	source, target := findAccount(t, e, "ethereum-mainnet"), findAccount(t, e, "base-mainnet")
	_, input, err := e.intentsAsset(source.ID, "ethereum-mainnet:native")
	if err != nil {
		t.Fatal(err)
	}
	_, output, err := e.intentsAsset(target.ID, evm.BaseUSDCAsset)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	e.intentsNow = func() time.Time { return now }
	e.intentsVerify = verifyIntentsFixture
	p := evmPlan(source)
	p.Payload = []byte(strings.Replace(string(p.Payload), `"chainId":"11155111"`, `"chainId":"1"`, 1))
	p.ID = ""
	p.ID = "evm:" + journal.Digest(p)
	r := oneclick.QuoteRequest{Dry: false, SwapType: "EXACT_INPUT", SlippageTolerance: 50, OriginAsset: "nep141:eth.omft.near", DepositType: "ORIGIN_CHAIN", DestinationAsset: "nep141:base-0x833589fcd6edb6e08f4c7c32d4f71b54bda02913.omft.near", Amount: p.Amount, RefundTo: source.Address, RefundType: "ORIGIN_CHAIN", Recipient: target.Address, RecipientType: "DESTINATION_CHAIN", Deadline: now.Add(time.Hour).Format("2006-01-02T15:04:05.000Z"), Confidentiality: "public", DepositMode: "SIMPLE"}
	q := oneclick.QuoteResponse{CorrelationID: "public-intents-7729", Timestamp: now.Format(time.RFC3339Nano), QuoteRequest: r, Quote: oneclick.Quote{AmountIn: p.Amount, AmountInFormatted: "0.000000000123456789", AmountInUSD: "1", MinAmountIn: p.Amount, AmountOut: "2500000", AmountOutFormatted: "2.5", AmountOutUSD: "2.5", MinAmountOut: "2487500", DepositAddress: p.Recipient, Deadline: now.Add(72 * time.Hour).Format(time.RFC3339Nano), TimeWhenInactive: now.Add(48 * time.Hour).Format(time.RFC3339Nano), RefundFee: "1000", WithdrawFee: "10000"}}
	raw := signedIntentsFixture(t, q, intentsPublicKey)
	q, err = verifyIntentsFixture(raw)
	if err != nil {
		t.Fatal(err)
	}
	b := intents.Binding{ID: p.ID, PaymentID: p.ID, Source: source, Target: target, SourceAsset: input, TargetAsset: output, OriginToken: oneclick.Token{AssetID: r.OriginAsset, Blockchain: "eth", Symbol: "ETH", Decimals: 18}, DestinationToken: oneclick.Token{AssetID: r.DestinationAsset, Blockchain: "base", Symbol: "USDC", Decimals: 6, ContractAddress: evm.BaseUSDCContract}, Request: r, Quote: raw, QuoteDigest: intents.Digest(raw), PlanDigest: journal.Digest(p), CreatedAt: now.Unix(), ExpiresAt: intents.QuoteExpiry(q)}
	if !b.MatchesPlan(p) {
		t.Fatal("invalid synthetic binding")
	}
	return e, u, p, b, q
}

func TestIntentsAtomicPreparationExactConsentSignedOnceAndEncryptedRestart(t *testing.T) {
	e, u, p, b, q := intentsSignerFixture(t)
	before := e.data.Generation
	if err := e.PrepareIntents(p, b); err != nil {
		t.Fatal("valid registered route could not prepare", err)
	}
	if e.data.Generation != before+1 || len(e.data.Operations) != 1 || len(e.data.Intents) != 1 || e.data.Operations[0].Signed != nil {
		t.Fatal("payment and binding were not one unsigned encrypted generation")
	}
	sealed, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Open(sealed, []byte(syntheticPassword))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	stored, err := vault.Decode(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Destroy()
	if len(stored.Intents) != 1 || len(stored.Operations) != 1 || !stored.Intents[0].Binding.MatchesPlan(stored.Operations[0].Plan) {
		t.Fatal("durable payment lacked exact quote before signing")
	}
	if bytes.Contains(sealed, b.Quote) || bytes.Contains(sealed, []byte(syntheticPhrase)) {
		t.Fatal("quote association or phrase exposed outside encrypted vault")
	}
	counted := &bybitSessionUI{testUI: u}
	e.UI = counted
	signed, err := e.SignIntents(p.ID)
	if err != nil || counted.inputCalls != 0 || counted.confirmCalls != 1 || e.intentsSigningAuth != nil {
		t.Fatal("exact native approval failed or repeated the unlocked password", err)
	}
	var tx types.Transaction
	if tx.UnmarshalBinary(signed.Bytes) != nil || tx.ChainId().Int64() != 1 || tx.To() == nil || !strings.EqualFold(tx.To().Hex(), p.Recipient) || tx.Value().String() != p.Amount || len(tx.Data()) != 0 {
		t.Fatal("funding signature changed approved native asset/amount/recipient or added a contract call")
	}
	if tx.Gas() != 25200 || tx.GasFeeCap().String() != "2000000001" || tx.GasTipCap().String() != "1" {
		t.Fatal("funding gas budget differed from exact approved plan")
	}
	approval := u.summaries[len(u.summaries)-1]
	for _, value := range []string{p.Recipient, p.Amount, p.MaxFee, p.Nonce, b.Source.Address, b.Target.Address, b.Request.OriginAsset, b.Request.DestinationAsset, "Minimum received: 2.487500 USDC", "Expected received: 2.500000 USDC", "Maximum slippage: 0.50%", q.Quote.RefundFee, q.Quote.WithdrawFee, "No app fee or partner credential", "irreversible", "not proof of destination delivery", "https://docs.near-intents.org/security-compliance/terms-of-service"} {
		if !strings.Contains(approval, value) {
			t.Fatal("exact approval omitted economics/identity/risk", value)
		}
	}
	if _, err = e.SignIntents(p.ID); err == nil {
		t.Fatal("original payment signed twice")
	}
	e.Lock()
	fresh := New(e.Files, u, e.Adapters)
	fresh.parameters = e.parameters
	fresh.intentsVerify = verifyIntentsFixture
	fresh.intentsNow = func() time.Time { return time.Now().UTC() }
	t.Cleanup(fresh.Lock)
	u.inputs = append(u.inputs, input(syntheticPassword))
	if err = fresh.Unlock(); err != nil {
		t.Fatal("encrypted restart failed", err)
	}
	if len(fresh.data.Intents) != 1 || len(fresh.data.Operations) != 1 || fresh.data.Operations[0].Signed == nil || !bytes.Equal(fresh.data.Operations[0].Signed.Bytes, signed.Bytes) || !bytes.Equal(fresh.data.Intents[0].Binding.Quote, b.Quote) {
		t.Fatal("restart lost or replaced original quote/signature")
	}
	if _, err = fresh.SignIntents(p.ID); err == nil {
		t.Fatal("restart authorized a replacement signature")
	}
}

func TestIntentsPrepareRejectsTamperedQuoteWalletRouteAndGasBeforeCommit(t *testing.T) {
	e, _, original, policy, _ := intentsSignerFixture(t)
	before, _ := e.Files.Read("vault.lwv")
	for _, kind := range []string{"key", "amount", "deposit", "memo", "refund", "destination", "minimum", "slippage", "source-asset", "target-asset", "token-chain", "zero-gas", "zero-gas-fee", "wrong-fee-asset", "expired", "future-timestamp", "unsafe-mode"} {
		t.Run(kind, func(t *testing.T) {
			p := original
			p.Payload = bytes.Clone(original.Payload)
			raw, _ := json.Marshal(policy)
			var b intents.Binding
			_ = json.Unmarshal(raw, &b)
			var q oneclick.QuoteResponse
			_ = json.Unmarshal(b.Quote, &q)
			switch kind {
			case "key":
				seed := sha256.Sum256([]byte("FOREIGN-PUBLIC-KEY"))
				b.Quote = signedIntentsFixture(t, q, ed25519.NewKeyFromSeed(seed[:]))
			case "amount":
				p.Amount = "123456790"
				b.Request.Amount = p.Amount
			case "deposit":
				p.Recipient = "0x3333333333333333333333333333333333333333"
			case "memo":
				p.Memo = "unapproved-memo"
			case "refund":
				b.Request.RefundTo = "0x3333333333333333333333333333333333333333"
			case "destination":
				b.Target.Address = "0x3333333333333333333333333333333333333333"
				b.Request.Recipient = b.Target.Address
			case "minimum":
				q.Quote.MinAmountOut = "1"
				b.Quote, _ = json.Marshal(q) // deliberately retain the old detached signature
			case "slippage":
				b.Request.SlippageTolerance = 1000
			case "source-asset":
				b.SourceAsset.Symbol = "FOREIGN"
			case "target-asset":
				b.TargetAsset.Contract = "0x3333333333333333333333333333333333333333"
			case "token-chain":
				b.OriginToken.Blockchain = "base"
			case "zero-gas-fee":
				p.MaxFee = "0"
			case "zero-gas":
				p.Payload = []byte(strings.Replace(string(p.Payload), `"gas":"25200"`, `"gas":"0"`, 1))
			case "wrong-fee-asset":
				p.FeeAsset = evm.USDTAsset
			case "expired":
				b.ExpiresAt = b.CreatedAt + 1
			case "future-timestamp":
				q.Timestamp = time.Now().Add(time.Hour).Format(time.RFC3339Nano)
				b.Quote = signedIntentsFixture(t, q, intentsPublicKey)
			case "unsafe-mode":
				q.QuoteRequest.DepositType = "INTENTS"
				b.Request = q.QuoteRequest
				b.Quote = signedIntentsFixture(t, q, intentsPublicKey)
			}
			p.ID = ""
			p.ID = "evm:" + journal.Digest(p)
			b.ID, b.PaymentID = p.ID, p.ID
			b.PlanDigest = journal.Digest(p)
			b.QuoteDigest = intents.Digest(b.Quote)
			if err := e.PrepareIntents(p, b); err == nil {
				t.Fatal("tampered binding accepted", kind)
			}
			after, _ := e.Files.Read("vault.lwv")
			if !bytes.Equal(before, after) || len(e.data.Operations) != 0 || len(e.data.Intents) != 0 {
				t.Fatal("rejected intent mutated reservations or encrypted state", kind)
			}
		})
	}
	adapters := e.Adapters
	e.Adapters = nil
	if e.PrepareIntents(original, policy) == nil {
		t.Fatal("missing exact chain adapter accepted")
	}
	e.Adapters = adapters
}

func TestIntentsRechecksExpiryAndCurrentQuoteAfterConsent(t *testing.T) {
	for _, kind := range []string{"expiry", "quote-change"} {
		t.Run(kind, func(t *testing.T) {
			e, u, p, b, q := intentsSignerFixture(t)
			if err := e.PrepareIntents(p, b); err != nil {
				t.Fatal(err)
			}
			e.UI = &adversarialUI{testUI: u, confirmHook: func() {
				if kind == "expiry" {
					e.intentsNow = func() time.Time { return time.Now().Add(2 * time.Hour) }
				} else {
					q.Quote.AmountOut = "2400000"
					q.Quote.MinAmountOut = "2388000"
					raw := signedIntentsFixture(t, q, intentsPublicKey)
					e.data.Intents[0].Binding.Quote = raw
					e.data.Intents[0].Binding.QuoteDigest = intents.Digest(raw)
				}
			}}
			if signed, err := e.SignIntents(p.ID); err == nil || len(signed.Bytes) != 0 {
				t.Fatal("stale or changed quote crossed exact consent", kind, err)
			}
			if e.data != nil && e.data.Operations[0].Signed != nil {
				t.Fatal("denied intent retained a new signature")
			}
		})
	}
}

func TestIntentsDefaultVerifierNeverTrustsTheTestKey(t *testing.T) {
	e, _, p, b, _ := intentsSignerFixture(t)
	e.intentsVerify = nil
	if err := e.PrepareIntents(p, b); err == nil || len(e.data.Intents) != 0 || len(e.data.Operations) != 0 {
		t.Fatal("production signer accepted a disposable test-key quote", err)
	}
	if _, err := oneclick.VerifyQuote(b.Quote); !errors.Is(err, oneclick.ErrInvalidSignature) {
		t.Fatal("production quote verifier accepted test key", err)
	}
}

func TestIntentsProviderSuccessNeedsExactReceiptAndRefundReservesSignedFee(t *testing.T) {
	for _, refund := range []bool{false, true} {
		t.Run(map[bool]string{false: "delivery", true: "refund"}[refund], func(t *testing.T) {
			e, _, p, b, q := intentsSignerFixture(t)
			if err := e.PrepareIntents(p, b); err != nil {
				t.Fatal(err)
			}
			signed, err := e.SignIntents(p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = e.Update(p.ID, "SUBMITTING", nil); err != nil {
				t.Fatal(err)
			}
			if err = e.Update(p.ID, "CONFIRMED", &model.Receipt{Identity: signed.Identity, State: "CONFIRMED", Timestamp: b.CreatedAt}); err != nil {
				t.Fatal(err)
			}
			state, provider := "CONFIRMED", "SUCCESS"
			observedState := "PROVIDER_SUCCESS"
			account, asset, value := b.Target, b.TargetAsset, q.Quote.MinAmountOut
			if refund {
				state, provider, observedState = "REFUNDED", "REFUNDED", "PROVIDER_REFUNDED"
				account, asset = b.Source, b.SourceAsset
				input, _ := amount.Atomic(p.Amount)
				fee, _ := amount.Atomic(q.Quote.RefundFee)
				value = input.Sub(input, fee).String()
			}
			if err = e.ObserveIntents(p.ID, observedState, provider, "", "", nil); err != nil || e.data.Intents[0].State != observedState {
				t.Fatal("provider-only result became delivery proof or was discarded", err)
			}
			hash := "0x" + strings.Repeat("b", 64)
			deliveryHash, refundHash := hash, ""
			if refund {
				deliveryHash, refundHash = "", hash
			}
			proof := model.Receipt{Identity: hash, State: "CONFIRMED", Timestamp: b.CreatedAt, Transfers: []model.HistoryTransfer{{ID: hash + ":0", Source: "public-provider-source", Destination: account.Address, Asset: asset, Atomic: value}}}
			before, _ := e.Files.Read("vault.lwv")
			for _, kind := range []string{"nil", "hash", "state", "address", "contract", "amount", "timestamp", "duplicate-effect", "missing-effect-id"} {
				t.Run(kind, func(t *testing.T) {
					raw, _ := json.Marshal(proof)
					var bad model.Receipt
					_ = json.Unmarshal(raw, &bad)
					r := &bad
					switch kind {
					case "nil":
						r = nil
					case "hash":
						bad.Identity = "unrelated-hash"
					case "state":
						bad.State = "PENDING"
					case "address":
						bad.Transfers[0].Destination = "foreign-recipient"
					case "contract":
						bad.Transfers[0].Asset.Contract = "foreign-contract"
					case "amount":
						bad.Transfers[0].Atomic = "1"
					case "timestamp":
						bad.Timestamp = b.CreatedAt - 1
					case "duplicate-effect":
						bad.Transfers = append(bad.Transfers, bad.Transfers[0])
					case "missing-effect-id":
						bad.Transfers[0].ID = ""
					}
					if err := e.ObserveIntents(p.ID, state, provider, deliveryHash, refundHash, r); err == nil {
						t.Fatal("unproved terminal result accepted", kind)
					}
					after, _ := e.Files.Read("vault.lwv")
					if !bytes.Equal(before, after) || e.data.Intents[0].State != observedState {
						t.Fatal("invalid receipt changed durable history")
					}
				})
			}
			if err = e.ObserveIntents(p.ID, state, provider, deliveryHash, refundHash, &proof); err != nil || e.data.Intents[0].State != state {
				t.Fatal("exact real-ledger observation could not settle history", err)
			}
			original, _ := json.Marshal(e.data.Intents[0])
			if err = e.ObserveIntents(p.ID, "FAILED", "FAILED", "different", "different", nil); err != nil {
				t.Fatal(err)
			}
			after, _ := json.Marshal(e.data.Intents[0])
			if !bytes.Equal(original, after) {
				t.Fatal("later provider error replaced terminal proof")
			}
			out, err := e.IntentsSwaps()
			if err != nil {
				t.Fatal(err)
			}
			out[0].Binding.Quote[0] ^= 1
			out[0].Receipt.Transfers[0].Atomic = "1"
			current, _ := json.Marshal(e.data.Intents[0])
			if !bytes.Equal(original, current) {
				t.Fatal("public history DTO mutated private evidence")
			}
		})
	}
}

package oneclick

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/decred/base58"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

var fixtureNow = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
var fixtureSeed = sha256.Sum256([]byte("PUBLIC-TEST-ONLY-oneclick-signing-vector-54739"))
var fixturePrivate = ed25519.NewKeyFromSeed(fixtureSeed[:])

func fixtureRequest(dry bool) QuoteRequest {
	return QuoteRequest{Dry: dry, SwapType: "EXACT_INPUT", SlippageTolerance: 100, OriginAsset: "nep141:eth-0xdac17f958d2ee523a2206206994597c13d831ec7.omft.near", DepositType: "ORIGIN_CHAIN", DestinationAsset: "nep141:wrap.near", Amount: "10000000", RefundTo: "0x1111111111111111111111111111111111111111", RefundType: "ORIGIN_CHAIN", Recipient: "public-fixture.near", RecipientType: "DESTINATION_CHAIN", Deadline: fixtureNow.Add(time.Hour).Format("2006-01-02T15:04:05.000Z"), Confidentiality: "public"}
}
func fixtureObject(request QuoteRequest) map[string]any {
	raw, _ := json.Marshal(request)
	var echo map[string]any
	_ = json.Unmarshal(raw, &echo)
	echo["depositMode"] = "SIMPLE"
	echo["quoteWaitingTimeMs"] = 0
	echo["insured"] = false
	echo["appFees"] = []any{}
	return map[string]any{"correlationId": "public-quote-54739", "timestamp": fixtureNow.Format(time.RFC3339Nano), "quoteRequest": echo, "quote": map[string]any{"amountIn": "10000000", "amountInFormatted": "10", "amountInUsd": "10.000000", "minAmountIn": "10000000", "amountOut": "5000000000000000000000000", "amountOutFormatted": "5", "amountOutUsd": "10.000000", "minAmountOut": "4950000000000000000000000", "depositAddress": "0x2222222222222222222222222222222222222222", "depositMemo": "memo+&not=route", "deadline": fixtureNow.Add(3 * 24 * time.Hour).Format(time.RFC3339Nano), "timeWhenInactive": fixtureNow.Add(2 * 24 * time.Hour).Format(time.RFC3339Nano), "timeEstimate": 60, "refundFee": "10000", "withdrawFee": "10000000000000000000"}}
}
func fixtureSigned(t *testing.T, obj map[string]any) []byte {
	t.Helper()
	raw, e := json.Marshal(obj)
	if e != nil {
		t.Fatal(e)
	}
	hash, e := QuoteHash(raw)
	if e != nil {
		t.Fatal(e)
	}
	obj["signature"] = "ed25519:" + base58.Encode(ed25519.Sign(fixturePrivate, []byte(hash)))
	raw, e = json.Marshal(obj)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}
func fixtureVerify(raw []byte) (QuoteResponse, error) {
	if e := verifyQuoteSignature(raw, "ed25519:"+base58.Encode(fixturePrivate.Public().(ed25519.PublicKey))); e != nil {
		return QuoteResponse{}, e
	}
	return parseVerifiedQuote(raw)
}
func response(raw []byte, status int) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(string(raw)))}
}
func fixtureClient(t *testing.T, transport roundTripFunc) *Client {
	t.Helper()
	c, e := NewWithTransport(transport)
	if e != nil {
		t.Fatal(e)
	}
	c.now = func() time.Time { return fixtureNow }
	c.verify = fixtureVerify
	return c
}

func TestQuoteClientExactPublicRequestBindingAndPinnedTrust(t *testing.T) {
	for _, dry := range []bool{false, true} {
		t.Run(map[bool]string{false: "live", true: "dry"}[dry], func(t *testing.T) {
			request := fixtureRequest(dry)
			raw := fixtureSigned(t, fixtureObject(request))
			calls := 0
			c := fixtureClient(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.URL.String() != Endpoint+"/v0/quote" || r.Method != "POST" || r.GetBody != nil || r.Header.Get("Authorization") != "" || r.Header.Get("User-Agent") == "" {
					t.Fatal("unsafe endpoint/authority/replay request", r)
				}
				body, _ := io.ReadAll(r.Body)
				var sent QuoteRequest
				if json.Unmarshal(body, &sent) != nil || sent != request || strings.Contains(string(body), "appFees") || strings.Contains(string(body), "sessionId") {
					t.Fatal("public exact request changed", string(body))
				}
				return response(raw, 201), nil
			})
			q, e := c.Quote(context.Background(), request)
			if e != nil || calls != 1 || q.QuoteRequest.Amount != request.Amount || len(q.Raw) == 0 {
				t.Fatal(q, e, calls)
			}
			if dry && (q.Quote.DepositAddress != "" || q.Quote.RefundFee != "" || q.Quote.TimeEstimate != "") {
				t.Fatal("dry unsigned execution/fee data exposed as authenticated", q.Quote)
			}
			c.verify = VerifyQuote
			if _, e = c.Quote(context.Background(), request); !errors.Is(e, ErrInvalidSignature) || calls != 2 {
				t.Fatal("local fixture key replaced production pin", e, calls)
			}
		})
	}
}

func TestQuoteNormalizesOnlyDeadlineToOfficialJavaScriptMilliseconds(t *testing.T) {
	request := fixtureRequest(false)
	request.Deadline = fixtureNow.Add(time.Hour + 123456789*time.Nanosecond).Format(time.RFC3339Nano)
	echo := request
	echo.Deadline = "2026-12-01T13:00:00.123Z"
	raw := fixtureSigned(t, fixtureObject(echo))
	calls := 0
	c := fixtureClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		body, _ := io.ReadAll(r.Body)
		var sent QuoteRequest
		_ = json.Unmarshal(body, &sent)
		if sent != echo {
			t.Fatalf("API request must use JS millisecond deadline without changing other fields: %s", body)
		}
		return response(raw, 201), nil
	})
	q, e := c.Quote(context.Background(), request)
	if e != nil || calls != 1 || q.QuoteRequest.Deadline != echo.Deadline {
		t.Fatal("official deadline normalization broke exact binding", e, calls)
	}
	if e = validateQuoteBound(q, request, fixtureNow); e != nil {
		t.Fatal("original request cannot bind normalized response", e)
	}
	request.Deadline = "2026-12-01T13:00:00.122Z"
	if validateQuoteBound(q, request, fixtureNow) == nil {
		t.Fatal("different refund-deadline millisecond accepted")
	}
}

func TestQuoteRejectsDifferentFreshEchoUnsafeModesAndExpiredResponses(t *testing.T) {
	mutations := []struct {
		name   string
		change func(map[string]any)
	}{
		{"recipient", func(o map[string]any) { o["quoteRequest"].(map[string]any)["recipient"] = "foreign.near" }},
		{"refund", func(o map[string]any) {
			o["quoteRequest"].(map[string]any)["refundTo"] = "0x3333333333333333333333333333333333333333"
		}},
		{"asset", func(o map[string]any) { o["quoteRequest"].(map[string]any)["destinationAsset"] = "nep141:foreign.near" }},
		{"slippage", func(o map[string]any) { o["quoteRequest"].(map[string]any)["slippageTolerance"] = 200 }},
		{"request-deadline", func(o map[string]any) {
			o["quoteRequest"].(map[string]any)["deadline"] = fixtureNow.Add(2 * time.Hour).Format(time.RFC3339)
		}},
		{"confidential", func(o map[string]any) { o["quoteRequest"].(map[string]any)["confidentiality"] = "advanced" }},
		{"app-fees", func(o map[string]any) {
			o["quoteRequest"].(map[string]any)["appFees"] = []any{map[string]any{"recipient": "foreign.near", "fee": 10}}
		}},
		{"arbitrary-contract-call", func(o map[string]any) {
			o["quoteRequest"].(map[string]any)["customRecipientMsg"] = "call arbitrary method"
		}},
		{"expired-timestamp", func(o map[string]any) { o["timestamp"] = fixtureNow.Add(-6 * time.Minute).Format(time.RFC3339) }},
		{"future-timestamp", func(o map[string]any) { o["timestamp"] = fixtureNow.Add(2 * time.Minute).Format(time.RFC3339) }},
		{"expired-live-address", func(o map[string]any) {
			o["quote"].(map[string]any)["deadline"] = fixtureNow.Add(-time.Second).Format(time.RFC3339)
			delete(o["quote"].(map[string]any), "timeWhenInactive")
		}},
		{"shadow-signed-field", func(o map[string]any) {
			o["quote"].(map[string]any)["DepositAddress"] = "0x3333333333333333333333333333333333333333"
		}},
		{"shadow-request", func(o map[string]any) { o["quoteRequest"].(map[string]any)["Recipient"] = "foreign.near" }},
		{"zero-output", func(o map[string]any) { o["quote"].(map[string]any)["minAmountOut"] = "0" }},
		{"larger-minimum", func(o map[string]any) { o["quote"].(map[string]any)["minAmountOut"] = "999999999999999999999999999999" }},
	}
	for _, m := range mutations {
		t.Run(m.name, func(t *testing.T) {
			request := fixtureRequest(false)
			o := fixtureObject(request)
			m.change(o)
			raw := fixtureSigned(t, o)
			calls := 0
			c := fixtureClient(t, func(*http.Request) (*http.Response, error) { calls++; return response(raw, 201), nil })
			if _, e := c.Quote(context.Background(), request); e == nil || calls != 1 {
				t.Fatal("unsafe quote accepted", e, calls)
			}
		})
	}
	calls := 0
	c := fixtureClient(t, func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("must not request") })
	for _, change := range []func(*QuoteRequest){func(q *QuoteRequest) { q.DepositType = "INTENTS" }, func(q *QuoteRequest) { q.RecipientType = "INTENTS" }, func(q *QuoteRequest) { q.RefundType = "INTENTS" }, func(q *QuoteRequest) { q.Confidentiality = "" }, func(q *QuoteRequest) { q.Amount = "0.1" }, func(q *QuoteRequest) { q.Amount = "0" }, func(q *QuoteRequest) { q.RefundTo = "private\nvalue" }, func(q *QuoteRequest) { q.Deadline = fixtureNow.Add(-time.Second).Format(time.RFC3339) }} {
		r := fixtureRequest(false)
		change(&r)
		if _, e := c.Quote(context.Background(), r); !errors.Is(e, ErrInvalidRequest) {
			t.Fatal("invalid request reached provider", e)
		}
	}
	if calls != 0 {
		t.Fatal("invalid requests performed I/O")
	}
}

func TestNoWriteReplayRedirectCredentialsOrProviderBodyLeak(t *testing.T) {
	for _, kind := range []string{"lost-ack", "redirect", "http-error", "duplicate-json", "oversized", "private-body"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			c := fixtureClient(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.GetBody != nil || r.Header.Get("Authorization") != "" || r.URL.Host != "1click.chaindefuser.com" {
					t.Fatal("write gained replay/credentials/foreignendpoint")
				}
				switch kind {
				case "lost-ack":
					return nil, errors.New("PRIVATE_PROVIDER_CANARY")
				case "redirect":
					v := response(nil, 307)
					v.Header.Set("Location", "https://attacker.invalid/")
					return v, nil
				case "http-error":
					return response([]byte("PRIVATE_PROVIDER_CANARY"), 400), nil
				case "duplicate-json":
					return response([]byte(`{"quote":{},"quote":{}}`), 200), nil
				case "oversized":
					return response([]byte(strings.Repeat(" ", maxResponseBytes+1)), 200), nil
				default:
					return response([]byte(`{"secret":"PRIVATE_PROVIDER_CANARY"}`), 200), nil
				}
			})
			_, e := c.Quote(context.Background(), fixtureRequest(false))
			if e == nil || strings.Contains(e.Error(), "PRIVATE_PROVIDER_CANARY") || calls != 1 {
				t.Fatal("unsafe retry/response propagation", e, calls)
			}
		})
	}
}

func TestStatusAndOptionalDepositNotificationBindOriginalAddressAndMemo(t *testing.T) {
	qraw := fixtureSigned(t, fixtureObject(fixtureRequest(false)))
	var qo any
	_ = json.Unmarshal(qraw, &qo)
	object := map[string]any{"correlationId": "public-status", "quoteResponse": qo, "status": "PROCESSING", "updatedAt": fixtureNow.Format(time.RFC3339), "swapDetails": map[string]any{"intentHashes": []string{}, "nearTxHashes": []string{}, "originChainTxHashes": []any{map[string]string{"hash": "original-chain-hash", "explorerUrl": "https://etherscan.io/tx/original-chain-hash"}}, "destinationChainTxHashes": []any{}, "depositedAmount": "10000000"}}
	raw, _ := json.Marshal(object)
	calls := 0
	address, memo := "0x2222222222222222222222222222222222222222", "memo+&not=route"
	c := fixtureClient(t, func(r *http.Request) (*http.Response, error) {
		calls++
		switch r.Method {
		case "GET":
			if r.URL.Path != "/v0/status" || len(r.URL.Query()) != 2 || r.URL.Query().Get("depositAddress") != address || r.URL.Query().Get("depositMemo") != memo {
				t.Fatal("status identity/query injection", r.URL)
			}
		case "POST":
			body, _ := io.ReadAll(r.Body)
			var v DepositSubmission
			_ = json.Unmarshal(body, &v)
			if r.URL.Path != "/v0/deposit/submit" || v.DepositAddress != address || v.Memo != memo || v.TxHash != "original-chain-hash" || r.GetBody != nil {
				t.Fatal("submission identity changed", string(body))
			}
		default:
			t.Fatal(r.Method)
		}
		return response(raw, 200), nil
	})
	status, e := c.Status(context.Background(), address, memo)
	if e != nil || status.Status != "PROCESSING" || len(status.QuoteResponse.Raw) == 0 || len(status.Raw) == 0 {
		t.Fatal(status, e)
	}
	if _, e = c.SubmitDeposit(context.Background(), DepositSubmission{DepositAddress: address, Memo: memo, TxHash: "original-chain-hash"}); e != nil || calls != 2 {
		t.Fatal(e, calls)
	}
	for _, test := range []struct{ address, memo string }{{"foreign", memo}, {address, "foreign"}} {
		if _, e = c.parseStatus(raw, test.address, test.memo); e == nil {
			t.Fatal("foreign status accepted")
		}
	}
	object["status"] = "INVENTED_SUCCESS"
	raw, _ = json.Marshal(object)
	if _, e = c.parseStatus(raw, address, memo); e == nil {
		t.Fatal("unknown state silently accepted")
	}
}

func TestTokenCataloguePreservesExactNativeAndContractIdentities(t *testing.T) {
	raw := `[{"assetId":"nep141:wrap.near","decimals":24,"blockchain":"near","symbol":"wNEAR","price":3.28,"priceUpdatedAt":"2026-12-01T11:32:31.128Z","contractAddress":"wrap.near"},{"assetId":"nep141:eth.omft.near","decimals":18,"blockchain":"eth","symbol":"ETH","price":1700,"priceUpdatedAt":"2026-12-01T11:32:31.128Z","contractAddress":null}]`
	c := fixtureClient(t, func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" || r.URL.String() != Endpoint+"/v0/tokens" || r.Header.Get("Authorization") != "" {
			t.Fatal(r)
		}
		return response([]byte(raw), 200), nil
	})
	list, e := c.Tokens(context.Background())
	if e != nil || len(list) != 2 || list[0].Decimals != 24 || list[0].ContractAddress != "wrap.near" || list[1].AssetID != "nep141:eth.omft.near" || list[1].ContractAddress != "" {
		t.Fatal(list, e)
	}
	for _, bad := range []string{strings.Replace(raw, `"decimals":24`, `"decimals":99`, 1), strings.Replace(raw, `"symbol":"wNEAR"`, `"Symbol":"wNEAR"`, 1), strings.Replace(raw, `"assetId":"nep141:eth.omft.near"`, `"assetId":"nep141:wrap.near"`, 1), "null", "[]"} {
		raw = bad
		if _, e = c.Tokens(context.Background()); e == nil {
			t.Fatal("unsafe catalogue accepted")
		}
	}
}

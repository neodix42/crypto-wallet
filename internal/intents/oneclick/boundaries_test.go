package oneclick

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestProductionConstructorTransportAndPublicValidationBoundaries(t *testing.T) {
	if _, err := NewWithTransport(nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("nil transport accepted")
	}
	c := New()
	defer c.Close()
	transport, ok := c.http.Transport.(*http.Transport)
	if !ok || transport.Proxy != nil || transport.TLSClientConfig.MinVersion < tls.VersionTLS12 || transport.ResponseHeaderTimeout <= 0 || transport.MaxResponseHeaderBytes != 16<<10 || !transport.DisableCompression || c.http.Timeout != 30*time.Second || c.http.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("production HTTP privacy/timeout/redirect policy changed")
	}
	calls := 0
	c = fixtureClient(t, func(*http.Request) (*http.Response, error) {
		calls++
		return response(nil, 503), nil
	})
	for _, mutation := range []func(*QuoteRequest){
		func(q *QuoteRequest) { q.SwapType = "EXACT_OUTPUT" },
		func(q *QuoteRequest) { q.SlippageTolerance = -1 },
		func(q *QuoteRequest) { q.SlippageTolerance = 10001 },
		func(q *QuoteRequest) { q.QuoteWaitingTimeMS = -1 },
		func(q *QuoteRequest) { q.QuoteWaitingTimeMS = 10001 },
		func(q *QuoteRequest) { q.DepositMode = "ARBITRARY" },
		func(q *QuoteRequest) { q.OriginAsset = q.DestinationAsset },
		func(q *QuoteRequest) { q.Recipient = string([]byte{0xff}) },
		func(q *QuoteRequest) { q.RefundTo = strings.Repeat("x", 257) },
		func(q *QuoteRequest) { q.Deadline = "invalid" },
		func(q *QuoteRequest) { q.Deadline = fixtureNow.Add(8 * 24 * time.Hour).Format(time.RFC3339) },
	} {
		r := fixtureRequest(false)
		mutation(&r)
		if _, err := c.Quote(context.Background(), r); !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("invalid quote performed a provider call", err)
		}
	}
	for _, args := range [][2]string{{"", ""}, {"address", "invalid\n"}, {strings.Repeat("a", 257), ""}} {
		if _, err := c.Status(context.Background(), args[0], args[1]); !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("invalid status identity performed I/O", err)
		}
	}
	for _, request := range []DepositSubmission{{}, {DepositAddress: "address", TxHash: "hash", Memo: "\n"}, {DepositAddress: "address", TxHash: "hash", NearSenderAccount: strings.Repeat("n", 65)}} {
		if _, err := c.SubmitDeposit(context.Background(), request); !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("invalid deposit notification performed I/O", err)
		}
	}
	if calls != 0 {
		t.Fatal("rejected public arguments reached provider", calls)
	}
	if _, err := c.Status(context.Background(), "original", ""); err == nil {
		t.Fatal("HTTP status failure disappeared")
	}
	if _, err := c.SubmitDeposit(context.Background(), DepositSubmission{DepositAddress: "original", TxHash: "original-tx"}); err == nil || calls != 2 {
		t.Fatal("failed notification was retried or accepted", err, calls)
	}
}

func TestCatalogueRejectsMalformedTokenMetadataWithoutTrustingPrice(t *testing.T) {
	for _, raw := range []string{
		`{}`, `[null]`, `[7]`,
		`[{"assetId":"a","blockchain":"eth","symbol":"ETH","decimals":18,"price":1e1000,"priceUpdatedAt":"2000-01-01T00:00:00Z"}]`,
		`[{"assetId":"a","blockchain":"eth","symbol":"ETH","decimals":18,"price":-1,"priceUpdatedAt":"2000-01-01T00:00:00Z"}]`,
		`[{"assetId":"a","blockchain":"eth","symbol":"ETH","decimals":18,"price":1,"priceUpdatedAt":"invalid"}]`,
		`[{"assetId":"a","blockchain":"eth","symbol":"ETH","decimals":18,"price":1}]`,
	} {
		t.Run(raw, func(t *testing.T) {
			c := fixtureClient(t, func(*http.Request) (*http.Response, error) { return response([]byte(raw), 200), nil })
			if _, err := c.Tokens(context.Background()); err == nil {
				t.Fatal("malformed catalogue metadata accepted")
			}
		})
	}
	c := fixtureClient(t, func(*http.Request) (*http.Response, error) { return response(nil, 429), nil })
	if _, err := c.Tokens(context.Background()); err == nil {
		t.Fatal("catalogue HTTP rejection accepted")
	}
}

func statusBoundaryObject(t *testing.T) map[string]any {
	t.Helper()
	raw := fixtureSigned(t, fixtureObject(fixtureRequest(false)))
	var quote any
	_ = json.Unmarshal(raw, &quote)
	return map[string]any{"correlationId": "public-boundary-status", "quoteResponse": quote, "status": "SUCCESS", "updatedAt": fixtureNow.Format(time.RFC3339), "swapDetails": map[string]any{"intentHashes": []string{"intent"}, "nearTxHashes": []string{"near"}, "originChainTxHashes": []any{map[string]string{"hash": "origin", "explorerUrl": "https://example.invalid/tx/origin"}}, "destinationChainTxHashes": []any{map[string]string{"hash": "target"}}, "amountIn": "10000000", "amountOut": "1", "withdrawFee": "0", "refundReason": ""}}
}

func TestStatusParserRejectsUnboundMalformedAndUnboundedObservations(t *testing.T) {
	for _, kind := range []string{"root", "missing-correlation", "shadow-status", "quote-signature", "dry-quote", "time", "details", "details-type", "amount", "refund-text", "intent-count", "near-count", "intent-empty", "origin-array", "origin-row", "origin-hash", "origin-url", "origin-userinfo", "destination-array", "destination-shadow"} {
		t.Run(kind, func(t *testing.T) {
			obj := statusBoundaryObject(t)
			details := obj["swapDetails"].(map[string]any)
			switch kind {
			case "missing-correlation":
				delete(obj, "correlationId")
			case "shadow-status":
				obj["Status"] = "FAILED"
			case "quote-signature":
				obj["quoteResponse"].(map[string]any)["signature"] = "wrong"
			case "dry-quote":
				var dry any
				_ = json.Unmarshal(fixtureSigned(t, fixtureObject(fixtureRequest(true))), &dry)
				obj["quoteResponse"] = dry
			case "time":
				obj["updatedAt"] = "invalid"
			case "details":
				obj["swapDetails"] = nil
			case "details-type":
				details["intentHashes"] = 1
			case "amount":
				details["depositedAmount"] = "-1"
			case "refund-text":
				details["refundReason"] = "private\ntext"
			case "intent-count":
				details["intentHashes"] = make([]string, 129)
			case "near-count":
				details["nearTxHashes"] = make([]string, 129)
			case "intent-empty":
				details["intentHashes"] = []string{""}
			case "origin-array":
				details["originChainTxHashes"] = "hash"
			case "origin-row":
				details["originChainTxHashes"] = []any{nil}
			case "origin-hash":
				details["originChainTxHashes"] = []any{map[string]string{"hash": ""}}
			case "origin-url":
				details["originChainTxHashes"] = []any{map[string]string{"hash": "origin", "explorerUrl": "http://example.invalid"}}
			case "origin-userinfo":
				details["originChainTxHashes"] = []any{map[string]string{"hash": "origin", "explorerUrl": "https://user:secret@example.invalid"}}
			case "destination-array":
				details["destinationChainTxHashes"] = make([]any, 129)
			case "destination-shadow":
				details["destinationChainTxHashes"] = []any{map[string]string{"hash": "target", "Hash": "foreign"}}
			}
			raw, _ := json.Marshal(obj)
			if kind == "root" {
				raw = []byte(`[]`)
			}
			c := fixtureClient(t, func(*http.Request) (*http.Response, error) { return response(raw, 200), nil })
			if _, err := c.Status(context.Background(), "0x2222222222222222222222222222222222222222", "memo+&not=route"); err == nil {
				t.Fatal("invalid provider observation accepted", kind)
			}
		})
	}
}

func TestQuoteSchemaRejectsEveryUnauthenticatedOrMalformedEconomicField(t *testing.T) {
	for _, kind := range []string{"request-object", "quote-object", "root-field", "request-type", "request-missing", "confidentiality-default", "insured", "rebates", "quote-modifier", "quote-type", "quote-missing", "formatted-start", "formatted-end", "formatted-character", "formatted-many-dots", "formatted-empty", "timestamp", "address", "memo", "deadline", "inactive", "inactive-after", "estimate-type", "estimate-overflow", "estimate-negative", "estimate-large", "estimate-zero", "refund-fee", "withdraw-fee"} {
		t.Run(kind, func(t *testing.T) {
			obj := fixtureObject(fixtureRequest(false))
			request, quote := obj["quoteRequest"].(map[string]any), obj["quote"].(map[string]any)
			valid := false
			switch kind {
			case "request-object":
				obj["quoteRequest"] = nil
			case "quote-object":
				obj["quote"] = nil
			case "root-field":
				delete(obj, "correlationId")
			case "request-type":
				request["slippageTolerance"] = "100"
			case "request-missing":
				delete(request, "refundTo")
			case "confidentiality-default":
				delete(request, "confidentiality")
				valid = true
			case "insured":
				request["insured"] = true
			case "rebates":
				request["rebates"] = []string{"private"}
			case "quote-modifier":
				quote["virtualChainRecipient"] = "foreign"
			case "quote-type":
				quote["amountOut"] = 1
			case "quote-missing":
				delete(quote, "minAmountOut")
			case "formatted-start":
				quote["amountOutFormatted"] = ".1"
			case "formatted-end":
				quote["amountOutUsd"] = "1."
			case "formatted-character":
				quote["amountInUsd"] = "-1"
			case "formatted-many-dots":
				quote["amountInFormatted"] = "1.2.3"
			case "formatted-empty":
				quote["amountInFormatted"] = ""
			case "timestamp":
				obj["timestamp"] = strings.Repeat("t", 41)
			case "address":
				quote["depositAddress"] = ""
			case "memo":
				quote["depositMemo"] = "\n"
			case "deadline":
				quote["deadline"] = "invalid"
			case "inactive":
				quote["timeWhenInactive"] = "invalid"
			case "inactive-after":
				quote["timeWhenInactive"] = fixtureNow.Add(4 * 24 * time.Hour).Format(time.RFC3339)
			case "estimate-type":
				quote["timeEstimate"] = "invalid"
			case "estimate-overflow":
				quote["timeEstimate"] = json.Number("1e1000")
			case "estimate-negative":
				quote["timeEstimate"] = -1
			case "estimate-large":
				quote["timeEstimate"] = 604801
			case "estimate-zero":
				quote["timeEstimate"] = 0
				valid = true
			case "refund-fee":
				quote["refundFee"] = "-1"
			case "withdraw-fee":
				quote["withdrawFee"] = "0.1"
			}
			obj["signature"] = "ed25519:PUBLIC-schema-test"
			raw, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			parsed, err := parseVerifiedQuote(raw)
			if valid {
				if err != nil || parsed.QuoteRequest.Confidentiality != "public" || kind == "estimate-zero" && parsed.Quote.TimeEstimate != "" {
					t.Fatal("documented safe default rejected", err)
				}
			} else if err == nil {
				t.Fatal("malformed quote projection accepted", kind)
			}
		})
	}
}

func TestExactRequestBindingAndHistoricalPublicVerifierRejectInvalidProjections(t *testing.T) {
	raw := fixtureSigned(t, fixtureObject(fixtureRequest(false)))
	q, err := fixtureVerify(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateQuote(q, fixtureRequest(false), fixtureNow); !errors.Is(err, ErrInvalidSignature) {
		t.Fatal("public verifier accepted test key", err)
	}
	for _, kind := range []string{"request-date", "request-mode", "echo-date", "timestamp", "live-expiry"} {
		request, candidate := fixtureRequest(false), q
		switch kind {
		case "request-date":
			request.Deadline = "invalid"
		case "request-mode":
			request.DepositMode = "unsafe"
		case "echo-date":
			candidate.QuoteRequest.Deadline = "invalid"
		case "timestamp":
			candidate.Timestamp = "invalid"
		case "live-expiry":
			candidate.Quote.Deadline = "invalid"
		}
		if validateQuoteBound(candidate, request, fixtureNow) == nil {
			t.Fatal("invalid request echo or expiry bound accepted", kind)
		}
	}
	if _, err = parseVerifiedQuote([]byte(`[]`)); !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("nonobject quote accepted")
	}
	before := bytes.Clone(raw)
	q.Raw = raw
	q.Quote.MinAmountOut = "1"
	_ = ValidateQuote(q, fixtureRequest(false), fixtureNow)
	if !bytes.Equal(raw, before) {
		t.Fatal("bound validation mutated original evidence")
	}
}

func TestLiveQuoteUsesEarliestSignedInactivityBoundary(t *testing.T) {
	request := fixtureRequest(false)
	for _, test := range []struct {
		name, inactive string
		valid          bool
	}{
		{"absent-inactivity", "", true},
		{"expired-inactivity", fixtureNow.Add(-time.Second).Format(time.RFC3339Nano), false},
		{"exact-expiry-margin", fixtureNow.Add(10 * time.Second).Format(time.RFC3339Nano), false},
		{"beyond-expiry-margin", fixtureNow.Add(10*time.Second + time.Nanosecond).Format(time.RFC3339Nano), true},
		{"malformed-inactivity", "invalid", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			obj := fixtureObject(request)
			quote := obj["quote"].(map[string]any)
			if test.inactive == "" {
				delete(quote, "timeWhenInactive")
			} else {
				quote["timeWhenInactive"] = test.inactive
			}
			raw := fixtureSigned(t, obj)
			client := fixtureClient(t, func(*http.Request) (*http.Response, error) { return response(raw, 201), nil })
			_, err := client.Quote(context.Background(), request)
			if test.valid && err != nil || !test.valid && !errors.Is(err, ErrInvalidResponse) {
				t.Fatal("client used a later deadline instead of the signed inactivity boundary", err)
			}
		})
	}
}

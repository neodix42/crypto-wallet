package oneclick

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestUpstreamSignedQuoteAcceptsOptionalUnsignedCorrelationID(t *testing.T) {
	for _, file := range []string{"official-dry.json", "official-live.json", "official-status-quote.json"} {
		t.Run(file, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/" + file)
			if err != nil {
				t.Fatal(err)
			}
			var original map[string]any
			if err := json.Unmarshal(raw, &original); err != nil {
				t.Fatal(err)
			}
			// The official staging vectors carry app fees, which this wallet
			// does not support. Remove only this unsigned metadata to exercise
			// its schema without changing any authenticated field or signature.
			delete(original["quoteRequest"].(map[string]any), "appFees")
			baselineRaw, err := json.Marshal(original)
			if err != nil {
				t.Fatal(err)
			}
			if err := verifyQuoteSignature(baselineRaw, upstreamStagingKey); err != nil {
				t.Fatal("official signature changed when excluded metadata was removed", err)
			}
			baseline, err := parseVerifiedQuote(baselineRaw)
			if err != nil {
				t.Fatal("official signed economic projection was rejected", err)
			}
			hash, err := QuoteHash(baselineRaw)
			if err != nil {
				t.Fatal(err)
			}
			for _, variant := range []struct {
				name    string
				present bool
				value   any
				want    string
			}{
				{name: "omitted"},
				{name: "null", present: true},
				{name: "empty", present: true, value: ""},
				{name: "bounded-trace", present: true, value: strings.Repeat("c", 128), want: strings.Repeat("c", 128)},
			} {
				t.Run(variant.name, func(t *testing.T) {
					var obj map[string]any
					if err := json.Unmarshal(baselineRaw, &obj); err != nil {
						t.Fatal(err)
					}
					delete(obj, "correlationId")
					if variant.present {
						obj["correlationId"] = variant.value
					}
					changed, err := json.Marshal(obj)
					if err != nil {
						t.Fatal(err)
					}
					before := bytes.Clone(changed)
					if changedHash, err := QuoteHash(changed); err != nil || changedHash != hash {
						t.Fatal("unsigned trace metadata changed the economic signature payload", err)
					}
					if err := verifyQuoteSignature(changed, upstreamStagingKey); err != nil {
						t.Fatal("unchanged independent upstream signature rejected", err)
					}
					got, err := parseVerifiedQuote(changed)
					if err != nil || got.CorrelationID != variant.want || got.Signature != baseline.Signature || got.Timestamp != baseline.Timestamp || got.QuoteRequest != baseline.QuoteRequest || got.Quote != baseline.Quote || !bytes.Equal(got.Raw, changed) || !bytes.Equal(changed, before) {
						t.Fatal("optional unsigned trace altered or rejected the authenticated quote", got, err)
					}
					if _, err := VerifyQuote(changed); !errors.Is(err, ErrInvalidSignature) {
						t.Fatal("optional metadata admitted the staging key into production trust", err)
					}
				})
			}
		})
	}
}

func TestStatusOptionalQuoteCorrelationPreservesSignatureAndExactFundingBinding(t *testing.T) {
	for _, name := range []string{"omitted", "null", "empty"} {
		t.Run(name, func(t *testing.T) {
			obj := statusBoundaryObject(t)
			quote := obj["quoteResponse"].(map[string]any)
			originalSignature := quote["signature"]
			originalRaw, _ := json.Marshal(quote)
			original, err := fixtureVerify(originalRaw)
			if err != nil {
				t.Fatal(err)
			}
			delete(quote, "correlationId")
			if name == "null" {
				quote["correlationId"] = nil
			} else if name == "empty" {
				quote["correlationId"] = ""
			}
			raw, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			c := fixtureClient(t, func(r *http.Request) (*http.Response, error) {
				calls++
				if r.Method != "GET" || r.URL.Query().Get("depositAddress") != original.Quote.DepositAddress || r.URL.Query().Get("depositMemo") != original.Quote.DepositMemo {
					t.Fatal("status changed exact original funding identity", r.URL)
				}
				return response(raw, 200), nil
			})
			got, err := c.Status(context.Background(), original.Quote.DepositAddress, original.Quote.DepositMemo)
			if err != nil || calls != 1 || got.Status != "SUCCESS" || got.CorrelationID != "public-boundary-status" || got.QuoteResponse.CorrelationID != "" || got.QuoteResponse.Signature != originalSignature || got.QuoteResponse.Timestamp != original.Timestamp || got.QuoteResponse.QuoteRequest != original.QuoteRequest || got.QuoteResponse.Quote != original.Quote {
				t.Fatal("status could not recover an unchanged signed quote without its unsigned trace", got, err, calls)
			}
			for _, wrong := range [][2]string{{"foreign-deposit", original.Quote.DepositMemo}, {original.Quote.DepositAddress, "foreign-memo"}} {
				if _, err := c.parseStatus(raw, wrong[0], wrong[1]); !errors.Is(err, ErrInvalidResponse) {
					t.Fatal("optional quote metadata weakened original deposit/memo binding", err)
				}
			}
		})
	}
}

func TestOptionalQuoteCorrelationRejectsMalformedMetadataAndSignedTampering(t *testing.T) {
	for _, scenario := range []string{"oversized", "control", "number", "boolean", "array", "object", "case-shadow", "signature", "amount", "minimum", "recipient", "refund", "asset", "memo", "deposit"} {
		t.Run(scenario, func(t *testing.T) {
			obj := statusBoundaryObject(t)
			quote := obj["quoteResponse"].(map[string]any)
			delete(quote, "correlationId")
			want := ErrInvalidResponse
			switch scenario {
			case "oversized":
				quote["correlationId"] = strings.Repeat("c", 129)
			case "control":
				quote["correlationId"] = "trace\nforeign"
			case "number":
				quote["correlationId"] = 1
			case "boolean":
				quote["correlationId"] = false
			case "array":
				quote["correlationId"] = []any{}
			case "object":
				quote["correlationId"] = map[string]any{}
			case "case-shadow":
				quote["CorrelationId"] = "shadow"
			case "signature":
				quote["signature"] = "ed25519:invalid"
				want = ErrInvalidSignature
			case "amount", "minimum", "memo", "deposit":
				fields := map[string]string{"amount": "amountOut", "minimum": "minAmountOut", "memo": "depositMemo", "deposit": "depositAddress"}
				values := map[string]string{"amount": "5000000000000000000000001", "minimum": "4949999999999999999999999", "memo": "foreign-memo", "deposit": "foreign-deposit"}
				quote["quote"].(map[string]any)[fields[scenario]] = values[scenario]
				want = ErrInvalidSignature
			case "recipient", "refund", "asset":
				fields := map[string]string{"recipient": "recipient", "refund": "refundTo", "asset": "destinationAsset"}
				quote["quoteRequest"].(map[string]any)[fields[scenario]] = "foreign"
				want = ErrInvalidSignature
			}
			raw, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			c := fixtureClient(t, func(*http.Request) (*http.Response, error) { calls++; return response(raw, 200), nil })
			if _, err := c.Status(context.Background(), "0x2222222222222222222222222222222222222222", "memo+&not=route"); !errors.Is(err, want) || calls != 1 {
				t.Fatal("malformed metadata or unchanged-signature tampering was accepted/retried", err, calls)
			}
		})
	}
}

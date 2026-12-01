package oneclick

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/decred/base58"
)

const upstreamStagingKey = "ed25519:5J5tkaxyPoR3Q9S8LXfo5bWnXK5Z2bctJ4mB9gENh7co"

func TestOfficialSDKQuoteSignatureVectors(t *testing.T) {
	for _, file := range []string{"official-dry.json", "official-live.json", "official-status-quote.json"} {
		t.Run(file, func(t *testing.T) {
			raw, e := os.ReadFile("testdata/" + file)
			if e != nil {
				t.Fatal(e)
			}
			if e = verifyQuoteSignature(raw, upstreamStagingKey); e != nil {
				t.Fatal("independent upstream signature rejected", e)
			}
			if _, e = VerifyQuote(raw); !errors.Is(e, ErrInvalidSignature) {
				t.Fatal("staging key entered production trust", e)
			}
			root, _ := jsonObject(raw)
			hash, e := QuoteHash(raw)
			if e != nil {
				t.Fatal(e)
			}
			var sig string
			_ = json.Unmarshal(root["signature"], &sig)
			if !ed25519.Verify(base58.Decode(strings.TrimPrefix(upstreamStagingKey, "ed25519:")), []byte(hash), base58.Decode(strings.TrimPrefix(sig, "ed25519:"))) {
				t.Fatal("official Base58-text signature contract changed")
			}
			digest, e := signedPayload(raw)
			if e != nil {
				t.Fatal(e)
			}
			sum := sha256.Sum256(digest)
			if ed25519.Verify(base58.Decode(strings.TrimPrefix(upstreamStagingKey, "ed25519:")), sum[:], base58.Decode(strings.TrimPrefix(sig, "ed25519:"))) {
				t.Fatal("raw digest was mistaken for signed Base58 text")
			}
		})
	}
}

func TestOfficialProjectionExclusionsAndDeadlinePrecedence(t *testing.T) {
	raw, _ := os.ReadFile("testdata/official-live.json")
	original, e := QuoteHash(raw)
	if e != nil {
		t.Fatal(e)
	}
	for _, field := range []string{"correlationId", "sessionId", "appFees", "depositMode", "confidentiality"} {
		var obj map[string]any
		_ = json.Unmarshal(raw, &obj)
		if field == "correlationId" {
			obj[field] = "UNSIGNED"
		} else {
			obj["quoteRequest"].(map[string]any)[field] = "UNSIGNED"
		}
		changed, _ := json.Marshal(obj)
		hash, e := QuoteHash(changed)
		if e != nil || hash != original {
			t.Fatal("upstream exclusion was accidentally included", field, e)
		}
	}
	var obj map[string]any
	_ = json.Unmarshal(raw, &obj)
	obj["quoteRequest"].(map[string]any)["deadline"] = "2026-06-24T19:00:00.000Z"
	changed, _ := json.Marshal(obj)
	hash, e := QuoteHash(changed)
	if e != nil || hash != original {
		t.Fatal("live address deadline does not overwrite request deadline as upstream specifies", e)
	}
	obj["quote"].(map[string]any)["deadline"] = "2026-06-27T19:00:00.000Z"
	changed, _ = json.Marshal(obj)
	if verifyQuoteSignature(changed, upstreamStagingKey) == nil {
		t.Fatal("tampered live deadline accepted")
	}
	for _, field := range []string{"depositAddress", "depositMemo", "amountOut", "minAmountOut", "refundFee", "withdrawFee"} {
		_ = json.Unmarshal(raw, &obj)
		obj["quote"].(map[string]any)[field] = "TAMPERED"
		changed, _ = json.Marshal(obj)
		if verifyQuoteSignature(changed, upstreamStagingKey) == nil {
			t.Fatal("tampered signed output accepted", field)
		}
	}
}

func TestStablePrimitiveJSONMatchesJavaScriptEscaping(t *testing.T) {
	for _, test := range []struct {
		in   any
		want string
	}{
		{"<>&\u2028\u2029雪😀\n\t\"\\", "\"<>&\u2028\u2029雪😀\\n\\t\\\"\\\\\""},
		{json.Number("1.0"), "1"}, {json.Number("-0"), "0"}, {json.Number("1e-7"), "1e-7"}, {json.Number("1e-6"), "0.000001"}, {json.Number("1e21"), "1e+21"},
	} {
		got, e := canonicalPrimitive(test.in)
		if e != nil || string(got) != test.want {
			t.Fatalf("JS serialization mismatch: %q != %q (%v)", got, test.want, e)
		}
	}
}

func FuzzQuoteSignatureParser(f *testing.F) {
	for _, name := range []string{"official-dry.json", "official-live.json", "official-status-quote.json"} {
		raw, _ := os.ReadFile("testdata/" + name)
		f.Add(raw)
	}
	for _, raw := range []string{"", " ", "null", "[]", `{"quote":{},"quote":{}}`, `{"signature":"ed25519:0"}`} {
		f.Add([]byte(raw))
	}
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 65536 {
			return
		}
		before := bytes.Clone(raw)
		_, _ = QuoteHash(raw)
		_, _ = VerifyQuote(raw)
		_, _ = parseVerifiedQuote(raw)
		if !bytes.Equal(raw, before) {
			t.Fatal("parser mutated input")
		}
	})
}

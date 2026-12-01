package oneclick

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestCanonicalSignedPrimitivesMatchJavaScriptAndRejectCompoundData(t *testing.T) {
	for _, test := range []struct {
		input any
		want  string
	}{
		{nil, "null"}, {false, "false"}, {true, "true"},
		{"\b\f\r\x00\x1f", `"\b\f\r\u0000\u001f"`},
		{json.Number("-0.0000"), "0"},
		{json.Number("1.0000000000000002"), "1.0000000000000002"},
		{json.Number("0.000001"), "0.000001"},
		{json.Number("0.00000001"), "1e-8"},
		{json.Number("1000000000000000000000"), "1e+21"},
	} {
		got, err := canonicalPrimitive(test.input)
		if err != nil || string(got) != test.want {
			t.Fatalf("JavaScript primitive changed: got %s want %s (%v)", got, test.want, err)
		}
	}
	for _, invalid := range []any{json.Number("invalid"), json.Number("1e1000"), []any{"nested"}, map[string]any{"nested": "object"}} {
		if _, err := canonicalPrimitive(invalid); !errors.Is(err, ErrInvalidResponse) {
			t.Fatal("unsafe signed primitive accepted", invalid, err)
		}
	}
	for _, test := range []struct {
		value any
		want  bool
	}{{nil, false}, {false, false}, {true, true}, {"", false}, {"x", true}, {json.Number("0"), false}, {json.Number("1"), true}, {json.Number("invalid"), false}, {[]any{}, true}, {map[string]any{}, true}} {
		if truthy(test.value) != test.want {
			t.Fatal("JavaScript optional field truthiness changed", test.value)
		}
	}
}

func TestSignedPayloadRejectsMalformedProjectionBeforeHashing(t *testing.T) {
	for _, kind := range []string{"request", "quote", "dry-missing", "dry-type", "required-missing", "timestamp-missing", "timestamp-type", "compound-amount", "compound-optional"} {
		t.Run(kind, func(t *testing.T) {
			obj := fixtureObject(fixtureRequest(false))
			request, quote := obj["quoteRequest"].(map[string]any), obj["quote"].(map[string]any)
			switch kind {
			case "request":
				obj["quoteRequest"] = []any{}
			case "quote":
				obj["quote"] = nil
			case "dry-missing":
				delete(request, "dry")
			case "dry-type":
				request["dry"] = "false"
			case "required-missing":
				delete(request, "amount")
			case "timestamp-missing":
				delete(obj, "timestamp")
			case "timestamp-type":
				obj["timestamp"] = 1
			case "compound-amount":
				quote["amountIn"] = []any{"1"}
			case "compound-optional":
				request["customRecipientMsg"] = map[string]any{"call": "foreign"}
			}
			raw, err := json.Marshal(obj)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := QuoteHash(raw); !errors.Is(err, ErrInvalidResponse) {
				t.Fatal("unbounded or nonprimitive projection acquired digest", kind, err)
			}
		})
	}
	if _, err := jsonValue([]byte(`{"invalid":`)); !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("malformed JSON primitive accepted")
	}
	valid := fixtureObject(fixtureRequest(false))
	validRaw := fixtureSigned(t, valid)
	var signatureObject map[string]any
	_ = json.Unmarshal(validRaw, &signatureObject)
	delete(signatureObject["quoteRequest"].(map[string]any), "dry")
	invalidSigned, _ := json.Marshal(signatureObject)
	if err := verifyQuoteSignature(invalidSigned, "ed25519:wrong-sized-key"); !errors.Is(err, ErrInvalidSignature) {
		t.Fatal("invalid manager key size accepted", err)
	}
	// Preserve a correctly sized detached signature, then break its projection.
	// It must fail at the hash boundary rather than verify unrelated raw bytes.
	if _, err := fixtureVerify(invalidSigned); !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("malformed payload reached detached signature check", err)
	}
}

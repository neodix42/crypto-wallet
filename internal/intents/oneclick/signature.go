package oneclick

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"math"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/decred/base58"
	"localwallet/internal/chains/chainutil"
)

// The projection and truthy optional fields below follow the official SDK at
// ae8b24e064785c8cba8081263e03e52fed4de089/src/quote-signature.ts. Signing is
// Ed25519 over the UTF-8 Base58 SHA256 text, not the raw digest or raw JSON.
var signedRequestFields = []string{"dry", "swapType", "slippageTolerance", "originAsset", "depositType", "destinationAsset", "amount", "refundTo", "refundType", "recipient", "recipientType", "deadline"}
var signedOptionalRequestFields = []string{"quoteWaitingTimeMs", "referral", "virtualChainRecipient", "virtualChainRefundRecipient", "customRecipientMsg"}
var signedAmountFields = []string{"amountIn", "amountInFormatted", "amountInUsd", "minAmountIn", "amountOut", "amountOutFormatted", "amountOutUsd", "minAmountOut"}
var signedLiveFields = []string{"depositAddress", "depositMemo", "deadline", "timeWhenInactive", "timeEstimate", "refundFee", "withdrawFee"}

func jsonObject(raw []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || len(raw) > maxResponseBytes || !utf8.Valid(raw) || chainutil.CheckJSON(raw) != nil || trimmed[0] != '{' {
		return nil, ErrInvalidResponse
	}
	var result map[string]json.RawMessage
	if json.Unmarshal(raw, &result) != nil || result == nil {
		return nil, ErrInvalidResponse
	}
	return result, nil
}

func jsonValue(raw []byte) (any, error) {
	var value any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if d.Decode(&value) != nil {
		return nil, ErrInvalidResponse
	}
	return value, nil
}

func truthy(v any) bool {
	switch x := v.(type) {
	case nil:
		return false
	case bool:
		return x
	case string:
		return x != ""
	case json.Number:
		n, e := x.Float64()
		return e == nil && n != 0
	default:
		return true
	}
}

func appendJSString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	for _, r := range s {
		switch r {
		case '"', '\\':
			dst = append(dst, '\\', byte(r))
		case '\b':
			dst = append(dst, '\\', 'b')
		case '\f':
			dst = append(dst, '\\', 'f')
		case '\n':
			dst = append(dst, '\\', 'n')
		case '\r':
			dst = append(dst, '\\', 'r')
		case '\t':
			dst = append(dst, '\\', 't')
		default:
			if r < 0x20 {
				const hex = "0123456789abcdef"
				dst = append(dst, '\\', 'u', '0', '0', hex[byte(r)>>4], hex[byte(r)&15])
			} else {
				dst = utf8.AppendRune(dst, r)
			}
		}
	}
	return append(dst, '"')
}

func canonicalPrimitive(v any) ([]byte, error) {
	switch x := v.(type) {
	case nil:
		return []byte("null"), nil
	case bool:
		if x {
			return []byte("true"), nil
		}
		return []byte("false"), nil
	case string:
		return appendJSString(nil, x), nil
	case json.Number:
		n, e := x.Float64()
		if e != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, ErrInvalidResponse
		}
		if n == 0 {
			return []byte("0"), nil
		}
		format := byte('f')
		if math.Abs(n) < 1e-6 || math.Abs(n) >= 1e21 {
			format = 'e'
		}
		s := strconv.FormatFloat(n, format, -1, 64)
		s = strings.ReplaceAll(strings.ReplaceAll(s, "e-0", "e-"), "e+0", "e+")
		return []byte(s), nil
	default:
		return nil, ErrInvalidResponse
	}
}

func signedPayload(raw []byte) ([]byte, error) {
	root, e := jsonObject(raw)
	if e != nil {
		return nil, e
	}
	request, e := jsonObject(root["quoteRequest"])
	if e != nil {
		return nil, e
	}
	quote, e := jsonObject(root["quote"])
	if e != nil {
		return nil, e
	}
	dry, err := jsonValue(request["dry"])
	if err != nil {
		return nil, ErrInvalidResponse
	}
	isDry, ok := dry.(bool)
	if !ok {
		return nil, ErrInvalidResponse
	}
	values := map[string]any{}
	copyFields := func(obj map[string]json.RawMessage, fields []string, optional bool) error {
		for _, key := range fields {
			encoded, present := obj[key]
			if !present {
				if optional {
					continue
				}
				return ErrInvalidResponse
			}
			v, err := jsonValue(encoded)
			if err != nil {
				return err
			}
			if !optional || truthy(v) {
				values[key] = v
			}
		}
		return nil
	}
	if copyFields(request, signedRequestFields, false) != nil || copyFields(request, signedOptionalRequestFields, true) != nil || copyFields(quote, signedAmountFields, false) != nil {
		return nil, ErrInvalidResponse
	}
	if !isDry && copyFields(quote, signedLiveFields, true) != nil {
		return nil, ErrInvalidResponse
	}
	timestamp, e := jsonValue(root["timestamp"])
	if e != nil {
		return nil, e
	}
	if _, ok := timestamp.(string); !ok {
		return nil, ErrInvalidResponse
	}
	values["timestamp"] = timestamp
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	result := []byte{'{'}
	for i, k := range keys {
		if i > 0 {
			result = append(result, ',')
		}
		result = appendJSString(result, k)
		result = append(result, ':')
		v, err := canonicalPrimitive(values[k])
		if err != nil {
			return nil, err
		}
		result = append(result, v...)
	}
	return append(result, '}'), nil
}

// QuoteHash reproduces the official SDK's stable JSON/SHA256/Base58 digest.
// A digest alone authenticates nothing; use VerifyQuote before consuming data.
func QuoteHash(raw []byte) (string, error) {
	payload, e := signedPayload(raw)
	if e != nil {
		return "", e
	}
	digest := sha256.Sum256(payload)
	return base58.Encode(digest[:]), nil
}

func verifyQuoteSignature(raw []byte, publicKey string) error {
	root, e := jsonObject(raw)
	if e != nil {
		return e
	}
	var signature string
	if json.Unmarshal(root["signature"], &signature) != nil || len(signature) > 128 {
		return ErrInvalidSignature
	}
	decode := func(s string) []byte { return base58.Decode(strings.TrimPrefix(s, "ed25519:")) }
	key, sig := decode(publicKey), decode(signature)
	if len(key) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
		return ErrInvalidSignature
	}
	hash, e := QuoteHash(raw)
	if e != nil {
		return e
	}
	if !ed25519.Verify(key, []byte(hash), sig) {
		return ErrInvalidSignature
	}
	return nil
}

package oneclick

import (
	"bytes"
	"encoding/json"
	"math"
	"math/big"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"localwallet/internal/chains/chainutil"
)

func text(s string, limit int, empty bool) bool {
	if len(s) > limit || !utf8.ValidString(s) || !empty && s == "" {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}
func integer(s string, positive bool) bool {
	n, e := chainutil.Big(s, 256)
	return e == nil && (!positive || n.Sign() > 0)
}
func atMost(a, b string) bool {
	x, ok := new(big.Int).SetString(a, 10)
	y, other := new(big.Int).SetString(b, 10)
	return ok && other && x.Cmp(y) <= 0
}
func decimalText(s string) bool {
	if s == "" || len(s) > 160 || strings.Count(s, ".") > 1 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && r != '.' {
			return false
		}
	}
	if s[0] == '.' || s[len(s)-1] == '.' {
		return false
	}
	return true
}
func instant(s string) (time.Time, error) {
	if len(s) > 40 {
		return time.Time{}, ErrInvalidResponse
	}
	t, e := time.Parse(time.RFC3339Nano, s)
	if e != nil {
		return t, ErrInvalidResponse
	}
	return t, nil
}

func canonicalRequest(r QuoteRequest) (QuoteRequest, error) {
	deadline, e := instant(r.Deadline)
	if e != nil {
		return QuoteRequest{}, ErrInvalidRequest
	}
	r.Deadline = deadline.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
	return r, nil
}

func validateRequest(r QuoteRequest, now time.Time) error {
	if r.SwapType != "EXACT_INPUT" || r.DepositType != "ORIGIN_CHAIN" || r.RecipientType != "DESTINATION_CHAIN" || r.RefundType != "ORIGIN_CHAIN" || r.Confidentiality != "public" || r.SlippageTolerance < 0 || r.SlippageTolerance > 10000 || r.QuoteWaitingTimeMS < 0 || r.QuoteWaitingTimeMS > 10000 || r.DepositMode != "" && r.DepositMode != "SIMPLE" && r.DepositMode != "MEMO" || !text(r.OriginAsset, 512, false) || !text(r.DestinationAsset, 512, false) || r.OriginAsset == r.DestinationAsset || !text(r.RefundTo, 256, false) || !text(r.Recipient, 256, false) || !integer(r.Amount, true) {
		return ErrInvalidRequest
	}
	deadline, e := instant(r.Deadline)
	if e != nil {
		return ErrInvalidRequest
	}
	if !now.IsZero() && (!deadline.After(now.Add(10*time.Second)) || deadline.After(now.Add(7*24*time.Hour))) {
		return ErrInvalidRequest
	}
	return nil
}

// Decode a projection of exact field names. encoding/json's case-insensitive
// struct matching must never let an unsigned AmountOut/DepositAddress alias
// overwrite its authenticated lower-camel-case field.
func project(obj map[string]json.RawMessage, fields, required []string, out any) error {
	clean := map[string]json.RawMessage{}
	for key := range obj {
		for _, expected := range fields {
			if key != expected && strings.EqualFold(key, expected) {
				return ErrInvalidResponse
			}
		}
	}
	for _, k := range fields {
		if v, ok := obj[k]; ok {
			clean[k] = v
		}
	}
	for _, k := range required {
		v, ok := clean[k]
		if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return ErrInvalidResponse
		}
	}
	b, e := json.Marshal(clean)
	if e != nil || json.Unmarshal(b, out) != nil {
		return ErrInvalidResponse
	}
	return nil
}
func emptyArray(obj map[string]json.RawMessage, key string) bool {
	v, ok := obj[key]
	if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return true
	}
	var values []json.RawMessage
	return json.Unmarshal(v, &values) == nil && len(values) == 0
}
func absentString(obj map[string]json.RawMessage, key string) bool {
	v, ok := obj[key]
	if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
		return true
	}
	var s string
	return json.Unmarshal(v, &s) == nil && s == ""
}

func parseVerifiedQuote(raw []byte) (QuoteResponse, error) {
	var response QuoteResponse
	root, e := jsonObject(raw)
	if e != nil {
		return response, e
	}
	request, e := jsonObject(root["quoteRequest"])
	if e != nil {
		return response, e
	}
	quote, e := jsonObject(root["quote"])
	if e != nil {
		return response, e
	}
	// The status API may omit/null the original quote's unsigned trace ID.
	// Timestamp and signature still authenticate the complete economic payload.
	if project(root, []string{"correlationId", "timestamp", "signature"}, []string{"timestamp", "signature"}, &response) != nil {
		return response, ErrInvalidResponse
	}
	requestFields := append(append([]string{}, signedRequestFields...), "confidentiality", "depositMode", "quoteWaitingTimeMs")
	if project(request, requestFields, signedRequestFields, &response.QuoteRequest) != nil {
		return response, ErrInvalidResponse
	}
	if response.QuoteRequest.Confidentiality == "" {
		response.QuoteRequest.Confidentiality = "public"
	}
	if validateRequest(response.QuoteRequest, time.Time{}) != nil || !emptyArray(request, "appFees") || !emptyArray(request, "rebates") {
		return response, ErrInvalidResponse
	}
	for _, key := range []string{"referral", "virtualChainRecipient", "virtualChainRefundRecipient", "customRecipientMsg"} {
		if !absentString(request, key) || !absentString(quote, key) {
			return response, ErrInvalidResponse
		}
	}
	if v, ok := request["insured"]; ok && !bytes.Equal(bytes.TrimSpace(v), []byte("null")) && !bytes.Equal(bytes.TrimSpace(v), []byte("false")) {
		return response, ErrInvalidResponse
	}
	quoteFields := append(append([]string{}, signedAmountFields...), signedLiveFields...)
	if project(quote, quoteFields, signedAmountFields, &response.Quote) != nil {
		return response, ErrInvalidResponse
	}
	q := &response.Quote
	if !text(response.CorrelationID, 128, true) || !text(response.Signature, 128, false) || !integer(q.AmountIn, true) || !integer(q.MinAmountIn, true) || !integer(q.AmountOut, true) || !integer(q.MinAmountOut, true) || q.AmountIn != response.QuoteRequest.Amount || q.MinAmountIn != q.AmountIn || !atMost(q.MinAmountOut, q.AmountOut) || !decimalText(q.AmountInFormatted) || !decimalText(q.AmountOutFormatted) || !decimalText(q.AmountInUSD) || !decimalText(q.AmountOutUSD) {
		return response, ErrInvalidResponse
	}
	// A valid manager signature does not widen the user's approved slippage.
	// Match the API's atomic-unit floor using integers, including one-unit lots.
	output, _ := new(big.Int).SetString(q.AmountOut, 10)
	minimum, _ := new(big.Int).SetString(q.MinAmountOut, 10)
	floor := new(big.Int).Mul(output, big.NewInt(int64(10000-response.QuoteRequest.SlippageTolerance)))
	floor.Quo(floor, big.NewInt(10000))
	if minimum.Cmp(floor) < 0 {
		return response, ErrInvalidResponse
	}
	if _, e = instant(response.Timestamp); e != nil {
		return response, e
	}
	if response.QuoteRequest.Dry {
		// Upstream includes optional fee/ETA fields in some dry responses, but
		// its dry signature authenticates only the eight amount fields.
		q.DepositAddress, q.DepositMemo, q.Deadline, q.TimeWhenInactive, q.TimeEstimate, q.RefundFee, q.WithdrawFee = "", "", "", "", "", "", ""
	} else {
		if !text(q.DepositAddress, 256, false) || !text(q.DepositMemo, 512, true) {
			return response, ErrInvalidResponse
		}
		expires, e := instant(q.Deadline)
		if e != nil {
			return response, e
		}
		if q.TimeWhenInactive != "" {
			inactive, e := instant(q.TimeWhenInactive)
			if e != nil || inactive.After(expires) {
				return response, ErrInvalidResponse
			}
		}
		if q.TimeEstimate != "" {
			n, e := q.TimeEstimate.Float64()
			if e != nil || math.IsInf(n, 0) || n < 0 || n > 604800 {
				return response, ErrInvalidResponse
			}
			if n == 0 {
				q.TimeEstimate = ""
			}
		}
		if q.RefundFee != "" && !integer(q.RefundFee, false) || q.WithdrawFee != "" && !integer(q.WithdrawFee, false) {
			return response, ErrInvalidResponse
		}
	}
	response.Raw = bytes.Clone(raw)
	return response, nil
}

// VerifyQuote authenticates the fixed production manager key and safe public
// exact-input schema. It accepts historical signatures for read-only recovery;
// ValidateQuote additionally binds a fresh request and its expiration.
func VerifyQuote(raw []byte) (QuoteResponse, error) {
	if e := verifyQuoteSignature(raw, ManagerPublicKey); e != nil {
		return QuoteResponse{}, e
	}
	return parseVerifiedQuote(raw)
}

func validateQuoteBound(response QuoteResponse, request QuoteRequest, now time.Time) error {
	var e error
	request, e = canonicalRequest(request)
	if e != nil {
		return e
	}
	if validateRequest(request, now) != nil {
		return ErrInvalidRequest
	}
	echo := response.QuoteRequest
	echo, e = canonicalRequest(echo)
	if e != nil {
		return ErrInvalidResponse
	}
	// The service fills the default deposit mode; actual execution uses the
	// signed deposit memo/address rather than trusting this unsigned enum.
	if request.DepositMode == "" {
		echo.DepositMode = ""
	}
	if echo != request {
		return ErrInvalidResponse
	}
	timestamp, e := instant(response.Timestamp)
	if e != nil || timestamp.After(now.Add(time.Minute)) || timestamp.Before(now.Add(-5*time.Minute)) {
		return ErrInvalidResponse
	}
	if !request.Dry {
		expires, e := instant(response.Quote.Deadline)
		if e != nil {
			return ErrInvalidResponse
		}
		if response.Quote.TimeWhenInactive != "" {
			inactive, err := instant(response.Quote.TimeWhenInactive)
			if err != nil {
				return ErrInvalidResponse
			}
			if inactive.Before(expires) {
				expires = inactive
			}
		}
		if !expires.After(now.Add(10 * time.Second)) {
			return ErrInvalidResponse
		}
	}
	return nil
}

func ValidateQuote(response QuoteResponse, request QuoteRequest, now time.Time) error {
	verified, e := VerifyQuote(response.Raw)
	if e != nil {
		return e
	}
	// A Go caller must consume the authenticated projection, not a mutated DTO.
	a, b := response, verified
	a.Raw, b.Raw = nil, nil
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	if !bytes.Equal(x, y) {
		return ErrInvalidResponse
	}
	return validateQuoteBound(verified, request, now)
}

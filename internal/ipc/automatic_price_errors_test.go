package ipc

import (
	"errors"
	"fmt"
	"testing"
)

func TestAutomaticPriceLimitOnlyAcceptsAuthoredFixedCategory(t *testing.T) {
	for _, code := range []string{"EXCHANGE_AUTOMATIC_PRICE_LIMIT", "EXCHANGE_AUTOMATIC_ORDER_LIMIT", "EXCHANGE_AUTOMATIC_APPROVAL_EXPIRED", "EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH", "EXCHANGE_AUTOMATIC_FILL_BELOW_MINIMUM", "EXCHANGE_AUTOMATIC_MARKET_UNAVAILABLE", "EXCHANGE_AUTOMATIC_PERMISSIONS"} {
		if PublicErrorCode(fmt.Errorf("private provider body: %w", NewRequestError(code))) != code || PublicErrorCode(errors.New(code)) != "REQUEST_FAILED_STATE_UNKNOWN" || SafeErrorCode(code+" private body") != "REQUEST_FAILED_STATE_UNKNOWN" {
			t.Fatal("automatic-swap diagnostic lost its structural trust boundary", code)
		}
	}
}

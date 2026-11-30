package ipc

import (
	"errors"
	"fmt"
	"testing"
)

func TestAutomaticPriceLimitOnlyAcceptsAuthoredFixedCategory(t *testing.T) {
	const code = "EXCHANGE_AUTOMATIC_PRICE_LIMIT"
	if PublicErrorCode(fmt.Errorf("private provider body: %w", NewRequestError(code))) != code || PublicErrorCode(errors.New(code)) != "REQUEST_FAILED_STATE_UNKNOWN" || SafeErrorCode(code+" private body") != "REQUEST_FAILED_STATE_UNKNOWN" {
		t.Fatal("price-limit diagnostic lost its structural trust boundary")
	}
}

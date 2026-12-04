package ipc

import (
	"errors"
	"fmt"
	"testing"
)

func TestIntentsSourcePreparationProofAcceptsOnlyAuthoredFixedCauses(t *testing.T) {
	for _, cause := range []string{"NEAR_NATIVE_FUNDS_INSUFFICIENT", "PAYMENT_QUOTE_UNAVAILABLE", "PAYMENT_QUOTE_INSUFFICIENT_FUNDS", "NEAR_TOKEN_NATIVE_FUNDS_INSUFFICIENT", "CHAIN_DATA_INVALID", "NETWORK_TIMEOUT", "PROVIDER_RATE_LIMITED"} {
		err := NewIntentsSourcePrepareError(cause)
		code := PublicErrorCode(fmt.Errorf("PRIVATE_PROVIDER_BODY: %w", err))
		if got, ok := IntentsSourcePrepareErrorCause(code); !ok || got != cause || SafeErrorCode(code) != code {
			t.Fatal("fixed source preparation proof lost its cause", code, got, ok)
		}
		if PublicErrorCode(errors.New(code)) != "REQUEST_FAILED_STATE_UNKNOWN" {
			t.Fatal("raw provider text forged a no-payment proof")
		}
	}
	for _, cause := range []string{"", "PAYMENT_PENDING", "PAYMENT_PENDING_UNAVAILABLE", "REQUEST_FAILED_STATE_UNKNOWN", "NEAR_NATIVE_FUNDS_INSUFFICIENT PRIVATE_BODY", "INTENTS_SOURCE_PREPARE__PAYMENT_QUOTE_UNAVAILABLE", "TRANSACTION_FAILED", "STORAGE_UNAVAILABLE"} {
		if PublicErrorCode(NewIntentsSourcePrepareError(cause)) != "REQUEST_FAILED_STATE_UNKNOWN" {
			t.Fatal("unsupported cause became a no-payment proof", cause)
		}
	}
}

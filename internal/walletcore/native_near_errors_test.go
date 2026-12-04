package walletcore

import (
	"errors"
	"fmt"
	"testing"

	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
)

func TestNativeNEARFundsFailureIsNotAProviderFeeFailure(t *testing.T) {
	const private = "PRIVATE_PROVIDER_BODY_CANARY"
	cause := fmt.Errorf("%s: %w", private, &near.InsufficientFeeBalanceError{FeeAsset: "near-mainnet:native", MaxFee: "1000", StorageReserve: "2000", Available: "999"})
	if got := publicRequestErrorCode(cause); got != "NEAR_NATIVE_FUNDS_INSUFFICIENT" {
		t.Fatal("ordinary NEAR send hid insufficient funds", got)
	}
	quoted := paymentQuoteError(cause)
	if got := ipc.PublicErrorCode(quoted); got != "NEAR_NATIVE_FUNDS_INSUFFICIENT" {
		t.Fatal("NEAR quote pretended the provider could not estimate fees", got)
	}
	proof := ipc.NewIntentsSourcePrepareError(ipc.PublicErrorCode(quoted))
	if got, ok := ipc.IntentsSourcePrepareErrorCause(ipc.PublicErrorCode(proof)); !ok || got != "NEAR_NATIVE_FUNDS_INSUFFICIENT" {
		t.Fatal("Intents source preparation lost its known prepayment cause", proof)
	}
	for _, raw := range []string{"NEAR_NATIVE_FUNDS_INSUFFICIENT", "NEAR_NATIVE_FUNDS_INSUFFICIENT " + private} {
		if publicRequestErrorCode(errors.New(raw)) != "REQUEST_FAILED_STATE_UNKNOWN" || ipc.PublicErrorCode(paymentQuoteError(errors.New(raw))) != "PAYMENT_QUOTE_UNAVAILABLE" {
			t.Fatal("provider error text impersonated checked insufficient funds")
		}
	}
}

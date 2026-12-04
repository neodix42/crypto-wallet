package walletsigner

import (
	"errors"
	"fmt"
	"testing"

	"localwallet/internal/chains/near"
)

func TestNativeNEARFundsFailureKeepsItsTypedPublicCause(t *testing.T) {
	if code := requestErrorCode(fmt.Errorf("PRIVATE_PROVIDER_BODY: %w", &near.InsufficientFeeBalanceError{})); code != "NEAR_NATIVE_FUNDS_INSUFFICIENT" {
		t.Fatal("private dispatch lost the checked NEAR budget failure", code)
	}
	if code := requestErrorCode(errors.New("NEAR_NATIVE_FUNDS_INSUFFICIENT PRIVATE_PROVIDER_BODY")); code == "NEAR_NATIVE_FUNDS_INSUFFICIENT" {
		t.Fatal("provider text forged a native NEAR funds failure")
	}
}

package walletsigner

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
)

func TestNEARTokenFailuresLeaveSignerAsFixedCategoriesOnly(t *testing.T) {
	for _, test := range []struct {
		err  error
		code string
	}{
		{near.ErrTokenSenderUnregistered, "NEAR_TOKEN_SENDER_UNREGISTERED"},
		{near.ErrTokenRecipientUnregistered, "NEAR_TOKEN_RECIPIENT_UNREGISTERED"},
		{near.ErrTokenBalanceInsufficient, "NEAR_TOKEN_BALANCE_INSUFFICIENT"},
		{near.ErrTokenNativeFundsInsufficient, "NEAR_TOKEN_NATIVE_FUNDS_INSUFFICIENT"},
		{near.ErrTokenPolicyChanged, "NEAR_TOKEN_POLICY_CHANGED"},
		{near.ErrTokenStorageUnsupported, "NEAR_TOKEN_STORAGE_UNSUPPORTED"},
		{near.ErrTokenRegistrationChanged, "NEAR_TOKEN_REGISTRATION_CHANGED"},
		{near.ErrTokenObservationUnavailable, "NEAR_TOKEN_OBSERVATION_UNAVAILABLE"},
	} {
		if code := requestErrorCode(fmt.Errorf("PRIVATE-CANARY-provider-body: %w", test.err)); code != test.code || ipc.SafeErrorCode(code) != code {
			t.Fatal("signer lost safe NEAR token failure", code)
		}
		if requestErrorCode(errors.New(test.code)) != "REQUEST_DENIED" {
			t.Fatal("provider string forged signer category")
		}
	}
	if code := requestErrorCode(errors.Join(near.ErrTokenObservationUnavailable, context.Canceled)); code != "REQUEST_CANCELLED" {
		t.Fatal("token layer hid read cancellation", code)
	}
	if code := requestErrorCode(errors.Join(near.ErrTokenObservationUnavailable, &chainutil.HTTPError{Status: 429})); code != "PROVIDER_RATE_LIMITED" {
		t.Fatal("token layer hid provider quota failure", code)
	}
}

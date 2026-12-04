package walletcore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
)

func TestNEARTokenFailuresKeepFixedPublicReasonsAcrossCoordinatorIPC(t *testing.T) {
	const private = "PRIVATE-CANARY-near-provider-body-and-credential-path"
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
		code := publicRequestErrorCode(fmt.Errorf("%s: %w", private, test.err))
		if code != test.code || ipc.SafeErrorCode(code) != code {
			t.Fatal("NEAR token reason became unknown", code, test.code)
		}
		var wire bytes.Buffer
		if err := (&ipc.Channel{W: &wire}).Write(ipc.Message{Version: 1, ID: "public-test", Session: "public-fixture-session", Method: "prepare", Body: []byte("null"), Error: code}); err != nil || bytes.Contains(wire.Bytes(), []byte(private)) {
			t.Fatal("private provider context escaped the public error frame", err)
		}
		if publicRequestErrorCode(errors.New(test.code+" "+private)) != "REQUEST_FAILED_STATE_UNKNOWN" {
			t.Fatal("provider text spoofed a token category")
		}
	}
	// A cancelled read remains cancellation even when a token-observation layer
	// adds context; it cannot become a persistent generic token failure.
	if code := publicRequestErrorCode(errors.Join(near.ErrTokenObservationUnavailable, context.Canceled)); code != "REQUEST_CANCELLED" {
		t.Fatal("token layer hid read cancellation", code)
	}
	if code := publicRequestErrorCode(errors.Join(near.ErrTokenObservationUnavailable, &chainutil.HTTPError{Status: 429})); code != "PROVIDER_RATE_LIMITED" {
		t.Fatal("token layer hid provider quota failure", code)
	}
}

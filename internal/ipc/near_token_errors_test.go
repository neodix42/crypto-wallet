package ipc

import (
	"errors"
	"fmt"
	"testing"
)

func TestNEARTokenCodesRequireAuthoredIPCError(t *testing.T) {
	for _, code := range []string{
		"NEAR_TOKEN_SENDER_UNREGISTERED", "NEAR_TOKEN_RECIPIENT_UNREGISTERED",
		"NEAR_TOKEN_BALANCE_INSUFFICIENT", "NEAR_TOKEN_NATIVE_FUNDS_INSUFFICIENT",
		"NEAR_TOKEN_POLICY_CHANGED", "NEAR_TOKEN_STORAGE_UNSUPPORTED",
		"NEAR_TOKEN_REGISTRATION_CHANGED", "NEAR_TOKEN_OBSERVATION_UNAVAILABLE",
	} {
		if got := PublicErrorCode(fmt.Errorf("PRIVATE-CANARY: %w", NewRequestError(code))); got != code {
			t.Fatal("authored NEAR failure lost across IPC", code, got)
		}
		if PublicErrorCode(errors.New(code)) != "REQUEST_FAILED_STATE_UNKNOWN" || SafeErrorCode(code+" PRIVATE-CANARY") != "REQUEST_FAILED_STATE_UNKNOWN" {
			t.Fatal("untrusted provider text forged NEAR category", code)
		}
	}
}

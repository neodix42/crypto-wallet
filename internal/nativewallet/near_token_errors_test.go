package nativewallet

import (
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/ipc"
)

func TestNEARTokenFailureDialogsExplainActualPreconditionWithoutProviderText(t *testing.T) {
	const private = "PRIVATE-CANARY-provider-body-and-api-key"
	for _, test := range []struct {
		code, detail string
	}{
		{"NEAR_TOKEN_SENDER_UNREGISTERED", "sending address"},
		{"NEAR_TOKEN_RECIPIENT_UNREGISTERED", "recipient"},
		{"NEAR_TOKEN_BALANCE_INSUFFICIENT", "tokens"},
		{"NEAR_TOKEN_NATIVE_FUNDS_INSUFFICIENT", "native NEAR"},
		{"NEAR_TOKEN_POLICY_CHANGED", "code or metadata"},
		{"NEAR_TOKEN_STORAGE_UNSUPPORTED", "storage requirement"},
		{"NEAR_TOKEN_REGISTRATION_CHANGED", "changed since preparation"},
		{"NEAR_TOKEN_OBSERVATION_UNAVAILABLE", "NEAR provider"},
	} {
		a, _, _ := fixture(t)
		a.reportError("Preparing payment and fresh transaction fee…", fmt.Errorf("%s: %w", private, ipc.NewRequestError(test.code)))
		view := a.view()
		if view.ErrorNotice == nil || view.ErrorNotice.Code != test.code || !strings.Contains(view.ErrorNotice.Message, test.detail) || strings.Contains(viewText(view), private) {
			t.Fatal("NEAR failure dialog lost its actionable private-safe reason", test.code)
		}
		for _, misleading := range []string{"without a classified public reason", "may have been sent", "No payment was prepared or sent"} {
			if strings.Contains(view.ErrorNotice.Message, misleading) {
				t.Fatal("token cause was confused with operation certainty", view.ErrorNotice.Message)
			}
		}
	}
}

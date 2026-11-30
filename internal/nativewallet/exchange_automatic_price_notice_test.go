package nativewallet

import (
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/ipc"
)

func TestAutomaticPriceLimitExplainsPreservedOriginalsWithoutProviderText(t *testing.T) {
	a, _, _ := fixture(t)
	a.reportError("Continue automatic Bybit swap", fmt.Errorf("PRIVATE_PROVIDER_CANARY: %w", ipc.NewRequestError("EXCHANGE_AUTOMATIC_PRICE_LIMIT")))
	v := a.view()
	if v.ErrorNotice == nil || v.ErrorNotice.Code != "EXCHANGE_AUTOMATIC_PRICE_LIMIT" || !strings.Contains(v.ErrorNotice.Message, "approved minimum") || !strings.Contains(v.ErrorNotice.Message, "No new spot order") || !strings.Contains(v.ErrorNotice.Message, "completed transfer remain recorded") || strings.Contains(viewText(v), "CANARY") || v.Status != "" {
		t.Fatal("price limit failure lost the exact cause, original-stage guidance or redaction", v.ErrorNotice)
	}
}

func TestAutomaticStageFailureExplainsSpecificGuardWithoutProviderText(t *testing.T) {
	for code, reason := range map[string]string{
		"EXCHANGE_AUTOMATIC_ORDER_LIMIT":        "quantity increments",
		"EXCHANGE_AUTOMATIC_APPROVAL_EXPIRED":   "approval expired",
		"EXCHANGE_AUTOMATIC_ORIGINAL_MISMATCH":  "original request does not match",
		"EXCHANGE_AUTOMATIC_FILL_BELOW_MINIMUM": "original spot order executed",
		"EXCHANGE_AUTOMATIC_MARKET_UNAVAILABLE": "saved pair",
		"EXCHANGE_AUTOMATIC_PERMISSIONS":        "Spot Trade permission",
	} {
		t.Run(code, func(t *testing.T) {
			a, _, _ := fixture(t)
			a.reportError("Continue automatic Bybit swap", fmt.Errorf("PRIVATE_PROVIDER_CANARY: %w", ipc.NewRequestError(code)))
			v := a.view()
			if v.ErrorNotice == nil || v.ErrorNotice.Code != code || !strings.Contains(v.ErrorNotice.Message, reason) || strings.Contains(viewText(v), "CANARY") || v.Status != "" {
				t.Fatal("automatic-swap guard lost its actionable reason or redaction", v.ErrorNotice)
			}
		})
	}
}

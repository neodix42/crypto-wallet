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

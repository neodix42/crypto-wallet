package nativewallet

import (
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/ipc"
)

func TestSpotResponseFieldErrorsExplainOriginalReadWithoutProviderValues(t *testing.T) {
	for field, hint := range map[string]string{
		"RESPONSE": "JSON envelope", "PAGE": "record list", "CURSOR": "pagination cursor", "CATEGORY": "spot category",
		"IDENTITY": "execution identity", "SIDE": "Buy or Sell", "ORDER_TYPE": "order type", "ORDER_QTY": "order quantity",
		"MARKET_UNIT": "baseCoin or quoteCoin", "LEVERAGE": "unleveraged account", "CUM_EXEC_QTY": "cumulative executed quantity",
		"CUM_EXEC_VALUE": "cumulative executed value", "CUM_EXEC_FEE": "cumulative trading fee", "AVG_PRICE": "average execution price",
		"ORDER_STATUS": "order status", "REJECT_REASON": "rejection field", "EXEC_PRICE": "execution price", "EXEC_QTY": "execution quantity",
		"EXEC_VALUE": "execution value", "EXEC_FEE": "execution fee", "FEE_CURRENCY": "fee currency", "EXTRA_FEES": "tax details",
	} {
		for _, stage := range []string{"EXECUTIONS", "ORDER_STATUS"} {
			a, _, _ := fixture(t)
			a.reportError("Check original Bybit swap", fmt.Errorf("PRIVATE_PROVIDER_BODY_CANARY: %w", ipc.NewExchangeReadError(stage, "SPOT_"+field)))
			view := a.view()
			if view.ErrorNotice == nil || !strings.Contains(view.ErrorNotice.Message, hint) || !strings.Contains(view.ErrorNotice.Message, "original request") || !strings.Contains(view.ErrorNotice.Message, "does not prove the trade failed") || strings.Contains(viewText(view), "CANARY") {
				t.Fatal("spot diagnostic lost its exact cause or exposed a provider value", field, view.ErrorNotice)
			}
		}
	}
}

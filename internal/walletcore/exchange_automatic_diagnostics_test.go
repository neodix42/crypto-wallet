package walletcore

import (
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
)

func TestAutomaticStageThreeReportsExactStoppedGuardAndKeepsCompletedOriginals(t *testing.T) {
	for _, scenario := range []struct{ name, code string }{
		{"expired", "EXCHANGE_AUTOMATIC_APPROVAL_EXPIRED"},
		{"permissions", "EXCHANGE_AUTOMATIC_PERMISSIONS"},
		{"unified", "EXCHANGE_UNIFIED_REQUIRED"},
		{"market", "EXCHANGE_AUTOMATIC_MARKET_UNAVAILABLE"},
		{"amount-limit", "EXCHANGE_AUTOMATIC_ORDER_LIMIT"},
		{"partial-fill", "EXCHANGE_AUTOMATIC_FILL_BELOW_MINIMUM"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			c, api, adapter, path, request := automaticSlipCoordinator(t, "Buy", 8)
			ready := automaticSlipReachTrade(t, c, api, request)
			minimum := c.automaticSwap.minimumTradeOutput
			automaticSlipFreshFill(t, api, "3.757", "0.001")
			switch scenario.name {
			case "expired":
				c.automaticSwap.grantExpiry = time.Now().Add(-time.Second)
			case "permissions":
				api.info.Permissions.Spot = nil
			case "unified":
				api.info.UTA = 0
			case "market":
				c.automaticSwap.view.Symbol = "BTCUSDT"
			case "amount-limit":
				api.instrument.LotSizeFilter.MinOrderAmt = "101"
			case "partial-fill":
				api.baseQuantity, api.quoteQuantity, api.tradeFee, api.netOutput = "1", "3.757", "0.001", "0.999"
				api.findOrder = func(symbol, link string) (*bybit.Order, error) {
					return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Buy", OrderType: "Market", Qty: api.order.Qty, MarketUnit: "quoteCoin", IsLeverage: "0", OrderStatus: "PartiallyFilledCanceled", CumExecQty: "1", CumExecValue: "3.757"}, nil
				}
			}
			stopped := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
			posts, operations := 1, 1
			if scenario.name == "partial-fill" {
				posts, operations = 2, 2
			}
			if stopped.State != "STOPPED" || stopped.Code != scenario.code || stopped.Stage != 3 || stopped.Progress != 2 || stopped.Steps[0].OperationID != ready.Steps[0].OperationID || stopped.Steps[1].OperationID != ready.Steps[1].OperationID || c.automaticSwap.minimumTradeOutput != minimum || api.posts != posts || adapter.submits != 1 || independentExchangeOperationCount(t, path) != operations {
				t.Fatal("specific stopped guard lost its diagnostic, original operations or immutable minimum", stopped)
			}
			// Checking the stopped workflow cannot retry the spot order or move
			// funds after a partial fill, even when a provider is available.
			again := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
			if again.Code != scenario.code || api.posts != posts {
				t.Fatal("stopped guard authorized another operation", again)
			}
		})
	}
}

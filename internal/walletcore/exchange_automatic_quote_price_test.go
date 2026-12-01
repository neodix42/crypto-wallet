package walletcore

import (
	"testing"
)

func TestAutomaticQuotePriceUsesExecutableSideAndSurvivesSavedRestore(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			c, api, _, path, request := automaticDestinationCoordinator(t, side)
			api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = "5", "4.9", "5.1"
			out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
			if err != nil {
				t.Fatal(err)
			}
			quote := out.(automaticSwapView)
			want := "4.9"
			if side == "Buy" {
				want = "5.1"
			}
			if quote.QuotePrice != want || api.posts != 0 {
				t.Fatal("quote used last trade or opposite side price, or gained economic authority", quote.QuotePrice)
			}
			automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			record := saveAutomaticFixtureRecord(t, c, path)
			if record.Policy.QuotePrice != want {
				t.Fatal("approval omitted the original quote price")
			}
			automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
			c.automaticSwap = nil
			api.ticker.Bid1Price, api.ticker.Ask1Price = "6.9", "7.1"
			out, err = c.handle(message("exchangeAutomaticSwapList", struct{}{}))
			if err != nil {
				t.Fatal(err)
			}
			list := out.(automaticSwapList)
			if len(list.Swaps) != 1 || list.Swaps[0].QuotePrice != want {
				t.Fatal("saved display replaced original reference with a later observation")
			}
			restored := automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
			if restored.QuotePrice != want || c.automaticSwap.active.Load() {
				t.Fatal("read-only restore changed reference or restored authority")
			}
		})
	}
}

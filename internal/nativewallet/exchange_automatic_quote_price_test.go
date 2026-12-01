package nativewallet

import (
	"strings"
	"testing"
)

func TestAutomaticQuotePriceAppearsBeforeEstimateAndRetainsOriginalUnits(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			a, _, _, _, _, result := automaticCrossNetworkFixture(t)
			want := "Quote price (ask): 3.757 USDT per APT"
			result.QuotePrice = "3.757"
			if side == "Sell" {
				a, _, _, _, result = automaticSwapNativeFixture(t)
				result.QuotePrice = "2500.25"
				want = "Quote price (bid): 2500.25 USDT per ETH"
			}
			a.autoSwap.result = &result
			nodes := a.bybitAutomaticSwapPage()
			price, estimate := -1, -1
			for i, n := range nodes {
				if n.ID == "autoSwapQuotePrice" {
					price = i
					if n.Text != want {
						t.Fatal("quote price lost direction or units", n.Text)
					}
				}
				if strings.HasPrefix(n.Text, "Estimated received:") {
					estimate = i
				}
			}
			if price < 0 || estimate < 0 || price >= estimate {
				t.Fatal("quote price did not precede Estimated received", price, estimate)
			}
			result.State, result.EstimatedOutput = "STOPPED", ""
			stored, found := findNode(a.bybitAutomaticSwapPage(), "autoSwapQuotePrice")
			if !found || stored.Text != want {
				t.Fatal("saved quote reference changed or disappeared")
			}
			result.QuotePrice = ""
			if _, found = findNode(a.bybitAutomaticSwapPage(), "autoSwapQuotePrice"); found {
				t.Fatal("legacy saved swap acquired an invented price")
			}
		})
	}
}

func TestAutomaticMalformedQuotePriceCannotEnterResult(t *testing.T) {
	a, _, _, account, result := automaticSwapNativeFixture(t)
	destination, selected := a.automaticSwapDestination()
	if !selected {
		t.Fatal("fixture destination unavailable")
	}
	for _, price := range []string{"0", "-1", "NaN", "1e3"} {
		result.QuotePrice = price
		if validAutomaticSwapResult(result, account.ID, result.SourceAssetID, result.TargetAssetID, destination) {
			t.Fatal("malformed price admitted", price)
		}
	}
}

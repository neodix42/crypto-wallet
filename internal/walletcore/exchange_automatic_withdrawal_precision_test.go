package walletcore

import (
	"testing"

	"localwallet/internal/ipc"
)

// A positive base/quote amount can still become zero at the withdrawal
// precision. Such a candidate must not abort the search for a tighter order.
func TestAutomaticSlippageSearchContinuesWhenWithdrawalRoundingMakesWorstZero(t *testing.T) {
	for _, scenario := range []struct {
		side, budget, price, baseStep string
	}{
		// 5.025 / (5 * 1.005) = 1; at 0.51% the whole-base-lot result
		// is 0.99, which becomes zero at integer withdrawal precision.
		{"Buy", "5.025", "5", "0.01"},
		// 1.0051 * 0.995 = 1.0000745; at 0.51% the result is
		// 0.99997399, again positive but below one withdrawal unit.
		{"Sell", "1.0051", "1", "0.0001"},
	} {
		t.Run(scenario.side, func(t *testing.T) {
			quote := exchangeQuote{Side: scenario.side, BidPrice: scenario.price, AskPrice: scenario.price, LastPrice: scenario.price, FeeRate: "0", BasePrecision: scenario.baseStep, QuotePrecision: "0.000001"}
			const approved, frozenMinimum = "1.00", "1"
			best, worst, fee, err := automaticSwapEstimate(quote, scenario.budget, approved, 0)
			if err != nil || best != "1" || worst != "0" || fee != "0" {
				t.Fatal("a zero-rounded worst candidate became a malformed quote", best, worst, fee, err)
			}
			selected, err := automaticSwapExecutionSlippage(quote, scenario.budget, approved, frozenMinimum, 0)
			if err != nil || selected != "0.50" {
				t.Fatal("zero-rounded wide tolerance blocked the largest safe tighter order", selected, err)
			}
			_, safeWorst, _, safeErr := automaticSwapEstimate(quote, scenario.budget, selected, 0)
			_, nextWorst, _, nextErr := automaticSwapEstimate(quote, scenario.budget, "0.51", 0)
			if safeErr != nil || nextErr != nil || safeWorst != frozenMinimum || nextWorst != "0" {
				t.Fatal("selected tolerance does not preserve the exact withdrawal boundary", safeWorst, nextWorst, safeErr, nextErr)
			}
			// The maximum remains approved at 1%; a genuinely impossible
			// absolute floor must stop rather than lower that floor or widen it.
			selected, err = automaticSwapExecutionSlippage(quote, scenario.budget, approved, "2", 0)
			if selected != "" || ipc.PublicErrorCode(err) != "EXCHANGE_AUTOMATIC_PRICE_LIMIT" {
				t.Fatal("an impossible frozen floor was weakened or misclassified", selected, err)
			}
		})
	}
}

package supervisor

import (
	"context"
	"errors"
)

func exchangeReadMethod(method string) bool {
	return method == "exchangeAutomaticSwapList" || method == "exchangeInventory" || method == "exchangeDepositPreview" || method == "exchangeFundingBalances" || method == "exchangeWithdrawOptions" || method == "exchangeTransferOptions" || method == "exchangeSpotCatalogue" || method == "exchangeSpotQuote" || method == "exchangeRecentSwaps"
}

// CallExchangeReadAt can stop only a selected venue observation. It grants no
// cancellation authority over deposit, transfer, withdrawal or trade approval.
func (c *Child) CallExchangeReadAt(ctx context.Context, generation uint64, method string, body, out any) error {
	if ctx == nil || c.SelfRole != "--internal-core" || !exchangeReadMethod(method) {
		return errors.New("exchange observations require a core read context")
	}
	return c.callContext(&generation, method, body, out, ctx)
}

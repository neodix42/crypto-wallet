package walletcore

import (
	"context"
	"time"
)

func exchangeReadMethod(method string) bool {
	return method == "exchangeAutomaticSwapList" || method == "exchangeInventory" || method == "exchangeDepositPreview" || method == "exchangeFundingBalances" || method == "exchangeWithdrawOptions" || method == "exchangeTransferOptions" || method == "exchangeSpotCatalogue" || method == "exchangeSpotQuote" || method == "exchangeRecentSwaps"
}

func (c *core) exchangeReadContextAt(duration time.Duration, epoch uint64, method string) (context.Context, context.CancelFunc) {
	if !exchangeReadMethod(method) {
		return c.networkContextAt(duration, epoch)
	}
	c.mu.Lock()
	session := c.requestSession
	c.mu.Unlock()
	return c.historyContextAt(duration, epoch, session)
}

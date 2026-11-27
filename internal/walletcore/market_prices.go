package walletcore

import (
	"context"
	"errors"
	"time"

	"localwallet/internal/marketdata"
	"localwallet/internal/model"
)

type marketPriceReader interface {
	Prices(context.Context) (marketdata.Snapshot, error)
}

// marketPricesAt has no account/asset/endpoint arguments. The coordinator
// derives public tracked-token identities from its reviewed adapters; no RPC
// credentials, wallet identities or holdings enter price requests. Results are
// display data and cannot change a payment.
func (c *core) marketPricesAt(epoch uint64) (marketdata.Snapshot, error) {
	c.mu.Lock()
	if !c.active || c.epoch != epoch || c.sessionCtx == nil {
		c.mu.Unlock()
		return marketdata.Snapshot{}, errors.New("wallet session changed")
	}
	if c.marketData == nil {
		c.marketData = marketdata.NewClient()
	}
	reader := c.marketData
	adapters := append([]model.Adapter(nil), c.adapters...)
	session := c.sessionCtx
	c.mu.Unlock()
	ctx, cancel := context.WithTimeout(session, 8*time.Second)
	defer cancel()
	var result marketdata.Snapshot
	var err error
	if usd, ok := reader.(interface {
		PricesUSD(context.Context, []marketdata.TokenIdentity) (marketdata.Snapshot, error)
	}); ok {
		identities := make([]marketdata.TokenIdentity, 0)
		for _, adapter := range adapters {
			for _, network := range adapter.Networks() {
				if !marketdata.ActiveMainnet(network) {
					continue
				}
				for _, asset := range network.Assets {
					if asset.Contract != "" && len(identities) < 512 {
						identities = append(identities, marketdata.TokenIdentity{NetworkID: network.ID, Family: network.Family, ChainID: network.ChainID, Asset: asset})
					}
				}
			}
		}
		result, err = usd.PricesUSD(ctx, identities)
	} else {
		result, err = reader.Prices(ctx)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch || ctx.Err() != nil {
		return marketdata.Snapshot{}, errors.New("wallet session changed")
	}
	return result, err
}

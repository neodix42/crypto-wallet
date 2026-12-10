package walletcore

import (
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange"
	"localwallet/internal/model"
)

// Receipt-only token support does not widen legacy deposit, swap or transfer
// policies. WithTokens contains only signer-approved, persisted watch policies.
func (c *core) exchangeWithdrawalAsset(accountID, assetID string) (model.Account, model.Asset, model.Adapter, error) {
	if account, asset, adapter, err := c.exchangeAsset(accountID, assetID); err == nil {
		return account, asset, adapter, nil
	}
	account, err := c.account(accountID)
	if err != nil || account.Family != "evm" || !evm.SupportsTokenImport(account.Network) {
		return model.Account{}, model.Asset{}, nil, errExchange
	}
	adapter, err := c.adapter(account.Network)
	if err != nil {
		return account, model.Asset{}, nil, err
	}
	ethereum, ok := adapter.(*evm.Adapter)
	if !ok {
		return account, model.Asset{}, nil, errExchange
	}
	existingQNT := assetID == evm.QNTAsset && ethereum.HasHistoricalQNTPolicy()
	for _, network := range adapter.Networks() {
		if network.ID != account.Network || network.Testnet {
			continue
		}
		for _, asset := range network.Assets {
			if asset.ID == assetID && asset.Contract != "" && (existingQNT || !evm.IsPinnedAsset(account.Network, asset.ID)) {
				return account, exchange.LedgerAsset(asset), adapter, nil
			}
		}
	}
	return account, model.Asset{}, nil, errExchange
}

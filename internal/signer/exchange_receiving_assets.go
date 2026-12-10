package signer

import (
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func (e *Engine) exchangeWithdrawalAsset(accountID, assetID string) (model.Account, model.Asset, error) {
	if account, asset, err := e.exchangeAsset(accountID, assetID); err == nil {
		return account, asset, nil
	}
	account, err := e.account(accountID)
	if err != nil || account.Family != "evm" || !evm.SupportsTokenImport(account.Network) {
		return model.Account{}, model.Asset{}, ErrDenied
	}
	var policy *model.ERC20Token
	for _, token := range e.TokenPolicies() {
		if token.Network == account.Network && token.Asset.ID == assetID && (evm.ValidateTokenPolicy(token) == nil || evm.IsCanonicalQNTPolicy(token)) {
			copy := token
			policy = &copy
		}
	}
	if policy == nil {
		return account, model.Asset{}, ErrDenied
	}
	adapter, err := e.adapter(account.Network)
	if err != nil {
		return account, model.Asset{}, ErrDenied
	}
	for _, network := range adapter.Networks() {
		if network.ID != account.Network || network.Testnet {
			continue
		}
		for _, asset := range network.Assets {
			if asset == policy.Asset {
				return account, exchange.LedgerAsset(asset), nil
			}
		}
	}
	return account, model.Asset{}, ErrDenied
}

func (e *Engine) exchangeOperationAsset(operation vault.ExchangeOperation) (model.Account, model.Asset, error) {
	provider, known := exchange.ProviderForEndpoint(operation.Endpoint)
	if known && provider.ID == "bybit" && operation.Kind == "withdraw" {
		return e.exchangeWithdrawalAsset(operation.AccountID, operation.AssetID)
	}
	return e.exchangeAsset(operation.AccountID, operation.AssetID)
}

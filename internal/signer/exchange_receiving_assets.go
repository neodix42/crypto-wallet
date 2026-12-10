package signer

import (
	"strings"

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
		if token.Network == account.Network && token.Asset.ID == assetID && evm.ValidateTokenPolicy(token) == nil {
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

func (e *Engine) exchangeUnregisteredReceivingAsset(accountID, assetID string, requested model.Asset) (model.Account, model.Asset, error) {
	account, err := e.account(accountID)
	if err != nil || account.Hidden || account.Family != "evm" || requested.ID != assetID {
		return model.Account{}, model.Asset{}, ErrDenied
	}
	adapter, err := e.adapter(account.Network)
	if err != nil || adapter.ValidateAddress(account.Network, account.Address) != nil {
		return model.Account{}, model.Asset{}, ErrDenied
	}
	for _, network := range adapter.Networks() {
		if network.ID != account.Network || network.Testnet {
			continue
		}
		for _, registered := range network.Assets {
			if registered.ID == assetID || exchange.ContractMatches(account.Network, registered.Contract, requested.Contract) || strings.EqualFold(exchange.LedgerAsset(registered).Symbol, requested.Symbol) {
				return model.Account{}, model.Asset{}, ErrDenied
			}
		}
		return account, requested, nil
	}
	return model.Account{}, model.Asset{}, ErrDenied
}

func (e *Engine) exchangeOperationAsset(operation vault.ExchangeOperation) (model.Account, model.Asset, error) {
	if operation.ReceivingAsset != nil {
		account, err := e.account(operation.AccountID)
		if err != nil || !operation.ValidReceivingAsset(account) {
			return model.Account{}, model.Asset{}, ErrDenied
		}
		return account, *operation.ReceivingAsset, nil
	}
	provider, known := exchange.ProviderForEndpoint(operation.Endpoint)
	if known && provider.ID == "bybit" && operation.Kind == "withdraw" {
		return e.exchangeWithdrawalAsset(operation.AccountID, operation.AssetID)
	}
	return e.exchangeAsset(operation.AccountID, operation.AssetID)
}

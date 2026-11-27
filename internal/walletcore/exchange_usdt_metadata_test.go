package walletcore

import (
	"testing"

	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

func TestUSDTDepositPreviewAndPaymentKeepValidatedETHAndTONRoutes(t *testing.T) {
	for _, network := range []string{"ethereum-mainnet", "ton-mainnet"} {
		t.Run(network, func(t *testing.T) {
			c, api, adapter, path := fixtureExchangeCoordinator(t)
			asset := model.Asset{ID: "ethereum-mainnet:usdt", Symbol: "USDT", Decimals: 6, Contract: evm.USDTContract}
			chain := api.chain
			chain.ContractAddress, chain.MinAccuracy = asset.Contract, "6"
			api.deposit.ContractAddress = "831ec7"
			if network == "ton-mainnet" {
				asset = model.Asset{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}
				state := readPublicState(t, path)
				state["accounts"] = []model.Account{{ID: "exchange-account", Family: "ton", Network: network, Address: "EQpublicSyntheticOwnedTON"}}
				writePublicState(t, path, state)
				adapter.networks = []model.Network{{ID: network, Family: "ton", Assets: []model.Asset{{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}, asset}}}
				chain.Chain, chain.ChainType, chain.ContractAddress = "TON", "TON", asset.Contract
				api.deposit = bybit.Deposit{Chain: "TON", ChainType: "TON", Address: "EQpublicSyntheticBybitTON", Tag: "1234567", ContractAddress: "621dfe", BatchReleaseLimit: "-1", MemoPresent: true}
			}
			// A reviewed foreign ledger label proves this incomplete row
			// cannot compete with TON. An unrecognized label cannot do so.
			invalid := bybit.Chain{Chain: "UNRELATED", ChainType: "Ethereum"}
			api.coinOverride = &bybit.Coin{Coin: "USDT", Name: "Tether USDT", Chains: []bybit.Chain{invalid, chain}, InvalidChains: map[string]string{"UNRELATED": "IDENTITY"}, InvalidChainIdentities: map[string]bybit.UnidentifiedChain{"UNRELATED": {ChainType: "Ethereum", ChainTypeKnown: true}}}
			out, err := c.handle(exchangeMessage("exchangeDepositPreview", map[string]any{"assetId": asset.ID}))
			if err != nil || out.(exchangeDepositPreview).Address != api.deposit.Address || out.(exchangeDepositPreview).Coin != "USDT" || adapter.prepares != 0 || adapter.submits != 0 || api.posts != 0 {
				t.Fatal("validated USDT deposit preview failed or changed funds", err)
			}
			result := exchangeResultCall(t, c, "exchangeDeposit", map[string]any{"assetId": asset.ID, "amount": "0.123456"})
			if result.State != "CONFIRMED" || adapter.lastTransfer.Asset != asset.ID || adapter.lastTransfer.Amount != "123456" || adapter.lastTransfer.Recipient != api.deposit.Address || adapter.lastTransfer.Memo != api.deposit.Tag || adapter.prepares != 1 || adapter.submits != 1 || api.posts != 0 {
				t.Fatal("validated USDT deposit lost exact amount, address, memo or wallet payment guards", result)
			}
			// The selected network still cannot use malformed metadata. Its
			// previous verified address is no substitute for a current route.
			api.coinOverride.InvalidChains[chain.Chain] = "IDENTITY"
			_, err = c.handle(exchangeMessage("exchangeDepositPreview", map[string]any{"assetId": asset.ID}))
			if publicRequestErrorCode(err) != "EXCHANGE_READ_COIN__METADATA_IDENTITY" || adapter.prepares != 1 || adapter.submits != 1 || api.posts != 0 {
				t.Fatal("invalid selected route became authority", err)
			}
		})
	}
}

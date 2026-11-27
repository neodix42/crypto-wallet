package exchange

import (
	"errors"
	"testing"

	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

func TestInvalidAlternateTONMetadataStillPreventsAmbiguousRouteSelection(t *testing.T) {
	for _, asset := range []model.Asset{
		{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9},
		{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster},
	} {
		account := model.Account{Network: "ton-mainnet", Family: "ton"}
		good := bybit.Chain{Chain: "TON", ChainType: "TON", ContractAddress: asset.Contract, ChainDeposit: "1", ChainWithdraw: "1"}
		bad := bybit.Chain{Chain: "ALTERNATE_TON", ChainType: good.ChainType, ContractAddress: good.ContractAddress}
		coin := bybit.Coin{Coin: asset.Symbol, Chains: []bybit.Chain{good, bad}, InvalidChains: map[string]string{bad.Chain: "IDENTITY"}}
		if _, err := MatchProviderRoute("bybit", account, asset, coin); !errors.Is(err, ErrRoute) {
			t.Fatal("invalid competing route was ignored instead of retaining ambiguity", asset.ID, err)
		}
		coin.Chains = []bybit.Chain{bad}
		var metadata *bybit.CoinMetadataError
		if _, err := MatchProviderRoute("bybit", account, asset, coin); !errors.As(err, &metadata) || metadata.Field != "IDENTITY" {
			t.Fatal("sole invalid route became deposit or withdrawal authority", asset.ID, err)
		}
	}
}

package routes

import (
	"testing"

	"localwallet/internal/chains/near"
	"localwallet/internal/model"
)

func TestDefaultNEARUSDTSupportsExistingIntentsRoute(t *testing.T) {
	catalogue := catalogueFixture(t)
	eth := Resolve("ethereum-mainnet", model.Asset{ID: "ethereum-mainnet:native", Symbol: "ETH", Decimals: 18}, catalogue)
	var found bool
	for _, network := range near.New().Networks() {
		for _, asset := range network.Assets {
			if asset.ID != near.USDTAsset {
				continue
			}
			found = true
			if network.ID != "near-mainnet" || asset.Contract != NEARUSDTContract || asset.Decimals != 6 {
				t.Fatal("default token differs from the reviewed mainnet issuer", network.ID, asset)
			}
			route := Resolve(network.ID, asset, catalogue)
			if !route.Source || !route.Receive || !route.Refund || route.Method != NEP141Transfer || !route.RequiresStorageCheck || route.ManagedNEAR {
				t.Fatal("default token lost its existing exact transfer/storage route", route)
			}
			if ValidatePair(route, eth) != nil || ValidatePair(eth, route) != nil || ValidateFunding(route, "managed-deposit.near", "") != nil {
				t.Fatal("default token cannot fund or receive through its reviewed route")
			}
			if missing := Resolve(network.ID, asset, nil); missing.Source || missing.Receive || missing.Refund {
				t.Fatal("default token authorized Intents without live catalogue evidence", missing)
			}
		}
	}
	if !found {
		t.Fatal("new NEAR wallets do not expose the default USDT descriptor")
	}
}

func TestCanonicalNEARUSDtMetadataAndLegacySymbolKeepExactIdentity(t *testing.T) {
	catalogue := catalogueFixture(t)
	eth := Resolve("ethereum-mainnet", model.Asset{ID: "ethereum-mainnet:native", Symbol: "ETH", Decimals: 18}, catalogue)
	for _, symbol := range []string{"USDt", "USDT"} {
		t.Run(symbol, func(t *testing.T) {
			asset := model.Asset{ID: "near-mainnet:nep141:" + NEARUSDTContract, Symbol: symbol, Decimals: 6, Contract: NEARUSDTContract}
			route := Resolve("near-mainnet", asset, catalogue)
			if !route.Source || !route.Receive || !route.Refund || route.Asset != asset || !route.RequiresStorageCheck || route.ManagedNEAR || route.Token.AssetID != "nep141:"+NEARUSDTContract {
				t.Fatal("canonical tracked issuer metadata was rejected or normalized into a different wallet descriptor", route)
			}
			if ValidatePair(route, eth) != nil || ValidatePair(eth, route) != nil || ValidateFunding(route, "managed-deposit.near", "") != nil {
				t.Fatal("canonical token symbol blocked its exact funding, receiving or refund route")
			}
		})
	}
	for _, mutation := range []string{"unreviewed-symbol", "foreign-contract", "wrong-network", "wrong-id", "wrong-decimals"} {
		t.Run(mutation, func(t *testing.T) {
			network := "near-mainnet"
			asset := model.Asset{ID: network + ":nep141:" + NEARUSDTContract, Symbol: "USDt", Decimals: 6, Contract: NEARUSDTContract}
			switch mutation {
			case "unreviewed-symbol":
				asset.Symbol = "usdt"
			case "foreign-contract":
				asset.Contract = "foreign-usdt.near"
			case "wrong-network":
				network = "near-testnet"
			case "wrong-id":
				asset.ID = "near-mainnet:nep141:foreign-usdt.near"
			case "wrong-decimals":
				asset.Decimals = 18
			}
			if route := Resolve(network, asset, catalogue); route.Source || route.Receive || route.Refund || route.SourceReason != WalletIdentityUnreviewed {
				t.Fatal("the issuer symbol alias authorized a foreign contract/network/precision", route)
			}
		})
	}
}

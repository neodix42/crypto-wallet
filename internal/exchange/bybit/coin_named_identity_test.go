package bybit

import (
	"context"
	"reflect"
	"testing"
)

func TestNamedInvalidMetadataRetainsIndependentIdentityPresence(t *testing.T) {
	for _, selected := range []struct{ coin, chain, label, contract string }{
		{"ZEN", "BASE", "Base", "0xf43eB8De897Fbc7F2502483B2Bef7Bb9EA179229"},
		{"USDT", "TON", "TON", "0:b113a994b5024a16719f69139328eb759596c38a25f59028b146fecdc3621dfe"},
	} {
		for _, field := range []string{"chainType", "contractAddress"} {
			for _, mutation := range []string{"missing", "null", "wrong-type"} {
				t.Run(selected.coin+"/"+field+"/"+mutation, func(t *testing.T) {
					good := usdtNetworkFixture(t, selected.chain)
					good["chainType"], good["contractAddress"] = selected.label, selected.contract
					bad := usdtNetworkFixture(t, selected.chain+"2")
					bad["chainType"], bad["contractAddress"] = selected.label, selected.contract
					switch mutation {
					case "missing":
						delete(bad, field)
					case "null":
						bad[field] = nil
					case "wrong-type":
						bad[field] = map[string]any{"unexpected": 42}
					}
					for _, depositOnly := range []bool{false, true} {
						client := testClient(t, coinRows(t, selected.coin, good, bad))
						var coin Coin
						var err error
						if depositOnly {
							coin, err = client.CoinInfoForDeposit(context.Background(), selected.coin)
						} else {
							coin, err = client.CoinInfo(context.Background(), selected.coin)
						}
						want := UnidentifiedChain{ChainType: selected.label, ChainTypeKnown: true, ContractAddress: selected.contract, ContractKnown: true}
						if field == "chainType" {
							want.ChainType, want.ChainTypeKnown = "", false
						} else {
							want.ContractAddress, want.ContractKnown = "", false
						}
						if err != nil || len(coin.Chains) != 2 || coin.InvalidChains[selected.chain+"2"] != "IDENTITY" || !reflect.DeepEqual(coin.InvalidChainIdentities[selected.chain+"2"], want) {
							t.Fatal("named invalid row lost independent missing-vs-known identity evidence", err, coin.InvalidChainIdentities)
						}
					}
				})
			}
		}
	}
	good, bad := usdtNetworkFixture(t, "ETH"), usdtNetworkFixture(t, "OTHER")
	bad["contractAddress"], bad["minAccuracy"] = "", ""
	coin, err := testClient(t, coinRows(t, "USDT", good, bad)).CoinInfo(context.Background(), "USDT")
	identity := coin.InvalidChainIdentities["OTHER"]
	if err != nil || coin.InvalidChains["OTHER"] != "PRECISION" || !identity.ContractKnown || identity.ContractAddress != "" || !identity.ChainTypeKnown {
		t.Fatal("explicit native identity was confused with an absent contract", err, identity)
	}
}

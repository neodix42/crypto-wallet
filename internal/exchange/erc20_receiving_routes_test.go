package exchange

import (
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

func TestUntrackedReceivingRoutesRequireActualNetworkFullContractAndNoAmbiguity(t *testing.T) {
	account := model.Account{ID: "owned", Family: "evm", Network: "ethereum-mainnet"}
	chain := bybit.Chain{Chain: "ETH", ChainType: "Ethereum", ContractAddress: "0x1234567890123456789012345678901234567890"}
	coin := bybit.Coin{Coin: "SLP", Chains: []bybit.Chain{chain}}
	if !ERC20ReceivingNetwork(account, chain) || ValidateUntrackedERC20ReceivingRoute(account, coin, chain) != nil {
		t.Fatal("actual Ethereum receiving metadata unavailable")
	}
	for _, change := range []string{"ronin", "wrong-label", "wrong-code", "short-contract", "native", "zero-contract", "testnet", "unsupported-evm", "duplicate", "ambiguous", "invalid"} {
		t.Run(change, func(t *testing.T) {
			a, row, metadata := account, chain, coin
			switch change {
			case "ronin":
				row.Chain, row.ChainType = "RON", "Ronin"
			case "wrong-label":
				row.ChainType = "Base"
			case "wrong-code":
				row.Chain = "ARBI"
			case "short-contract":
				row.ContractAddress = "123456"
			case "native":
				row.ContractAddress = ""
			case "zero-contract":
				row.ContractAddress = "0x0000000000000000000000000000000000000000"
			case "testnet":
				a.Network = "ethereum-sepolia"
			case "unsupported-evm":
				a.Network = "hyperevm-mainnet"
			case "duplicate":
				metadata.Chains = []bybit.Chain{chain, chain}
			case "ambiguous":
				metadata.UnidentifiedChains = []bybit.UnidentifiedChain{{}}
			case "invalid":
				metadata.InvalidChains = map[string]string{"ETH": "IDENTITY"}
			}
			if ValidateUntrackedERC20ReceivingRoute(a, metadata, row) == nil {
				t.Fatal("uncertain route became trackable", change)
			}
		})
	}
	coin.UnidentifiedChains = []bybit.UnidentifiedChain{{ChainType: "Bitcoin", ChainTypeKnown: true, ContractAddress: "", ContractKnown: true}}
	if ValidateUntrackedERC20ReceivingRoute(account, coin, chain) != nil {
		t.Fatal("provably foreign metadata hid Ethereum")
	}
}

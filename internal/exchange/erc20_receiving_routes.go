package exchange

import (
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

// ERC20ReceivingNetwork verifies only an offered service network and its full
// contract. It does not manufacture an asset, approve a token policy or grant
// withdrawal authority; an untracked contract still needs explicit import.
func ERC20ReceivingNetwork(account model.Account, chain bybit.Chain) bool {
	if account.Family != "evm" || !evm.SupportsTokenImport(account.Network) || strings.Contains(account.Network, "sepolia") || len(chain.ContractAddress) != 42 || !common.IsHexAddress(chain.ContractAddress) || common.HexToAddress(chain.ContractAddress) == (common.Address{}) {
		return false
	}
	switch account.Network {
	case "ethereum-mainnet":
		return chain.Chain == "ETH" && knownRouteLabel(account.Network, chain.ChainType)
	case "arbitrum-mainnet":
		return chain.Chain == "ARBI" && knownRouteLabel(account.Network, chain.ChainType)
	case "base-mainnet":
		return chain.Chain != "" && (chain.ChainType == "Base" || chain.ChainType == "BASE" || chain.Chain == "BASE" && chain.ChainType == "Base Mainnet")
	}
	return false
}

// ValidateUntrackedERC20ReceivingRoute retains ambiguity checks before offering
// an explicit tracking action. No registered asset ID is synthesized here.
func ValidateUntrackedERC20ReceivingRoute(account model.Account, coin bybit.Coin, candidate bybit.Chain) error {
	if !ERC20ReceivingNetwork(account, candidate) || coin.InvalidChains[candidate.Chain] != "" {
		return ErrRoute
	}
	matches := 0
	for _, chain := range coin.Chains {
		if ERC20ReceivingNetwork(account, chain) && ContractMatches(account.Network, chain.ContractAddress, candidate.ContractAddress) {
			matches++
		}
	}
	if matches != 1 {
		return ErrRoute
	}
	couldMatch := func(row bybit.UnidentifiedChain) bool {
		if row.ContractKnown && fullContractEvidence(row.ContractAddress) && !ContractMatches(account.Network, candidate.ContractAddress, row.ContractAddress) {
			return false
		}
		if row.ChainTypeKnown && !knownRouteLabel(account.Network, row.ChainType) {
			for network := range routeNames {
				if knownRouteLabel(network, row.ChainType) {
					return false
				}
			}
		}
		return true
	}
	for _, row := range coin.UnidentifiedChains {
		if couldMatch(row) {
			return &bybit.CoinMetadataError{Field: "IDENTITY"}
		}
	}
	for _, row := range coin.Chains {
		if coin.InvalidChains[row.Chain] == "" || differsFromExactServiceChain("bybit", account.Network, row.Chain) {
			continue
		}
		identity, known := coin.InvalidChainIdentities[row.Chain]
		if !known {
			identity = bybit.UnidentifiedChain{ChainType: row.ChainType, ChainTypeKnown: row.ChainType != "", ContractAddress: row.ContractAddress, ContractKnown: row.ContractAddress != ""}
		}
		if couldMatch(identity) {
			return &bybit.CoinMetadataError{Field: "IDENTITY"}
		}
	}
	return nil
}

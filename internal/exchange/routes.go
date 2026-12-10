// Package exchange binds exchange ledger routes to registered wallet identities.
package exchange

import (
	"encoding/hex"
	"errors"
	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"strings"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

var ErrRoute = errors.New("Bybit does not provide an unambiguous supported wallet network")

var routeNames = map[string][]string{
	"ethereum-mainnet": {"Ethereum", "Ethereum(ERC20)", "Ethereum (ERC20)", "ERC20", "ETH"},
	"base-mainnet":     {"Base", "BASE"},
	"arbitrum-mainnet": {"Arbitrum One", "Arbitrum", "ARBITRUM"},
	"hyperevm-mainnet": {"HyperEVM", "Hyperliquid HyperEVM", "HYPEREVM"},
	"near-mainnet":     {"NEAR", "NEAR Protocol", "Near Protocol"},
	"aptos-mainnet":    {"APTOS", "Aptos"},
	"ton-mainnet":      {"TON", "Toncoin", "TON (The Open Network)"},
	"bitcoin-mainnet":  {"Bitcoin", "BTC"},
}

var hyperEVMNames = []string{"Hyperliquid", "HyperLiquid", "Hyperliquid (HYPE)", "HypeEVM"}

// SupportsWalletAsset limits wallet-linked QNT operations to Bybit. The
// operation still needs its own exact wallet and provider checks.
func SupportsWalletAsset(provider, assetID string) bool {
	return assetID != evm.QNTAsset || provider == "bybit"
}

// USDT0 is the reviewed Arbitrum representation of the exchange's USDT
// ledger. The immutable wallet asset ID/contract and on-chain precision stay.
func LedgerAsset(asset model.Asset) model.Asset {
	if asset.ID == evm.ArbitrumUSDTAsset && asset.Contract == evm.ArbitrumUSDTContract && asset.Symbol == "USDT0" {
		asset.Symbol = "USDT"
	}
	return asset
}

func ContractMatches(network, a, b string) bool {
	if network == "ton-mainnet" {
		parse := func(s string) *address.Address {
			var a *address.Address
			var err error
			if strings.Contains(s, ":") {
				a, err = address.ParseRawAddr(s)
			} else {
				a, err = address.ParseAddr(s)
			}
			if err != nil {
				return nil
			}
			return a
		}
		x, y := parse(a), parse(b)
		return x != nil && y != nil && x.Equals(y)
	}
	return strings.EqualFold(a, b)
}

// ValidateRoute treats chain identifiers as Bybit service identifiers, never as
// EVM chain IDs. Explicit ledger labels and exact token contracts must match;
// the core must obtain all fields from the authenticated selected service.
func ValidateRoute(account model.Account, asset model.Asset, chain, chainType, contract string) error {
	return ValidateProviderRoute("bybit", account, asset, chain, chainType, contract)
}

func ValidateProviderRoute(provider string, account model.Account, asset model.Asset, chain, chainType, contract string) error {
	if _, ok := ProviderByID(provider); !ok {
		return ErrRoute
	}
	if chain == "" || len(chain) > 40 || asset.ID == "" || !strings.HasPrefix(asset.ID, account.Network+":") {
		return ErrRoute
	}
	if (asset.ID == evm.QNTAsset || asset.Symbol == "QNT") &&
		(asset.ID != evm.QNTAsset || asset.Contract != evm.QNTContract || asset.Symbol != "QNT" || asset.Decimals != 18 || !SupportsWalletAsset(provider, asset.ID)) {
		return ErrRoute
	}
	// TON is the ledger, GRAM is its current native currency. The durable
	// :TON identifier remains unchanged; the ticker cannot admit an unrelated
	// jetton or revive an obsolete TON spot/deposit route for a new operation.
	if account.Network == "ton-mainnet" {
		switch asset.ID {
		case "ton-mainnet:TON":
			if asset.Symbol != "GRAM" || asset.Decimals != 9 || asset.Contract != "" || contract != "" {
				return ErrRoute
			}
		case "ton-mainnet:USDT":
			if provider != "bybit" || asset.Symbol != "USDT" || asset.Decimals != 6 || asset.Contract != ton.USDTMaster || !ContractMatches(account.Network, contract, ton.USDTMaster) {
				return ErrRoute
			}
		default:
			return ErrRoute
		}
	}
	// Bitcoin has its own registered native descriptor. Require the exact
	// Bybit Bitcoin service chain, never Lightning or a wrapped BTC token on
	// another ledger merely sharing its ticker.
	if account.Network == "bitcoin-mainnet" {
		if provider != "bybit" || asset.ID != "bitcoin-mainnet:BTC" || asset.Symbol != "BTC" || asset.Decimals != 8 || asset.Contract != "" || contract != "" || chain != "BTC" || chainType != "Bitcoin" && chainType != "BTC" {
			return ErrRoute
		}
		return nil
	}
	if asset.Contract == "" {
		nativeID := account.Network + ":native"
		if account.Network == "ton-mainnet" {
			nativeID = "ton-mainnet:TON"
		}
		if contract != "" || asset.ID != nativeID {
			return ErrRoute
		}
	} else if !ContractMatches(account.Network, asset.Contract, contract) {
		return ErrRoute
	}
	if account.Network == "arbitrum-mainnet" && (provider != "bybit" || chain != "ARBI") {
		return ErrRoute
	}
	if account.Network == "ethereum-mainnet" {
		expected := "ETH"
		if provider == "kucoin" {
			expected = "eth"
		}
		if chain != expected {
			return ErrRoute
		}
	}
	// The same HYPE ticker and EVM-shaped address also exist on HyperCore.
	// Every Bybit HyperEVM label must retain its reviewed service-chain code.
	if provider == "bybit" && account.Network == "hyperevm-mainnet" && chain != "HYPEREVM" {
		return ErrRoute
	}
	if provider == "bybit" && account.Network == "base-mainnet" && chain != "BASE" {
		return ErrRoute
	}
	// Bybit also calls this ledger Base Mainnet. Bind that display alias to
	// its exact BASE service code; contract verification above still applies.
	if provider == "bybit" && account.Network == "base-mainnet" && chain == "BASE" && chainType == "Base Mainnet" {
		return nil
	}
	// Bybit's exact HyperEVM chain code disambiguates the older generic
	// Hyperliquid display name from its separate HyperCore ledger.
	if provider == "bybit" && account.Network == "hyperevm-mainnet" && chain == "HYPEREVM" {
		for _, label := range hyperEVMNames {
			if chainType == label {
				return nil
			}
		}
	}
	for _, name := range routeNames[account.Network] {
		if chainType == name {
			return nil
		}
	}
	return ErrRoute
}

func knownRouteLabel(network, label string) bool {
	for _, name := range routeNames[network] {
		if name == label {
			return true
		}
	}
	if network == "base-mainnet" && label == "Base Mainnet" {
		return true
	}
	if network == "hyperevm-mainnet" {
		for _, name := range hyperEVMNames {
			if name == label {
				return true
			}
		}
	}
	return false
}

func unidentifiedCouldMatch(account model.Account, asset model.Asset, row bybit.UnidentifiedChain) bool {
	if row.ContractKnown && fullContractEvidence(row.ContractAddress) {
		if asset.Contract == "" {
			if row.ContractAddress != "" {
				return false
			}
		} else if !ContractMatches(account.Network, asset.Contract, row.ContractAddress) {
			return false
		}
	}
	if row.ChainTypeKnown && !knownRouteLabel(account.Network, row.ChainType) {
		for network := range routeNames {
			if knownRouteLabel(network, row.ChainType) {
				return false
			}
		}
	}
	// An unrecognized/missing label or unknown contract is uncertainty, not
	// proof that this invalid row belongs to another wallet network/asset.
	return true
}

func fullContractEvidence(contract string) bool {
	if contract == "" {
		return true // Explicit documented absence identifies a native asset.
	}
	if len(contract) == 42 && strings.EqualFold(contract[:2], "0x") {
		decoded, err := hex.DecodeString(contract[2:])
		if err == nil && len(decoded) == 20 {
			return true
		}
	}
	if strings.Contains(contract, ":") {
		_, err := address.ParseRawAddr(contract)
		return err == nil
	}
	_, err := address.ParseAddr(contract)
	return err == nil
}

func differsFromExactServiceChain(provider, network, chain string) bool {
	switch network {
	case "ethereum-mainnet":
		if provider == "kucoin" {
			return chain != "eth"
		}
		return chain != "ETH"
	case "bitcoin-mainnet":
		return provider == "bybit" && chain != "BTC"
	case "arbitrum-mainnet":
		return provider == "bybit" && chain != "ARBI"
	}
	return false
}

// MatchRoute rejects ambiguous multiple matches instead of selecting the first
// ticker-compatible chain. Maintenance flags are retained for the caller.
func MatchRoute(account model.Account, asset model.Asset, coin bybit.Coin) (bybit.Chain, error) {
	return MatchProviderRoute("bybit", account, asset, coin)
}

func MatchProviderRoute(provider string, account model.Account, asset model.Asset, coin bybit.Coin) (bybit.Chain, error) {
	if coin.Coin != asset.Symbol {
		return bybit.Chain{}, ErrRoute
	}
	var match *bybit.Chain
	for _, chain := range coin.Chains {
		if ValidateProviderRoute(provider, account, asset, chain.Chain, chain.ChainType, chain.ContractAddress) != nil {
			continue
		}
		if match != nil {
			return bybit.Chain{}, ErrRoute
		}
		copy := chain
		match = &copy
	}
	if match == nil {
		return bybit.Chain{}, ErrRoute
	}
	for _, row := range coin.Chains {
		if coin.InvalidChains[row.Chain] == "" || differsFromExactServiceChain(provider, account.Network, row.Chain) || ValidateProviderRoute(provider, account, asset, row.Chain, row.ChainType, row.ContractAddress) == nil {
			continue
		}
		identity, known := coin.InvalidChainIdentities[row.Chain]
		if !known {
			// Internal callers without wire-presence evidence must preserve
			// uncertainty: empty identity fields do not prove a native asset or
			// a foreign ledger. Positive typed evidence can still exclude one.
			identity = bybit.UnidentifiedChain{ChainType: row.ChainType, ChainTypeKnown: row.ChainType != "", ContractAddress: row.ContractAddress, ContractKnown: row.ContractAddress != ""}
		}
		if unidentifiedCouldMatch(account, asset, identity) {
			return bybit.Chain{}, &bybit.CoinMetadataError{Field: "IDENTITY"}
		}
	}
	for _, row := range coin.UnidentifiedChains {
		if unidentifiedCouldMatch(account, asset, row) {
			return bybit.Chain{}, &bybit.CoinMetadataError{Field: "IDENTITY"}
		}
	}
	if coin.InvalidChains[match.Chain] != "" {
		return bybit.Chain{}, &bybit.CoinMetadataError{Field: coin.InvalidChains[match.Chain]}
	}
	return *match, nil
}

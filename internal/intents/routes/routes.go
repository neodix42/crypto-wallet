// Package routes intersects reviewed wallet identities with the live 1Click
// catalogue. Catalogue inclusion never authorizes a payment or proves delivery.
package routes

import (
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/model"
)

const (
	NEARUSDCContract   = "17208628f84f5d6ad33f0da3bbbeb27ffcb398eac501a31bd6ad2011e36133a1"
	NEARUSDTContract   = "usdt.tether-token.near"
	HyperCoreUSDCToken = "USDC:0x6d1e7cde53ba9467b783cb7c530ce054"
	HyperCoreHYPEToken = "HYPE:0x0d01dc56dcaaca66ad901c959b4011ec"
)

type Method string

const (
	NativeTransfer Method = "native-transfer"
	ERC20Transfer  Method = "erc20-transfer"
	JettonTransfer Method = "jetton-transfer"
	NEP141Transfer Method = "nep141-transfer"
	SpotSend       Method = "hypercore-spot-send"
)

type Reason string

const (
	Available                 Reason = ""
	CatalogueUnavailable      Reason = "catalogue-unavailable"
	CatalogueInvalid          Reason = "catalogue-invalid"
	WalletIdentityUnreviewed  Reason = "wallet-identity-unreviewed"
	NotListed                 Reason = "not-listed"
	ProviderIdentityMismatch  Reason = "provider-identity-mismatch"
	ProviderAssetIDUnreviewed Reason = "provider-asset-id-unreviewed"
	HyperCorePerpsDelivery    Reason = "hypercore-perps-delivery"
	HyperCoreRefundUnverified Reason = "hypercore-refund-unverified"
	OriginUnsupported         Reason = "origin-unsupported"
	DeliveryUnverified        Reason = "delivery-ledger-unverified"
	SameAsset                 Reason = "same-asset"
	InvalidFundingAddress     Reason = "invalid-funding-address"
	UnsupportedFundingMemo    Reason = "unsupported-funding-memo"
	DirectVerifierDeposit     Reason = "direct-verifier-deposit"
)

func (r Reason) Message() string {
	switch r {
	case Available:
		return ""
	case CatalogueUnavailable:
		return "The live 1Click asset catalogue is unavailable. No route is assumed."
	case CatalogueInvalid:
		return "The live 1Click asset catalogue contains ambiguous or invalid identities."
	case WalletIdentityUnreviewed:
		return "This exact wallet network and asset identity has no reviewed 1Click route."
	case NotListed:
		return "1Click does not currently list this exact reviewed asset route."
	case ProviderIdentityMismatch:
		return "The listed 1Click asset differs from its reviewed chain, contract or precision."
	case ProviderAssetIDUnreviewed:
		return "This 1Click asset ID requires an identity review before it can be used."
	case HyperCorePerpsDelivery:
		return "1Click delivers this HyperCore USDC route to perps; this wallet supports the separate spot balance."
	case HyperCoreRefundUnverified:
		return "HyperCore spotSend funding is documented, but an exact refund to this wallet's spot balance is not verified."
	case OriginUnsupported:
		return "1Click does not support this exact asset as an origin for swaps."
	case DeliveryUnverified:
		return "The provider's chain label does not establish delivery to this wallet's exact ledger."
	case SameAsset:
		return "Select a different exact destination asset for the swap."
	case InvalidFundingAddress:
		return "The deposit address is not valid for this exact origin wallet network."
	case UnsupportedFundingMemo:
		return "The deposit requires a memo this wallet's exact transfer path cannot preserve."
	case DirectVerifierDeposit:
		return "Native NEAR requires a managed 1Click deposit address, never a direct verifier or wrap.near transfer."
	default:
		return "This route is unavailable."
	}
}

type Route struct {
	NetworkID                                 string
	Asset                                     model.Asset
	Token                                     oneclick.Token
	Source, Receive, Refund                   bool
	SourceReason, ReceiveReason, RefundReason Reason
	ManagedNEAR                               bool
	RequiresStorageCheck                      bool
	Method                                    Method
}

type PairError struct {
	Role   string
	Reason Reason
}

func (e *PairError) Error() string { return e.Role + ": " + e.Reason.Message() }

func pairError(role string, reason Reason) error {
	if reason == Available {
		reason = ProviderIdentityMismatch
	}
	return &PairError{Role: role, Reason: reason}
}

type binding struct {
	network, walletID, assetID, blockchain    string
	method                                    Method
	contract                                  string
	managedNEAR, storage                      bool
	sourceReason, receiveReason, refundReason Reason
}

// These provider asset IDs were read from the official /v0/tokens catalogue on
// 2026-12-01. Native and token identities remain distinct even on one chain.
// The two NEAR stablecoins also require an existing explicitly approved wallet
// NEP-141 policy; these descriptors do not import or register a token.
func bindings() []binding {
	return []binding{
		{network: "ethereum-mainnet", walletID: "ethereum-mainnet:native", assetID: "nep141:eth.omft.near", blockchain: "eth", method: NativeTransfer},
		{network: "ethereum-mainnet", walletID: evm.USDTAsset, assetID: "nep141:eth-0xdac17f958d2ee523a2206206994597c13d831ec7.omft.near", blockchain: "eth", method: ERC20Transfer, contract: evm.USDTContract},
		{network: "ethereum-mainnet", walletID: evm.USDCAsset, assetID: "nep141:eth-0xa0b86991c6218b36c1d19d4a2e9eb0ce3606eb48.omft.near", blockchain: "eth", method: ERC20Transfer, contract: evm.USDCContract},
		{network: "arbitrum-mainnet", walletID: "arbitrum-mainnet:native", assetID: "nep141:arb.omft.near", blockchain: "arb", method: NativeTransfer},
		{network: "arbitrum-mainnet", walletID: evm.ARBAsset, assetID: "nep141:arb-0x912ce59144191c1204e64559fe8253a0e49e6548.omft.near", blockchain: "arb", method: ERC20Transfer, contract: evm.ARBContract},
		{network: "arbitrum-mainnet", walletID: evm.ArbitrumUSDCAsset, assetID: "nep141:arb-0xaf88d065e77c8cc2239327c5edb3a432268e5831.omft.near", blockchain: "arb", method: ERC20Transfer, contract: evm.ArbitrumUSDCContract},
		{network: "arbitrum-mainnet", walletID: evm.ArbitrumUSDTAsset, assetID: "nep141:arb-0xfd086bc7cd5c481dcc9c85ebe478a1c0b69fcbb9.omft.near", blockchain: "arb", method: ERC20Transfer, contract: evm.ArbitrumUSDTContract},
		{network: "base-mainnet", walletID: "base-mainnet:native", assetID: "nep141:base.omft.near", blockchain: "base", method: NativeTransfer},
		{network: "base-mainnet", walletID: evm.BaseUSDCAsset, assetID: "nep141:base-0x833589fcd6edb6e08f4c7c32d4f71b54bda02913.omft.near", blockchain: "base", method: ERC20Transfer, contract: evm.BaseUSDCContract},
		{network: "near-mainnet", walletID: "near-mainnet:native", assetID: "nep141:wrap.near", blockchain: "near", method: NativeTransfer, contract: "wrap.near", managedNEAR: true},
		{network: "near-mainnet", walletID: "near-mainnet:nep141:" + NEARUSDCContract, assetID: "nep141:" + NEARUSDCContract, blockchain: "near", method: NEP141Transfer, contract: NEARUSDCContract, storage: true},
		{network: "near-mainnet", walletID: "near-mainnet:nep141:" + NEARUSDTContract, assetID: "nep141:" + NEARUSDTContract, blockchain: "near", method: NEP141Transfer, contract: NEARUSDTContract, storage: true},
		{network: "ton-mainnet", walletID: "ton-mainnet:TON", assetID: "nep245:v2_1.omni.hot.tg:1117_", blockchain: "ton", method: NativeTransfer},
		{network: "ton-mainnet", walletID: "ton-mainnet:USDT", assetID: "nep245:v2_1.omni.hot.tg:1117_3tsdfyziyc7EJbP2aULWSKU4toBaAcN4FdTgfm5W1mC4ouR", blockchain: "ton", method: JettonTransfer, contract: ton.USDTMaster},
		{network: "bitcoin-mainnet", walletID: "bitcoin-mainnet:BTC", assetID: "nep141:btc.omft.near", blockchain: "btc", method: NativeTransfer},
		{network: "aptos-mainnet", walletID: "aptos-mainnet:native", assetID: "nep141:aptos.omft.near", blockchain: "aptos", method: NativeTransfer},
		// The official Hyperliquid guide documents spotSend source funding,
		// but destination USDC arrives in perps, not this wallet's spot ledger.
		// No spot refund capability or automatic perps/spot move is invented.
		{network: "hypercore-mainnet", walletID: "hypercore-mainnet:" + HyperCoreUSDCToken, assetID: "1cs_v1:hypercore:hip1:0x6d1e7cde53ba9467b783cb7c530ce054", blockchain: "hypercore", method: SpotSend, contract: "0x6d1e7cde53ba9467b783cb7c530ce054", sourceReason: HyperCoreRefundUnverified, receiveReason: HyperCorePerpsDelivery, refundReason: HyperCoreRefundUnverified},
		// The current catalogue labels this ERC-20 as hypercore. A dry origin
		// request explicitly refuses it. A successful dry destination quote
		// alone does not prove HyperEVM chain-ID999 delivery or refund semantics.
		{network: "hyperevm-mainnet", walletID: evm.HyperEVMUSDCAsset, assetID: "1cs_v1:hypercore:erc20:0xb88339CB7199b77E23DB6E890353E22632Ba630f", blockchain: "hypercore", method: ERC20Transfer, contract: evm.HyperEVMUSDCContract, sourceReason: OriginUnsupported, receiveReason: DeliveryUnverified, refundReason: DeliveryUnverified},
	}
}

func reviewedAsset(network string, asset model.Asset) bool {
	for _, adapter := range chains.All() {
		for _, n := range adapter.Networks() {
			if n.ID != network || n.Testnet {
				continue
			}
			for _, registered := range n.Assets {
				if registered == asset {
					return true
				}
			}
		}
	}
	if network == "near-mainnet" {
		// Canonical Tether ft_metadata reports USDt; retain the old USDT
		// descriptor for existing approved policies. Each spelling remains
		// bound to this exact issuer contract, asset ID, network and precision.
		for _, entry := range []struct{ contract, symbol string }{{NEARUSDCContract, "USDC"}, {NEARUSDTContract, "USDt"}, {NEARUSDTContract, "USDT"}} {
			if asset == (model.Asset{ID: network + ":nep141:" + entry.contract, Symbol: entry.symbol, Decimals: 6, Contract: entry.contract}) {
				return true
			}
		}
	}
	return false
}

func unavailable(r Route, reason Reason) Route {
	r.Source, r.Receive, r.Refund = false, false, false
	r.SourceReason, r.ReceiveReason, r.RefundReason = reason, reason, reason
	return r
}

// Resolve is read-only. The caller must supply the exact owned adapter asset
// descriptor (including separately approved tracked NEP-141 policies), then
// independently perform current balance, storage, fee and route checks before
// preparation. Nil catalogue means no observation, not an unsupported asset.
func Resolve(network string, asset model.Asset, catalogue []oneclick.Token) Route {
	r := Route{NetworkID: network, Asset: asset}
	if !reviewedAsset(network, asset) {
		return unavailable(r, WalletIdentityUnreviewed)
	}
	if catalogue == nil {
		return unavailable(r, CatalogueUnavailable)
	}
	if len(catalogue) > 10000 {
		return unavailable(r, CatalogueInvalid)
	}
	seen := make(map[string]bool, len(catalogue))
	for _, token := range catalogue {
		if token.AssetID == "" || len(token.AssetID) > 512 || seen[token.AssetID] {
			return unavailable(r, CatalogueInvalid)
		}
		seen[token.AssetID] = true
	}
	var expected *binding
	for _, candidate := range bindings() {
		if candidate.network == network && candidate.walletID == asset.ID {
			expected = &candidate
			break
		}
	}
	if expected == nil {
		return unavailable(r, NotListed)
	}
	r.Method, r.ManagedNEAR, r.RequiresStorageCheck = expected.method, expected.managedNEAR, expected.storage
	for _, token := range catalogue {
		if token.AssetID != expected.assetID {
			continue
		}
		if token.Blockchain != expected.blockchain || token.Decimals != asset.Decimals || !contractMatches(network, expected.contract, token.ContractAddress) {
			return unavailable(r, ProviderIdentityMismatch)
		}
		r.Token = token
		r.SourceReason, r.ReceiveReason, r.RefundReason = expected.sourceReason, expected.receiveReason, expected.refundReason
		r.Source, r.Receive, r.Refund = r.SourceReason == Available, r.ReceiveReason == Available, r.RefundReason == Available
		return r
	}
	for _, token := range catalogue {
		if token.Blockchain == expected.blockchain && token.Decimals == asset.Decimals && contractMatches(network, expected.contract, token.ContractAddress) {
			return unavailable(r, ProviderAssetIDUnreviewed)
		}
	}
	return unavailable(r, NotListed)
}

func contractMatches(network, expected, observed string) bool {
	if expected == "" || observed == "" {
		return expected == observed
	}
	if network == "ton-mainnet" {
		parse := func(value string) *address.Address {
			var a *address.Address
			var err error
			if strings.Contains(value, ":") {
				a, err = address.ParseRawAddr(value)
			} else {
				a, err = address.ParseAddr(value)
			}
			if err != nil || a.IsTestnetOnly() {
				return nil
			}
			return a
		}
		a, b := parse(expected), parse(observed)
		return a != nil && b != nil && a.Equals(b)
	}
	if strings.HasPrefix(expected, "0x") {
		if len(expected) != len(observed) || !strings.HasPrefix(observed, "0x") {
			return false
		}
		if _, err := hex.DecodeString(observed[2:]); err != nil {
			return false
		}
		return strings.EqualFold(expected, observed)
	}
	return expected == observed
}

func ValidatePair(source, destination Route) error {
	if !source.Source || source.Token.AssetID == "" {
		return pairError("source", source.SourceReason)
	}
	if !source.Refund {
		return pairError("refund", source.RefundReason)
	}
	if !destination.Receive || destination.Token.AssetID == "" {
		return pairError("destination", destination.ReceiveReason)
	}
	verifiedSource := Resolve(source.NetworkID, source.Asset, []oneclick.Token{source.Token})
	verifiedDestination := Resolve(destination.NetworkID, destination.Asset, []oneclick.Token{destination.Token})
	if !verifiedSource.Source || !verifiedSource.Refund {
		return pairError("source", ProviderIdentityMismatch)
	}
	if !verifiedDestination.Receive {
		return pairError("destination", ProviderIdentityMismatch)
	}
	if source.Token.AssetID == destination.Token.AssetID {
		return &PairError{Role: "destination", Reason: SameAsset}
	}
	return nil
}

// ValidateFunding is a pure preflight shared by the coordinator and signer.
// Exact plan preparation/approval still verifies current fees, balances, token
// policy and any required NEP-141 storage. Nothing here imports a token, wraps
// NEAR, registers storage, grants an allowance or submits a transfer.
func ValidateFunding(route Route, depositAddress, memo string) error {
	if !route.Source {
		return pairError("source", route.SourceReason)
	}
	if !route.Refund {
		return pairError("refund", route.RefundReason)
	}
	// Reconstruct the pinned metadata policy; writable exported flags cannot
	// turn a foreign token ID or a blocked perps route into funding authority.
	verified := Resolve(route.NetworkID, route.Asset, []oneclick.Token{route.Token})
	if !verified.Source || !verified.Refund {
		return &PairError{Role: "deposit", Reason: ProviderIdentityMismatch}
	}
	if verified.ManagedNEAR && (depositAddress == "intents.near" || depositAddress == "intents.far" || depositAddress == "wrap.near") {
		return &PairError{Role: "deposit", Reason: DirectVerifierDeposit}
	}
	if !utf8.ValidString(memo) || strings.ContainsRune(memo, 0) || memo != "" && (verified.NetworkID != "ton-mainnet" || len(memo) > 120) {
		return &PairError{Role: "deposit", Reason: UnsupportedFundingMemo}
	}
	for _, adapter := range chains.All() {
		for _, network := range adapter.Networks() {
			if network.ID == verified.NetworkID && !network.Testnet {
				if adapter.ValidateAddress(network.ID, depositAddress) == nil {
					return nil
				}
				return &PairError{Role: "deposit", Reason: InvalidFundingAddress}
			}
		}
	}
	return &PairError{Role: "deposit", Reason: InvalidFundingAddress}
}

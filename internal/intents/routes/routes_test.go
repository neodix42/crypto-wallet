package routes

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/model"
)

func catalogueFixture(t *testing.T) []oneclick.Token {
	t.Helper()
	raw, err := os.ReadFile("testdata/tokens-20261201.json")
	if err != nil {
		t.Fatal(err)
	}
	var tokens []oneclick.Token
	if err = json.Unmarshal(raw, &tokens); err != nil {
		t.Fatal(err)
	}
	return tokens
}

type walletRoute struct {
	network string
	asset   model.Asset
}

func walletAssets(t *testing.T) []walletRoute {
	t.Helper()
	var result []walletRoute
	for _, adapter := range chains.All() {
		for _, network := range adapter.Networks() {
			if network.Testnet {
				continue
			}
			for _, asset := range network.Assets {
				result = append(result, walletRoute{network.ID, asset})
			}
		}
	}
	if len(result) != 21 {
		t.Fatal("review the entire route matrix when the wallet default registry changes", len(result))
	}
	// USDT is now a default; include only the separately imported USDC policy.
	// Canonical USDt and legacy USDT descriptors are checked in near_metadata_test.
	result = append(result, walletRoute{"near-mainnet", model.Asset{ID: "near-mainnet:nep141:" + NEARUSDCContract, Symbol: "USDC", Decimals: 6, Contract: NEARUSDCContract}})
	return result
}

// Frozen independently from the official live catalogue. These are wallet
// asset IDs, not ticker symbols: ETH/USDC/USDT on different ledgers stay apart.
var usableWalletIDs = map[string]bool{
	"ethereum-mainnet:native": true,
	evm.USDTAsset:             true, evm.USDCAsset: true,
	"arbitrum-mainnet:native": true,
	evm.ARBAsset:              true, evm.ArbitrumUSDCAsset: true, evm.ArbitrumUSDTAsset: true,
	"base-mainnet:native": true, evm.BaseUSDCAsset: true,
	"near-mainnet:native":                     true,
	"near-mainnet:nep141:" + NEARUSDCContract: true,
	"near-mainnet:nep141:" + NEARUSDTContract: true,
	"ton-mainnet:TON":                         true, "ton-mainnet:USDT": true,
	"bitcoin-mainnet:BTC": true, "aptos-mainnet:native": true,
}

func TestAllReviewedWalletAssetsHaveExactRouteOrSpecificDirectionalReason(t *testing.T) {
	catalogue := catalogueFixture(t)
	for _, wallet := range walletAssets(t) {
		t.Run(wallet.asset.ID, func(t *testing.T) {
			r := Resolve(wallet.network, wallet.asset, catalogue)
			if r.NetworkID != wallet.network || r.Asset != wallet.asset {
				t.Fatal("route rewrote the selected wallet identity", r)
			}
			if usableWalletIDs[wallet.asset.ID] {
				if !r.Source || !r.Receive || !r.Refund || r.Token.AssetID == "" || r.SourceReason != Available || r.ReceiveReason != Available || r.RefundReason != Available || r.Method == "" {
					t.Fatal("exact listed wallet asset was unavailable", r)
				}
				return
			}
			if r.Source || r.Receive || r.Refund {
				t.Fatal("unlisted or incompatible ledger acquired a usable route", r)
			}
			switch wallet.asset.ID {
			case "hypercore-mainnet:" + HyperCoreUSDCToken:
				if r.Token.Decimals != 8 || r.Method != SpotSend || r.SourceReason != HyperCoreRefundUnverified || r.ReceiveReason != HyperCorePerpsDelivery || r.RefundReason != HyperCoreRefundUnverified {
					t.Fatal("spot/perps USDC incompatibility lost its exact funding/refund reasons", r)
				}
			case evm.HyperEVMUSDCAsset:
				if r.Token.Decimals != 6 || r.SourceReason != OriginUnsupported || r.ReceiveReason != DeliveryUnverified || r.RefundReason != DeliveryUnverified {
					t.Fatal("ambiguous HyperEVM ERC20 catalogue entry became a HyperCore spot route", r)
				}
			default:
				if r.SourceReason != NotListed || r.ReceiveReason != NotListed || r.RefundReason != NotListed {
					t.Fatal("a missing asset was presented as a provider failure or fabricated route", r)
				}
			}
		})
	}
}

func TestEveryWalletPairChecksSourceDestinationAndRefundSeparately(t *testing.T) {
	catalogue := catalogueFixture(t)
	wallets := walletAssets(t)
	usable := 0
	for _, source := range wallets {
		for _, destination := range wallets {
			t.Run(source.asset.ID+"/to/"+destination.asset.ID, func(t *testing.T) {
				a, b := Resolve(source.network, source.asset, catalogue), Resolve(destination.network, destination.asset, catalogue)
				err := ValidatePair(a, b)
				want := usableWalletIDs[source.asset.ID] && usableWalletIDs[destination.asset.ID] && source.asset.ID != destination.asset.ID
				if (err == nil) != want {
					t.Fatal("pair ignored an exact source, destination or refund constraint", a, b, err)
				}
				if want {
					usable++
				} else {
					var unavailable *PairError
					if !errors.As(err, &unavailable) || unavailable.Role == "" || unavailable.Reason == Available || unavailable.Reason.Message() == "" {
						t.Fatal("unavailable pair lost its typed safe reason", err)
					}
				}
			})
		}
	}
	if usable != 240 {
		t.Fatal("review the supported pair intersection when the catalogue or wallet registry changes", usable)
	}
	eth := Resolve("ethereum-mainnet", model.Asset{ID: "ethereum-mainnet:native", Symbol: "ETH", Decimals: 18}, catalogue)
	btc := Resolve("bitcoin-mainnet", model.Asset{ID: "bitcoin-mainnet:BTC", Symbol: "BTC", Decimals: 8}, catalogue)
	if ValidatePair(eth, btc) != nil || ValidatePair(btc, eth) != nil || eth.ManagedNEAR || btc.ManagedNEAR {
		t.Fatal("BTC/ETH cross-chain routes incorrectly required a NEAR account", eth, btc)
	}
	// A source cannot become usable merely because its funding transfer works.
	eth.Refund, eth.RefundReason = false, HyperCoreRefundUnverified
	var unavailable *PairError
	if err := ValidatePair(eth, btc); !errors.As(err, &unavailable) || unavailable.Role != "refund" || unavailable.Reason != HyperCoreRefundUnverified {
		t.Fatal("source transfer support bypassed its separate refund policy", err)
	}
}

func TestRouteIdentityRejectsTickerAliasesWrongChainsContractsAndDecimals(t *testing.T) {
	base := catalogueFixture(t)
	asset := model.Asset{ID: evm.ArbitrumUSDCAsset, Symbol: "USDC", Decimals: 6, Contract: evm.ArbitrumUSDCContract}
	id := "nep141:arb-0xaf88d065e77c8cc2239327c5edb3a432268e5831.omft.near"
	for _, mutation := range []string{"blockchain", "bridged-usdc", "decimals", "asset-id", "native-contract"} {
		t.Run(mutation, func(t *testing.T) {
			catalogue := append([]oneclick.Token(nil), base...)
			for i := range catalogue {
				if catalogue[i].AssetID != id {
					continue
				}
				switch mutation {
				case "blockchain":
					catalogue[i].Blockchain = "eth"
				case "bridged-usdc":
					catalogue[i].ContractAddress = "0xff970a61a04b1ca14834a43f5de4533ebddb5cc8"
				case "decimals":
					catalogue[i].Decimals = 8
				case "asset-id":
					catalogue[i].AssetID = "nep141:unreviewed-usdc.near"
				case "native-contract":
					catalogue[i].ContractAddress = ""
				}
			}
			r := Resolve("arbitrum-mainnet", asset, catalogue)
			if r.Source || r.Receive || r.Refund || r.SourceReason != ProviderIdentityMismatch && r.SourceReason != ProviderAssetIDUnreviewed {
				t.Fatal("USDC ticker overrode exact upstream and wallet identity", r)
			}
		})
	}
	for _, wallet := range walletAssets(t) {
		for _, change := range []string{"asset-id", "symbol", "decimals", "contract", "network"} {
			t.Run(wallet.asset.ID+"/wrong-wallet-"+change, func(t *testing.T) {
				bad, network := wallet.asset, wallet.network
				switch change {
				case "asset-id":
					bad.ID += ":foreign"
				case "symbol":
					bad.Symbol = "FAKE"
				case "decimals":
					bad.Decimals++
				case "contract":
					bad.Contract += "foreign"
				case "network":
					network = strings.ReplaceAll(network, "mainnet", "testnet")
				}
				r := Resolve(network, bad, base)
				if r.Source || r.Receive || r.Refund || r.SourceReason != WalletIdentityUnreviewed {
					t.Fatal("unapproved wallet descriptor acquired an intents route", r)
				}
			})
		}
	}
}

func TestNativeAndTokenNormalizationNeverChangesLedgerOrWrappedIdentity(t *testing.T) {
	base := catalogueFixture(t)
	tonAsset := model.Asset{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}
	master, err := address.ParseRawAddr(ton.USDTMaster)
	if err != nil {
		t.Fatal(err)
	}
	for _, contract := range []string{ton.USDTMaster, master.String(), master.Bounce(false).String()} {
		catalogue := append([]oneclick.Token(nil), base...)
		for i := range catalogue {
			if catalogue[i].Blockchain == "ton" && catalogue[i].Decimals == 6 {
				catalogue[i].ContractAddress = contract
			}
		}
		if r := Resolve("ton-mainnet", tonAsset, catalogue); !r.Source || !r.Receive || !r.Refund {
			t.Fatal("same mainnet jetton master changed with address encoding", r)
		}
	}
	wrong := append([]oneclick.Token(nil), base...)
	for i := range wrong {
		if wrong[i].Blockchain == "ton" && wrong[i].Decimals == 6 {
			wrong[i].ContractAddress = master.Testnet(true).String()
		}
	}
	if r := Resolve("ton-mainnet", tonAsset, wrong); r.Source || r.SourceReason != ProviderIdentityMismatch {
		t.Fatal("testnet-only master encoding became a mainnet route", r)
	}
	eth := model.Asset{ID: "ethereum-mainnet:native", Symbol: "ETH", Decimals: 18}
	for _, contract := range []string{"0x0000000000000000000000000000000000000000", "0xC02aaA39b223FE8D0A0e5C4F27eAD9083C756Cc2"} {
		catalogue := append([]oneclick.Token(nil), base...)
		for i := range catalogue {
			if catalogue[i].AssetID == "nep141:eth.omft.near" {
				catalogue[i].ContractAddress = contract
			}
		}
		if r := Resolve("ethereum-mainnet", eth, catalogue); r.Source || r.SourceReason != ProviderIdentityMismatch {
			t.Fatal("ERC20/wrapped ETH masqueraded as native ETH", r)
		}
	}
	for _, wallet := range []walletRoute{{"bitcoin-mainnet", model.Asset{ID: "bitcoin-mainnet:USDC", Symbol: "USDC", Decimals: 6}}, {"near-mainnet", model.Asset{ID: "near-mainnet:nep141:eth.bridge.near", Symbol: "ETH", Decimals: 18, Contract: "eth.bridge.near"}}} {
		if r := Resolve(wallet.network, wallet.asset, base); r.Source || r.Receive || r.Refund || r.SourceReason != WalletIdentityUnreviewed {
			t.Fatal("ticker invented an unsupported Bitcoin stablecoin or wrapped-EVM route", r)
		}
	}
	for _, wallet := range walletAssets(t) {
		r := Resolve(wallet.network, wallet.asset, base)
		if wallet.network == "near-mainnet" {
			if r.ManagedNEAR != (wallet.asset.Contract == "") || r.RequiresStorageCheck != (wallet.asset.Contract != "") || r.Method != map[bool]Method{true: NativeTransfer, false: NEP141Transfer}[wallet.asset.Contract == ""] {
				t.Fatal("managed native NEAR was confused with token wrapping or implicit storage registration", r)
			}
		}
	}
}

func TestMissingCatalogueAndMalformedDuplicatesAreNotUnsupportedSuccess(t *testing.T) {
	asset := model.Asset{ID: "bitcoin-mainnet:BTC", Symbol: "BTC", Decimals: 8}
	if r := Resolve("bitcoin-mainnet", asset, nil); r.Source || r.SourceReason != CatalogueUnavailable {
		t.Fatal("unavailable catalogue was reported as unsupported", r)
	}
	if r := Resolve("bitcoin-mainnet", asset, []oneclick.Token{}); r.Source || r.SourceReason != NotListed {
		t.Fatal("complete empty catalogue invented a BTC route", r)
	}
	base := catalogueFixture(t)
	for _, catalogue := range [][]oneclick.Token{append(append([]oneclick.Token(nil), base...), base[0]), append(append([]oneclick.Token(nil), base...), oneclick.Token{}), make([]oneclick.Token, 10001)} {
		if r := Resolve("bitcoin-mainnet", asset, catalogue); r.Source || r.Receive || r.Refund || r.SourceReason != CatalogueInvalid {
			t.Fatal("ambiguous catalogue supplied a usable route", r)
		}
	}
}

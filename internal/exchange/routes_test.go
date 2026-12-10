package exchange

import (
	"errors"
	"strings"
	"testing"

	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

const publicUSDTContract = "0xdAC17F958D2ee523a2206206994597C13D831ec7"

func TestQNTProviderRouteRequiresCanonicalEthereumBybitIdentity(t *testing.T) {
	account := model.Account{Network: "ethereum-mainnet", Family: "evm"}
	qnt := model.Asset{ID: evm.QNTAsset, Symbol: "QNT", Contract: evm.QNTContract, Decimals: 18}
	if err := ValidateProviderRoute("bybit", account, qnt, "ETH", "Ethereum (ERC20)", strings.ToLower(qnt.Contract)); err != nil {
		t.Fatal("canonical Bybit Ethereum route rejected", err)
	}
	if err := ValidateProviderRoute("binance", account, qnt, "ETH", "Ethereum (ERC20)", qnt.Contract); err == nil {
		t.Fatal("Bybit QNT policy granted a Binance route")
	}
	impostor := qnt
	impostor.Contract = publicUSDTContract
	impostor.ID = evm.USDTAsset
	if err := ValidateProviderRoute("bybit", account, impostor, "ETH", "Ethereum (ERC20)", impostor.Contract); err == nil {
		t.Fatal("a different tracked contract used the QNT ticker for withdrawal")
	}
}

func nativeRoute(network, symbol string) (model.Account, model.Asset) {
	id := network + ":native"
	if network == "ton-mainnet" {
		id = network + ":TON"
	}
	asset := model.Asset{ID: id, Symbol: symbol}
	if network == "ton-mainnet" {
		asset.Decimals = 9
	}
	return model.Account{ID: network + "-fixture-account", Network: network}, asset
}

func TestExchangeRoutesUseActualWalletRegistryIdentities(t *testing.T) {
	labels := map[string]string{"ethereum-mainnet": "Ethereum", "base-mainnet": "Base", "hyperevm-mainnet": "HyperEVM", "near-mainnet": "NEAR", "aptos-mainnet": "APTOS", "ton-mainnet": "TON", "bitcoin-mainnet": "Bitcoin"}
	seen := map[string]bool{}
	for _, adapter := range chains.All() {
		for _, network := range adapter.Networks() {
			label, ok := labels[network.ID]
			if !ok {
				continue
			}
			seen[network.ID] = true
			for _, asset := range network.Assets {
				// Only Bybit's explicitly reviewed canonical jetton route is added.
				if network.ID == "ton-mainnet" && asset.Contract != "" {
					if err := ValidateRoute(model.Account{Network: network.ID}, asset, "TON", label, asset.Contract); err != nil {
						t.Fatal("reviewed canonical Bybit jetton rejected", err)
					}
					for _, provider := range []string{"binance", "kucoin"} {
						if !errors.Is(ValidateProviderRoute(provider, model.Account{Network: network.ID}, asset, "TON", label, asset.Contract), ErrRoute) {
							t.Fatal("wallet jetton addition authorized an unreviewed exchange route", provider, asset.ID)
						}
					}
					continue
				}
				chain := "ETH"
				if network.ID == "bitcoin-mainnet" {
					chain = "BTC"
				}
				if network.ID == "hyperevm-mainnet" {
					chain = "HYPEREVM"
				}
				if network.ID == "base-mainnet" {
					chain = "BASE"
				}
				if err := ValidateRoute(model.Account{Network: network.ID}, asset, chain, label, asset.Contract); err != nil {
					t.Fatalf("actual registered wallet asset rejected: %s %v", asset.ID, err)
				}
			}
		}
	}
	if len(seen) != len(labels) {
		t.Fatal("registry coverage lost", seen)
	}
	account, asset := nativeRoute("ton-mainnet", "GRAM")
	asset.ID = "ton-mainnet:native"
	if ValidateRoute(account, asset, "TON", "TON", "") == nil {
		t.Fatal("unregistered TON asset admitted")
	}
}

func registeredRouteAsset(t *testing.T, networkID, symbol string) (model.Account, model.Asset) {
	t.Helper()
	for _, adapter := range chains.All() {
		for _, network := range adapter.Networks() {
			if network.ID != networkID {
				continue
			}
			for _, asset := range network.Assets {
				if asset.Symbol == symbol {
					return model.Account{Network: networkID, Family: network.Family}, asset
				}
			}
		}
	}
	t.Fatal("missing registered route asset", networkID, symbol)
	return model.Account{}, model.Asset{}
}

func TestBybitBaseZENMainnetAliasKeepsExactServiceAndFullContractBinding(t *testing.T) {
	account, asset := registeredRouteAsset(t, "base-mainnet", "ZEN")
	chain := bybit.Chain{Chain: "BASE", ChainType: "Base Mainnet", ContractAddress: asset.Contract, ChainDeposit: "1", ChainWithdraw: "1"}
	coin := bybit.Coin{Coin: "ZEN", Chains: []bybit.Chain{chain}}
	if got, err := MatchRoute(account, asset, coin); err != nil || got != chain {
		t.Fatal("reviewed exact Base ZEN route rejected", err)
	}
	for _, change := range []func(*bybit.Chain){
		func(row *bybit.Chain) { row.Chain = "ETH" },
		func(row *bybit.Chain) { row.Chain = "8453" },
		func(row *bybit.Chain) { row.ChainType = "Horizen" },
		func(row *bybit.Chain) { row.ChainType = "Base Sepolia" },
		func(row *bybit.Chain) { row.ContractAddress = "" },
		func(row *bybit.Chain) { row.ContractAddress = asset.Contract[len(asset.Contract)-6:] },
		func(row *bybit.Chain) { row.ContractAddress = publicUSDTContract },
	} {
		bad := chain
		change(&bad)
		if _, err := MatchRoute(account, asset, bybit.Coin{Coin: "ZEN", Chains: []bybit.Chain{bad}}); err == nil {
			t.Fatal("alias authorized another service chain, ledger or token", bad)
		}
	}
	for _, provider := range []string{"binance", "kucoin"} {
		if ValidateProviderRoute(provider, account, asset, chain.Chain, chain.ChainType, chain.ContractAddress) == nil {
			t.Fatal("Bybit alias broadened another provider", provider)
		}
	}
	coin.Chains = append(coin.Chains, bybit.Chain{Chain: "BASE", ChainType: "Base", ContractAddress: asset.Contract})
	if _, err := MatchRoute(account, asset, coin); !errors.Is(err, ErrRoute) {
		t.Fatal("alias hid another matching Base route", err)
	}
}

func TestBybitUSDTDoesNotInventBaseRouteFromAnotherSupportedLedger(t *testing.T) {
	base, baseUSDT := registeredRouteAsset(t, "base-mainnet", "USDT")
	ethereum, ethereumUSDT := registeredRouteAsset(t, "ethereum-mainnet", "USDT")
	coin := bybit.Coin{Coin: "USDT", Chains: []bybit.Chain{{Chain: "ETH", ChainType: "Ethereum", ContractAddress: ethereumUSDT.Contract, ChainDeposit: "1", ChainWithdraw: "1"}}}
	if _, err := MatchRoute(ethereum, ethereumUSDT, coin); err != nil {
		t.Fatal("reported Ethereum USDT route rejected", err)
	}
	if _, err := MatchRoute(base, baseUSDT, coin); !errors.Is(err, ErrRoute) {
		t.Fatal("missing Base USDT route synthesized from ticker or EVM address compatibility", err)
	}
}

func TestBybitBitcoinRouteRequiresRegisteredNativeIdentityAndExactChain(t *testing.T) {
	account, asset := registeredRouteAsset(t, "bitcoin-mainnet", "BTC")
	for _, label := range []string{"Bitcoin", "BTC"} {
		coin := bybit.Coin{Coin: "BTC", Chains: []bybit.Chain{{Chain: "BTC", ChainType: label, ChainDeposit: "1", ChainWithdraw: "1"}}}
		if _, err := MatchRoute(account, asset, coin); err != nil {
			t.Fatal("registered native Bitcoin route rejected", label, err)
		}
	}
	for _, row := range []struct{ chain, label, contract string }{
		{"LIGHTNING", "Bitcoin", ""}, {"BTC", "Lightning", ""}, {"ETH", "Bitcoin", ""}, {"BTC", "Ethereum", ""},
		{"BTC", "Bitcoin", publicUSDTContract}, {"btc", "Bitcoin", ""},
	} {
		if ValidateRoute(account, asset, row.chain, row.label, row.contract) == nil {
			t.Fatal("another service/ledger/token was accepted as native BTC", row)
		}
	}
	for _, change := range []func(*model.Asset){
		func(asset *model.Asset) { asset.ID = "bitcoin-mainnet:native" },
		func(asset *model.Asset) { asset.Symbol = "WBTC" },
		func(asset *model.Asset) { asset.Decimals = 18 },
		func(asset *model.Asset) { asset.Contract = publicUSDTContract },
	} {
		bad := asset
		change(&bad)
		if ValidateRoute(account, bad, "BTC", "Bitcoin", "") == nil {
			t.Fatal("unregistered Bitcoin asset descriptor accepted", bad)
		}
	}
	account.Network = "bitcoin-testnet"
	asset.ID = "bitcoin-testnet:BTC"
	if ValidateRoute(account, asset, "BTC", "Bitcoin", "") == nil {
		t.Fatal("mainnet service accepted a Bitcoin testnet wallet")
	}
}

func TestUnidentifiedMetadataRowsBlockPossibleMatchesButNotProvenForeignIdentity(t *testing.T) {
	for _, selection := range []struct{ network, symbol, chain, label string }{
		{"base-mainnet", "ZEN", "BASE", "Base Mainnet"},
		{"ethereum-mainnet", "USDT", "ETH", "Ethereum"},
		{"bitcoin-mainnet", "BTC", "BTC", "Bitcoin"},
	} {
		account, asset := registeredRouteAsset(t, selection.network, selection.symbol)
		foreignLabel := "TON"
		for _, test := range []struct {
			name    string
			row     bybit.UnidentifiedChain
			allowed bool
		}{
			{"foreign-ledger", bybit.UnidentifiedChain{ChainType: foreignLabel, ChainTypeKnown: true}, true},
			{"foreign-contract", bybit.UnidentifiedChain{ContractAddress: "0x1111111111111111111111111111111111111111", ContractKnown: true}, true},
			{"same-ledger-and-contract", bybit.UnidentifiedChain{ChainType: selection.label, ChainTypeKnown: true, ContractAddress: asset.Contract, ContractKnown: true}, false},
			{"same-ledger-unknown-contract", bybit.UnidentifiedChain{ChainType: selection.label, ChainTypeKnown: true}, false},
			{"same-contract-unknown-ledger", bybit.UnidentifiedChain{ContractAddress: asset.Contract, ContractKnown: true}, false},
			{"unknown-ledger-and-contract", bybit.UnidentifiedChain{}, false},
			{"unrecognized-ledger", bybit.UnidentifiedChain{ChainType: "Unreviewed network alias", ChainTypeKnown: true}, false},
			{"truncated-contract", bybit.UnidentifiedChain{ChainType: selection.label, ChainTypeKnown: true, ContractAddress: "179229", ContractKnown: true}, false},
			{"malformed-contract", bybit.UnidentifiedChain{ChainType: selection.label, ChainTypeKnown: true, ContractAddress: "not-a-full-contract", ContractKnown: true}, false},
			{"foreign-full-ton-contract", bybit.UnidentifiedChain{ContractAddress: "0:1111111111111111111111111111111111111111111111111111111111111111", ContractKnown: true}, true},
		} {
			t.Run(selection.symbol+"/"+test.name, func(t *testing.T) {
				coin := bybit.Coin{Coin: asset.Symbol, Chains: []bybit.Chain{{Chain: selection.chain, ChainType: selection.label, ContractAddress: asset.Contract, ChainDeposit: "1", ChainWithdraw: "1"}}, UnidentifiedChains: []bybit.UnidentifiedChain{test.row}}
				got, err := MatchRoute(account, asset, coin)
				if test.allowed {
					if err != nil || got != coin.Chains[0] {
						t.Fatal("provably foreign malformed row poisoned verified route", err)
					}
				} else {
					var typed *bybit.CoinMetadataError
					if !errors.As(err, &typed) || typed.Field != "IDENTITY" || got != (bybit.Chain{}) {
						t.Fatal("uncertain or matching unidentified row became route authority", err)
					}
				}
			})
		}
	}
}

func TestNamedInvalidIncompleteIdentityCannotHideCompetingBaseOrTONRoute(t *testing.T) {
	for _, selection := range []struct{ network, symbol, chain, label, alternate, alternateLabel string }{
		{"base-mainnet", "ZEN", "BASE", "Base Mainnet", "BASE2", "Base"},
		{"ton-mainnet", "USDT", "TON", "TON", "TON2", "TON"},
	} {
		account, asset := registeredRouteAsset(t, selection.network, selection.symbol)
		for _, missing := range []string{"contract", "label", "both"} {
			t.Run(selection.symbol+"/"+missing, func(t *testing.T) {
				good := bybit.Chain{Chain: selection.chain, ChainType: selection.label, ContractAddress: asset.Contract, ChainDeposit: "1", ChainWithdraw: "1"}
				bad := bybit.Chain{Chain: selection.alternate, ChainType: selection.alternateLabel, ContractAddress: asset.Contract}
				if missing != "label" {
					bad.ContractAddress = ""
				}
				if missing != "contract" {
					bad.ChainType = ""
				}
				for _, rows := range [][]bybit.Chain{{good, bad}, {bad, good}} {
					coin := bybit.Coin{Coin: asset.Symbol, Chains: rows, InvalidChains: map[string]string{bad.Chain: "IDENTITY"}}
					var metadata *bybit.CoinMetadataError
					if _, err := MatchRoute(account, asset, coin); !errors.As(err, &metadata) || metadata.Field != "IDENTITY" {
						t.Fatal("incomplete named competing row was mistaken for a foreign ledger/token", err)
					}
				}
			})
		}
	}
}

func TestNamedInvalidIdentityUsesOnlyIndependentFullEvidenceToExcludeCompetition(t *testing.T) {
	for _, selection := range []struct{ network, symbol, chain, label, alternateLabel string }{
		{"base-mainnet", "ZEN", "BASE", "Base Mainnet", "Base"},
		{"ton-mainnet", "USDT", "TON", "TON", "TON"},
	} {
		account, asset := registeredRouteAsset(t, selection.network, selection.symbol)
		for _, test := range []struct {
			name     string
			identity bybit.UnidentifiedChain
			allowed  bool
		}{
			{"unknown-contract", bybit.UnidentifiedChain{ChainType: selection.alternateLabel, ChainTypeKnown: true}, false},
			{"unknown-label", bybit.UnidentifiedChain{ContractAddress: asset.Contract, ContractKnown: true}, false},
			{"unknown-both", bybit.UnidentifiedChain{}, false},
			{"unrecognized-label", bybit.UnidentifiedChain{ChainType: "Unreviewed alias", ChainTypeKnown: true, ContractAddress: asset.Contract, ContractKnown: true}, false},
			{"truncated-contract", bybit.UnidentifiedChain{ChainType: selection.alternateLabel, ChainTypeKnown: true, ContractAddress: asset.Contract[len(asset.Contract)-6:], ContractKnown: true}, false},
			{"malformed-contract", bybit.UnidentifiedChain{ChainType: selection.alternateLabel, ChainTypeKnown: true, ContractAddress: "0xnot-a-full-contract", ContractKnown: true}, false},
			{"foreign-known-ledger", bybit.UnidentifiedChain{ChainType: "Ethereum", ChainTypeKnown: true}, true},
			{"foreign-known-ledger-malformed-contract", bybit.UnidentifiedChain{ChainType: "Ethereum", ChainTypeKnown: true, ContractAddress: "malformed", ContractKnown: true}, true},
			{"foreign-full-evm-contract", bybit.UnidentifiedChain{ContractAddress: "0x1111111111111111111111111111111111111111", ContractKnown: true}, true},
			{"foreign-full-ton-contract", bybit.UnidentifiedChain{ContractAddress: "0:1111111111111111111111111111111111111111111111111111111111111111", ContractKnown: true}, true},
			{"explicit-native-contract", bybit.UnidentifiedChain{ChainType: selection.alternateLabel, ChainTypeKnown: true, ContractKnown: true}, true},
		} {
			t.Run(selection.symbol+"/"+test.name, func(t *testing.T) {
				good := bybit.Chain{Chain: selection.chain, ChainType: selection.label, ContractAddress: asset.Contract, ChainDeposit: "1", ChainWithdraw: "1"}
				bad := bybit.Chain{Chain: selection.chain + "2", ChainType: test.identity.ChainType, ContractAddress: test.identity.ContractAddress}
				coin := bybit.Coin{Coin: asset.Symbol, Chains: []bybit.Chain{good, bad}, InvalidChains: map[string]string{bad.Chain: "IDENTITY"}, InvalidChainIdentities: map[string]bybit.UnidentifiedChain{bad.Chain: test.identity}}
				got, err := MatchRoute(account, asset, coin)
				if test.allowed {
					if err != nil || got != good {
						t.Fatal("independently proven foreign identity poisoned the selected route", err)
					}
				} else {
					var metadata *bybit.CoinMetadataError
					if !errors.As(err, &metadata) || metadata.Field != "IDENTITY" || got != (bybit.Chain{}) {
						t.Fatal("uncertain named identity was treated as proof of a foreign token/ledger", err)
					}
				}
			})
		}
	}
}

func TestNamedInvalidDifferentIDsRemainForeignOnAlreadyExactServiceChains(t *testing.T) {
	for _, selection := range []struct{ network, symbol, chain, label string }{
		{"ethereum-mainnet", "USDT", "ETH", "Ethereum"},
		{"bitcoin-mainnet", "BTC", "BTC", "Bitcoin"},
		{"arbitrum-mainnet", "USDT0", "ARBI", "Arbitrum One"},
	} {
		account, asset := registeredRouteAsset(t, selection.network, selection.symbol)
		asset = LedgerAsset(asset)
		good := bybit.Chain{Chain: selection.chain, ChainType: selection.label, ContractAddress: asset.Contract, ChainDeposit: "1", ChainWithdraw: "1"}
		bad := bybit.Chain{Chain: selection.chain + "2", ChainType: selection.label}
		coin := bybit.Coin{Coin: asset.Symbol, Chains: []bybit.Chain{bad, good}, InvalidChains: map[string]string{bad.Chain: "IDENTITY"}, InvalidChainIdentities: map[string]bybit.UnidentifiedChain{bad.Chain: {ChainType: selection.label, ChainTypeKnown: true}}}
		if got, err := MatchRoute(account, asset, coin); err != nil || got != good {
			t.Fatal("an already excluded service code poisoned an exact-code route", selection.network, err)
		}
	}
}

func TestExchangeRouteMatchesActualLedgerAndFullTokenIdentity(t *testing.T) {
	for _, row := range []struct{ network, symbol, chain, chainType string }{
		{"ethereum-mainnet", "ETH", "ETH", "Ethereum"},
		{"ethereum-mainnet", "ETH", "ETH", "Ethereum (ERC20)"},
		{"ethereum-mainnet", "ETH", "ETH", "Ethereum(ERC20)"},
		{"ethereum-mainnet", "ETH", "ETH", "ERC20"},
		{"ethereum-mainnet", "ETH", "ETH", "ETH"},
		{"base-mainnet", "ETH", "BASE", "Base"},
		{"base-mainnet", "ETH", "BASE", "BASE"},
		{"hyperevm-mainnet", "HYPE", "HYPEREVM", "HyperEVM"},
		{"hyperevm-mainnet", "HYPE", "HYPEREVM", "Hyperliquid HyperEVM"},
		{"near-mainnet", "NEAR", "service-near", "NEAR"},
		{"near-mainnet", "NEAR", "service-near", "NEAR Protocol"},
		{"near-mainnet", "NEAR", "service-near", "Near Protocol"},
		{"aptos-mainnet", "APT", "service-aptos", "Aptos"},
		{"aptos-mainnet", "APT", "service-aptos", "APTOS"},
		{"ton-mainnet", "GRAM", "service-ton", "TON"},
		{"ton-mainnet", "GRAM", "service-ton", "Toncoin"},
		{"ton-mainnet", "GRAM", "service-ton", "TON (The Open Network)"},
	} {
		t.Run(row.network+"/"+row.chainType, func(t *testing.T) {
			account, asset := nativeRoute(row.network, row.symbol)
			if e := ValidateRoute(account, asset, row.chain, row.chainType, ""); e != nil {
				t.Fatal(e)
			}
			// A shared address/ticker never makes another ledger a valid route.
			if e := ValidateRoute(account, asset, row.chain, "Arbitrum One", ""); !errors.Is(e, ErrRoute) {
				t.Fatal("foreign ledger accepted", e)
			}
			if e := ValidateRoute(account, asset, row.chain, row.chainType, publicUSDTContract); !errors.Is(e, ErrRoute) {
				t.Fatal("native/token confusion", e)
			}
		})
	}
	account, _ := nativeRoute("ethereum-mainnet", "ETH")
	token := model.Asset{ID: "ethereum-mainnet:usdt", Symbol: "USDT", Decimals: 6, Contract: publicUSDTContract}
	for _, contract := range []string{publicUSDTContract, strings.ToLower(publicUSDTContract), strings.ToUpper(publicUSDTContract)} {
		if e := ValidateRoute(account, token, "ETH", "Ethereum", contract); e != nil {
			t.Fatal("full contract rejected", e)
		}
	}
	for _, contract := range []string{"", publicUSDTContract[len(publicUSDTContract)-6:], "0x1111111111111111111111111111111111111111"} {
		if e := ValidateRoute(account, token, "ETH", "Ethereum", contract); !errors.Is(e, ErrRoute) {
			t.Fatal("wrong/truncated contract accepted", e)
		}
	}
	base, _ := nativeRoute("base-mainnet", "ETH")
	if ValidateRoute(base, token, "ETH", "Ethereum", publicUSDTContract) == nil {
		t.Fatal("Ethereum token selected on Base")
	}
}

func TestExchangeRouteRejectsWrongEnvironmentUnsupportedAndMalformedSelections(t *testing.T) {
	account, asset := nativeRoute("ethereum-mainnet", "ETH")
	for _, row := range []struct {
		account                    model.Account
		asset                      model.Asset
		chain, chainType, contract string
	}{
		{account, asset, "", "Ethereum", ""},
		{account, asset, strings.Repeat("A", 41), "Ethereum", ""},
		{account, asset, "BASE", "Ethereum", ""},
		{account, asset, "ETH", "ethereum", ""},
		{account, model.Asset{ID: "", Symbol: "ETH"}, "ETH", "Ethereum", ""},
		{account, model.Asset{ID: "base-mainnet:native", Symbol: "ETH"}, "ETH", "Ethereum", ""},
		{account, model.Asset{ID: "ethereum-mainnet:unregistered", Symbol: "ETH"}, "ETH", "Ethereum", ""},
	} {
		if e := ValidateRoute(row.account, row.asset, row.chain, row.chainType, row.contract); !errors.Is(e, ErrRoute) {
			t.Fatalf("unsafe selection accepted: %+v %v", row, e)
		}
	}
	for _, network := range []string{"ethereum-sepolia", "arbitrum-mainnet", "arbitrum-sepolia", "ton-testnet", "near-testnet", "aptos-testnet", "decred-mainnet", "decred-testnet", "hypercore-mainnet", "hypercore-testnet", "unknown"} {
		account, asset := nativeRoute(network, "HYPE")
		for _, label := range []string{"Ethereum", "Arbitrum One", "TON", "HyperEVM", "NEAR", "APTOS", "Decred", "HyperCore"} {
			if ValidateRoute(account, asset, "ETH", label, "") == nil {
				t.Fatal("unsupported/environment substitution", network, label)
			}
		}
	}
}

func TestExchangeMatchRouteRejectsAmbiguityAndPreservesProviderMaintenance(t *testing.T) {
	account, asset := nativeRoute("ton-mainnet", "GRAM")
	route := bybit.Chain{Chain: "service-ton", ChainType: "TON", ChainDeposit: "0", ChainWithdraw: "1", DepositMin: "1", WithdrawFee: "0.1", WithdrawPercentageFee: "0", MinAccuracy: "9", ContractAddress: ""}
	coin := bybit.Coin{Coin: "GRAM", Name: "Gram", Chains: []bybit.Chain{
		{Chain: "ETH", ChainType: "Ethereum", ContractAddress: publicUSDTContract}, route,
	}}
	got, e := MatchRoute(account, asset, coin)
	if e != nil || got != route {
		t.Fatal("route/maintenance fields changed", got, e)
	}
	got.Chain = "mutated"
	if coin.Chains[1].Chain != "service-ton" {
		t.Fatal("result aliased provider state")
	}
	other := route
	other.Chain = "alternate-ton"
	other.ChainType = "Toncoin"
	ambiguous := coin
	ambiguous.Chains = append(append([]bybit.Chain(nil), coin.Chains...), other)
	if _, e := MatchRoute(account, asset, ambiguous); !errors.Is(e, ErrRoute) {
		t.Fatal("ambiguous route selected", e)
	}
	foreign := coin
	foreign.Coin = "USDT"
	if _, e := MatchRoute(account, asset, foreign); !errors.Is(e, ErrRoute) {
		t.Fatal("wrong coin selected", e)
	}
	missing := coin
	missing.Chains = coin.Chains[:1]
	if _, e := MatchRoute(account, asset, missing); !errors.Is(e, ErrRoute) {
		t.Fatal("missing network invented", e)
	}
	if _, e := MatchRoute(account, asset, bybit.Coin{Coin: "GRAM"}); !errors.Is(e, ErrRoute) {
		t.Fatal("empty route accepted", e)
	}
}

func TestGramNativeRoutesRejectOldTickerAndTokenImpostorsForNewOperations(t *testing.T) {
	account, canonical := nativeRoute("ton-mainnet", "GRAM")
	for _, provider := range []string{"bybit", "binance", "kucoin"} {
		coin := bybit.Coin{Coin: "GRAM", Name: "Gram", Chains: []bybit.Chain{{Chain: "TON", ChainType: "TON"}}}
		if _, err := MatchProviderRoute(provider, account, canonical, coin); err != nil {
			t.Fatal("canonical GRAM route unavailable", provider, err)
		}
		for _, change := range []func(*model.Asset){
			func(a *model.Asset) { a.Symbol = "TON" },
			func(a *model.Asset) { a.Decimals = 18 },
			func(a *model.Asset) { a.ID = "ton-mainnet:GRAM" },
			func(a *model.Asset) { a.ID = "ton-mainnet:jetton:public-impostor"; a.Contract = "public-impostor" },
			func(a *model.Asset) { a.Contract = "public-impostor" },
		} {
			bad := canonical
			change(&bad)
			if ValidateProviderRoute(provider, account, bad, "TON", "TON", bad.Contract) == nil {
				t.Fatal("ticker/precision/token substitution authorized", provider, bad)
			}
		}
		coin.Coin = "TON"
		if _, err := MatchProviderRoute(provider, account, canonical, coin); err == nil {
			t.Fatal("old TON service asset reused for new GRAM operation", provider)
		}
	}
}

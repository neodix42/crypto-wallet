package nativewallet

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/chains/near"
	"localwallet/internal/marketdata"
	"localwallet/internal/model"
)

func TestNetworkUSDBalancesIncludeEveryTrackedAssetAndStayWithinAccount(t *testing.T) {
	now := time.Now()
	a := valuationFixture(now)
	a.fields = map[string]string{}
	want := map[string]string{"eth": "3,015.53", "base": "510.47", "arb": "2,000.13"}
	for _, account := range a.state.Accounts {
		value := a.walletValuation(account, now)
		if value.State != "ready" || value.USD != want[account.ID] {
			t.Fatal("network lost native or tracked-token value", account.ID, value)
		}
		row, ok := findNode(a.groupPage(0).Nodes, "open/"+account.ID)
		if !ok || len(row.Children) != 5 || row.Children[2].ID != "usdBalance/"+account.ID || row.Children[2].Text != "$"+want[account.ID] || !strings.Contains(row.Children[2].Tooltip, "USD") {
			t.Fatal("network USD column is missing or misbound", row)
		}
	}
	other := a.state.Accounts[1]
	other.ID = "another-base-account"
	other.Index = 1
	other.Address = "0x456"
	a.state.Accounts = append(a.state.Accounts, other)
	a.balances[other.ID] = a.balances["base"]
	if a.portfolioValuation(0, now).USD != "5,526.13" || a.portfolioValuation(1, now).USD != "510.47" {
		t.Fatal("account totals mixed deterministic indices")
	}
}

func TestContractUSDPricesIncludeAdditionalTokensWithoutTrustingTheirTicker(t *testing.T) {
	now := time.Now()
	a := valuationFixture(now)
	contract := "0x1111111111111111111111111111111111111111"
	asset := model.Asset{ID: "base-mainnet:erc20:" + contract, Contract: contract, Symbol: "USDT", Decimals: 6}
	a.networks[1].Assets = append(a.networks[1].Assets, asset)
	a.balances["base"] = append(a.balances["base"], model.Balance{Asset: asset.ID, Atomic: "2500000", State: "FINAL", At: "verified-block"})
	decimals := uint8(6)
	key := marketdata.TokenPriceKey("base-mainnet", asset.ID)
	a.marketPrices.TokenUSD = map[string]marketdata.Quote{key: {Pair: key, Price: "4.2", ObservedAt: now.UnixMilli(), Source: "DefiLlama public contract prices", TokenDecimals: &decimals}}
	base := a.walletValuation(a.state.Accounts[1], now)
	if base.State != "ready" || base.USD != "520.97" || a.portfolioValuation(0, now).USD != "5,536.63" {
		t.Fatal("contract-priced tracked token was omitted or valued as its spoofed ticker", base)
	}
	wrong := uint8(18)
	quote := a.marketPrices.TokenUSD[key]
	quote.TokenDecimals = &wrong
	a.marketPrices.TokenUSD[key] = quote
	if got := a.walletValuation(a.state.Accounts[1], now); got.State != "partial" || got.USD != "510.47" || got.UnpricedAssets != 1 {
		t.Fatal("wrong token precision was trusted", got)
	}
	delete(a.marketPrices.TokenUSD, key)
	if got := a.walletValuation(a.state.Accounts[1], now); got.State != "partial" || !strings.Contains(got.Detail, "USD token prices unavailable") {
		t.Fatal("unpriced token disappeared from subtotal scope", got)
	}
}

func TestUSDTotalUsesObservedConversionRatherThanAssumingUSDTIsOneDollar(t *testing.T) {
	now := time.Now()
	a := valuationFixture(now)
	a.marketPrices.USDTUSD.Price = "0.9"
	if got := a.portfolioValuation(0, now); got.State != "ready" || got.USD != "4,973.51" {
		t.Fatal("USDT was silently treated as USD", got)
	}
	a.marketPrices.USDTUSD = nil
	if got := a.portfolioValuation(0, now); got.State != "unavailable" || got.USD != "" {
		t.Fatal("missing USD conversion became a dollar price", got)
	}
}

func TestPortfolioUSDIncludesBothNearPoolsWithoutCountingWithdrawableOrRewardsTwice(t *testing.T) {
	now := time.Now()
	a, _, _, account, hash := stakingPortfolioFixture(t)
	native := model.Asset{ID: "near-mainnet:native", Symbol: "NEAR", Decimals: 24}
	a.networks = []model.Network{{ID: "near-mainnet", Family: "near", ChainID: "mainnet", Name: "NEAR", Assets: []model.Asset{native}}}
	a.marketPrices = marketdata.Snapshot{Quotes: map[string]marketdata.Quote{"NEARUSDT": {Pair: "NEARUSDT", Price: "2", ObservedAt: now.UnixMilli(), Source: "Bybit public spot"}}, USDTUSD: &marketdata.Quote{Pair: "USDTUSD", Price: "0.9", ObservedAt: now.UnixMilli(), Source: "Coinbase public exchange rates"}}
	a.queueStakingPortfolio(account)
	entry := a.stakingPortfolio.entries[account.ID]
	entry.queued = false
	result := stakingPortfolioAnswer(account, hash, entry.pools)
	entry.result = &result
	before, _ := json.Marshal(a.balances)
	if got := a.portfolioValuation(0, now); got.State != "ready" || got.USD != "19.80" || got.PricedAssets != 3 {
		t.Fatal("staking totals lost a pool or double-counted withdrawable funds", got)
	}
	for _, pool := range entry.result.Pools {
		pool.State.CanWithdraw = false
	}
	if got := a.walletValuation(account, now); got.USD != "19.80" || got.State != "ready" {
		t.Fatal("unstaking availability changed total ownership", got)
	}
	entry.result.Pools[1].State = nil
	entry.result.Pools[1].Error = near.StakingPoolUnavailable
	if got := a.portfolioValuation(0, now); got.State != "partial" || got.USD != "14.40" || got.UnpricedAssets != 1 || !strings.Contains(got.Detail, atomicNodesMainnet) {
		t.Fatal("failed pool erased successful balances or became zero", got)
	}
	after, _ := json.Marshal(a.balances)
	if string(before) != string(after) {
		t.Fatal("display valuation changed spendable balances")
	}
	// A new liquid observation after a withdrawal cannot include old pool funds.
	a.balances[account.ID][0].Atomic = "6000000000000000000000000"
	a.balances[account.ID][0].At = base58.Encode(append([]byte{1}, make([]byte, 31)...))
	if got := a.portfolioValuation(0, now); got.State == "ready" || got.USD != "10.80" {
		t.Fatal("old staking snapshot was mixed with a new liquid balance", got)
	}
}

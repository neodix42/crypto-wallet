package nativewallet

import (
	"fmt"
	"math/big"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"localwallet/internal/amount"
	"localwallet/internal/marketdata"
	"localwallet/internal/model"
)

// PortfolioValuation is an indicative USD subtotal of visible native, tracked
// token and supported staking balances. Unknown observations remain explicit.
type PortfolioValuation struct {
	USD            string             `json:"usd,omitempty"`
	State          string             `json:"state"` // loading, ready, partial, unavailable, testnet
	PricedAssets   int                `json:"pricedAssets"`
	UnpricedAssets int                `json:"unpricedAssets"`
	ObservedAt     int64              `json:"observedAt,omitempty"`
	Detail         string             `json:"detail"`
	Missing        []PortfolioMissing `json:"missing,omitempty"`
}

type PortfolioMissing struct {
	NetworkID string `json:"networkId"`
	Network   string `json:"network"`
	AssetID   string `json:"assetId"`
	Symbol    string `json:"symbol"`
	Reason    string `json:"reason"`
	Pool      string `json:"pool,omitempty"`
}

// clearMarketPrices invalidates a pending UI callback; coordinator cancellation
// follows its existing session lifecycle. Market data is public, never durable.
func (a *App) clearMarketPrices() {
	a.marketPricesRevision++
	a.marketPrices = marketdata.Snapshot{}
	a.marketPricesAttempt = time.Time{}
	a.marketPricesLoading = false
}

// refreshMarketPrices is called once after an unlocked snapshot and on the UI
// tick. It does not mark global wallet work busy, request confirmation, reset
// user inactivity or load exchange credentials. The coordinator caches attempts.
func (a *App) refreshMarketPrices() {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.environment != "mainnet" || a.marketPricesLoading || (!a.marketPricesAttempt.IsZero() && time.Since(a.marketPricesAttempt) < marketdata.RefreshInterval) {
		return
	}
	a.marketPricesLoading = true
	a.marketPricesAttempt = time.Now()
	a.marketPricesRevision++
	revision, epoch, g := a.marketPricesRevision, a.epoch, a.core.Generation()
	a.render()
	go func() {
		var prices marketdata.Snapshot
		err := a.callAt(g, "marketPrices", struct{}{}, &prices)
		a.ui.Dispatch(func() {
			if a.closed || a.state.Locked || a.epoch != epoch || a.marketPricesRevision != revision {
				return
			}
			if a.core.Generation() != g {
				a.lock()
				return
			}
			a.marketPricesLoading = false
			if err != nil {
				a.marketPrices = marketdata.Snapshot{}
			} else {
				a.marketPrices = prices
			}
			a.render()
		})
	}()
}

func (a *App) portfolioValuation(index uint32, now time.Time) PortfolioValuation {
	return a.valueAccounts(index, "", now)
}

func (a *App) walletValuation(account model.Account, now time.Time) PortfolioValuation {
	return a.valueAccounts(account.GroupIndex(), account.ID, now)
}

func (a *App) valueAccounts(index uint32, accountID string, now time.Time) PortfolioValuation {
	result := PortfolioValuation{State: "unavailable", Detail: "Indicative USD value of last observed visible native and all tracked-token balances, including supported NEAR pool staked and unstaked funds once. Rewards are included in staked funds. Excludes hidden wallets and exchange custody. Contract prices are matched by network and exact token identity; public USDT spot prices use the observed USDT/USD conversion. Public prices are observations, not executable offers. Unpriced assets remain explicit."}
	if a.environment != "mainnet" {
		result.State = "testnet"
		result.Detail = "Testnet assets are not assigned a real USD value."
		return result
	}
	if a.state.Locked {
		result.Detail = "Unlock to observe balances and indicative public market prices."
		return result
	}
	total := new(big.Rat)
	seen := map[string]bool{}
	loading := a.marketPricesLoading
	assetBudget := 512
	missing := func(network model.Network, asset model.Asset, reason string) {
		result.UnpricedAssets++
		if len(result.Missing) < 512 {
			result.Missing = append(result.Missing, PortfolioMissing{NetworkID: network.ID, Network: valuationLabel(network.Name, network.ID, 80), AssetID: asset.ID, Symbol: valuationLabel(asset.Symbol, "Unknown token", 24), Reason: reason})
		}
	}
	for _, account := range a.state.Accounts {
		if account.GroupIndex() != index || account.Hidden || accountID != "" && account.ID != accountID {
			continue
		}
		network := a.network(account.Network)
		if !marketdata.ActiveMainnet(network) {
			continue
		}
		address := account.Address
		if account.Family == "evm" || account.Family == "hypercore" {
			address = strings.ToLower(address)
		}
		accountKey := account.Network + "\x00" + address
		// Equal EVM addresses on different chains remain independent balance domains;
		// duplicate descriptors on the same chain must not double-count funds.
		if seen[accountKey] {
			continue
		}
		seen[accountKey] = true
		observations, loaded := a.balances[account.ID]
		if !loaded && !a.balanceErrors[account.ID] {
			loading = true
		}
		seenAssets := map[string]bool{}
		for _, asset := range network.Assets {
			if seenAssets[asset.ID] {
				missing(network, asset, "duplicate asset metadata")
				continue
			}
			seenAssets[asset.ID] = true
			if assetBudget == 0 {
				missing(network, asset, "valuation limit reached")
				continue
			}
			assetBudget--
			var balance model.Balance
			matches := 0
			for _, candidate := range observations {
				if candidate.Asset == asset.ID {
					balance = candidate
					matches++
				}
			}
			atomic, err := amount.Atomic(balance.Atomic)
			if a.balanceErrors[account.ID] || matches != 1 || !completeObservation(balance) || err != nil || asset.Decimals > 77 {
				missing(network, asset, "balance unavailable or not yet loaded")
				continue
			}
			if atomic.Sign() == 0 {
				result.PricedAssets++
				continue
			}
			value, observedAt, reason := a.assetUSDValue(network, asset, atomic, now)
			if reason != "" {
				missing(network, asset, reason)
				continue
			}
			total.Add(total, value)
			if observedAt > 0 && (result.ObservedAt == 0 || observedAt < result.ObservedAt) {
				result.ObservedAt = observedAt
			}
			result.PricedAssets++
		}
		positions, pending := a.stakingPortfolioPositions(account)
		loading = loading || pending
		for _, position := range positions {
			native := model.Asset{ID: account.Network + ":native", Symbol: "NEAR", Decimals: 24}
			poolMissing := func(reason string) {
				before := len(result.Missing)
				missing(network, native, reason)
				if len(result.Missing) > before {
					result.Missing[len(result.Missing)-1].Pool = position.Pool
				}
			}
			if assetBudget == 0 {
				poolMissing("valuation limit reached")
				continue
			}
			assetBudget--
			if position.Error != "" || position.State == nil {
				poolMissing("staking position unavailable")
				continue
			}
			staked, err := amount.Atomic(position.State.Staked)
			if err != nil {
				poolMissing("staking position unavailable")
				continue
			}
			unstaked, err := amount.Atomic(position.State.Unstaked)
			if err != nil {
				poolMissing("staking position unavailable")
				continue
			}
			quantity := new(big.Int).Add(staked, unstaked)
			if quantity.BitLen() > 128 {
				poolMissing("staking position unavailable")
				continue
			}
			if quantity.Sign() == 0 {
				result.PricedAssets++
				continue
			}
			value, observedAt, reason := a.assetUSDValue(network, native, quantity, now)
			if reason != "" {
				poolMissing(reason)
				continue
			}
			total.Add(total, value)
			result.PricedAssets++
			if observedAt > 0 && (result.ObservedAt == 0 || observedAt < result.ObservedAt) {
				result.ObservedAt = observedAt
			}
		}
	}
	if result.PricedAssets > 0 {
		result.USD = formatUSD(total)
	}
	switch {
	case loading:
		result.State = "loading"
	case result.UnpricedAssets > 0 && result.PricedAssets > 0:
		result.State = "partial"
	case result.UnpricedAssets > 0 || result.PricedAssets == 0:
		result.State = "unavailable"
	default:
		result.State = "ready"
	}
	if result.UnpricedAssets > 0 {
		result.Detail += " This is a partial subtotal."
		for _, group := range []struct{ reason, title string }{
			{"balance unavailable or not yet loaded", "Balances unavailable or not yet loaded"},
			{"fresh USD price unavailable", "Fresh USD prices unavailable"},
			{"USD token price unavailable", "USD token prices unavailable"},
			{"staking position unavailable", "Staking positions unavailable"},
			{"unrecognized pricing identity", "Unrecognized pricing identities"},
			{"duplicate asset metadata", "Duplicate asset metadata"},
			{"valuation limit reached", "Valuation limit reached"},
		} {
			var names []string
			for _, entry := range result.Missing {
				if entry.Reason == group.reason {
					name := entry.Network + " / " + entry.Symbol
					if entry.Pool != "" {
						name += " (" + entry.Pool + ")"
					}
					names = append(names, name)
				}
			}
			if len(names) > 0 {
				result.Detail += " " + group.title + ": " + strings.Join(names, "; ") + "."
			}
		}
		if extra := result.UnpricedAssets - len(result.Missing); extra > 0 {
			result.Detail += fmt.Sprintf(" %d additional observations exceed the detail limit.", extra)
		}
	}

	if result.ObservedAt > 0 {
		result.Detail += " Oldest included market observation: " + time.UnixMilli(result.ObservedAt).UTC().Format(time.RFC3339) + "."
	}
	return result
}

func (a *App) assetUSDValue(network model.Network, asset model.Asset, atomic *big.Int, now time.Time) (*big.Rat, int64, string) {
	identity := marketdata.TokenIdentity{NetworkID: network.ID, Family: network.Family, ChainID: network.ChainID, Asset: asset}
	price := new(big.Rat)
	observedAt := int64(0)
	if quote, ok := marketdata.FreshTokenUSD(a.marketPrices, identity, now); ok {
		price.SetString(quote.Price)
		observedAt = quote.ObservedAt
	} else {
		pair, known := marketdata.IdentityPair(network, asset)
		if !known {
			if asset.Contract != "" {
				return nil, 0, "USD token price unavailable"
			}
			return nil, 0, "unrecognized pricing identity"
		}
		conversion, ok := marketdata.FreshUSDConversion(a.marketPrices, now)
		if !ok {
			return nil, 0, "fresh USD price unavailable"
		}
		price.SetString(conversion.Price)
		observedAt = conversion.ObservedAt
		if pair != "USDT" {
			quote, ok := marketdata.FreshQuote(a.marketPrices, pair, now)
			if !ok {
				return nil, 0, "fresh USD price unavailable"
			}
			spot, _ := new(big.Rat).SetString(quote.Price)
			price.Mul(price, spot)
			if quote.ObservedAt < observedAt {
				observedAt = quote.ObservedAt
			}
		}
	}
	units := new(big.Rat).SetFrac(atomic, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(asset.Decimals)), nil))
	return new(big.Rat).Mul(units, price), observedAt, ""
}

// Round only the final exact rational subtotal to cents for its approximate
// display. No balance, atomic quantity or transaction amount is rounded.
func formatUSD(total *big.Rat) string {
	scaled := new(big.Rat).Mul(total, big.NewRat(100, 1))
	quotient, remainder := new(big.Int), new(big.Int)
	quotient.QuoRem(scaled.Num(), scaled.Denom(), remainder)
	if new(big.Int).Lsh(remainder, 1).Cmp(scaled.Denom()) >= 0 {
		quotient.Add(quotient, big.NewInt(1))
	}
	cents := new(big.Int)
	wholeValue := new(big.Int)
	wholeValue.QuoRem(quotient, big.NewInt(100), cents)
	whole := wholeValue.String()
	var grouped strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			grouped.WriteByte(',')
		}
		grouped.WriteRune(c)
	}
	return fmt.Sprintf("%s.%02d", grouped.String(), cents.Int64())
}

// Metadata labels are display-only. Pricing uses exact identities above; control
// characters and oversized labels cannot disguise an unavailable currency.
func valuationLabel(value, fallback string, limit int) string {
	if value == "" || len(value) > limit || !utf8.ValidString(value) || strings.IndexFunc(value, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) >= 0 {
		if len(fallback) > limit || !utf8.ValidString(fallback) {
			return "Unknown"
		}
		return fallback
	}
	return value
}

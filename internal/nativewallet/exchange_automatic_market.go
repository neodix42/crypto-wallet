package nativewallet

import (
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

// Automatic and manual selection drafts are independent. A current manual
// catalogue can seed this read-only cache without sharing its mutable request
// state, selected symbol, side or quote.
func (a *App) automaticSwapMarkets() *freeSpotUI {
	r := a.bybitAutomaticData()
	if r.markets == nil {
		r.markets = &freeSpotUI{}
		if a.wizard != nil && a.wizard.free != nil {
			if manual := a.wizard.free.spot; manual != nil && a.freeSpotCurrent(manual) && !manual.catalogueAt.IsZero() && time.Since(manual.catalogueAt) < 5*time.Minute {
				r.markets.connection, r.markets.endpoint = manual.connection, manual.endpoint
				r.markets.markets = append([]freeSpotMarket(nil), manual.markets...)
				r.markets.catalogueAt = manual.catalogueAt
			}
		}
	}
	return r.markets
}

func (a *App) automaticSwapMarket() (freeSpotMarket, bool) {
	r := a.automaticSwapMarkets()
	if a.freeSpotCurrent(r) {
		for _, market := range r.markets {
			if market.Symbol == a.fields["autoSwapMarket"] {
				return market, true
			}
		}
	}
	return freeSpotMarket{}, false
}

func (a *App) automaticSwapRoute() (model.Account, model.Asset, model.Asset, string) {
	account, ok := a.account(a.fields["autoSwapAccount"])
	if !ok || account.Hidden || account.Address == "" {
		return account, model.Asset{}, model.Asset{}, "Select a supported source wallet and asset."
	}
	var source, target model.Asset
	for _, asset := range a.network(account.Network).Assets {
		if asset.ID == a.fields["autoSwapSourceAsset"] && exchangeAssetAllowed(account, asset) {
			source = asset
		}
	}
	if source.ID == "" {
		return account, source, target, "Select a supported asset to send."
	}
	market, selected := a.automaticSwapMarket()
	if !selected {
		return account, source, target, "Select a Spot market and Buy or Sell."
	}
	if !market.Tradable {
		return account, source, target, "The selected Spot market is currently unavailable."
	}
	if market.QuoteCoin != "USDT" && market.QuoteCoin != "USDC" {
		return account, source, target, "Automatic Swap requires a market quoted in USDT or USDC. This market remains available in the Step-by-Step Spot market selector."
	}
	spend, receive := market.BaseCoin, market.QuoteCoin
	side := a.fields["autoSwapSide"]
	if side == "Buy" {
		spend, receive = receive, spend
	} else if side != "Sell" {
		return account, source, target, "Choose Buy or Sell."
	}
	if exchange.LedgerAsset(source).Symbol != spend {
		return account, source, target, side + " " + market.BaseCoin + " spends " + spend + ". Select " + spend + " as the asset to send, or change direction."
	}
	for _, asset := range a.network(account.Network).Assets {
		if !exchangeAssetAllowed(account, asset) || exchange.LedgerAsset(asset).Symbol != receive || asset.ID == source.ID {
			continue
		}
		if target.ID != "" && target.ID != asset.ID {
			return account, source, model.Asset{}, "The receive asset has ambiguous wallet identities on this network."
		}
		target = asset
	}
	if target.ID == "" {
		return account, source, target, "This market receives " + receive + ", which has no supported return route to the original wallet address on this network."
	}
	return account, source, target, ""
}

func (a *App) automaticSwapMarketOptions() []webui.Option {
	r := a.automaticSwapMarkets()
	var options []webui.Option
	if a.freeSpotCurrent(r) {
		for _, market := range r.markets {
			text := market.BaseCoin + " / " + market.QuoteCoin
			if !market.Tradable {
				text += " · unavailable"
			}
			options = append(options, webui.Option{ID: market.Symbol, Text: text})
		}
	}
	return options
}

func (a *App) nextBybitAutomaticMarket() bool {
	if !a.bybitAutomaticScreen() || a.active != "exchange" {
		return false
	}
	r := a.automaticSwapMarkets()
	ttl := 5 * time.Minute
	if r.catalogueReason != "" {
		ttl = 5 * time.Second
	}
	if !a.freeSpotCurrent(r) || r.catalogueAt.IsZero() || time.Since(r.catalogueAt) >= ttl {
		return a.startBybitAutomaticMarkets(false)
	}
	return false
}

func (a *App) startBybitAutomaticMarkets(user bool) bool {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || !a.bybitAutomaticScreen() || automaticSwapActive(a.bybitAutomaticData()) {
		return false
	}
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected || connection.Provider != "bybit" {
		return false
	}
	u, r := a.bybitAutomaticData(), a.automaticSwapMarkets()
	if r.catalogueLoading && r.catalogueContext != nil && r.catalogueContext.Err() == nil && a.freeSpotCurrent(r) {
		return false
	}
	if r.connection != connection || r.endpoint != a.exchangeEndpoint() {
		r.markets = nil
	}
	r.connection, r.endpoint = connection, a.exchangeEndpoint()
	r.catalogueLoading = true
	r.catalogueSerial++
	serial, epoch, generation, endpoint := r.catalogueSerial, a.epoch, a.core.Generation(), r.endpoint
	ctx, cancel := a.freeReadContext("automaticSpotCatalogue")
	r.catalogueContext = ctx
	a.render()
	go func() {
		var out struct {
			Provider, ObservedAt string
			Complete             bool
			Markets              []freeSpotMarket
		}
		err := a.callExchangeRead(ctx, generation, "exchangeSpotCatalogue", struct{}{}, &out)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.catalogueSerial != serial {
				return
			}
			r.catalogueLoading = false
			if a.closed || a.epoch != epoch || a.autoSwap != u || u.markets != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			if ctx.Err() != nil || !a.freeSpotCurrent(r) || r.endpoint != endpoint || a.active != "exchange" || !a.bybitAutomaticScreen() || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || automaticSwapActive(u) {
				return
			}
			seen := map[string]bool{}
			if err == nil && (out.Provider != "bybit" || !out.Complete || out.Markets == nil || len(out.Markets) > 4096) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err == nil {
				for _, market := range out.Markets {
					if !spotCoinText(market.BaseCoin) || !spotCoinText(market.QuoteCoin) || market.BaseCoin == market.QuoteCoin || market.Symbol != market.BaseCoin+market.QuoteCoin || seen[market.Symbol] {
						err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
						break
					}
					seen[market.Symbol] = true
				}
			}
			r.catalogueAt, r.catalogueReason = time.Now(), ""
			if err != nil {
				r.catalogueReason = safeError(err)
				if user {
					a.reportError("Read automatic swap markets", err)
				}
			} else {
				r.markets = out.Markets
				if result := u.result; result != nil && result.State == "QUOTED" {
					_, source, target, reason := a.automaticSwapRoute()
					if reason != "" || result.Symbol != a.fields["autoSwapMarket"] || result.Side != a.fields["autoSwapSide"] || result.SourceAssetID != source.ID || result.TargetAssetID != target.ID {
						u.revision++
						u.result, u.reason = nil, ""
					}
				}
			}
			a.render()
		})
	}()
	return true
}

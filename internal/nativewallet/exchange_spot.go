package nativewallet

import (
	"context"
	"math/big"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

type freeSpotMarket struct {
	Symbol, BaseCoin, QuoteCoin, Status, Reason string
	Tradable                                    bool
}
type freeSpotQuote struct {
	Provider, Symbol, BaseCoin, QuoteCoin, Side, SpendCoin, ReceiveCoin                      string
	UnifiedAvailable, LastPrice, BidPrice, AskPrice                                          string
	BasePrecision, QuotePrecision, MinOrderAmount, MaxOrderQty, FeeRate, FeeCoin, ObservedAt string
}
type freeSpotUI struct {
	connection                     freeTrackingConnection
	endpoint                       string
	markets                        []freeSpotMarket
	quote                          *freeSpotQuote
	catalogueAt                    time.Time
	quoteAt                        time.Time
	catalogueReason, quoteReason   string
	catalogueLoading, quoteLoading bool
	catalogueSerial, quoteSerial   uint64
	catalogueContext, quoteContext context.Context
}

func (a *App) freeSpotState() *freeSpotUI {
	u := a.freeData()
	if u.spot == nil {
		u.spot = &freeSpotUI{}
	}
	return u.spot
}

func spotCoinText(value string) bool {
	if len(value) == 0 || len(value) > 24 {
		return false
	}
	for _, c := range value {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

func (a *App) freeSpotCurrent(r *freeSpotUI) bool {
	connection, _, valid := a.freeTrackingStatus()
	return valid && connection.Connected && connection.Provider == "bybit" && a.selectedExchangeProvider().ID == "bybit" && r.connection == connection && r.endpoint == a.exchangeEndpoint()
}

func (a *App) freeSpotMarket() (freeSpotMarket, bool) {
	r := a.freeSpotState()
	if !a.freeSpotCurrent(r) {
		return freeSpotMarket{}, false
	}
	for _, m := range r.markets {
		if m.Symbol == a.fields["freePair"] {
			return m, true
		}
	}
	return freeSpotMarket{}, false
}

func (a *App) freeSpotSide() string {
	if a.fields["freeSpotSide"] == "" {
		a.fields["freeSpotSide"] = "Buy"
	}
	return a.fields["freeSpotSide"]
}

func (a *App) freeSpotQuoteCurrent() bool {
	m, ok := a.freeSpotMarket()
	r := a.freeSpotState()
	q := r.quote
	if !ok || !m.Tradable || q == nil || q.Provider != "bybit" || q.Symbol != m.Symbol || q.BaseCoin != m.BaseCoin || q.QuoteCoin != m.QuoteCoin || q.Side != a.freeSpotSide() {
		return false
	}
	spend, receive := m.BaseCoin, m.QuoteCoin
	if q.Side == "Buy" {
		spend, receive = receive, spend
	} else if q.Side != "Sell" {
		return false
	}
	if q.SpendCoin != spend || q.ReceiveCoin != receive || q.FeeCoin != receive {
		return false
	}
	at, err := time.Parse(time.RFC3339Nano, q.ObservedAt)
	if err != nil || time.Since(at) < -time.Second || time.Since(at) >= time.Minute {
		return false
	}
	for _, v := range []string{q.BasePrecision, q.QuotePrecision, q.MinOrderAmount, q.MaxOrderQty, q.BidPrice, q.AskPrice, q.LastPrice} {
		n, e := exchangeInputAtomic(v)
		if e != nil || n.Sign() <= 0 {
			return false
		}
	}
	available, e := exchangeInputAtomic(q.UnifiedAvailable)
	if e != nil || available.Sign() < 0 {
		return false
	}
	fee, e := exchangeInputAtomic(q.FeeRate)
	return e == nil && fee.Sign() >= 0 && fee.Cmp(exchangeInputScale()) <= 0
}

func (a *App) freeSpotField(key string) bool {
	if key != "freePair" && key != "freeSpotSide" {
		return false
	}
	r := a.freeSpotState()
	a.exchangeRevision++
	r.quoteSerial++
	r.quoteLoading = false
	r.quote = nil
	r.quoteReason = ""
	r.quoteAt = time.Time{}
	if cancel := a.freeData().readCancels["spotQuote"]; cancel != nil {
		cancel()
	}
	delete(a.fields, "freeTradeAmount")
	return true
}

func (a *App) nextFreeSpotRead() bool {
	if a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 3 || a.selectedExchangeProvider().ID != "bybit" {
		return false
	}
	r := a.freeSpotState()
	ttl := 5 * time.Minute
	if r.catalogueReason != "" {
		ttl = 5 * time.Second
	}
	if !a.freeSpotCurrent(r) || r.catalogueAt.IsZero() || time.Since(r.catalogueAt) >= ttl {
		return a.startFreeSpotCatalogue(false)
	}
	if m, ok := a.freeSpotMarket(); ok && m.Tradable && !a.freeSpotQuoteCurrent() && (r.quoteAt.IsZero() || time.Since(r.quoteAt) >= 5*time.Second) {
		return a.startFreeSpotQuote(false)
	}
	return false
}

func (a *App) startFreeSpotCatalogue(user bool) bool {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 3 || a.selectedExchangeProvider().ID != "bybit" {
		return false
	}
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected || connection.Provider != "bybit" {
		return false
	}
	u := a.freeData()
	r := a.freeSpotState()
	if r.catalogueLoading && r.catalogueContext != nil && r.catalogueContext.Err() == nil && r.connection == connection && r.endpoint == a.exchangeEndpoint() {
		return false
	}
	if r.connection != connection || r.endpoint != a.exchangeEndpoint() {
		r.markets = nil
		r.quote = nil
	}
	r.connection, r.endpoint = connection, a.exchangeEndpoint()
	r.catalogueLoading = true
	r.catalogueSerial++
	serial, epoch, generation, endpoint := r.catalogueSerial, a.epoch, a.core.Generation(), r.endpoint
	ctx, cancel := a.freeReadContext("spotCatalogue")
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
			if a.closed || a.epoch != epoch || a.wizard == nil || a.wizard.free != u || u.spot != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			if ctx.Err() != nil || !a.freeSpotCurrent(r) || r.endpoint != endpoint || a.active != "exchange" || a.wizard.viewStep != 3 || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background {
				return
			}
			seen := map[string]bool{}
			if err == nil && (out.Provider != "bybit" || !out.Complete || out.Markets == nil || len(out.Markets) > 4096) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err == nil {
				for _, m := range out.Markets {
					if !spotCoinText(m.BaseCoin) || !spotCoinText(m.QuoteCoin) || m.BaseCoin == m.QuoteCoin || m.Symbol != m.BaseCoin+m.QuoteCoin || seen[m.Symbol] {
						err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
						break
					}
					seen[m.Symbol] = true
				}
			}
			r.catalogueAt = time.Now()
			r.catalogueReason = ""
			if err != nil {
				r.catalogueReason = safeError(err)
				if user {
					a.reportError("Read spot markets", err)
				}
			} else {
				r.markets = out.Markets
				if _, ok := a.freeSpotMarket(); !ok {
					delete(a.fields, "freePair")
					r.quote = nil
				}
			}
			a.render()
		})
	}()
	return true
}

func (a *App) startFreeSpotQuote(user bool) bool {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 3 {
		return false
	}
	m, valid := a.freeSpotMarket()
	side := a.freeSpotSide()
	if !valid || !m.Tradable || side != "Buy" && side != "Sell" {
		return false
	}
	u := a.freeData()
	r := a.freeSpotState()
	if r.quoteLoading && r.quoteContext != nil && r.quoteContext.Err() == nil {
		return false
	}
	r.quoteSerial++
	r.quoteLoading = true
	r.quoteReason = ""
	r.quoteAt = time.Now()
	serial, epoch, generation := r.quoteSerial, a.epoch, a.core.Generation()
	connection, endpoint := r.connection, r.endpoint
	ctx, cancel := a.freeReadContext("spotQuote")
	r.quoteContext = ctx
	a.render()
	go func() {
		var out freeSpotQuote
		err := a.callExchangeRead(ctx, generation, "exchangeSpotQuote", map[string]string{"symbol": m.Symbol, "side": side}, &out)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.quoteSerial != serial {
				return
			}
			r.quoteLoading = false
			if a.closed || a.epoch != epoch || a.wizard == nil || a.wizard.free != u || u.spot != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			current, ok := a.freeSpotMarket()
			if ctx.Err() != nil || !ok || current.Symbol != m.Symbol || a.freeSpotSide() != side || !a.freeSpotCurrent(r) || r.connection != connection || r.endpoint != endpoint || a.active != "exchange" || a.wizard.viewStep != 3 || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background {
				return
			}
			r.quote = &out
			if err == nil && !a.freeSpotQuoteCurrent() {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err != nil {
				r.quote = nil
				r.quoteReason = safeError(err)
				if user {
					a.reportError("Read spot market", err)
				}
			} else {
				r.quoteReason = ""
			}
			a.render()
		})
	}()
	return true
}

func (a *App) freeSpotValidation() exchangeInputValidation {
	v := exchangeInputValidation{}
	quantity, e := exchangeInputAtomic(a.fields["freeTradeAmount"])
	if e != nil || quantity.Sign() <= 0 {
		v.SwapError = "Enter a positive decimal amount; signs, exponents and separators are not supported."
		if a.fields["freeTradeAmount"] != "" {
			v.InputError = v.SwapError
		}
	}
	s, err := amount.Parse(a.fields["slippage"], 2)
	slip, invalid := amount.Atomic(s)
	if err != nil || invalid != nil || slip.Sign() <= 0 || slip.Cmp(big.NewInt(100)) > 0 {
		v.SlippageError = "Enter a slippage limit from 0.01% to 1%."
	}
	if v.SwapError != "" {
		return v
	}
	if !a.freeSpotQuoteCurrent() {
		v.SwapError = "Select a spot market and refresh its current trading limits."
		return v
	}
	q := a.freeSpotState().quote
	stepText := q.BasePrecision
	if q.Side == "Buy" {
		stepText = q.QuotePrecision
	}
	step, _ := exchangeInputAtomic(stepText)
	minimum, _ := exchangeInputAtomic(q.MinOrderAmount)
	maximum, _ := exchangeInputAtomic(q.MaxOrderQty)
	bid, _ := exchangeInputAtomic(q.BidPrice)
	switch {
	case v.SlippageError != "":
		v.SwapError = v.SlippageError
	case !exchangeInputAtLeast(q.UnifiedAvailable, a.fields["freeTradeAmount"]):
		v.SwapError = "Amount exceeds available Unified " + q.SpendCoin + "."
	case new(big.Int).Mod(quantity, step).Sign() != 0:
		v.SwapError = "Amount must be a multiple of " + stepText + " " + q.SpendCoin + "."
	case q.Side == "Buy":
		if quantity.Cmp(minimum) < 0 {
			v.SwapError = "Amount is below the minimum order value of " + q.MinOrderAmount + " " + q.QuoteCoin + "."
		} else if new(big.Int).Mul(quantity, exchangeInputScale()).Cmp(new(big.Int).Mul(maximum, bid)) > 0 {
			v.SwapError = "Amount exceeds the current maximum order size."
		}
	default:
		notional := new(big.Int).Mul(quantity, bid)
		notional.Mul(notional, new(big.Int).Sub(big.NewInt(10000), slip))
		notional.Div(notional, new(big.Int).Mul(exchangeInputScale(), big.NewInt(10000)))
		if quantity.Cmp(maximum) > 0 {
			v.SwapError = "Amount exceeds the current maximum order size."
		} else if notional.Cmp(minimum) < 0 {
			v.SwapError = "Amount is below the minimum order value of " + q.MinOrderAmount + " " + q.QuoteCoin + "."
		}
	}
	v.InputError = v.SwapError
	v.SwapValid = v.SwapError == ""
	return v
}

func (a *App) freeSpotPage(disabled bool) []webui.Node {
	r := a.freeSpotState()
	side := a.freeSpotSide()
	var options []webui.Option
	if a.freeSpotCurrent(r) {
		for _, m := range r.markets {
			text := m.BaseCoin + " / " + m.QuoteCoin
			if !m.Tradable {
				text += " · unavailable"
			}
			options = append(options, webui.Option{ID: m.Symbol, Text: text})
		}
	}
	catalogue := node("label", "observationStatus/spotCatalogue", "Spot markets", "idle")
	catalogue.Tooltip = "Connect Bybit to load all currently listed spot markets."
	if r.catalogueLoading {
		catalogue.Value, catalogue.Tooltip = "loading", "Reading all Bybit spot markets…"
	} else if r.catalogueReason != "" {
		catalogue.Value, catalogue.Tooltip = "error", r.catalogueReason
	} else if len(options) > 0 {
		catalogue.Value, catalogue.Tooltip = "ready", "All currently reported Bybit spot markets are available to search."
	}
	market := node("label", "observationStatus/spotMarket", "Market data", "idle")
	market.Tooltip = "Select a market and Buy or Sell to read current prices and available Unified funds."
	if r.quoteLoading {
		market.Value, market.Tooltip = "loading", "Reading current spot prices, trading limits and Unified funds…"
	} else if r.quoteReason != "" {
		market.Value, market.Tooltip = "error", r.quoteReason
	} else if a.freeSpotQuoteCurrent() {
		market.Value, market.Tooltip = "ready", "Current spot rules and available Unified funds verified."
	}
	nodes := []webui.Node{heading("3. Swap on Spot"), row(catalogue, market), a.button("freeRefreshPairs", "Refresh spot markets", disabled || a.busy), a.combo("freePair", "Spot market", options), a.combo("freeSpotSide", "Buy / Sell", []webui.Option{{ID: "Buy", Text: "Buy"}, {ID: "Sell", Text: "Sell"}}), a.button("freeRefreshMarket", "Refresh market", disabled || a.busy || a.fields["freePair"] == "")}
	spend := ""
	m, chosen := a.freeSpotMarket()
	if chosen {
		spend = m.BaseCoin
		if side == "Buy" {
			spend = m.QuoteCoin
		}
	}
	price := node("label", "freeSpotPrice", "Last price: not yet verified", "")
	funds := node("label", "freeSpotAvailable", "Unified available: not yet verified", "")
	if q := r.quote; q != nil && a.freeSpotQuoteCurrent() {
		price.Text = "Last price: " + q.LastPrice + " " + q.QuoteCoin
		funds.Text = "Unified available: " + q.UnifiedAvailable + " " + q.SpendCoin
	}
	nodes = append(nodes, price, funds)
	v := a.freeSpotValidation()
	field := a.entry("freeTradeAmount", "Amount to spend"+func() string {
		if spend != "" {
			return " (" + spend + ")"
		}
		return ""
	}())
	field.InputMode, field.Error = "decimal", v.InputError
	slippage := a.entry("slippage", "Maximum slippage (%)")
	slippage.InputMode, slippage.Error = "decimal", v.SlippageError
	text := "Buy"
	if side == "Sell" {
		text = "Sell"
	}
	if chosen {
		text += " " + m.BaseCoin
	}
	button := a.button("freeSwap", text, disabled || a.busy || !v.SwapValid)
	button.Tooltip = v.SwapError
	nodes = append(nodes, field, slippage, button)
	return nodes
}

func (a *App) freeSpotAction(id string) bool {
	switch id {
	case "freeRefreshBalances":
		if a.wizard == nil || a.wizard.viewStep != 3 {
			return false
		}
		a.startFreeInventory(false, true)
		if _, ok := a.freeSpotMarket(); ok {
			a.startFreeSpotQuote(true)
		}
		return true
	case "freeRefreshPairs":
		a.startFreeSpotCatalogue(true)
		return true
	case "freeRefreshMarket":
		a.startFreeSpotQuote(true)
		return true
	case "freeSwap":
		if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || a.wizard == nil || a.wizard.viewStep != 3 {
			return true
		}
		v := a.freeSpotValidation()
		if !v.SwapValid {
			a.errorText("Trade on Bybit spot", v.SwapError)
			return true
		}
		q := *a.freeSpotState().quote
		amountText, slip := a.fields["freeTradeAmount"], a.fields["slippage"]
		u := a.freeData()
		u.writing = true
		a.invalidateFreeVenueObservations()
		u.spot.quote = nil
		var result wizardResult
		apply := func() {
			u.writing = false
			if a.wizard == nil || a.wizard.free != u {
				return
			}
			if result.ID != "" {
				found := false
				for i := range u.operations {
					if u.operations[i].ID == result.ID {
						u.operations[i].wizardResult = result
						found = true
					}
				}
				if !found {
					u.operations = append(u.operations, freeExchangeOperation{Stage: 3, wizardResult: result})
				}
				a.freeOperationOutcome("Bybit spot order", result)
			}
		}
		a.workWithFeedback("Trade on Bybit spot", func(g uint64) (func(), error) {
			err := a.callAt(g, "exchangeSpotOrder", map[string]string{"symbol": q.Symbol, "side": q.Side, "amount": amountText, "slippage": slip}, &result)
			return apply, err
		}, func(err error) {
			if err != nil {
				apply()
				return
			}
			if result.ID != "" && result.State != "FAILED" && (result.State != "UNKNOWN" || result.RemoteID != "") {
				a.notice(freeOperationInformation(result))
			}
		})
		return true
	}
	return false
}

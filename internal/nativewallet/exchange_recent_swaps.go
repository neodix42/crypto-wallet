package nativewallet

import (
	"context"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

type freeSwapHistoryRow struct {
	OrderID, Symbol, BaseCoin, QuoteCoin, Side, Price, Amount, Value, Time string
}

type freeSwapHistory struct {
	Provider, ObservedAt, Scope, ReadError string
	Rows                                   []freeSwapHistoryRow
	More                                   bool
}

type freeRecentSwapsUI struct {
	history    *freeSwapHistory
	connection freeTrackingConnection
	generation uint64
	checking   bool
	checkedAt  time.Time
	serial     uint64
	ctx        context.Context
}

func (a *App) freeRecentSwapsData() *freeRecentSwapsUI {
	u := a.freeData()
	if u.recentSwaps == nil {
		u.recentSwaps = &freeRecentSwapsUI{}
	}
	return u.recentSwaps
}

func (a *App) freeRecentSwapNodes(disabled bool) []webui.Node {
	r := a.freeRecentSwapsData()
	connection, _, valid := a.freeTrackingStatus()
	current := valid && connection.Connected && connection.Provider == "bybit" && r.connection == connection && r.generation == a.core.Generation()
	info := node("label", "historyInfo/bybit-swaps", "", "")
	info.Tooltip = "Up to ten newest executed, unleveraged spot orders in Bybit's recent seven-day history, including partial fills and orders placed outside this app. Amounts are gross before fees; time is the last order update (UTC)."
	if current && r.history != nil && r.history.Scope != "" {
		info.Tooltip = r.history.Scope
	}
	nodes := []webui.Node{{Kind: "row", ID: "historyToolbar/bybit-swaps", Children: []webui.Node{heading("Recent swaps"), info, a.button("freeRefreshSwaps", "Refresh swaps", disabled || a.busy || r.checking)}}}
	if !valid || !connection.Connected || connection.Provider != "bybit" {
		return append(nodes, label("Connect Bybit to load recent swaps."))
	}
	if !current || r.history == nil {
		if r.checking {
			return append(nodes, label("Reading recent swaps…"))
		}
		return append(nodes, label("Recent swaps have not been loaded yet."))
	}
	if r.history.ReadError != "" {
		nodes = append(nodes, label("Recent swap history is unavailable or incomplete. "+safeError(ipc.NewRequestError(r.history.ReadError))))
	}
	if len(r.history.Rows) == 0 {
		if r.history.ReadError == "" {
			nodes = append(nodes, label("No executed swaps in the loaded seven-day history."))
		}
		return nodes
	}
	head := row(label("Pair"), label("Direction"), label("Price"), label("Amount"), label("Time (UTC)"))
	table := webui.Node{Kind: "column", ID: "freeRecentSwapsTable", Children: []webui.Node{head}, Tooltip: r.history.Scope}
	for index, swap := range r.history.Rows {
		if index == 10 {
			break
		}
		pair, price, amount := swap.Symbol, swap.Price+" quote units per base unit", swap.Amount+" base units · "+swap.Value+" quote units"
		if swap.BaseCoin != "" && swap.QuoteCoin != "" {
			pair = swap.BaseCoin + "/" + swap.QuoteCoin
			price = swap.Price + " " + swap.QuoteCoin + "/" + swap.BaseCoin
			amount = swap.Amount + " " + swap.BaseCoin + " · " + swap.Value + " " + swap.QuoteCoin
		}
		item := row(label(pair), label(swap.Side), label(price), label(amount), label(withdrawalDate(swap.Time)))
		item.Tooltip = "Bybit order ID: " + swap.OrderID + ". Gross executed amounts before fees."
		table.Children = append(table.Children, item)
	}
	return append(nodes, table)
}

func (a *App) nextFreeRecentSwaps(manual bool) bool {
	if a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background || a.active != "exchange" || a.selectedExchangeProvider().ID != "bybit" || a.wizard == nil || a.wizard.free == nil || a.wizard.viewStep != 3 {
		return false
	}
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected || connection.Provider != "bybit" {
		return false
	}
	u, r := a.freeData(), a.freeRecentSwapsData()
	if r.checking && r.ctx != nil && r.ctx.Err() == nil {
		return false
	}
	if !manual && r.connection == connection && r.generation == a.core.Generation() && time.Since(r.checkedAt) < 15*time.Second {
		return false
	}
	r.checking = true
	r.serial++
	serial, epoch, generation, revision := r.serial, a.epoch, a.core.Generation(), a.exchangeRevision
	ctx, cancel := a.freeReadContext("recentSwaps")
	r.ctx = ctx
	a.render()
	go func() {
		var history freeSwapHistory
		err := a.callExchangeRead(ctx, generation, "exchangeRecentSwaps", struct{}{}, &history)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.serial != serial {
				return
			}
			r.checking = false
			if a.closed || a.epoch != epoch || a.wizard == nil || a.wizard.free != u || u.recentSwaps != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			current, _, currentValid := a.freeTrackingStatus()
			if ctx.Err() != nil || !currentValid || current != connection || a.exchangeRevision != revision || a.active != "exchange" || a.wizard.viewStep != 3 || a.state.Locked || !a.state.RecoveryConfirmed || a.busy {
				return
			}
			if err == nil && (history.Provider != "bybit" || history.Rows == nil || len(history.Rows) > 10) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err != nil {
				history = freeSwapHistory{Provider: "bybit", Rows: []freeSwapHistoryRow{}, ReadError: ipc.ClassifyErrorCode(err)}
			}
			r.history, r.connection, r.generation, r.checkedAt = &history, connection, generation, time.Now()
			if manual && err != nil {
				a.reportError("Read recent Bybit swaps", err)
			}
			a.render()
		})
	}()
	return true
}

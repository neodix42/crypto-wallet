package nativewallet

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

type freeTransferOption struct{ Coin, Available, ObservedAt string }
type freeTransferSelection struct {
	connection          freeTrackingConnection
	coin                string
	version, generation uint64
}
type freeTransferOptionsPage struct {
	Provider, FromAccountType, ObservedAt, Cursor, NextCursor string
	Coins                                                     []freeTransferOption
	CheckedCoins                                              []string
	Unknown                                                   []struct{ Coin, Error string }
	Total, Inspected                                          int
	Complete                                                  bool
}
type freeTransferOptions struct {
	connection         freeTrackingConnection
	entries, pending   map[string]freeTransferOption
	checking, complete bool
	serial, version    uint64
	checkedAt          time.Time
	cursor, reason     string
	total, inspected   int
}

func freeTransferPool(key string) string {
	if key == "freeMoveAsset" {
		return "FUND"
	}
	if key == "freeReturnAsset" {
		return "UNIFIED"
	}
	return ""
}
func freeTransferCoin(coin string) bool {
	if coin == "" || len(coin) > 24 {
		return false
	}
	for _, ch := range coin {
		if !(ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}
func freePositiveTransfer(value string) bool {
	n, err := exchangeInputAtomic(value)
	return err == nil && n.Sign() > 0
}
func freeTransferFresh(value freeTransferOption) bool {
	at, err := time.Parse(time.RFC3339Nano, value.ObservedAt)
	return freeTransferCoin(value.Coin) && freePositiveTransfer(value.Available) && err == nil && time.Since(at) >= -5*time.Second && time.Since(at) < time.Minute
}

func (a *App) freeTransferChoices(key string) []freeTransferOption {
	from := freeTransferPool(key)
	u := a.freeData()
	r := u.transferOptions[from]
	connection, _, valid := a.freeTrackingStatus()
	if from == "" || !valid || !connection.Connected || connection.Provider != "bybit" || r == nil || r.connection != connection || r.version != u.transferVersion {
		return nil
	}
	choices := []freeTransferOption{}
	for _, value := range r.entries {
		if freeTransferFresh(value) {
			choices = append(choices, value)
		}
	}
	sort.Slice(choices, func(i, j int) bool { return choices[i].Coin < choices[j].Coin })
	return choices
}
func (a *App) freeTransferSelected(key string) (freeTransferOption, bool) {
	from := freeTransferPool(key)
	if !a.freeTransferSelectionCurrent(from) {
		return freeTransferOption{}, false
	}
	for _, choice := range a.freeTransferChoices(key) {
		if choice.Coin == a.fields[key] {
			return choice, true
		}
	}
	return freeTransferOption{}, false
}

func (a *App) freeTransferSelectionCurrent(from string) bool {
	key := "freeMoveAsset"
	if from == "UNIFIED" {
		key = "freeReturnAsset"
	}
	selection, exists := a.freeData().transferSelections[from]
	connection, _, valid := a.freeTrackingStatus()
	return (from == "FUND" || from == "UNIFIED") && exists && valid && connection.Connected && selection.connection == connection && selection.version == a.freeData().transferVersion && selection.generation == a.core.Generation() && selection.coin == a.fields[key]
}

func (a *App) freeTransferRowAction(id string) bool {
	if !strings.HasPrefix(id, "freeSelectTransfer/") {
		return false
	}
	parts := strings.Split(id, "/")
	if len(parts) != 3 || !freeTransferCoin(parts[2]) || a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || a.wizard == nil || a.selectedExchangeProvider().ID != "bybit" {
		return true
	}
	from, coin := parts[1], parts[2]
	step, key, field := 2, "freeMoveAsset", "freeMoveAmount"
	if from == "UNIFIED" {
		step, key, field = 4, "freeReturnAsset", "freeReturnAmount"
	} else if from != "FUND" {
		return true
	}
	if a.wizard.viewStep != step {
		return true
	}
	asset, found := a.freeInventoryAsset(coin)
	pool := asset.Funding
	if from == "UNIFIED" {
		pool = asset.Unified
	}
	if !found || !inventoryPoolPositive(pool) {
		return true
	}
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected {
		return true
	}
	u := a.freeData()
	if u.transferSelections == nil {
		u.transferSelections = map[string]freeTransferSelection{}
	}
	u.transferSelections[from] = freeTransferSelection{connection: connection, coin: coin, version: u.transferVersion, generation: a.core.Generation()}
	a.fields[key], a.fields[field] = coin, pool.WalletBalance
	if u.assetEdited == nil {
		u.assetEdited = map[string]bool{}
	}
	if u.transferEdited == nil {
		u.transferEdited = map[string]bool{}
	}
	if u.transferDefaults == nil {
		u.transferDefaults = map[string]string{}
	}
	u.assetEdited[key], u.transferEdited[field], u.transferDefaults[field] = true, false, pool.WalletBalance
	a.exchangeRevision++
	if choice, okay := a.freeTransferSelected(key); okay {
		a.freeVenueTransferDraft(field, choice)
	}
	a.stopBalanceRefresh(true)
	a.startFreeTransferOptionsForCoin(from, true, coin)
	a.render()
	return true
}
func (a *App) freeTransferSelector(key string, disabled bool) webui.Node {
	choice, _ := a.freeTransferSelected(key)
	options := []webui.Option{}
	for _, value := range a.freeTransferChoices(key) {
		options = append(options, webui.Option{ID: value.Coin, Text: value.Coin})
	}
	control := a.combo(key, "Asset to move", options)
	control.Value = choice.Coin
	control.Disabled = disabled || len(options) == 0
	return control
}

func (a *App) nextFreeTransferOptions() bool {
	if a.wizard == nil || (a.wizard.viewStep != 2 && a.wizard.viewStep != 4) {
		return false
	}
	from := "FUND"
	if a.wizard.viewStep == 4 {
		from = "UNIFIED"
	}
	return a.startFreeTransferOptions(from, false)
}
func (a *App) startFreeTransferOptions(from string, user bool) bool {
	return a.startFreeTransferOptionsForCoin(from, user, "")
}

func (a *App) startFreeTransferOptionsForCoin(from string, user bool, coin string) bool {
	if from != "FUND" && from != "UNIFIED" || a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background || a.active != "exchange" || a.selectedExchangeProvider().ID != "bybit" {
		return false
	}
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected || connection.Provider != "bybit" {
		return false
	}
	u := a.freeData()
	if u.transferOptions == nil {
		u.transferOptions = map[string]*freeTransferOptions{}
	}
	r := u.transferOptions[from]
	if r == nil || r.connection != connection {
		r = &freeTransferOptions{connection: connection, entries: map[string]freeTransferOption{}}
		u.transferOptions[from] = r
	}
	if r.checking && coin == "" {
		return false
	}
	if !user && r.complete && r.version == u.transferVersion && !r.checkedAt.IsZero() && time.Since(r.checkedAt) < 30*time.Second {
		return false
	}
	cursor := r.cursor
	if user || coin != "" || r.complete || r.version != u.transferVersion || r.pending == nil {
		cursor = ""
		r.pending = map[string]freeTransferOption{}
		r.complete = false
	}
	r.checking = true
	r.serial++
	serial, epoch, generation, version := r.serial, a.epoch, a.core.Generation(), u.transferVersion
	view := a.wizard.viewStep
	ctx, cancel := a.freeReadContext("transferOptions/" + from)
	a.render()
	go func() {
		var page freeTransferOptionsPage
		request := map[string]string{"fromAccountType": from, "cursor": cursor}
		if coin != "" {
			request["coin"] = coin
		}
		err := a.callExchangeRead(ctx, generation, "exchangeTransferOptions", request, &page)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.serial != serial {
				return
			}
			r.checking = false
			if ctx.Err() != nil {
				return
			}
			if a.closed || a.epoch != epoch || a.wizard == nil || a.wizard.free != u || u.transferOptions[from] != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			current, _, good := a.freeTrackingStatus()
			if !good || current != connection || a.active != "exchange" || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.wizard.viewStep != view || u.transferVersion != version {
				return
			}
			if err == nil && !validFreeTransferOptions(page, from) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err != nil {
				r.reason, r.checkedAt, r.complete = safeError(err), time.Now(), true
				r.version = version
				r.entries = map[string]freeTransferOption{}
				r.pending = nil
				r.cursor = ""
				if user {
					a.reportError("Reading available Bybit transfer assets", err)
				}
			} else {
				for _, coin := range page.CheckedCoins {
					delete(r.entries, coin)
					delete(r.pending, coin)
				}
				for _, value := range page.Coins {
					r.entries[value.Coin] = value
					r.pending[value.Coin] = value
				}
				r.version, r.total, r.inspected, r.complete = version, page.Total, page.Inspected, page.Complete
				r.reason = ""
				if len(page.Unknown) > 0 {
					r.reason = "Some assets have unverified transfer availability."
				}
				r.cursor = page.NextCursor
				r.checkedAt = time.Now()
				if page.Complete {
					r.entries = r.pending
					r.pending = nil
				}
			}
			a.freeRefreshTransferDrafts()
			a.render()
		})
	}()
	return true
}

func validFreeTransferOptions(page freeTransferOptionsPage, from string) bool {
	if page.Provider != "bybit" || page.FromAccountType != from || page.Coins == nil || page.CheckedCoins == nil || len(page.CheckedCoins) > 32 || len(page.Coins) > 32 || page.Total < 0 || page.Total > 4096 || page.Inspected < len(page.CheckedCoins) || page.Inspected > page.Total || page.Cursor == "" || len(page.Cursor) > 64 || len(page.NextCursor) > 64 || page.NextCursor == page.Cursor || page.Complete != (page.Inspected == page.Total) || page.Complete != (page.NextCursor == "") {
		return false
	}
	checked := map[string]bool{}
	for _, coin := range page.CheckedCoins {
		if !freeTransferCoin(coin) || checked[coin] {
			return false
		}
		checked[coin] = true
	}
	seen := map[string]bool{}
	for _, value := range page.Coins {
		if !checked[value.Coin] || seen[value.Coin] || !freeTransferFresh(value) {
			return false
		}
		seen[value.Coin] = true
	}
	for _, value := range page.Unknown {
		if !checked[value.Coin] || seen[value.Coin] || value.Error == "" {
			return false
		}
		seen[value.Coin] = true
	}
	return len(page.CheckedCoins) > 0 || page.Total == 0
}

func (a *App) freeVenueTransferDraft(field string, choice freeTransferOption) {
	u := a.freeData()
	if u.transferEdited[field] {
		return
	}
	previous, managed := u.transferDefaults[field]
	if a.fields[field] != "" && (!managed || a.fields[field] != previous) {
		return
	}
	if u.transferDefaults == nil {
		u.transferDefaults = map[string]string{}
	}
	value := choice.Available
	if field == "freeReturnAmount" && u.outputCoin == choice.Coin && freePositiveTransfer(u.outputAmount) && exchangeInputAtLeast(choice.Available, u.outputAmount) {
		value = u.outputAmount
	}
	a.fields[field], u.transferDefaults[field] = value, value
}
func (a *App) freeTransferPage(step int, disabled bool) []webui.Node {
	key, field, from, title, button, action := "freeMoveAsset", "freeMoveAmount", "FUND", "2. Move Funding to Unified", "Move to Unified", "freeMove"
	if step == 4 {
		key, field, from, title, button, action = "freeReturnAsset", "freeReturnAmount", "UNIFIED", "4. Move Unified to Funding", "Move to Funding", "freeReturn"
	}
	choice, selected := a.freeTransferSelected(key)
	if selected {
		a.freeVenueTransferDraft(field, choice)
	}
	name := "Funding"
	if from == "UNIFIED" {
		name = "Unified"
	}
	available := "No verified positive " + name + " transfer funds."
	if selected {
		available = name + " available: " + choice.Available + " " + choice.Coin
	}
	inputTitle := "Amount to move"
	selection := node("label", "freeTransferSelection/"+from, "Select an asset in the balances table.", "")
	if a.freeTransferSelectionCurrent(from) {
		inputTitle += " (" + a.fields[key] + ")"
		selection.Text = "Selected asset: " + a.fields[key]
	}
	input := a.entry(field, inputTitle)
	input.InputMode = "decimal"
	valid := selected && freePositiveTransfer(input.Value) && exchangeInputAtLeast(choice.Available, input.Value)
	if input.Value != "" && !valid {
		input.Error = "Enter a positive amount within the verified available balance."
		if !selected {
			input.Error = "Waiting for verified transfer availability for the selected asset. Refresh balances if it remains unavailable."
		}
	}
	state, detail := "idle", "Connect Bybit to read verified available transfer funds."
	if r := a.freeData().transferOptions[from]; r != nil {
		detail = "Checked " + strconv.Itoa(r.inspected) + " of " + strconv.Itoa(r.total) + " reported assets. Only fresh positive safe funds are selectable."
		if r.complete {
			state = "ready"
		}
		if r.reason != "" {
			state = "error"
			detail += " " + r.reason
		}
		if r.checking {
			state = "loading"
		}
	}
	status := node("label", "observationStatus/exchangeTransfer/"+from, "Transfer funds", state)
	status.Tooltip = detail
	nodes := []webui.Node{heading(title), status, selection}
	nodes = append(nodes, a.freeInventoryNodes(step, disabled)...)
	controls := row(input, a.button(action, button, disabled || !valid))
	controls.ID = "freeTransferAmountRow/" + from
	return append(nodes, label(available), controls)
}

func (a *App) freeVenueTransferAction(id string) bool {
	if id == "freeRefreshFunding" {
		if a.wizard != nil && (a.wizard.viewStep == 2 || a.wizard.viewStep == 4) {
			from := "FUND"
			if a.wizard.viewStep == 4 {
				from = "UNIFIED"
			}
			a.startFreeTransferOptions(from, true)
			return true
		}
		return false
	}
	if id != "freeMove" && id != "freeReturn" {
		return false
	}
	if a.busy || a.closed || a.active != "exchange" {
		return true
	}
	key, field, from, stage := "freeMoveAsset", "freeMoveAmount", "FUND", 2
	if id == "freeReturn" {
		key, field, from, stage = "freeReturnAsset", "freeReturnAmount", "UNIFIED", 4
	}
	choice, ok := a.freeTransferSelected(key)
	value := a.fields[field]
	if !ok || !freePositiveTransfer(value) || !exchangeInputAtLeast(choice.Available, value) {
		a.errorText("Move own Bybit funds", "Select verified positive available funds and enter an affordable amount.")
		return true
	}
	coin := choice.Coin
	a.freeWork("Move own Bybit funds", true, func(g uint64) (freeExchangeUpdate, error) {
		var result wizardResult
		err := a.callAt(g, "exchangeVenueTransfer", map[string]string{"coin": coin, "amount": value, "fromAccountType": from}, &result)
		if err == nil && (result.ID == "" || result.Kind != "transfer") {
			err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		if err != nil {
			return freeExchangeUpdate{}, err
		}
		return freeExchangeUpdate{result: &freeExchangeOperation{Stage: stage, wizardResult: result}}, nil
	})
	return true
}

// Every new economic action starts a new ledger observation; a cursor into
// the old ten-minute snapshot must not keep showing pre-transfer balances.
func (a *App) invalidateFreeVenueObservations() {
	u := a.freeData()
	a.stopFreeObservationReads()
	u.transferVersion++
	for _, r := range u.transferOptions {
		r.entries = map[string]freeTransferOption{}
		r.pending = nil
		r.complete = false
		r.cursor = ""
		r.checkedAt = time.Time{}
	}
	if r := u.inventory; r != nil {
		r.cursor = ""
		r.previous = nil
		r.checkedAt = time.Time{}
	}
	if r := u.spot; r != nil {
		r.quoteSerial++
		r.quoteLoading = false
		r.quote = nil
		r.quoteAt = time.Time{}
		r.quoteReason = ""
	}
	u.balanceScope = ""
	u.balanceCheckedAt = time.Time{}
}

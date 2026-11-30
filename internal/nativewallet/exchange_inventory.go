package nativewallet

import (
	"context"
	"strconv"
	"strings"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

type exchangeReadBackend interface {
	CallExchangeReadAt(context.Context, uint64, string, any, any) error
}

// Only public observations use this transport. Approval and execution always
// keep the foreground request lifecycle and their original operation identity.
func (a *App) callExchangeRead(ctx context.Context, generation uint64, method string, body, out any) error {
	if reader, ok := a.core.(exchangeReadBackend); ok {
		return reader.CallExchangeReadAt(ctx, generation, method, body, out)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.callAt(generation, method, body, out)
}

func (a *App) freeReadContext(kind string) (context.Context, context.CancelFunc) {
	u := a.freeData()
	if u.readCancels == nil {
		u.readCancels = map[string]context.CancelFunc{}
	}
	if old := u.readCancels[kind]; old != nil {
		old()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	u.readCancels[kind] = cancel
	return ctx, cancel
}

func (a *App) stopFreeObservationReads() {
	if a.autoSwap != nil {
		r := &a.autoSwap.saved
		if r.loading {
			r.checked = time.Time{}
		}
		r.serial++
		r.loading = false
	}
	if a.autoSwap != nil && a.autoSwap.withdrawal != nil {
		r := a.autoSwap.withdrawal
		// A cancelled backend may finish after navigation. Release only these
		// read slots now and prevent its callbacks from changing a newer read.
		r.serial++
		r.addressSerial++
		r.loading, r.addressLoading = false, false
	}
	if a.wizard == nil || a.wizard.free == nil {
		return
	}
	u := a.wizard.free
	for key, cancel := range u.readCancels {
		cancel()
		delete(u.readCancels, key)
	}
	if r := u.coinWithdrawal; r != nil {
		r.serial++
		r.loading = false
	}
	u.balanceSerial++
	u.balanceChecking = false
	if r := u.automatic; r != nil {
		if r.checking {
			if r.kind == "status" {
				r.statusAt = time.Time{}
			} else if r.kind == "deposit" {
				r.depositAt = time.Time{}
			}
		}
		r.serial++
		r.checking, r.kind = false, ""
	}
	if r := u.inventory; r != nil {
		r.serial++
		r.checking = false
		r.refreshRequested = false
		r.requestedCursor, r.requestedMode = "", ""
		if r.page == nil {
			r.checkedAt = time.Time{}
		}
	}
	for _, r := range u.transferOptions {
		r.serial++
		r.checking = false
	}
}

type freeInventoryPool struct {
	State, WalletBalance, Available, AvailableKind, Error string
}
type freeInventoryNetwork struct {
	Chain, ChainType, ContractAddress, State, Error string
	DepositEnabled, WithdrawEnabled                 bool
}
type freeInventoryRow struct {
	Coin                       string
	Funding, Unified           freeInventoryPool
	NetworkState, NetworkError string
	Networks                   []freeInventoryNetwork
}
type freeInventoryPage struct {
	Provider, State, Coverage, ObservedAt, LedgerObservedAt string
	FundingState, FundingError, UnifiedState, UnifiedError  string
	Rows                                                    []freeInventoryRow
	Total                                                   int
	Cursor, NextCursor                                      string
	Limited                                                 bool
}
type freeExchangeInventory struct {
	page              *freeInventoryPage
	connection        freeTrackingConnection
	checking          bool
	stale             bool
	refreshRequested  bool
	requestedCursor   string
	requestedMode     string
	serial            uint64
	checkedAt         time.Time
	reason, cursor    string
	previous          []string
	offset            int
	networksRequested bool
	networksLoaded    bool
}

func (a *App) nextFreeInventory() bool {
	if a.wizard == nil || a.wizard.viewStep < 0 || a.wizard.viewStep > 5 {
		return false
	}
	u := a.freeData()
	if u.inventory != nil && u.inventory.refreshRequested {
		return a.readFreeInventory(u.inventory.requestedCursor, u.inventory.requestedMode, true)
	}
	connection, _, valid := a.freeTrackingStatus()
	if u.inventory != nil && valid && u.inventory.connection == connection && (u.inventory.checking || !u.inventory.checkedAt.IsZero() && time.Since(u.inventory.checkedAt) < time.Minute) {
		return false
	}
	return a.startFreeInventory(false, false)
}

func (a *App) startFreeInventory(more, user bool) bool {
	u := a.freeData()
	if u.inventory == nil {
		u.inventory = &freeExchangeInventory{}
	}
	r := u.inventory
	cursor, mode := "", "refresh"
	if more {
		if r.page == nil || r.page.NextCursor == "" {
			return false
		}
		cursor, mode = r.page.NextCursor, "next"
	} else if !user && !r.stale && r.cursor != "" && r.page != nil {
		cursor, mode = r.cursor, "same"
	}
	return a.readFreeInventory(cursor, mode, user)
}

func (a *App) readFreeInventory(cursor, mode string, user bool) bool {
	r := a.freeData().inventory
	connection, _, valid := a.freeTrackingStatus()
	includeNetworks := valid && r != nil && r.connection == connection && r.networksRequested
	return a.readFreeInventoryWithNetworks(cursor, mode, user, includeNetworks)
}

func (a *App) readFreeInventoryWithNetworks(cursor, mode string, user, includeNetworks bool) bool {
	if a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.active != "exchange" || a.selectedExchangeProvider().ID != "bybit" {
		return false
	}
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected || connection.Provider != "bybit" {
		return false
	}
	u := a.freeData()
	if u.inventory == nil {
		u.inventory = &freeExchangeInventory{}
	}
	r := u.inventory
	if r.connection != connection {
		r.page, r.previous, r.cursor, r.offset = nil, nil, "", 0
		r.stale, r.reason = false, ""
		r.networksRequested, r.networksLoaded = false, false
		r.connection = connection
		cursor, mode = "", "refresh"
	}
	r.networksRequested = includeNetworks
	if user {
		a.stopBalanceRefresh(true)
	}
	if a.background {
		if user {
			r.refreshRequested = true
			r.requestedCursor, r.requestedMode = cursor, mode
			a.notice("Refreshing exchange balances…")
			a.render()
		}
		return user
	}
	r.refreshRequested = false
	r.requestedCursor, r.requestedMode = "", ""
	if r.checking {
		if !user {
			return false
		}
		if cancel := u.readCancels["inventory"]; cancel != nil {
			cancel()
		}
	}
	r.checking, r.checkedAt = true, time.Now()
	r.serial++
	serial, epoch, generation := r.serial, a.epoch, a.core.Generation()
	revision, view := u.readRevision, a.wizard.viewStep
	identity := a.freeAutomaticIdentity()
	ctx, cancel := a.freeReadContext("inventory")
	if user {
		a.notice("Refreshing exchange balances…")
	}
	a.render()
	go func() {
		var page freeInventoryPage
		request := map[string]any{"cursor": cursor}
		if !includeNetworks {
			request["ledgerOnly"] = true
		}
		err := a.callExchangeRead(ctx, generation, "exchangeInventory", request, &page)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.serial != serial {
				return
			}
			r.checking = false
			if ctx.Err() == context.Canceled {
				r.checkedAt = time.Time{}
				return
			}
			if ctx.Err() == context.DeadlineExceeded {
				err = ipc.NewRequestError("NETWORK_TIMEOUT")
			}
			if a.closed || a.epoch != epoch || a.wizard == nil || a.wizard.free != u || u.inventory != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			current, _, currentValid := a.freeTrackingStatus()
			if !currentValid || current != connection || a.active != "exchange" || a.busy || a.state.Locked || !a.state.RecoveryConfirmed || a.selectedExchangeProvider().ID != "bybit" || u.readRevision != revision || a.wizard.viewStep != view || a.freeAutomaticIdentity() != identity {
				r.checkedAt = time.Time{}
				return
			}
			if err == nil && (page.Provider != "bybit" || page.Rows == nil || len(page.Rows) > 32 || page.Total < len(page.Rows) || page.Total > 8192 || len(page.Cursor) > 64 || len(page.NextCursor) > 64) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			ledgerFailure := page.FundingState == "unknown" || page.UnifiedState == "unknown"
			if err != nil || ledgerFailure && r.page != nil {
				r.stale = r.page != nil
				r.reason = freeInventoryFailure(page, err)
				a.freeInventoryFailureNotice(r.reason)
			} else {
				switch mode {
				case "next":
					r.previous = append(r.previous, r.cursor)
					r.offset += len(r.page.Rows)
				case "previous":
					r.previous = r.previous[:len(r.previous)-1]
					r.offset -= len(page.Rows)
				case "same":
				default:
					r.previous, r.offset = nil, 0
				}
				r.page, r.cursor, r.reason, r.stale = &page, page.Cursor, "", false
				r.networksLoaded = includeNetworks
				if page.State == "partial" {
					r.reason = freeInventoryFailure(page, nil)
					a.freeInventoryFailureNotice(r.reason)
				} else if user {
					a.notice("Exchange balances refreshed.")
				}
			}
			a.render()
		})
	}()
	return true
}

func freeInventoryFailure(page freeInventoryPage, err error) string {
	if err != nil {
		return ipc.ClassifyErrorCode(err) + ": " + safeError(err)
	}
	for _, code := range []string{page.FundingError, page.UnifiedError} {
		if code != "" {
			failure := ipc.NewRequestError(code)
			return ipc.ClassifyErrorCode(failure) + ": " + safeError(failure)
		}
	}
	return "Some exchange balances or networks could not be refreshed."
}

func (a *App) freeInventoryFailureNotice(reason string) {
	a.notice("Exchange balance refresh failed. " + reason)
}

func inventoryPoolText(pool freeInventoryPool) string {
	if pool.State == "not-reported" {
		return "Not reported"
	}
	if pool.State != "observed" || pool.WalletBalance == "" {
		return "Unavailable"
	}
	text := pool.WalletBalance
	if pool.AvailableKind == "transferable" && pool.Available != "" {
		return text + " · transferable " + pool.Available
	}
	return text + " · transferable unknown"
}

func inventoryBalanceCell(pool freeInventoryPool) webui.Node {
	value := pool.WalletBalance
	if pool.State == "not-reported" {
		value = "Not reported"
	} else if pool.State != "observed" || value == "" {
		value = "Unavailable"
	}
	cell := label(value)
	cell.Tooltip = inventoryPoolText(pool)
	return cell
}

func inventoryPoolPositive(pool freeInventoryPool) bool {
	return pool.State == "observed" && freePositiveTransfer(pool.WalletBalance)
}

func inventoryPoolZero(pool freeInventoryPool) bool {
	value, err := exchangeInputAtomic(pool.WalletBalance)
	return pool.State == "observed" && err == nil && value.Sign() == 0
}

func (a *App) freeInventoryAsset(coin string) (freeInventoryRow, bool) {
	r := a.freeData().inventory
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected || r == nil || r.connection != connection || r.page == nil {
		return freeInventoryRow{}, false
	}
	var result freeInventoryRow
	found := false
	for _, row := range r.page.Rows {
		if row.Coin == coin {
			if found {
				return freeInventoryRow{}, false
			}
			result, found = row, true
		}
	}
	return result, found
}

func (a *App) freeInventoryNodes(step int, disabled bool) []webui.Node {
	u := a.freeData()
	r := u.inventory
	connection, _, valid := a.freeTrackingStatus()
	current := valid && connection.Connected && r != nil && r.connection == connection
	status := "Funding and Unified balances load automatically. Load assets and networks to read the full network table."
	if !valid || !connection.Connected {
		status = "Connect Bybit to read Funding and Unified assets and their networks."
	}
	if current && r.checking {
		status = "Reading Bybit balances…"
		if r.networksRequested {
			status = "Reading Bybit assets and networks…"
		}
	}
	headers := row(label("Asset"), label("Funding balance"), label("Unified balance"))
	if step == 3 {
		headers = row(label("Asset"), label("Unified balance"))
	} else if step == 5 {
		headers = row(label("Asset"), label("Funding balance"))
	}
	balances := webui.Node{Kind: "column", ID: "freeExchangeBalancesTable", Children: []webui.Node{headers}}
	from, key := "", ""
	if step == 2 {
		from, key = "FUND", "freeMoveAsset"
	}
	if step == 4 {
		from, key = "UNIFIED", "freeReturnAsset"
	}
	if step == 5 && a.freeCoinWithdrawalCurrent() {
		balances.Value = a.fields["freeWithdrawCoin"]
	}
	if from != "" && a.freeTransferSelectionCurrent(from) {
		balances.Value = a.fields[key]
	}
	showZero := a.check("freeShowZeroBalances", "Show zero balances")
	showZero.Value = strconv.FormatBool(a.fields["freeShowZeroBalances"] == "true")
	table := webui.Node{Kind: "column", ID: "freeExchangeInventoryTable", Children: []webui.Node{row(label("Asset"), label("Funding balance"), label("Unified balance"), label("Network"), label("Deposit"), label("Withdrawal"))}}
	if current && r.page != nil {
		p := r.page
		status = "Assets " + strconv.Itoa(r.offset+1) + "–" + strconv.Itoa(r.offset+len(p.Rows)) + " of " + strconv.Itoa(p.Total) + ". Balances observed " + inventoryTime(p.LedgerObservedAt) + "; networks observed " + inventoryTime(p.ObservedAt) + "."
		if !r.networksLoaded {
			status = "Assets " + strconv.Itoa(r.offset+1) + "–" + strconv.Itoa(r.offset+len(p.Rows)) + " of " + strconv.Itoa(p.Total) + ". Balances observed " + inventoryTime(p.LedgerObservedAt) + ". Networks have not been loaded."
		}
		if p.Total == 0 {
			status = "No Funding or Unified assets were reported."
			if p.State != "observed" {
				status = "Funding and Unified holdings could not be fully retrieved."
			}
		}
		if p.State != "observed" {
			status += " Some balances or networks are unavailable; unknown values are not zero."
		}
		if p.Limited {
			status += " Some owned-wallet route links could not be enumerated."
		}
		for _, asset := range p.Rows {
			hideZero := inventoryPoolZero(asset.Funding) && inventoryPoolZero(asset.Unified)
			if step == 3 {
				hideZero = inventoryPoolZero(asset.Unified)
			} else if step == 5 {
				hideZero = inventoryPoolZero(asset.Funding)
			}
			if showZero.Value == "true" || !hideZero {
				selection := label(asset.Coin)
				if from != "" {
					pool := asset.Funding
					if from == "UNIFIED" {
						pool = asset.Unified
					}
					selection = a.button("freeSelectTransfer/"+from+"/"+asset.Coin, asset.Coin, disabled || a.busy || !inventoryPoolPositive(pool))
					selection.Tooltip = "Select " + asset.Coin + " and fill its maximum source balance. Availability is checked before moving funds."
				}
				if step == 5 {
					selection = a.button("freeSelectWithdrawal/"+asset.Coin, asset.Coin, disabled || a.busy || !inventoryPoolPositive(asset.Funding))
				}
				line := row(selection, inventoryBalanceCell(asset.Funding), inventoryBalanceCell(asset.Unified))
				if step == 3 {
					line = row(selection, inventoryBalanceCell(asset.Unified))
				} else if step == 5 {
					line = row(selection, inventoryBalanceCell(asset.Funding))
				}
				line.ID = "freeBalance/" + asset.Coin
				balances.Children = append(balances.Children, line)
			}
			networks := asset.Networks
			if len(networks) == 0 {
				networks = []freeInventoryNetwork{{State: "unknown"}}
			}
			for index, network := range networks {
				name := network.ChainType
				if name == "" {
					name = network.Chain
				}
				if name == "" {
					name = "Network unavailable"
				}
				if network.Chain != "" && !strings.EqualFold(network.Chain, name) {
					name += " (" + network.Chain + ")"
				}
				deposit, withdraw := "Unavailable", "Unavailable"
				if network.State == "observed" {
					deposit, withdraw = "Suspended", "Suspended"
					if network.DepositEnabled {
						deposit = "Available"
					}
					if network.WithdrawEnabled {
						withdraw = "Available"
					}
				}
				line := row(label(asset.Coin), label(inventoryPoolText(asset.Funding)), label(inventoryPoolText(asset.Unified)), label(name), label(deposit), label(withdraw))
				line.ID = "freeInventory/" + asset.Coin + "/" + strconv.Itoa(index)
				line.Children[3].Tooltip = network.ContractAddress
				table.Children = append(table.Children, line)
			}
		}
	}
	if current && r.reason != "" {
		status += " Refresh failed. " + r.reason
	}
	if current && r.stale {
		for i := 1; i < len(balances.Children); i++ {
			for j := 1; j < len(balances.Children[i].Children); j++ {
				cell := &balances.Children[i].Children[j]
				cell.Tooltip = "Last reported balance; refresh failed. " + cell.Tooltip
			}
		}
	}
	previous := a.button("freePreviousInventory", "Previous assets", disabled || a.busy || !current || r.checking || r.stale || len(r.previous) == 0)
	more := a.button("freeMoreInventory", "More assets", disabled || a.busy || !current || r.checking || r.stale || r.page == nil || r.page.NextCursor == "")
	state := "idle"
	if current && r.page != nil {
		state = "ready"
	}
	if current && (r.reason != "" || r.page != nil && r.page.State != "observed") {
		state = "error"
	}
	if current && r.checking {
		state = "loading"
	}
	observation := node("label", "observationStatus/exchangeInventory", "Assets", state)
	observation.Tooltip = status
	group := webui.Node{Kind: "column", ID: "freeExchangeInventory", Children: []webui.Node{observation, showZero}}
	if step == 1 {
		group.Children = append(group.Children, a.button("freeRefreshBalances", "Refresh balances", disabled || a.busy))
	}
	group.Children = append(group.Children, balances)
	if step == 1 || step == 5 {
		loadText := "Load Bybit assets and networks"
		if current && r.networksLoaded {
			loadText = "Refresh Bybit assets and networks"
		}
		group.Children = append(group.Children, a.button("freeLoadInventory", loadText, disabled || a.busy || !valid || !connection.Connected || current && r.checking && r.networksRequested))
	}
	if (step == 1 || step == 5) && current && r.networksLoaded {
		group.Children = append(group.Children, table)
	}
	group.Children = append(group.Children, row(previous, more))
	return []webui.Node{group}
}

func inventoryTime(value string) string {
	if t, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return t.Local().Format("15:04:05")
	}
	return "at an unknown time"
}

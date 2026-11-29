package nativewallet

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func assertNativeInventoryCoin(t *testing.T, a *App, coin, funding, unified string) {
	t.Helper()
	table, ok := findNode(a.exchangePage(), "freeExchangeBalancesTable")
	if !ok {
		t.Fatal("balance table disappeared")
	}
	line, ok := findNode(table.Children, "freeBalance/"+coin)
	if !ok || len(line.Children) != 3 || line.Children[1].Text != funding || line.Children[2].Text != unified {
		t.Fatal("balance table lost its exact reported amounts", coin, line)
	}
}

func TestFreeDepositRefreshBalancesEventReplacesObservationWithoutChangingDraft(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	page := nativeInventoryPage("USDT")
	page.Cursor, page.NextCursor = "old-first-page", "old-next-page"
	page.Total = 2
	var cursors []string
	backend.handler = func(g uint64, method string, body, out any) error {
		cursors = append(cursors, assertInventoryRead(t, g, method, body))
		return answer(out, page)
	}
	a.nextFreeInventory()
	ui.apply(t)
	a.event(webui.Event{ID: "field/freeDepositAmount", Value: "0.123456"})
	before := map[string]string{}
	for k, v := range a.fields {
		before[k] = v
	}
	page = nativeInventoryPage("USDT", "SLP")
	page.Cursor = "fresh-first-page"
	page.Rows[0].Funding.WalletBalance = "11.234567"
	page.Rows[1].Funding.WalletBalance = "5.987654"
	a.event(webui.Event{ID: "freeRefreshBalances"})
	if a.busy || a.background || !a.freeData().inventory.checking {
		t.Fatal("Refresh balances did not start an independent read")
	}
	ui.apply(t)
	r := a.freeData().inventory
	assertNativeInventoryCoin(t, a, "USDT", "11.234567", "Not reported")
	assertNativeInventoryCoin(t, a, "SLP", "5.987654", "Not reported")
	if !reflect.DeepEqual(cursors, []string{"", ""}) || r.stale || r.cursor != "fresh-first-page" || r.offset != 0 || len(r.previous) != 0 || !reflect.DeepEqual(a.fields, before) || len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 || backend.killed.Load() != 0 || ui.cancels.Load() != 0 {
		t.Fatal("explicit refresh reused a frozen cursor or changed the wallet draft/authority", cursors, a.fields)
	}
	var order []string
	var visit func([]webui.Node)
	visit = func(nodes []webui.Node) {
		for _, n := range nodes {
			if n.ID == "freeRefreshBalances" || n.ID == "freeExchangeBalancesTable" {
				order = append(order, n.ID)
			}
			visit(n.Children)
		}
	}
	visit(a.exchangePage())
	if !reflect.DeepEqual(order, []string{"freeRefreshBalances", "freeExchangeBalancesTable"}) {
		t.Fatal("Refresh balances is not above its balances table", order)
	}
}

func TestFreeDepositRefreshPreemptsStreamingWalletBalancesWithoutLosingCompletedRows(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	fast, slow := a.state.Accounts[0], a.state.Accounts[1]
	started, stopped := make(chan context.Context, 1), make(chan struct{})
	a.core = &streamingBalanceBackend{testBackend: backend, stream: func(ctx context.Context, _ uint64, _ []string, emit func(model.BalanceBatchResult)) error {
		emit(nativeBalanceResult(a, fast, "123"))
		started <- ctx
		<-ctx.Done()
		emit(nativeBalanceResult(a, slow, "999"))
		close(stopped)
		return ctx.Err()
	}}
	backend.handler = func(g uint64, method string, body, out any) error {
		assertInventoryRead(t, g, method, body)
		return answer(out, nativeInventoryPage("USDT"))
	}
	a.balanceQueue = []string{fast.ID, slow.ID}
	a.nextBalance()
	var active context.Context
	select {
	case active = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("streaming wallet balance refresh did not start")
	}
	ui.apply(t)
	a.event(webui.Event{ID: "freeRefreshBalances"})
	if active.Err() == nil || a.balanceRefresh != nil || a.background || !a.freeData().inventory.checking || !reflect.DeepEqual(a.balanceQueue, []string{slow.ID}) {
		t.Fatal("explicit exchange refresh silently waited for an unrelated wallet stream", a.balanceQueue)
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("preempted wallet stream was not cancelled")
	}
	for range 3 { // Late wallet row, wallet completion, and inventory completion.
		ui.apply(t)
	}
	assertNativeInventoryCoin(t, a, "USDT", "1.23456789", "Not reported")
	if len(a.balances[fast.ID]) != 1 || a.balances[fast.ID][0].Atomic != "123" || len(a.balances[slow.ID]) != 0 || a.freeData().inventory.checking || a.background || a.busy || backend.killed.Load() != 0 || len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 {
		t.Fatal("preemption accepted stale wallet data or lost a completed observation")
	}
}

func TestFreeInventoryCurrentCallbackAppliesDuringUnrelatedBackgroundRead(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	backend.handler = func(g uint64, method string, body, out any) error {
		assertInventoryRead(t, g, method, body)
		return answer(out, nativeInventoryPage("USDT"))
	}
	a.nextFreeInventory()
	callback := depositPollCallback(t, ui)
	a.background = true
	callback()
	assertNativeInventoryCoin(t, a, "USDT", "1.23456789", "Not reported")
	if !a.background || a.freeData().inventory.checking || a.freeData().inventory.stale || len(a.errorQueue) != 0 || backend.killed.Load() != 0 {
		t.Fatal("independent inventory callback discarded its result or changed another background owner")
	}
}

func TestFreeDepositRefreshQueuedBehindOtherBackgroundReadRunsBeforeThrottle(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	page := nativeInventoryPage("USDT")
	reads := 0
	backend.handler = func(g uint64, method string, body, out any) error {
		reads++
		assertInventoryRead(t, g, method, body)
		return answer(out, page)
	}
	a.nextFreeInventory()
	ui.apply(t)
	previous := a.freeData().inventory.page
	a.background = true // For example, an existing connection-status read.
	a.event(webui.Event{ID: "freeRefreshBalances"})
	if !a.freeData().inventory.refreshRequested || reads != 1 || a.freeData().inventory.checking || a.freeData().inventory.page != previous || !strings.Contains(a.view().Status, "Refreshing") {
		t.Fatal("explicit refresh was lost while another background owner completed")
	}
	page.Rows[0].Funding.WalletBalance = "8.123456"
	a.background = false
	if !a.nextFreeInventory() {
		t.Fatal("queued explicit refresh was suppressed by the recent observation throttle")
	}
	ui.apply(t)
	assertNativeInventoryCoin(t, a, "USDT", "8.123456", "Not reported")
	if a.freeData().inventory.refreshRequested || a.freeData().inventory.checking || reads != 2 || len(a.errorQueue) != 0 || backend.killed.Load() != 0 {
		t.Fatal("queued refresh did not drain exactly once")
	}
}

func TestFreeInventoryQueuedPaginationKeepsRequestedCursorAndDirection(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	first, second := nativeInventoryPage("FIRST"), nativeInventoryPage("SECOND")
	first.Cursor, first.NextCursor, first.Total = "frozen-first", "frozen-second", 2
	second.Cursor, second.Total = "frozen-second", 2
	var cursors []string
	backend.handler = func(g uint64, method string, body, out any) error {
		cursor := assertInventoryRead(t, g, method, body)
		cursors = append(cursors, cursor)
		if cursor == "frozen-second" {
			return answer(out, second)
		}
		if cursor != "" && cursor != "frozen-first" {
			return errors.New("unexpected inventory pagination cursor")
		}
		return answer(out, first)
	}
	a.nextFreeInventory()
	ui.apply(t)
	for _, step := range []struct {
		action, coin, cursor string
		offset, previous     int
	}{
		{"freeMoreInventory", "SECOND", "frozen-second", 1, 1},
		{"freePreviousInventory", "FIRST", "frozen-first", 0, 0},
	} {
		a.background = true
		a.event(webui.Event{ID: step.action})
		if !a.freeData().inventory.refreshRequested || a.freeData().inventory.checking {
			t.Fatal("pagination was lost while an unrelated background read completed", step.action)
		}
		a.background = false
		if !a.nextFreeInventory() {
			t.Fatal("queued pagination was suppressed by the recent-read throttle", step.action)
		}
		ui.apply(t)
		r := a.freeData().inventory
		assertNativeInventoryCoin(t, a, step.coin, "1.23456789", "Not reported")
		if r.cursor != step.cursor || r.offset != step.offset || len(r.previous) != step.previous || r.refreshRequested || r.stale {
			t.Fatal("queued pagination changed the frozen page or lost its direction", step.action, r)
		}
	}
	if !reflect.DeepEqual(cursors, []string{"", "frozen-second", "frozen-first"}) || len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 || backend.killed.Load() != 0 {
		t.Fatal("queued pagination refreshed the ledger or acquired action authority", cursors)
	}
}

type controlledNativeInventoryRead struct {
	ctx      context.Context
	response chan freeInventoryPage
}

type controlledNativeInventoryBackend struct {
	*testBackend
	requests chan controlledNativeInventoryRead
}

func (b *controlledNativeInventoryBackend) CallExchangeReadAt(ctx context.Context, generation uint64, method string, body, out any) error {
	if generation != 1 || method != "exchangeInventory" || !reflect.DeepEqual(body, map[string]any{"cursor": "", "ledgerOnly": true}) {
		return errors.New("unexpected inventory refresh authority")
	}
	read := controlledNativeInventoryRead{ctx: ctx, response: make(chan freeInventoryPage, 1)}
	b.requests <- read
	// Complete even after cancellation to exercise late provider responses.
	return answer(out, <-read.response)
}

func nextControlledNativeInventoryRead(t *testing.T, b *controlledNativeInventoryBackend) controlledNativeInventoryRead {
	t.Helper()
	select {
	case read := <-b.requests:
		return read
	case <-time.After(3 * time.Second):
		t.Fatal("inventory refresh did not reach its cancellable transport")
		return controlledNativeInventoryRead{}
	}
}

func TestFreeDepositExplicitRefreshSupersedesInflightReadAndRejectsLateCompletion(t *testing.T) {
	a, ui, original := nativeInventoryFixture(t)
	backend := &controlledNativeInventoryBackend{testBackend: original, requests: make(chan controlledNativeInventoryRead, 2)}
	a.core = backend
	a.nextFreeInventory()
	old := nextControlledNativeInventoryRead(t, backend)
	a.event(webui.Event{ID: "freeRefreshBalances"})
	current := nextControlledNativeInventoryRead(t, backend)
	if old.ctx.Err() == nil || current.ctx.Err() != nil || !a.freeData().inventory.checking {
		t.Fatal("explicit refresh did not replace the old inventory read")
	}
	old.response <- nativeInventoryPage("STALECANARY")
	ui.apply(t)
	if !a.freeData().inventory.checking || a.freeData().inventory.page != nil {
		t.Fatal("late cancelled completion replaced or cleared the fresh refresh")
	}
	current.response <- nativeInventoryPage("USDT")
	ui.apply(t)
	assertNativeInventoryCoin(t, a, "USDT", "1.23456789", "Not reported")
	if a.freeData().inventory.checking || a.freeData().inventory.stale || len(a.errorQueue) != 0 || backend.killed.Load() != 0 || ui.cancels.Load() != 0 {
		t.Fatal("replacement inventory gained prompt/session authority")
	}
}

func TestFreeDepositFailedRefreshPreservesLastReportedRowsAndRetryRecovers(t *testing.T) {
	for _, failure := range []string{"transport", "both-pools", "funding", "unified"} {
		t.Run(failure, func(t *testing.T) {
			a, ui, backend := nativeInventoryFixture(t)
			page := nativeInventoryPage("USDT")
			page.Cursor, page.NextCursor, page.Total = "old-page", "old-next", 2
			var readErr error
			backend.handler = func(g uint64, method string, body, out any) error {
				assertInventoryRead(t, g, method, body)
				if readErr != nil {
					return readErr
				}
				return answer(out, page)
			}
			a.nextFreeInventory()
			ui.apply(t)
			previous := a.freeData().inventory.page
			page = nativeInventoryPage()
			page.State = "partial"
			if failure == "transport" {
				readErr = fmt.Errorf("PRIVATE_CANARY credentials=never-display: %w", ipc.NewRequestError("PROVIDER_RATE_LIMITED"))
			} else {
				if failure != "unified" {
					page.FundingState, page.FundingError = "unknown", "EXCHANGE_READ_BALANCE__BYBIT_10005"
				}
				if failure != "funding" {
					page.UnifiedState, page.UnifiedError = "unknown", "PROVIDER_UNAVAILABLE"
				}
			}
			a.event(webui.Event{ID: "freeRefreshBalances"})
			ui.apply(t)
			r := a.freeData().inventory
			assertNativeInventoryCoin(t, a, "USDT", "1.23456789", "Not reported")
			if r.page != previous || !r.stale || r.reason == "" || a.statusIsError || a.view().Status == "" || len(a.errorQueue) != 0 {
				t.Fatal("failed refresh cleared its previous rows or failed to report status", a.status, r)
			}
			for _, id := range []string{"freePreviousInventory", "freeMoreInventory"} {
				button, ok := findNode(a.exchangePage(), id)
				if !ok || !button.Disabled {
					t.Fatal("stale ledger retained invalid pagination", id, button)
				}
			}
			balance, _ := findNode(a.exchangePage(), "freeBalance/USDT")
			if !strings.Contains(strings.ToLower(viewText(balance)), "last reported") || strings.Contains(viewText(a.view()), "PRIVATE_CANARY") || strings.Contains(a.status, "credentials=") {
				t.Fatal("stale balance was not labelled or provider details escaped", balance, a.status)
			}
			readErr = nil
			page = nativeInventoryPage("USDT")
			page.Cursor = "recovered-page"
			page.Rows[0].Funding.WalletBalance = "9.87654321"
			a.event(webui.Event{ID: "freeRefreshBalances"})
			ui.apply(t)
			assertNativeInventoryCoin(t, a, "USDT", "9.87654321", "Not reported")
			if r.stale || r.reason != "" || r.page == previous || r.cursor != "recovered-page" || len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 || backend.killed.Load() != 0 {
				t.Fatal("fresh successful retry did not restore current balances", r)
			}
		})
	}
}

func TestFreeDepositFirstPartialInventoryStillDisplaysKnownRows(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	page := nativeInventoryPage("USDT")
	page.State, page.UnifiedState, page.UnifiedError = "partial", "unknown", "PROVIDER_UNAVAILABLE"
	page.Rows[0].Unified = freeInventoryPool{State: "unknown", Error: "PROVIDER_UNAVAILABLE"}
	backend.handler = func(g uint64, method string, body, out any) error {
		assertInventoryRead(t, g, method, body)
		return answer(out, page)
	}
	a.event(webui.Event{ID: "freeRefreshBalances"})
	ui.apply(t)
	assertNativeInventoryCoin(t, a, "USDT", "1.23456789", "Unavailable")
	if a.freeData().inventory.page == nil || len(a.errorQueue) != 0 || a.statusIsError || a.view().Status == "" {
		t.Fatal("first partial observation hid its known balance or opened a modal")
	}
}

func TestFreeDepositVerifiedEmptyRefreshClearsPreviouslyReportedAssets(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	page := nativeInventoryPage("USDT")
	backend.handler = func(g uint64, method string, body, out any) error {
		assertInventoryRead(t, g, method, body)
		return answer(out, page)
	}
	a.nextFreeInventory()
	ui.apply(t)
	previous := a.freeData().inventory.page
	assertNativeInventoryCoin(t, a, "USDT", "1.23456789", "Not reported")
	page = nativeInventoryPage() // Both ledgers were successfully observed empty.
	page.Cursor = "verified-empty-page"
	a.event(webui.Event{ID: "freeRefreshBalances"})
	ui.apply(t)
	r := a.freeData().inventory
	table, ok := findNode(a.exchangePage(), "freeExchangeBalancesTable")
	_, oldRow := findNode(table.Children, "freeBalance/USDT")
	if !ok || oldRow || len(table.Children) != 1 || r.page == previous || r.page.Total != 0 || r.page.Rows == nil || len(r.page.Rows) != 0 || r.page.FundingState != "observed" || r.page.UnifiedState != "observed" || r.cursor != "verified-empty-page" || r.stale || r.reason != "" || a.statusIsError || len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 {
		t.Fatal("verified empty ledgers retained old assets or became a failed refresh", table, r)
	}
}

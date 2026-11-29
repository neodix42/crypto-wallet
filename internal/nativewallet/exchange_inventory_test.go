package nativewallet

// Disposable public fixtures exercise observation and navigation authority.
// They contain no credentials and never call a venue or execute a payment.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func nativeInventoryPage(coins ...string) freeInventoryPage {
	page := freeInventoryPage{Provider: "bybit", State: "observed", Coverage: "venue ledger, not deposit origin", ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), LedgerObservedAt: time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), FundingState: "observed", UnifiedState: "observed", Total: len(coins), Rows: []freeInventoryRow{}}
	for _, coin := range coins {
		page.Rows = append(page.Rows, freeInventoryRow{Coin: coin, Funding: freeInventoryPool{State: "observed", WalletBalance: "1.23456789", AvailableKind: "transferable", Available: "1"}, Unified: freeInventoryPool{State: "not-reported"}, NetworkState: "observed", Networks: []freeInventoryNetwork{{Chain: "PUBLIC", ChainType: "Complete public network name", State: "observed", DepositEnabled: true, WithdrawEnabled: false}}})
	}
	return page
}

func nativeInventoryFixture(t *testing.T) (*App, *testFrontend, *testBackend) {
	t.Helper()
	a, ui, backend, _, _ := automaticNativeFixture(t)
	return a, ui, backend
}

func assertInventoryRead(t *testing.T, generation uint64, method string, body any) string {
	t.Helper()
	if generation != 1 || method != "exchangeInventory" {
		t.Errorf("inventory requested unrelated authority: generation=%d method=%s", generation, method)
	}
	fields := freeRequestFields(t, body)
	cursor, ok := fields["cursor"].(string)
	if !ok || len(fields) != 1 && (len(fields) != 2 || fields["ledgerOnly"] != true) {
		t.Error("inventory request gained account/action authority", fields)
	}
	return cursor
}

func TestFreeInventoryObservesUnsupportedHeldAssetsWithoutInventingBalancesOrAuthority(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	bitcoin, btc := freeBitcoinSource(t, a)
	a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
	a.event(webui.Event{ID: "field/freeDepositAmount", Value: "0.125"})
	page := nativeInventoryPage("VENUECOIN", "USDT", "PARTIAL")
	page.State = "partial"
	page.Rows[0].Networks = []freeInventoryNetwork{
		{Chain: "PUBLIC1", ChainType: "Public network one", ContractAddress: "0x1111111111111111111111111111111111111111", State: "observed", DepositEnabled: true, WithdrawEnabled: true},
		{Chain: "PUBLIC2", ChainType: "Public network two", State: "observed", DepositEnabled: false, WithdrawEnabled: true},
	}
	page.Rows[1].Funding = freeInventoryPool{State: "observed", WalletBalance: "0", AvailableKind: "transferable", Available: "0"}
	page.Rows[1].Unified = freeInventoryPool{State: "unknown", WalletBalance: "0", Error: "PROVIDER_UNAVAILABLE"}
	page.Rows[1].Networks = nil
	page.Rows[2].Funding = freeInventoryPool{State: "unknown"}
	page.Rows[2].Unified = freeInventoryPool{State: "not-reported"}
	calls := 0
	backend.handler = func(g uint64, method string, body, out any) error {
		calls++
		if assertInventoryRead(t, g, method, body) != "" {
			t.Error("initial inventory used an unrelated cursor")
		}
		return answer(out, page)
	}
	activity, generation := a.lastActivity, backend.Generation()
	if !a.readFreeInventoryWithNetworks("", "refresh", true, true) || a.nextFreeInventory() || a.busy || a.background {
		t.Fatal("explicit inventory blocked the foreground or duplicated its read")
	}
	ui.apply(t)
	if calls != 1 || !a.lastActivity.Equal(activity) || backend.Generation() != generation || backend.killed.Load() != 0 || ui.cancels.Load() != 0 || len(a.freeData().operations) != 0 {
		t.Fatal("inventory changed authority, prompts, activity or the signer session")
	}
	nodes := a.exchangePage()
	table, ok := findNode(nodes, "freeExchangeInventoryTable")
	if !ok || len(table.Children) != 5 {
		t.Fatal("unsupported venue holdings or per-network rows were omitted", table)
	}
	for _, index := range []int{0, 1} {
		line, found := findNode(table.Children, "freeInventory/VENUECOIN/"+string(rune('0'+index)))
		if !found || line.Children[0].Text != "VENUECOIN" || line.Children[1].Text != "1.23456789 · transferable 1" || line.Children[2].Text != "Not reported" {
			t.Fatal("unowned coin was hidden or an absent Unified balance became zero", line)
		}
	}
	first, _ := findNode(table.Children, "freeInventory/VENUECOIN/0")
	if first.Children[3].Text != "Public network one (PUBLIC1)" || first.Children[3].Tooltip != page.Rows[0].Networks[0].ContractAddress || first.Children[4].Text != "Available" || first.Children[5].Text != "Available" {
		t.Fatal("network identity or supported read capability was lost", first)
	}
	second, _ := findNode(table.Children, "freeInventory/VENUECOIN/1")
	if second.Children[4].Text != "Suspended" || second.Children[5].Text != "Available" {
		t.Fatal("network-specific deposit/withdrawal state was fabricated", second)
	}
	zero, _ := findNode(table.Children, "freeInventory/USDT/0")
	if zero.Children[1].Text != "0 · transferable 0" || zero.Children[2].Text != "Unavailable" || zero.Children[3].Text != "Network unavailable" || zero.Children[4].Text != "Unavailable" || zero.Children[5].Text != "Unavailable" {
		t.Fatal("explicit zero, unknown pool or unknown network were conflated", zero)
	}
	partial, _ := findNode(table.Children, "freeInventory/PARTIAL/0")
	if partial.Children[1].Text != "Unavailable" || partial.Children[2].Text != "Not reported" {
		t.Fatal("unavailable observation became zero or an absent asset became available", partial)
	}
	var checkInert func([]webui.Node)
	checkInert = func(nodes []webui.Node) {
		for _, n := range nodes {
			if n.Kind == "button" || n.Kind == "entry" || n.Kind == "combo" || n.Kind == "address" {
				t.Fatal("observational inventory acquired an action or execution destination", n.ID)
			}
			checkInert(n.Children)
		}
	}
	checkInert(table.Children)
	if a.fields["freeAccount"] != bitcoin.ID || a.fields["freeAsset"] != btc.ID || a.fields["freeDepositAmount"] != "0.125" {
		t.Fatal("inventory replaced the chosen wallet or its draft")
	}
}

func TestFreeInventoryPaginationReplacesRowsAndPreservesEnteredSourceAndAmount(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	bitcoin, btc := freeBitcoinSource(t, a)
	a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
	a.event(webui.Event{ID: "field/freeDepositAmount", Value: "0.00000001"})
	first, second := nativeInventoryPage("FIRST", "SECOND"), nativeInventoryPage("THIRD")
	first.Total, first.NextCursor = 3, "opaque-page-two"
	first.Cursor, second.Cursor = "opaque-page-one", "opaque-page-two"
	second.Total = 3
	var cursors []string
	backend.handler = func(g uint64, method string, body, out any) error {
		cursor := assertInventoryRead(t, g, method, body)
		cursors = append(cursors, cursor)
		switch cursor {
		case "", "opaque-page-one":
			return answer(out, first)
		case "opaque-page-two":
			return answer(out, second)
		default:
			t.Error("page navigation invented a cursor", cursor)
			return errors.New("unknown cursor")
		}
	}
	if !a.readFreeInventoryWithNetworks("", "refresh", true, true) {
		t.Fatal("first inventory page did not start")
	}
	ui.apply(t)
	for _, step := range []struct{ action, visible, absent string }{{"freeMoreInventory", "THIRD", "FIRST"}, {"freePreviousInventory", "FIRST", "THIRD"}} {
		a.event(webui.Event{ID: step.action})
		ui.apply(t)
		table, _ := findNode(a.exchangePage(), "freeExchangeInventoryTable")
		if !strings.Contains(viewText(table), `"Text":"`+step.visible+`"`) || strings.Contains(viewText(table), `"Text":"`+step.absent+`"`) {
			t.Fatal("page navigation appended or retained a superseded page", step.action, table)
		}
		if a.fields["freeAccount"] != bitcoin.ID || a.fields["freeAsset"] != btc.ID || a.fields["freeDepositAmount"] != "0.00000001" || a.wizard.viewStep != 1 || len(a.freeData().operations) != 0 {
			t.Fatal("page navigation changed source, draft, visible step or original operations")
		}
		if step.action == "freeMoreInventory" {
			a.freeData().inventory.checkedAt = time.Now().Add(-2 * time.Minute)
			if !a.nextFreeInventory() {
				t.Fatal("current-page background observation did not refresh")
			}
			ui.apply(t)
			if a.freeData().inventory.offset != 2 || a.freeData().inventory.cursor != "opaque-page-two" || len(a.freeData().inventory.previous) != 1 || a.freeData().inventory.page.Rows[0].Coin != "THIRD" {
				t.Fatal("automatic refresh reset the current page or its back navigation")
			}
		}
	}
	if a.freeData().inventory.offset != 0 {
		t.Fatal("returning to the first frozen page lost its range")
	}
	if !reflect.DeepEqual(cursors, []string{"", "opaque-page-two", "opaque-page-two", "opaque-page-one"}) {
		t.Fatal("Previous refreshed the ledger instead of revisiting its original frozen cursor", cursors)
	}
}

func TestFreeInventoryDropsEveryStaleObservationContext(t *testing.T) {
	for _, change := range []string{"provider", "connection", "endpoint", "profile", "session", "free-state", "selection", "navigation", "view", "revision", "tab", "foreground", "locked", "recovery", "closed"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend := nativeInventoryFixture(t)
			u := a.freeData()
			backend.handler = func(g uint64, method string, body, out any) error {
				assertInventoryRead(t, g, method, body)
				return answer(out, nativeInventoryPage("STALECANARY"))
			}
			if !a.nextFreeInventory() {
				t.Fatal("inventory observation did not start")
			}
			callback := depositPollCallback(t, ui)
			switch change {
			case "provider":
				a.fields["exchangeProvider"] = "binance"
			case "connection":
				var status map[string]any
				_ = json.Unmarshal(a.exchange, &status)
				status["keySuffix"] = "changed"
				a.exchange, _ = json.Marshal(status)
			case "endpoint":
				a.fields["region"] = "https://api.bybit.eu"
			case "profile":
				a.epoch++
			case "session":
				backend.generation.Add(1)
			case "free-state":
				a.wizard.free = &exchangeFreeUI{}
			case "selection":
				bitcoin, _ := freeBitcoinSource(t, a)
				a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
			case "navigation":
				a.event(webui.Event{ID: "wizardStep/5"})
			case "view":
				a.wizard.viewStep = 3
			case "revision":
				u.readRevision++
			case "tab":
				a.event(webui.Event{ID: "tab", Value: "settings"})
			case "foreground":
				a.busy = true
			case "locked":
				a.state.Locked = true
			case "recovery":
				a.state.RecoveryConfirmed = false
			case "closed":
				a.closed = true
			}
			callback()
			if u.inventory.page != nil {
				t.Fatal("stale inventory reached the current page", change)
			}
			if change == "session" && !a.state.Locked {
				t.Fatal("replaced signer generation did not invalidate the view")
			}
		})
	}
}

func TestFreeInventoryPendingAmountEditKeepsCurrentReadAndTypedOrClearedDraft(t *testing.T) {
	for _, draft := range []string{"0.125", ""} {
		t.Run("amount-"+draft, func(t *testing.T) {
			a, ui, backend := nativeInventoryFixture(t)
			a.fields["freeDepositAmount"] = "0.1"
			backend.handler = func(g uint64, method string, body, out any) error {
				assertInventoryRead(t, g, method, body)
				return answer(out, nativeInventoryPage("NEWOBSERVATION"))
			}
			if !a.nextFreeInventory() {
				t.Fatal("inventory did not start")
			}
			callback := depositPollCallback(t, ui)
			a.event(webui.Event{ID: "field/freeDepositAmount", Value: draft})
			before := map[string]string{}
			for key, value := range a.fields {
				before[key] = value
			}
			callback()
			if a.freeData().inventory.page == nil || a.freeData().inventory.page.Rows[0].Coin != "NEWOBSERVATION" || !reflect.DeepEqual(before, a.fields) {
				t.Fatal("typing discarded a current balance observation or its callback replaced form state")
			}
		})
	}
}

func TestFreeInventoryFailuresHaveSafeStatusWithoutErrorDialog(t *testing.T) {
	for _, user := range []bool{false, true} {
		t.Run(map[bool]string{false: "automatic", true: "explicit"}[user], func(t *testing.T) {
			a, ui, backend := nativeInventoryFixture(t)
			backend.handler = func(g uint64, method string, body, _ any) error {
				assertInventoryRead(t, g, method, body)
				return fmt.Errorf("PRIVATE_API_SECRET_CANARY response={credentials:private}: %w", ipc.NewRequestError("PROVIDER_RATE_LIMITED"))
			}
			if user {
				a.event(webui.Event{ID: "freeRefreshInventory"})
			} else if !a.nextFreeInventory() {
				t.Fatal("automatic inventory did not start")
			}
			ui.apply(t)
			if strings.Contains(viewText(a.view()), "PRIVATE_API_SECRET_CANARY") || strings.Contains(viewText(a.view()), "credentials:private") || a.freeData().inventory.reason == "" || a.busy || a.background || backend.killed.Load() != 0 {
				t.Fatal("failed observation exposed provider internals or interrupted the session")
			}
			if len(a.errorQueue) != 0 || !strings.Contains(viewText(a.freeInventoryNodes(1, false)), "Refresh failed") || a.nextFreeInventory() {
				t.Fatal("failed observation opened an error modal, hid its status or ignored throttle")
			}
			if user && (a.statusIsError || !strings.Contains(a.view().Status, safeError(ipc.NewRequestError("PROVIDER_RATE_LIMITED")))) {
				t.Fatal("explicit refresh failure lost its safe status-bar error", a.status)
			}
		})
	}
}

func TestFreeInventoryMalformedPageCannotReplaceCurrentObservation(t *testing.T) {
	for _, change := range []string{"provider", "null-rows", "too-many", "total", "cursor"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend := nativeInventoryFixture(t)
			page := nativeInventoryPage("VALID")
			switch change {
			case "provider":
				page.Provider = "foreign"
			case "null-rows":
				page.Rows = nil
			case "too-many":
				page.Rows, page.Total = make([]freeInventoryRow, 33), 33
			case "total":
				page.Total = 0
			case "cursor":
				page.NextCursor = strings.Repeat("x", 65)
			}
			backend.handler = func(_ uint64, _ string, _, out any) error { return answer(out, page) }
			a.nextFreeInventory()
			ui.apply(t)
			if a.freeData().inventory.page != nil || !strings.HasPrefix(a.freeData().inventory.reason, "PROVIDER_INVALID_RESPONSE: ") || !strings.Contains(a.freeData().inventory.reason, safeError(ipc.NewRequestError("PROVIDER_INVALID_RESPONSE"))) {
				t.Fatal("invalid inventory became a current balance or network catalogue", change)
			}
		})
	}
}

type cancellableInventoryBackend struct {
	*testBackend
	started chan context.Context
	reads   atomic.Int32
}

func (b *cancellableInventoryBackend) CallExchangeReadAt(ctx context.Context, generation uint64, method string, body, out any) error {
	if generation != b.Generation() || method != "exchangeInventory" || !reflect.DeepEqual(body, map[string]any{"cursor": "", "ledgerOnly": true}) {
		return errors.New("unexpected read authority")
	}
	b.reads.Add(1)
	b.started <- ctx
	<-ctx.Done()
	return ctx.Err()
}

func TestFreeInventoryOptionalReadCancellationKeepsSignerAndActionsUntouched(t *testing.T) {
	a, ui, original := nativeInventoryFixture(t)
	backend := &cancellableInventoryBackend{testBackend: original, started: make(chan context.Context, 2)}
	a.core = backend
	if !a.nextFreeInventory() {
		t.Fatal("optional read transport was not used")
	}
	var first context.Context
	select {
	case first = <-backend.started:
	case <-time.After(3 * time.Second):
		t.Fatal("optional inventory read did not start")
	}
	bitcoin, _ := freeBitcoinSource(t, a)
	a.event(webui.Event{ID: "field/freeAccount", Value: bitcoin.ID})
	if first.Err() == nil {
		t.Fatal("changing selected source left its observation transport running")
	}
	ui.apply(t)
	if backend.killed.Load() != 0 || backend.Generation() != 1 || a.state.Locked || len(a.errorQueue) != 0 || ui.cancels.Load() != 0 || len(a.freeData().operations) != 0 {
		t.Fatal("observation cancellation killed the signer, revoked a prompt or touched operations")
	}
	if !a.nextFreeInventory() {
		t.Fatal("cancelling an unadopted inventory page suppressed its replacement read")
	}
	select {
	case <-backend.started:
	case <-time.After(3 * time.Second):
		t.Fatal("replacement read did not start")
	}
	a.stopFreeObservationReads()
	ui.apply(t)
	if backend.reads.Load() != 2 || backend.killed.Load() != 0 {
		t.Fatal("replacement read gained action or kill authority")
	}
}

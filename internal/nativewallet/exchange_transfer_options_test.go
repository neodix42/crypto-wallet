package nativewallet

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/uiprompt"
	"localwallet/internal/webui"
)

func nativeTransferPage(from string, coins ...string) freeTransferOptionsPage {
	page := freeTransferOptionsPage{Provider: "bybit", FromAccountType: from, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Cursor: "opaque-current", Coins: []freeTransferOption{}, CheckedCoins: []string{}, Total: len(coins), Inspected: len(coins), Complete: true}
	for _, coin := range coins {
		page.CheckedCoins = append(page.CheckedCoins, coin)
		page.Coins = append(page.Coins, freeTransferOption{Coin: coin, Available: "7.123456789123456789", ObservedAt: page.ObservedAt})
	}
	return page
}

// A ready test state with explicit ledger, safe observations and a deliberate
// prior selection. No fixture-only fallback exists in production.
func seedTransferFunds(t *testing.T, a *App, from string, values map[string]string) {
	t.Helper()
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected {
		t.Fatal("fixture lacks verified venue connection")
	}
	u := a.freeData()
	if u.transferOptions == nil {
		u.transferOptions = map[string]*freeTransferOptions{}
	}
	r := &freeTransferOptions{connection: connection, version: u.transferVersion, complete: true, checkedAt: time.Now(), entries: map[string]freeTransferOption{}}
	for coin, value := range values {
		if freePositiveTransfer(value) {
			r.entries[coin] = freeTransferOption{Coin: coin, Available: value, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
		}
	}
	u.transferOptions[from] = r
	seedTransferLedger(t, a, from, values)
	key, amount, _, _ := transferSelectionFields(from)
	coin := a.fields[key]
	if _, exists := r.entries[coin]; !exists {
		coins := make([]string, 0, len(r.entries))
		for candidate := range r.entries {
			coins = append(coins, candidate)
		}
		sort.Strings(coins)
		coin = ""
		if len(coins) > 0 {
			coin = coins[0]
		}
	}
	if coin == "" {
		delete(a.fields, key)
		delete(u.transferSelections, from)
	} else {
		seedTransferPin(t, a, from, coin)
	}
	if !u.transferEdited[amount] {
		previous, managed := u.transferDefaults[amount]
		if a.fields[amount] == "" || managed && a.fields[amount] == previous {
			if u.transferDefaults == nil {
				u.transferDefaults = map[string]string{}
			}
			a.fields[amount], u.transferDefaults[amount] = values[coin], values[coin]
		}
	}
}
func transferNativeFixture(t *testing.T, step int) (*App, *testFrontend, *testBackend) {
	t.Helper()
	a, ui, backend := nativeInventoryFixture(t)
	a.event(webui.Event{ID: fmt.Sprintf("wizardStep/%d", step)})
	return a, ui, backend
}
func assertTransferRead(t *testing.T, method string, body any, from string) string {
	t.Helper()
	fields := freeRequestFields(t, body)
	coin, present := fields["coin"]
	validCoin := !present
	if name, okay := coin.(string); present && okay {
		validCoin = freeTransferCoin(name)
	}
	if method != "exchangeTransferOptions" || (len(fields) != 2 && len(fields) != 3) || fields["fromAccountType"] != from || !validCoin {
		t.Errorf("safe-options gained unrelated authority: %s %v", method, fields)
	}
	cursor, _ := fields["cursor"].(string)
	return cursor
}

func TestTransferSafeOptionsDoNotAutomaticallySelectRowsOrGrantAuthority(t *testing.T) {
	for _, step := range []int{2, 4} {
		t.Run(fmt.Sprint(step), func(t *testing.T) {
			a, ui, backend := transferNativeFixture(t, step)
			from, key := "FUND", "freeMoveAsset"
			if step == 4 {
				from, key = "UNIFIED", "freeReturnAsset"
			}
			a.fields[key] = "old-owned-HYPE|hyperevm-mainnet:native"
			seedTransferLedger(t, a, from, map[string]string{"VENUECOIN": "7.123456789123456789", "HYPE": "0", "UNKNOWN": "1"})
			page := nativeTransferPage(from, "VENUECOIN")
			page.CheckedCoins = append(page.CheckedCoins, "HYPE", "UNKNOWN")
			page.Total, page.Inspected = 3, 3
			page.Unknown = append(page.Unknown, struct{ Coin, Error string }{"UNKNOWN", "PROVIDER_UNAVAILABLE"})
			backend.handler = func(_ uint64, method string, body, out any) error {
				assertTransferRead(t, method, body, from)
				return answer(out, page)
			}
			if !a.nextFreeTransferOptions() {
				t.Fatal("safe funds read did not start")
			}
			ui.apply(t)
			view := a.exchangePage()
			choices := a.freeTransferChoices(key)
			table, _ := findNode(view, "freeExchangeBalancesTable")
			_, _, action, _ := transferSelectionFields(from)
			button, _ := findNode(view, action)
			if len(choices) != 1 || choices[0].Coin != "VENUECOIN" || table.Value != "" || !button.Disabled {
				t.Fatal("safe observation silently selected a row or acquired authority", choices, table.Value, button)
			}
			if _, found := findNode(view, "field/"+key); found {
				t.Fatal("removed asset dropdown remains visible")
			}
			if len(a.freeData().operations) != 0 || a.busy || a.background {
				t.Fatal("read acquired economic authority")
			}
		})
	}
}

func TestTransferOptionsPaginateAllCoinsAndKeepEditedDraftDuringRefresh(t *testing.T) {
	a, ui, backend := transferNativeFixture(t, 2)
	seedTransferLedger(t, a, "FUND", map[string]string{"COIN000": "9"})
	first, second := nativeTransferPage("FUND"), nativeTransferPage("FUND")
	for i := 0; i < 40; i++ {
		coin := fmt.Sprintf("COIN%03d", i)
		target := &first
		if i >= 32 {
			target = &second
		}
		target.CheckedCoins = append(target.CheckedCoins, coin)
		target.Coins = append(target.Coins, freeTransferOption{Coin: coin, Available: "9", ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)})
	}
	first.Total, first.Inspected, first.Complete, first.NextCursor = 40, 32, false, "opaque-second"
	second.Total, second.Inspected, second.Cursor = 40, 40, "opaque-second"
	backend.handler = func(_ uint64, method string, body, out any) error {
		if assertTransferRead(t, method, body, "FUND") == "opaque-second" {
			return answer(out, second)
		}
		return answer(out, first)
	}
	a.nextFreeTransferOptions()
	ui.apply(t)
	seedTransferPin(t, a, "FUND", "COIN000")
	a.event(webui.Event{ID: "field/freeMoveAmount", Value: "0.123456789123456789"})
	if !a.nextFreeTransferOptions() {
		t.Fatal("remaining positive funds were silently capped32")
	}
	ui.apply(t)
	table, _ := findNode(a.exchangePage(), "freeExchangeBalancesTable")
	if len(a.freeTransferChoices("freeMoveAsset")) != 40 || table.Value != "COIN000" || a.fields["freeMoveAmount"] != "0.123456789123456789" || a.fields["freeMoveAsset"] != "COIN000" {
		t.Fatal("pagination moved selection/draft or lost safe observations", table.Value, a.fields["freeMoveAmount"])
	}
}

func TestTransferSelectionKeepsLedgerCandidateWhenSeparateOptionsExpireOrFail(t *testing.T) {
	for _, scenario := range []string{"zero", "unknown", "expired", "failed"} {
		t.Run(scenario, func(t *testing.T) {
			a, ui, backend := transferNativeFixture(t, 2)
			seedTransferLedger(t, a, "FUND", map[string]string{"USDT": "7.123456789123456789"})
			page := nativeTransferPage("FUND", "USDT")
			backend.handler = func(_ uint64, _ string, _, out any) error { return answer(out, page) }
			a.nextFreeTransferOptions()
			ui.apply(t)
			seedTransferPin(t, a, "FUND", "USDT")
			a.fields["freeMoveAmount"] = "2"
			if scenario == "expired" {
				r := a.freeData().transferOptions["FUND"]
				value := r.entries["USDT"]
				value.ObservedAt = time.Now().Add(-time.Minute - time.Second).UTC().Format(time.RFC3339Nano)
				r.entries["USDT"] = value
				a.render()
			} else {
				page.Coins = []freeTransferOption{}
				if scenario == "unknown" {
					page.Unknown = append(page.Unknown, struct{ Coin, Error string }{"USDT", "PROVIDER_UNAVAILABLE"})
				}
				if scenario == "failed" {
					backend.handler = func(_ uint64, _ string, _, _ any) error { return ipc.NewRequestError("PROVIDER_UNAVAILABLE") }
				}
				a.startFreeTransferOptions("FUND", true)
				ui.apply(t)
			}
			view := a.exchangePage()
			table, _ := findNode(view, "freeExchangeBalancesTable")
			button, _ := findNode(view, "freeMove")
			if len(a.freeTransferChoices("freeMoveAsset")) != 0 || table.Value != "USDT" || button.Disabled || a.fields["freeMoveAmount"] != "2" {
				t.Fatal("separate observation blocked the explicit fresh-check action or replaced a draft", scenario, table.Value, button, a.fields["freeMoveAmount"])
			}
		})
	}
}

func TestVenueTransferActionSendsOnlyExactCoinAmountDirectionOnceAndNoticeCannotReplay(t *testing.T) {
	for _, step := range []int{2, 4} {
		t.Run(fmt.Sprint(step), func(t *testing.T) {
			a, ui, backend := transferNativeFixture(t, step)
			from, action, amount := "FUND", "freeMove", "freeMoveAmount"
			if step == 4 {
				from, action, amount = "UNIFIED", "freeReturn", "freeReturnAmount"
			}
			writes, notices := 0, 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				switch method {
				case "exchangeTransferOptions":
					return answer(out, nativeTransferPage(from, "VENUECOIN"))
				case "exchangeVenueTransfer":
					writes++
					fields := freeRequestFields(t, body)
					if len(fields) != 3 || fields["coin"] != "VENUECOIN" || fields["amount"] != "0.123456789123456789" || fields["fromAccountType"] != from {
						t.Error("own transfer bound arbitrary wallet/UID/destination", fields)
					}
					return answer(out, wizardResult{ID: strings.Repeat("a", 32), Kind: "transfer", State: "CONFIRMED", RemoteID: "original-public-request"})
				case "exchangeWizardLoad":
					return answer(out, map[string]any{"operations": []any{}})
				default:
					t.Errorf("venue transfer acquired unrelated authority: %s", method)
					return nil
				}
			}
			ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
				notices++
				if p.Kind != "notice" || p.Title != "Transfer completed" || writes != 1 {
					t.Error("own move requested authority or reported early completion", p.Kind, p.Title)
				}
				return uiprompt.Reply{}, uiprompt.ErrCancelled
			}
			seedTransferLedger(t, a, from, map[string]string{"VENUECOIN": "7.123456789123456789"})
			a.event(webui.Event{ID: "freeSelectTransfer/" + from + "/VENUECOIN"})
			a.event(webui.Event{ID: "field/" + amount, Value: "0.123456789123456789"})
			a.event(webui.Event{ID: action})
			ui.apply(t)
			if writes != 1 || notices != 1 || len(a.freeData().operations) != 1 || a.freeData().operations[0].AccountID != "" || a.busy {
				t.Fatal("result closing replayed, lost original or fabricated wallet", writes, notices)
			}
		})
	}
}

func TestTransferOptionsRejectForgedSelectionAndOldCallbackAfterWriteOrNavigation(t *testing.T) {
	for _, change := range []string{"navigation", "away-back", "cancel-only", "write", "connection", "session"} {
		t.Run(change, func(t *testing.T) {
			a, ui, backend := transferNativeFixture(t, 2)
			backend.handler = func(_ uint64, _ string, _, out any) error { return answer(out, nativeTransferPage("FUND", "OLDCOIN")) }
			a.nextFreeTransferOptions()
			callback := depositPollCallback(t, ui)
			switch change {
			case "navigation":
				a.event(webui.Event{ID: "wizardStep/4"})
			case "away-back":
				a.event(webui.Event{ID: "wizardStep/4"})
				a.event(webui.Event{ID: "wizardStep/2"})
			case "cancel-only":
				a.freeData().readCancels["transferOptions/FUND"]()
			case "write":
				a.invalidateFreeVenueObservations()
			case "connection":
				var status map[string]any
				_ = json.Unmarshal(a.exchange, &status)
				status["keySuffix"] = "changed"
				a.exchange, _ = json.Marshal(status)
			case "session":
				backend.generation.Add(1)
			}
			callback()
			if len(a.freeTransferChoices("freeMoveAsset")) != 0 {
				t.Fatal("old source funds revived after scope change")
			}
		})
	}
	a, _, backend := transferNativeFixture(t, 2)
	calls := 0
	backend.handler = func(_ uint64, _ string, _, _ any) error { calls++; return nil }
	a.fields["freeMoveAsset"], a.fields["freeMoveAmount"] = "FORGED", "1"
	a.event(webui.Event{ID: "freeMove"})
	if calls != 0 || len(a.errorQueue) == 0 {
		t.Fatal("unobserved selector acquired transfer authority")
	}
}

func TestCanceledQueuedInventoryCannotPublishAfterReturnToSamePage(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	backend.handler = func(_ uint64, _ string, _, out any) error { return answer(out, nativeInventoryPage("CANCELED")) }
	a.nextFreeInventory()
	callback := depositPollCallback(t, ui)
	a.freeData().readCancels["inventory"]()
	callback()
	if a.freeData().inventory.page != nil {
		t.Fatal("canceled response revived inventory on same page")
	}
}

func TestVenuePendingOriginalResumesExactReadOnlyIDWithoutWalletBinding(t *testing.T) {
	for _, kind := range []string{"transfer", "swap"} {
		t.Run(kind, func(t *testing.T) {
			a, ui, backend, _, _ := freeNativeFixture(t)
			id := strings.Repeat("c", 32)
			autoStatus(t, a, freePublicOperation{Provider: "bybit", ID: id, Kind: kind, State: "PENDING", Venue: true})
			a.freeData()
			calls := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				calls++
				fields := freeRequestFields(t, body)
				if method != "exchangeReconcile" || len(fields) != 2 || fields["id"] != id || fields["provider"] != "bybit" {
					t.Error("venue tracking acquired wallet or replacement authority", method, fields)
				}
				return answer(out, wizardResult{ID: id, Kind: kind, State: "CONFIRMED"})
			}
			status, revision := a.status, a.statusRevision
			if !a.nextFreeExchangeCheck() {
				t.Fatal("durable venue operation was not resumed")
			}
			ui.apply(t)
			operations := a.freeData().operations
			if calls != 1 || len(operations) != 1 || operations[0].ID != id || operations[0].AccountID != "" || operations[0].State != "CONFIRMED" || !operations[0].restored || a.status != status || a.statusRevision != revision || len(a.errorQueue) != 0 {
				t.Fatal("venue restart changed identity, authority or notices", operations, calls)
			}
		})
	}
}

func TestVenueMarkerCannotBypassOnchainOrOwnedDescriptorGuards(t *testing.T) {
	a, _, _, source, _ := freeNativeFixture(t)
	base := freePublicOperation{Provider: "bybit", ID: strings.Repeat("d", 32), Kind: "transfer", State: "PENDING", Venue: true}
	for _, scenario := range []string{"unmarked", "withdraw", "deposit", "provider", "wallet", "asset", "bad-id", "upper-id"} {
		value := base
		switch scenario {
		case "unmarked":
			value.Venue = false
		case "withdraw":
			value.Kind = "withdraw"
		case "deposit":
			value.Kind = "deposit"
		case "provider":
			value.Provider = "binance"
		case "wallet":
			value.AccountID = source.ID
		case "asset":
			value.AssetID = "ethereum-mainnet:native"
		case "bad-id":
			value.ID = strings.Repeat("z", 32)
		case "upper-id":
			value.ID = strings.Repeat("D", 32)
		}
		if a.ownedFreePublicOperation(value) {
			t.Fatal("invalid venue marker supplied a reconciliation fallback", scenario)
		}
	}
}

func TestEconomicWriteInvalidatesFrozenInventoryCursorButKeepsOldDisplayUntilReplacement(t *testing.T) {
	a, _, _ := transferNativeFixture(t, 2)
	page := nativeInventoryPage("OLDCOIN")
	page.Cursor = "old-second-page"
	a.freeData().inventory = &freeExchangeInventory{page: &page, cursor: page.Cursor, previous: []string{"old-first-page"}, offset: 32, checkedAt: time.Now()}
	a.invalidateFreeVenueObservations()
	r := a.freeData().inventory
	if r.cursor != "" || len(r.previous) != 0 || !r.checkedAt.IsZero() || r.page != &page || r.offset != 32 || a.freeData().transferVersion != 1 {
		t.Fatal("new action reused frozen balances or mislabeled old display", r)
	}
}

func TestCrossStepVenueTransferRevokesSpotFundsAndQueuedQuoteCannotReviveThem(t *testing.T) {
	t.Run("transfer", func(t *testing.T) {
		a, ui, backend, market := nativeSpotFixture(t, "Sell")
		quote := nativeSpotQuote(market, "Sell", "10")
		spot := a.freeSpotState()
		spot.quote = &quote
		spot.quoteAt = time.Now()
		a.event(webui.Event{ID: "wizardStep/2"})
		seedTransferFunds(t, a, "FUND", map[string]string{"VENUECOIN": "7"})
		a.fields["freeMoveAsset"], a.fields["freeMoveAmount"] = "VENUECOIN", "1"
		writes := 0
		backend.handler = func(_ uint64, method string, _, out any) error {
			switch method {
			case "exchangeVenueTransfer":
				writes++
				return answer(out, wizardResult{ID: strings.Repeat("e", 32), Kind: "transfer", State: "CONFIRMED"})
			case "exchangeWizardLoad":
				return answer(out, map[string]any{"operations": []any{}})
			default:
				t.Errorf("unexpected transfer authority %s", method)
				return nil
			}
		}
		serial := spot.quoteSerial
		a.event(webui.Event{ID: "freeMove"})
		if spot.quote != nil || !spot.quoteAt.IsZero() || spot.quoteSerial <= serial || spot.quoteLoading {
			t.Fatal("transfer retained pre-action spot spending authority")
		}
		ui.apply(t)
		a.event(webui.Event{ID: "wizardStep/3"})
		if button, _ := findNode(a.exchangePage(), "freeSwap"); !button.Disabled || writes != 1 {
			t.Fatal("returning to Spot revived pre-transfer funds")
		}
	})
	t.Run("queued", func(t *testing.T) {
		a, ui, backend, market := nativeSpotFixture(t, "Sell")
		backend.handler = func(_ uint64, method string, _, out any) error {
			if method != "exchangeSpotQuote" {
				t.Errorf("unexpected read %s", method)
			}
			return answer(out, nativeSpotQuote(market, "Sell", "10"))
		}
		if !a.startFreeSpotQuote(true) {
			t.Fatal("quote did not start")
		}
		callback := depositPollCallback(t, ui)
		a.invalidateFreeVenueObservations()
		callback()
		if a.freeSpotState().quote != nil || a.freeSpotState().quoteLoading {
			t.Fatal("queued pre-action quote revived old Unified funds")
		}
	})
}

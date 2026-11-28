package nativewallet

import (
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

// A ledger observation establishes display and a transfer draft, never backend
// permission to move its wallet balance. Execution rechecks exact-coin authority.
func seedTransferLedger(t *testing.T, a *App, from string, values map[string]string) {
	t.Helper()
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected {
		t.Fatal("ledger fixture lacks its authenticated connection")
	}
	u := a.freeData()
	if u.inventory == nil || u.inventory.connection != connection || u.inventory.page == nil {
		page := nativeInventoryPage()
		u.inventory = &freeExchangeInventory{page: &page, connection: connection}
	}
	page := u.inventory.page
	for coin, amount := range values {
		index := -1
		for i := range page.Rows {
			if page.Rows[i].Coin == coin {
				index = i
				break
			}
		}
		if index == -1 {
			page.Rows = append(page.Rows, freeInventoryRow{Coin: coin, Funding: freeInventoryPool{State: "observed", WalletBalance: "0"}, Unified: freeInventoryPool{State: "observed", WalletBalance: "0"}, NetworkState: "unknown"})
			index = len(page.Rows) - 1
		}
		pool := freeInventoryPool{State: "observed", WalletBalance: amount}
		if from == "FUND" {
			page.Rows[index].Funding = pool
		} else if from == "UNIFIED" {
			page.Rows[index].Unified = pool
		} else {
			t.Fatal("unknown ledger pool", from)
		}
	}
	sort.Slice(page.Rows, func(i, j int) bool { return page.Rows[i].Coin < page.Rows[j].Coin })
	page.Total = len(page.Rows)
	page.ObservedAt, page.LedgerObservedAt = time.Now().UTC().Format(time.RFC3339Nano), time.Now().UTC().Format(time.RFC3339Nano)
	u.inventory.checkedAt = time.Now()
}

func transferSelectionFields(pool string) (key, amount, action string, step int) {
	if pool == "FUND" {
		return "freeMoveAsset", "freeMoveAmount", "freeMove", 2
	}
	return "freeReturnAsset", "freeReturnAmount", "freeReturn", 4
}

// Legacy action fixtures represent a deliberate earlier selection with a
// currently observed ledger and safe budget; production never invents this pin.
func seedTransferPin(t *testing.T, a *App, pool, coin string) {
	t.Helper()
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Connected {
		t.Fatal("selection fixture lacks its authenticated connection")
	}
	u := a.freeData()
	if u.transferSelections == nil {
		u.transferSelections = map[string]freeTransferSelection{}
	}
	row, found := a.freeInventoryAsset(coin)
	if !found {
		t.Fatal("selection fixture lacks its displayed row")
	}
	maximum := row.Funding.WalletBalance
	if pool == "UNIFIED" {
		maximum = row.Unified.WalletBalance
	}
	u.transferSelections[pool] = freeTransferSelection{connection: connection, coin: coin, maximum: maximum, version: u.transferVersion, generation: a.core.Generation()}
	key, _, _, _ := transferSelectionFields(pool)
	a.fields[key] = coin
}

func TestTransferRowSelectionFillsExactSourceMaximumWithoutAutomaticTransfer(t *testing.T) {
	for _, pool := range []string{"FUND", "UNIFIED"} {
		t.Run(pool, func(t *testing.T) {
			key, amount, action, step := transferSelectionFields(pool)
			a, ui, backend := transferNativeFixture(t, step)
			seedTransferLedger(t, a, pool, map[string]string{"USDT": "1549.606", "BTC": "0.12345678"})
			reads := 0
			backend.handler = func(_ uint64, method string, _, _ any) error {
				reads++
				t.Error("row selection requested backend authority", method)
				return fmt.Errorf("unexpected row-selection request")
			}
			before := a.exchangePage()
			if _, found := findNode(before, "field/"+key); found {
				t.Fatal("removed asset dropdown remains visible")
			}
			button, found := findNode(before, "freeSelectTransfer/"+pool+"/USDT")
			if !found || button.Disabled || button.Text != "USDT" {
				t.Fatal("positive displayed source funds cannot be selected", button)
			}
			if a.fields[key] != "" || a.fields[amount] != "" {
				t.Fatal("ledger refresh silently selected or filled an asset")
			}
			a.event(webui.Event{ID: button.ID})
			page := a.exchangePage()
			table, _ := findNode(page, "freeExchangeBalancesTable")
			move, _ := findNode(page, action)
			if table.Value != "USDT" || a.fields[key] != "USDT" || a.fields[amount] != "1549.606" || move.Disabled || len(a.freeData().operations) != 0 {
				t.Fatal("selection lost exact source maximum or remained blocked on an unrelated read", table.Value, a.fields[amount], move)
			}
			inline, _ := findNode(page, "freeTransferAmountRow/"+pool)
			if inline.Kind != "row" || len(inline.Children) != 2 || inline.Children[0].ID != "field/"+amount || inline.Children[1].ID != action {
				t.Fatal("amount and transfer action are not adjacent", inline)
			}
			move, _ = findNode(a.exchangePage(), action)
			if move.Disabled || reads != 0 || len(a.freeData().operations) != 0 || a.busy || a.background {
				t.Fatal("positive displayed funds did not enable only the explicit action", move, reads)
			}
			a.event(webui.Event{ID: "field/" + amount, Value: "1.25"})
			a.event(webui.Event{ID: button.ID})
			if a.fields[amount] != "1549.606" || a.fields[key] != "USDT" {
				t.Fatal("reselecting the same row did not restore its maximum")
			}
			if len(ui.queue) != 0 {
				t.Fatal("selection scheduled a separate asynchronous gate")
			}
			if len(a.freeData().operations) != 0 {
				t.Fatal("reselection submitted an economic operation")
			}
		})
	}
}

func TestTransferLedgerMaximumStillRequiresFreshBackendAuthority(t *testing.T) {
	for _, scenario := range []string{"restricted", "zero", "failed"} {
		t.Run(scenario, func(t *testing.T) {
			a, ui, backend := transferNativeFixture(t, 2)
			seedTransferLedger(t, a, "FUND", map[string]string{"USDT": "1549.606"})
			writes := 0
			backend.handler = func(_ uint64, method string, body, out any) error {
				if method == "exchangeWizardLoad" {
					return answer(out, map[string]any{"operations": []any{}})
				}
				writes++
				fields := freeRequestFields(t, body)
				if method != "exchangeVenueTransfer" || len(fields) != 3 || fields["coin"] != "USDT" || fields["amount"] != "1549.606" || fields["fromAccountType"] != "FUND" {
					t.Error("explicit transfer lost its exact candidate binding", method, fields)
				}
				code := "INSUFFICIENT_FUNDS"
				if scenario == "failed" {
					code = "PROVIDER_UNAVAILABLE"
				}
				return ipc.NewRequestError(code)
			}
			a.event(webui.Event{ID: "freeSelectTransfer/FUND/USDT"})
			button, _ := findNode(a.exchangePage(), "freeMove")
			if button.Disabled || writes != 0 || len(a.freeData().operations) != 0 {
				t.Fatal("candidate selection performed an action or remained stuck", scenario)
			}
			a.event(webui.Event{ID: "freeMove"})
			ui.apply(t)
			if writes != 1 || len(a.freeData().operations) != 0 || a.fields["freeMoveAmount"] != "1549.606" || a.busy || len(a.errorQueue) == 0 {
				t.Fatal("backend refusal created an operation or erased the exact draft", scenario, a.fields)
			}
		})
	}
}

func TestTransferTableFiltersOnlyKnownZeroInBothPools(t *testing.T) {
	a, _, _ := transferNativeFixture(t, 2)
	seedTransferLedger(t, a, "FUND", map[string]string{"ZERO": "0", "SCALEZERO": "0.000000", "FUNDPOS": "1549.606", "UNIPOS": "0", "UNKNOWN": "0", "ABSENT": "0", "DEBT": "-0.1"})
	seedTransferLedger(t, a, "UNIFIED", map[string]string{"UNIPOS": "5.0940127", "SCALEZERO": "0.000"})
	for i := range a.freeData().inventory.page.Rows {
		row := &a.freeData().inventory.page.Rows[i]
		if row.Coin == "UNKNOWN" {
			row.Funding.State = "unknown"
		}
		if row.Coin == "ABSENT" {
			row.Funding = freeInventoryPool{State: "not-reported"}
		}
	}
	page := a.exchangePage()
	checkbox, ok := findNode(page, "field/freeShowZeroBalances")
	if !ok || checkbox.Kind != "check" || checkbox.Value != "false" || checkbox.Text != "Show zero balances" {
		t.Fatal("zero-balance visibility is not explicitly default-off", checkbox)
	}
	table, _ := findNode(page, "freeExchangeBalancesTable")
	for _, coin := range []string{"FUNDPOS", "UNIPOS", "UNKNOWN", "ABSENT", "DEBT"} {
		if _, ok := findNode(table.Children, "freeBalance/"+coin); !ok {
			t.Fatal("positive, debt or unreported asset was hidden", coin)
		}
	}
	for _, coin := range []string{"ZERO", "SCALEZERO"} {
		if _, ok := findNode(table.Children, "freeBalance/"+coin); ok {
			t.Fatal("known all-zero asset is shown by default", coin)
		}
	}
	a.event(webui.Event{ID: "field/freeShowZeroBalances", Value: "true"})
	table, _ = findNode(a.exchangePage(), "freeExchangeBalancesTable")
	if len(table.Children) != 8 {
		t.Fatal("Show zero balances did not restore all reported rows", table)
	}
	zero, _ := findNode(table.Children, "freeBalance/ZERO")
	if zero.Children[0].Kind == "button" && !zero.Children[0].Disabled {
		t.Fatal("showing a zero balance granted transfer selection")
	}
	a.event(webui.Event{ID: "field/freeShowZeroBalances", Value: "false"})
	table, _ = findNode(a.exchangePage(), "freeExchangeBalancesTable")
	if _, ok := findNode(table.Children, "freeBalance/ZERO"); ok {
		t.Fatal("zero-balance filtering did not return after unchecking")
	}
}

func TestTransferRowSupersedesOldCoinReadAndRefreshKeepsEditedDraft(t *testing.T) {
	a, ui, backend := transferNativeFixture(t, 2)
	seedTransferLedger(t, a, "FUND", map[string]string{"USDT": "1549.606", "BTC": "0.12345678"})
	backend.handler = func(_ uint64, method string, body, out any) error {
		fields := freeRequestFields(t, body)
		if method != "exchangeTransferOptions" || fields["fromAccountType"] != "FUND" {
			t.Error("selection requested unrelated authority", method, fields)
		}
		coin, _ := fields["coin"].(string)
		page := nativeTransferPage("FUND", coin)
		if coin == "BTC" {
			page.Coins[0].Available = "0.12345678"
		} else {
			page.Coins[0].Available = "1549.606"
		}
		return answer(out, page)
	}
	a.event(webui.Event{ID: "freeSelectTransfer/FUND/USDT"})
	a.startFreeTransferOptionsForCoin("FUND", true, "USDT")
	old := depositPollCallback(t, ui)
	a.event(webui.Event{ID: "freeSelectTransfer/FUND/BTC"})
	a.startFreeTransferOptionsForCoin("FUND", true, "BTC")
	current := depositPollCallback(t, ui)
	old()
	if a.fields["freeMoveAsset"] != "BTC" || a.fields["freeMoveAmount"] != "0.12345678" || !a.freeData().transferOptions["FUND"].checking {
		t.Fatal("superseded read replaced the chosen asset or cleared its progress")
	}
	current()
	a.event(webui.Event{ID: "field/freeMoveAmount", Value: "0.0123"})
	before := map[string]string{}
	for k, v := range a.fields {
		before[k] = v
	}
	seedTransferLedger(t, a, "FUND", map[string]string{"BTC": "0.1"})
	if table, _ := findNode(a.exchangePage(), "freeExchangeBalancesTable"); table.Value != "BTC" || !reflect.DeepEqual(before, a.fields) {
		t.Fatal("balance refresh changed selected row or typed amount", table.Value, a.fields)
	}
}

func TestTransferRowRejectsForeignPoolUnknownCoinAndStaleConnection(t *testing.T) {
	for _, scenario := range []string{"wrong-pool", "absent-coin", "zero", "invalid-name", "connection"} {
		t.Run(scenario, func(t *testing.T) {
			a, _, backend := transferNativeFixture(t, 2)
			seedTransferLedger(t, a, "FUND", map[string]string{"USDT": "1549.606", "ZERO": "0"})
			action := "freeSelectTransfer/FUND/USDT"
			switch scenario {
			case "wrong-pool":
				action = "freeSelectTransfer/UNIFIED/USDT"
			case "absent-coin":
				action = "freeSelectTransfer/FUND/FORGED"
			case "zero":
				action = "freeSelectTransfer/FUND/ZERO"
			case "invalid-name":
				action = "freeSelectTransfer/FUND/USDT/more"
			case "connection":
				a.freeData().inventory.connection.KeySuffix = "another-key"
			}
			backend.handler = func(_ uint64, method string, _, _ any) error {
				t.Error("forged row acquired backend authority", scenario, method)
				return fmt.Errorf("unexpected method %s", method)
			}
			a.event(webui.Event{ID: action})
			if a.fields["freeMoveAsset"] != "" || a.fields["freeMoveAmount"] != "" || len(a.freeData().operations) != 0 || a.busy {
				t.Fatal("forged or foreign row was adopted", scenario)
			}
		})
	}
}

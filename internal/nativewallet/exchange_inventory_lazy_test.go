package nativewallet

import (
	"encoding/json"
	"testing"
	"time"

	"localwallet/internal/webui"
)

func TestFreeInventoryLoadsNetworksOnlyAfterExplicitClick(t *testing.T) {
	for _, step := range []int{1, 5} {
		t.Run(string(rune('0'+step)), func(t *testing.T) {
			a, ui, backend := nativeInventoryFixture(t)
			a.wizard.viewStep = step
			reads := 0
			backend.handler = func(g uint64, method string, body, out any) error {
				reads++
				assertInventoryRead(t, g, method, body)
				fields := freeRequestFields(t, body)
				if (reads == 1 || reads == 3) && fields["ledgerOnly"] != true {
					t.Error("automatic balance observation requested network metadata", fields)
				}
				if reads == 2 && len(fields) != 1 {
					t.Error("explicit network load did not request the full catalogue", fields)
				}
				return answer(out, nativeInventoryPage("APT", "USDT"))
			}
			if _, loaded := findNode(a.exchangePage(), "freeExchangeInventoryTable"); loaded {
				t.Fatal("network table appeared before any request")
			}
			if load, found := findNode(a.exchangePage(), "freeLoadInventory"); !found || load.Disabled {
				t.Fatal("network catalogue has no enabled explicit load action", load)
			}
			if !a.nextFreeInventory() {
				t.Fatal("compact balance observation did not start")
			}
			ui.apply(t)
			if _, loaded := findNode(a.exchangePage(), "freeExchangeInventoryTable"); loaded || a.freeData().inventory.networksRequested {
				t.Fatal("automatic balances loaded or displayed the full network table")
			}
			if balances, found := findNode(a.exchangePage(), "freeExchangeBalancesTable"); !found || len(balances.Children) != 3 {
				t.Fatal("lazy networks removed the compact balance ledger", balances)
			}
			a.event(webui.Event{ID: "freeLoadInventory"})
			if _, loaded := findNode(a.exchangePage(), "freeExchangeInventoryTable"); loaded {
				t.Fatal("network table appeared before the explicit load finished")
			}
			ui.apply(t)
			if table, loaded := findNode(a.exchangePage(), "freeExchangeInventoryTable"); !loaded || len(table.Children) != 3 || reads != 2 || !a.freeData().inventory.networksLoaded {
				t.Fatal("explicit load did not fill and display the network table", table, reads)
			}
			var connection map[string]any
			if err := json.Unmarshal(a.exchange, &connection); err != nil {
				t.Fatal(err)
			}
			connection["keySuffix"] = "new-key"
			a.exchange, _ = json.Marshal(connection)
			a.freeData().inventory.checkedAt = time.Time{}
			if !a.nextFreeInventory() {
				t.Fatal("changed connection did not read fresh balances")
			}
			ui.apply(t)
			if _, loaded := findNode(a.exchangePage(), "freeExchangeInventoryTable"); loaded || a.freeData().inventory.networksRequested || reads != 3 {
				t.Fatal("network opt-in leaked to a different connection")
			}
			if a.busy || a.background || len(a.errorQueue) != 0 || len(a.freeData().operations) != 0 || backend.killed.Load() != 0 {
				t.Fatal("optional catalogue observation changed economic or session authority")
			}
		})
	}
}

func TestFreeInventoryBalanceRefreshDoesNotOptIntoNetworks(t *testing.T) {
	a, ui, backend := nativeInventoryFixture(t)
	backend.handler = func(g uint64, method string, body, out any) error {
		assertInventoryRead(t, g, method, body)
		if freeRequestFields(t, body)["ledgerOnly"] != true {
			t.Error("balance refresh silently loaded network metadata")
		}
		return answer(out, nativeInventoryPage("USDT"))
	}
	a.event(webui.Event{ID: "freeRefreshBalances"})
	ui.apply(t)
	if _, loaded := findNode(a.exchangePage(), "freeExchangeInventoryTable"); loaded || a.freeData().inventory.networksRequested {
		t.Fatal("balance refresh displayed the optional network table")
	}
}

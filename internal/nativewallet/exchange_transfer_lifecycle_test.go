package nativewallet

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/model"
	"localwallet/internal/webui"
)

func transferLedgerPage() freeInventoryPage {
	page := nativeInventoryPage("USDT")
	page.Rows[0].Funding = freeInventoryPool{State: "observed", WalletBalance: "1549.606"}
	page.Rows[0].Unified = freeInventoryPool{State: "observed", WalletBalance: "5.0940127"}
	return page
}

// Exercise the scheduler and actual observation callbacks: no fixture seeds
// transfer options, inventory, a selection pin or the amount field. An unrelated
// streaming wallet read may run concurrently; it must neither discard a current
// inventory callback nor erase the selected row's exact entered amount.
func TestTransferTickRefreshAndStreamingPreemptionPreserveSelectedLedgerDraft(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		for _, draft := range []string{"maximum", "edited", "cleared"} {
			t.Run(from+"/"+draft, func(t *testing.T) {
				key, field, action, step := transferSelectionFields(from)
				a, ui, backend := transferNativeFixture(t, step)
				a.lastStatus = time.Now()
				status := append(json.RawMessage(nil), a.exchange...)
				page := transferLedgerPage()
				var methods []string
				backend.handler = func(g uint64, method string, body, out any) error {
					methods = append(methods, method)
					switch method {
					case "exchangeStatus":
						return answer(out, status)
					case "exchangeInventory":
						assertInventoryRead(t, g, method, body)
						return answer(out, page)
					default:
						t.Error("automatic refresh or selection requested unrelated authority", method)
						return errors.New("unexpected transfer lifecycle request")
					}
				}
				a.tick() // Connection status, then the shared Funding/Unified ledger.
				ui.apply(t)
				a.tick()
				ui.apply(t)
				if !reflect.DeepEqual(methods, []string{"exchangeStatus", "exchangeInventory"}) {
					t.Fatal("transfer page scheduled a separate availability gate", methods)
				}
				a.event(webui.Event{ID: "freeSelectTransfer/" + from + "/USDT"})
				maximum := "1549.606"
				if from == "UNIFIED" {
					maximum = "5.0940127"
				}
				if a.fields[key] != "USDT" || a.fields[field] != maximum {
					t.Fatal("table click did not fill its exact source maximum", a.fields)
				}
				button, _ := findNode(a.exchangePage(), action)
				if button.Disabled || len(ui.queue) != 0 || len(a.freeData().operations) != 0 {
					t.Fatal("positive selected row waited for another read or submitted an action", button)
				}
				value := maximum
				if draft == "edited" {
					value = "1"
				} else if draft == "cleared" {
					value = ""
				}
				if draft != "maximum" {
					a.event(webui.Event{ID: "field/" + field, Value: value})
				}
				u := a.freeData()
				refreshedMaximum := "1400"
				if from == "FUND" {
					page.Rows[0].Funding.WalletBalance = refreshedMaximum
				} else {
					refreshedMaximum = "4"
					page.Rows[0].Unified.WalletBalance = refreshedMaximum
				}
				u.automatic.statusAt = time.Now().Add(-time.Minute)
				u.inventory.checkedAt = time.Now().Add(-2 * time.Minute)
				a.tick()
				ui.apply(t) // Automatic status must preserve the amount and selection.
				a.tick()
				inventory := depositPollCallback(t, ui)
				started, stopped := make(chan struct{}), make(chan struct{})
				a.core = &streamingBalanceBackend{testBackend: backend, stream: func(ctx context.Context, _ uint64, _ []string, _ func(model.BalanceBatchResult)) error {
					close(started)
					<-ctx.Done()
					close(stopped)
					return ctx.Err()
				}}
				a.balanceQueue = []string{a.state.Accounts[0].ID}
				a.nextBalance()
				select {
				case <-started:
				case <-time.After(3 * time.Second):
					t.Fatal("streaming wallet refresh did not start")
				}
				inventory() // Current exchange rows publish during wallet reads.
				choice, current := a.freeTransferSelected(key)
				if a.fields[field] != value || !a.freeTransferSelectionCurrent(from) || !current || choice.Available != refreshedMaximum || !a.background || u.inventory.checkedAt.IsZero() {
					t.Fatal("concurrent wallet read discarded current exchange balances or erased the draft", a.fields, choice)
				}
				a.stopBalanceRefresh(false)
				<-stopped
				ui.apply(t)
				button, _ = findNode(a.exchangePage(), action)
				input, _ := findNode(a.exchangePage(), "field/"+field)
				if a.fields[key] != "USDT" || a.fields[field] != value || input.Value != value || button.Disabled != (draft != "edited") || strings.Contains(input.Error, "Waiting") {
					t.Fatal("real automatic refresh cleared/overwrote the draft or left an affordable move waiting", a.fields, button, input)
				}
				if !reflect.DeepEqual(methods, []string{"exchangeStatus", "exchangeInventory", "exchangeStatus", "exchangeInventory"}) || len(u.operations) != 0 || a.busy || a.background || backend.killed.Load() != 0 || a.nextFreeInventory() {
					t.Fatal("read lifecycle acquired economic or session authority", methods)
				}
			})
		}
	}
}

func TestTransferRealInventoryRefreshNeverOverwritesMaximumAndOnlyCapsItsOwnPool(t *testing.T) {
	for _, update := range []string{"higher", "lower", "zero", "unknown", "error", "another-page"} {
		t.Run(update, func(t *testing.T) {
			a, ui, backend := transferNativeFixture(t, 2)
			page := transferLedgerPage()
			readError := false
			backend.handler = func(g uint64, method string, body, out any) error {
				assertInventoryRead(t, g, method, body)
				if readError {
					return errors.New("public observation unavailable")
				}
				return answer(out, page)
			}
			a.nextFreeInventory()
			ui.apply(t)
			a.event(webui.Event{ID: "freeSelectTransfer/FUND/USDT"})
			switch update {
			case "higher":
				page.Rows[0].Funding.WalletBalance = "9999"
			case "lower":
				page.Rows[0].Funding.WalletBalance = "100"
			case "zero":
				page.Rows[0].Funding.WalletBalance = "0"
			case "unknown":
				page.Rows[0].Funding = freeInventoryPool{State: "unknown"}
			case "error":
				readError = true
			case "another-page":
				page = nativeInventoryPage("OTHER")
			}
			a.freeData().inventory.checkedAt = time.Now().Add(-2 * time.Minute)
			a.nextFreeInventory()
			ui.apply(t)
			button, _ := findNode(a.exchangePage(), "freeMove")
			if a.fields["freeMoveAmount"] != "1549.606" || a.fields["freeMoveAsset"] != "USDT" || button.Disabled != (update == "lower" || update == "zero" || update == "unknown") || len(a.freeData().operations) != 0 {
				t.Fatal("inventory update rewrote its draft, used Unified funds, or left a separate read gate", update, a.fields, button)
			}
		})
	}
}

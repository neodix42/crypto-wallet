package nativewallet

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRecentSwapsTableFormatsAmountsDirectionsTimesAndCapsRows(t *testing.T) {
	a, _, _, _, _ := freeNativeFixture(t)
	a.wizard.viewStep = 3
	r := a.freeRecentSwapsData()
	r.connection, _, _ = a.freeTrackingStatus()
	r.generation = a.core.Generation()
	r.history = &freeSwapHistory{Provider: "bybit", Rows: []freeSwapHistoryRow{}}
	for index := 0; index < 12; index++ {
		r.history.Rows = append(r.history.Rows, freeSwapHistoryRow{OrderID: fmt.Sprint(index), Symbol: "APTUSDT", BaseCoin: "APT", QuoteCoin: "USDT", Side: "Buy", Price: "4.050000036855", Amount: "1.23456789", Value: "5", Time: "2026-11-04T01:02:03Z"})
	}
	r.history.Rows[1].Side = "Sell"
	r.history.Rows[2].Symbol, r.history.Rows[2].BaseCoin, r.history.Rows[2].QuoteCoin = "ETHBTC", "", ""
	nodes := a.freeRecentSwapNodes(false)
	table, found := findNode(nodes, "freeRecentSwapsTable")
	text := viewText(table)
	if !found || len(table.Children) != 11 || !strings.Contains(text, "4.050000036855 USDT/APT") || !strings.Contains(text, "1.23456789 APT · 5 USDT") || !strings.Contains(text, "2026-11-04 01:02:03") || !strings.Contains(text, "Sell") || !strings.Contains(text, "4.050000036855 quote units per base unit") || !strings.Contains(text, "1.23456789 base units · 5 quote units") {
		t.Fatal("recent swaps lost exact units, values, direction, time or ten-row limit", text)
	}
	page := a.exchangePage()
	if _, found := findNode(page, "freeRecentSwapsTable"); !found {
		t.Fatal("swap step omitted its recent swaps table")
	}
	a.wizard.viewStep = 1
	if _, found := findNode(a.exchangePage(), "freeRecentSwapsTable"); found {
		t.Fatal("recent swaps leaked into another step")
	}
}

func TestRecentSwapsBackgroundReadsRejectStaleAndCancelledResults(t *testing.T) {
	for _, scenario := range []string{"current", "stale", "cancelled", "unavailable", "background"} {
		t.Run(scenario, func(t *testing.T) {
			a, ui, backend, _, _ := freeNativeFixture(t)
			a.wizard.viewStep = 3
			a.freeData()
			before := a.lastActivity
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeRecentSwaps" {
					t.Error("swap history acquired economic authority", method)
					return errors.New("unexpected method")
				}
				if scenario == "unavailable" {
					return errors.New("synthetic provider unavailable")
				}
				return answer(out, freeSwapHistory{Provider: "bybit", Rows: []freeSwapHistoryRow{{OrderID: "public-swap", Symbol: "APTUSDT", Side: "Buy"}}})
			}
			if !a.nextFreeRecentSwaps(false) || a.busy || !a.lastActivity.Equal(before) || a.nextFreeRecentSwaps(false) {
				t.Fatal("recent swap read blocked the UI or duplicated its request")
			}
			if scenario == "stale" {
				a.exchangeRevision++
			} else if scenario == "cancelled" {
				a.stopFreeObservationReads()
			} else if scenario == "background" {
				a.background = true
			}
			ui.apply(t)
			r := a.freeRecentSwapsData()
			if scenario == "stale" || scenario == "cancelled" {
				if r.history != nil {
					t.Fatal("stale/cancelled history was adopted")
				}
			} else if r.history == nil || scenario == "current" && len(r.history.Rows) != 1 || scenario == "unavailable" && r.history.ReadError == "" {
				t.Fatal("recent swap read lost its safe result", r.history)
			}
			if a.busy || !a.lastActivity.Equal(before) || len(a.freeData().operations) != 0 {
				t.Fatal("history read changed activity or original operations")
			}
		})
	}
}

func TestRecentSwapsUnloadedDisconnectedAndEmptyRemainDistinct(t *testing.T) {
	a, _, _, _, _ := freeNativeFixture(t)
	a.wizard.viewStep = 3
	if text := viewText(a.freeRecentSwapNodes(false)); strings.Contains(text, "Reading recent") || !strings.Contains(text, "not been loaded") {
		t.Fatal("unloaded history claimed a running read", text)
	}
	r := a.freeRecentSwapsData()
	r.checking = true
	if !strings.Contains(viewText(a.freeRecentSwapNodes(false)), "Reading recent swaps") {
		t.Fatal("active read omitted loading state")
	}
	r.checking = false
	r.connection, _, _ = a.freeTrackingStatus()
	r.generation = a.core.Generation()
	r.history = &freeSwapHistory{Rows: []freeSwapHistoryRow{}, ObservedAt: time.Now().UTC().Format(time.RFC3339)}
	if !strings.Contains(viewText(a.freeRecentSwapNodes(false)), "No executed swaps") {
		t.Fatal("verified empty history omitted empty state")
	}
	a.exchange, _ = json.Marshal(map[string]any{"provider": "bybit", "connected": false})
	if text := viewText(a.freeRecentSwapNodes(false)); !strings.Contains(text, "Connect Bybit") || strings.Contains(text, "Reading recent") || a.nextFreeRecentSwaps(false) {
		t.Fatal("disconnected history claimed a running read", text)
	}
}

package nativewallet

import (
	"encoding/json"
	"testing"
)

func TestDeleteUnavailableHistoricalSwapRetainsCompatibleOriginalWithoutExchangePermissions(t *testing.T) {
	capture := automaticHistoricalSavedWire(t)
	a, ui, backend, _, _, _ := automaticCrossNetworkFixture(t)
	a.state.Accounts, a.networks = capture.Accounts, capture.Networks
	a.exchange, _ = json.Marshal(automaticNavigationStatus(a, false))
	current, historical := capture.Result.Swaps[0], capture.Result.Swaps[1]
	deletes := 0
	backend.handler = func(_ uint64, method string, body, out any) error {
		switch method {
		case "exchangeAutomaticSwapList":
			return json.Unmarshal(capture.Wire, out)
		case "exchangeAutomaticSwapDelete":
			deletes++
			if fields := freeRequestFields(t, body); len(fields) != 1 || fields["id"] != historical.ID {
				t.Error("archive changed the selected historical identity", fields)
			}
			return answer(out, map[string]any{"id": historical.ID, "workflowId": historical.ID, "deleted": true})
		default:
			t.Error("read-only tracking deletion gained exchange/economic authority", method)
			return nil
		}
	}
	if !a.startAutomaticSwapSavedRead(false) {
		t.Fatal("saved list did not start")
	}
	ui.apply(t)
	r := a.autoSwap
	if len(r.saved.swaps) != 1 || len(r.saved.unavailableSwaps) != 1 || r.saved.unavailable != 1 {
		t.Fatal("historical row was not retained separately")
	}
	for _, id := range []string{"autoSwapOpen/" + historical.ID, "autoSwapResume/" + historical.ID} {
		if _, found := findNode(a.exchangePage(), id); found {
			t.Fatal("unavailable record gained an executable action", id)
		}
	}
	remove, found := findNode(a.exchangePage(), "autoSwapDelete/"+historical.ID)
	if !found || remove.Disabled {
		t.Fatal("owned historical pending row lacks read-only Delete without a connection")
	}
	a.bybitAutomaticSwapAction(remove.ID)
	ui.apply(t)
	if deletes != 1 || len(r.saved.swaps) != 1 || r.saved.swaps[0].ID != current.ID || r.saved.swaps[0].Steps[0].OperationID != current.Steps[0].OperationID || len(r.saved.unavailableSwaps) != 0 || r.saved.unavailable != 0 || r.saved.reason != "" || r.result != nil || r.driving {
		t.Fatal("deleting historical tracking changed a compatible original or retained its unavailable count")
	}
	a.bybitAutomaticSwapAction(remove.ID)
	if deletes != 1 || a.busy {
		t.Fatal("stale historical Delete was dispatched again")
	}
}

func TestDeleteUnavailableSwapCannotAdmitForgedForeignDescriptors(t *testing.T) {
	for _, mutation := range []string{"foreign address", "unknown wallet", "wrong network", "malformed metadata"} {
		t.Run(mutation, func(t *testing.T) {
			capture := automaticHistoricalSavedWire(t)
			a, ui, backend, _, _, _ := automaticCrossNetworkFixture(t)
			a.state.Accounts, a.networks = capture.Accounts, capture.Networks
			historical := capture.Result.Swaps[1]
			switch mutation {
			case "foreign address":
				historical.ReturnAddress = "foreign-address"
			case "unknown wallet":
				historical.SourceAccountID = "foreign-wallet"
			case "wrong network":
				historical.WithdrawalNetwork = "ethereum-mainnet"
			case "malformed metadata":
				historical.QuotePrice = "NaN"
			}
			a.autoSwap.saved.unavailableSwaps = []bybitAutomaticSwapResult{historical}
			a.autoSwap.saved.updateUnavailableReason()
			backend.handler = func(_ uint64, method string, _, _ any) error {
				t.Error("forged historical descriptor reached backend", method)
				return nil
			}
			if _, found := findNode(a.exchangePage(), "autoSwapDelete/"+historical.ID); found {
				t.Fatal("forged historical descriptor gained a Delete action")
			}
			a.bybitAutomaticSwapAction("autoSwapDelete/" + historical.ID)
			if a.busy {
				ui.apply(t)
				t.Fatal("forged deletion started foreground work")
			}
			if a.autoSwap.result != nil || a.autoSwap.driving || len(a.autoSwap.saved.unavailableSwaps) != 1 {
				t.Fatal("forged descriptor changed local tracking or authority")
			}
		})
	}
}

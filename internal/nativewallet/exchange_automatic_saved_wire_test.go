package nativewallet

import (
	"encoding/json"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/model"
)

type automaticSavedWireFixture struct {
	Accounts []model.Account
	Networks []model.Network
	Wire     json.RawMessage `json:"-"`
	Result   struct {
		Swaps    []bybitAutomaticSwapResult
		Deposits []automaticSwapOriginalDeposit
	}
}

func automaticHistoricalSavedWire(t *testing.T) automaticSavedWireFixture {
	t.Helper()
	raw, err := os.ReadFile("testdata/automatic_saved_stage_three.json")
	if err != nil {
		t.Fatal(err)
	}
	var capture automaticSavedWireFixture
	if err = json.Unmarshal(raw, &capture); err != nil {
		t.Fatal(err)
	}
	var envelope struct{ Result json.RawMessage }
	if err = json.Unmarshal(raw, &envelope); err != nil {
		t.Fatal(err)
	}
	capture.Wire = envelope.Result
	return capture
}

func TestAutomaticSavedStageThreeWireKeepsCompatibleWorkflowAndIsolatesHistoricalAsset(t *testing.T) {
	capture := automaticHistoricalSavedWire(t)
	a, ui, backend, _, _, _ := automaticCrossNetworkFixture(t)
	a.state.Accounts, a.networks = capture.Accounts, capture.Networks
	current, historical := capture.Result.Swaps[0], capture.Result.Swaps[1]
	if a.validSavedAutomaticSwap(historical) || !a.validSavedAutomaticSwap(current) {
		t.Fatal("fixture does not distinguish current USDT→APT from historical TON→USDT")
	}
	methods := []string{}
	backend.handler = func(_ uint64, method string, body, out any) error {
		methods = append(methods, method)
		if method == "exchangeAutomaticSwapList" {
			// Preserve the actual lower-camel production wire rather than
			// serializing the receiver's own DTO back to itself.
			return json.Unmarshal(capture.Wire, out)
		}
		if method != "exchangeAutomaticSwapStatus" || freeRequestFields(t, body)["id"] != current.ID {
			t.Error("historical row gained opening, approval or execution authority", method, body)
		}
		return answer(out, current)
	}
	if !a.startAutomaticSwapSavedRead(false) {
		t.Fatal("saved list did not start")
	}
	ui.apply(t)
	r := a.autoSwap
	if len(r.saved.swaps) != 1 || r.saved.swaps[0].ID != current.ID || r.saved.unavailable != 1 || !strings.Contains(r.saved.reason, "1 saved automatic swap is unavailable") || strings.Contains(r.saved.reason, "malformed") || r.driving || r.result != nil {
		t.Fatal("historical registry mismatch hid the compatible original or restored authority", r.saved.reason)
	}
	if _, visible := findNode(a.exchangePage(), "autoSwapOpen/"+historical.ID); visible {
		t.Fatal("unavailable historical row can be opened")
	}
	a.openSavedAutomaticSwap(historical.ID)
	if len(methods) != 1 || r.result != nil {
		t.Fatal("unavailable row issued a backend request")
	}
	a.openSavedAutomaticSwap(current.ID)
	ui.apply(t)
	if len(methods) != 2 || r.result == nil || r.result.Stage != 3 || r.result.Progress != 2 || r.result.Steps[0].OperationID != current.Steps[0].OperationID || r.result.Steps[1].OperationID != current.Steps[1].OperationID || len(r.result.BalanceChecks) != 2 || r.driving {
		t.Fatal("compatible original lost completed IDs, balance checks or required explicit Resume")
	}
}

func TestAutomaticSavedHistoricalMissingWalletsStayUnavailableWithoutAuthority(t *testing.T) {
	capture := automaticHistoricalSavedWire(t)
	a, ui, backend, _, _, _ := automaticCrossNetworkFixture(t)
	a.state.Accounts, a.networks = nil, capture.Networks
	calls := 0
	backend.handler = func(_ uint64, method string, _, out any) error {
		calls++
		if method != "exchangeAutomaticSwapList" {
			t.Error("missing wallet gained a backend action", method)
		}
		return json.Unmarshal(capture.Wire, out)
	}
	if !a.startAutomaticSwapSavedRead(false) {
		t.Fatal("saved list did not start")
	}
	ui.apply(t)
	if len(a.autoSwap.saved.swaps) != 0 || a.autoSwap.saved.unavailable != 2 || !strings.Contains(a.autoSwap.saved.reason, "2 saved automatic swaps are unavailable") {
		t.Fatal("locally missing wallets corrupted the batch or admitted foreign identities", a.autoSwap.saved.reason)
	}
	for _, record := range capture.Result.Swaps {
		a.openSavedAutomaticSwap(record.ID)
	}
	if calls != 1 || a.autoSwap.result != nil || a.autoSwap.driving {
		t.Fatal("missing wallet was opened or resumed")
	}
}

func TestAutomaticSavedHistoricalIsolationStillRejectsMalformedOrDuplicateBatch(t *testing.T) {
	for _, scenario := range []string{"duplicate unavailable", "duplicate deposit", "foreign destination", "invalid steps", "invalid balances", "oversized batch"} {
		t.Run(scenario, func(t *testing.T) {
			capture := automaticHistoricalSavedWire(t)
			switch scenario {
			case "duplicate unavailable":
				capture.Result.Swaps = append(capture.Result.Swaps, capture.Result.Swaps[1])
			case "duplicate deposit":
				current := capture.Result.Swaps[0]
				capture.Result.Deposits = []automaticSwapOriginalDeposit{{ID: capture.Result.Swaps[1].ID, SourceAccountID: current.SourceAccountID, SourceAssetID: current.SourceAssetID, Amount: "100", SourceCoin: "USDT"}}
			case "foreign destination":
				capture.Result.Swaps[1].ReturnAddress = "foreign-address"
			case "invalid steps":
				capture.Result.Swaps[1].Steps = nil
			case "invalid balances":
				capture.Result.Swaps[1].BalanceChecks = capture.Result.Swaps[0].BalanceChecks
				capture.Result.Swaps[1].BalanceChecks[0].State = "INVENTED"
			case "oversized batch":
				for len(capture.Result.Swaps) <= 100 {
					capture.Result.Swaps = append(capture.Result.Swaps, capture.Result.Swaps[1])
				}
			}
			a, ui, backend, _, _, _ := automaticCrossNetworkFixture(t)
			a.state.Accounts, a.networks = capture.Accounts, capture.Networks
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeAutomaticSwapList" {
					t.Error("malformed saved batch gained authority", method)
				}
				return answer(out, capture.Result)
			}
			if !a.startAutomaticSwapSavedRead(false) {
				t.Fatal("saved list did not start")
			}
			ui.apply(t)
			if len(a.autoSwap.saved.swaps) != 0 || a.autoSwap.saved.unavailable != 0 || !strings.Contains(a.autoSwap.saved.reason, "malformed") || a.autoSwap.driving {
				t.Fatal("malformed/duplicate records were reclassified as locally unavailable", a.autoSwap.saved.reason)
			}
		})
	}
}

func TestAutomaticSavedReadCancellationReleasesSlotBeforeOldCallback(t *testing.T) {
	for _, completion := range []string{"old-first", "new-first"} {
		t.Run(completion, func(t *testing.T) {
			capture := automaticHistoricalSavedWire(t)
			a, ui, backend, _, _, _ := automaticCrossNetworkFixture(t)
			a.state.Accounts, a.networks = capture.Accounts, capture.Networks
			r := &a.autoSwap.saved
			r.checked = time.Now() // Cancelling a manual refresh must allow an immediate automatic replacement.
			ready := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			var releaseOnce [2]sync.Once
			for index := range release {
				index := index
				t.Cleanup(func() { releaseOnce[index].Do(func() { close(release[index]) }) })
			}
			var reads atomic.Int32
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeAutomaticSwapList" {
					t.Error("saved read cancellation gained unrelated authority", method)
					return nil
				}
				index := int(reads.Add(1)) - 1
				if index >= len(ready) {
					t.Error("saved read duplicated unexpectedly")
					return nil
				}
				close(ready[index])
				// Deliberately ignore cancellation until after the next read starts.
				<-release[index]
				var result struct {
					Swaps    []bybitAutomaticSwapResult
					Deposits []automaticSwapOriginalDeposit
				}
				if err := json.Unmarshal(capture.Wire, &result); err != nil {
					return err
				}
				result.Swaps[0].Message = []string{"stale-old-read", "fresh-replacement-read"}[index]
				return answer(out, result)
			}
			if !a.startAutomaticSwapSavedRead(true) {
				t.Fatal("manual saved refresh did not start")
			}
			waitAutomaticRequest(t, ready[0])
			serial := r.serial
			a.stopFreeObservationReads()
			if r.loading || r.serial == serial || !r.checked.IsZero() {
				t.Fatal("cancellation retained the saved read slot or its freshness")
			}
			if !a.startAutomaticSwapSavedRead(false) {
				t.Fatal("cancelled old callback blocked an immediate saved-list replacement")
			}
			waitAutomaticRequest(t, ready[1])
			order := []int{0, 1}
			if completion == "new-first" {
				order = []int{1, 0}
			}
			for position, index := range order {
				releaseOnce[index].Do(func() { close(release[index]) })
				ui.apply(t)
				if position == 0 && index == 0 && (!r.loading || len(r.swaps) != 0) {
					t.Fatal("old callback cleared or overwrote the replacement read")
				}
			}
			if reads.Load() != 2 || r.loading || len(r.swaps) != 1 || r.swaps[0].Message != "fresh-replacement-read" || r.unavailable != 1 || a.autoSwap.result != nil || a.autoSwap.driving || backend.killed.Load() != 0 || len(a.errorQueue) != 0 {
				t.Fatal("late cancellation displaced fresh saved state or changed session/flow authority")
			}
		})
	}
}

func TestAutomaticSavedReadCancellationPreservesRunningFlowControls(t *testing.T) {
	a, _, _, _, _, original := automaticCrossNetworkFixture(t)
	original.State, original.Stage, original.Progress = "WAITING", 3, 2
	r := a.autoSwap
	r.result, r.driving, r.checking = &original, true, true
	r.saved.loading = true
	r.saved.checked = time.Now()
	a.stopFreeObservationReads()
	if r.result != &original || r.result.State != "WAITING" || r.result.Stage != 3 || r.result.Progress != 2 || !r.driving || !r.checking || r.saved.loading {
		t.Fatal("cancelling a saved-list observation altered an active original flow")
	}
}

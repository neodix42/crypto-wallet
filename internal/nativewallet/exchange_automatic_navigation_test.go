package nativewallet

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

// These navigation fixtures exercise public controller reads only. No backend
// method in these tests may prepare, approve, sign or submit an operation.
func automaticNavigationFixture(t *testing.T) (*App, *testFrontend, *testBackend) {
	t.Helper()
	a, ui, backend, _, target, _ := automaticCrossNetworkFixture(t)
	a.exchange, _ = json.Marshal(automaticNavigationStatus(a, true))
	a.autoSwap.connection, _, _ = a.freeTrackingStatus()
	seedAutomaticDestination(t, a, target, "APT", "APT")
	a.autoSwap.saved.checked = time.Now()
	// A valid hidden manual Deposit page must never be read by Automatic Swap.
	manualSource := ethAccount(t, a)
	a.wizard.viewStep = 1
	a.fields["freeAccount"], a.fields["freeAsset"] = manualSource.ID, manualSource.Network+":native"
	a.fields["freeDepositAmount"] = "0.25"
	return a, ui, backend
}

func automaticNavigationStatus(a *App, connected bool) map[string]any {
	return map[string]any{"provider": "bybit", "configured": true, "connected": connected, "endpoint": a.exchangeEndpoint(), "keySuffix": "TEST"}
}

func automaticNavigationDraft(a *App) map[string]string {
	fields := make(map[string]string)
	for _, key := range []string{"autoSwapAccount", "autoSwapSourceAsset", "autoSwapTargetAsset", "autoSwapMarket", "autoSwapSide", "autoSwapAmount", "autoSwapSlippage", "autoSwapWithdrawalNetwork", "autoSwapDestination", "freeAccount", "freeAsset", "freeDepositAmount"} {
		fields[key] = a.fields[key]
	}
	return fields
}

func assertAutomaticNavigationControls(t *testing.T, a *App, disabled bool) {
	t.Helper()
	for _, id := range []string{"field/autoSwapWithdrawalNetwork", "field/autoSwapDestination", "autoSwapRefreshWithdrawal"} {
		control, found := findNode(a.exchangePage(), id)
		if !found || control.Disabled != disabled {
			t.Fatalf("withdrawal control %s disabled=%v, want %v (found=%v)", id, control.Disabled, disabled, found)
		}
	}
}

func TestBybitAutomaticNavigationRestoresWithdrawalControlsThroughFreshReadOnlyStatus(t *testing.T) {
	a, ui, backend := automaticNavigationFixture(t)
	draft := automaticNavigationDraft(a)
	page, address := *a.autoSwap.withdrawal.page, *a.autoSwap.withdrawal.address
	a.autoSwap.withdrawal.at = time.Now().Add(-time.Minute)
	a.autoSwap.withdrawal.addressAt = time.Now().Add(-time.Minute)
	var calls []string
	backend.handler = func(generation uint64, method string, body, out any) error {
		calls = append(calls, method)
		if generation != 1 {
			t.Error("navigation read changed the unlocked session")
		}
		switch method {
		case "exchangeSettings":
			return answer(out, automaticNavigationStatus(a, false))
		case "exchangeStatus":
			return answer(out, automaticNavigationStatus(a, true))
		case "exchangeWithdrawOptions":
			fields := freeRequestFields(t, body)
			if fields["coin"] != "APT" || fields["sourceAccountId"] != draft["autoSwapAccount"] || fields["existingFunds"] != true || fields["coinBased"] != true {
				t.Error("navigation changed the automatic withdrawal identity", fields)
			}
			return answer(out, page)
		case "exchangeWithdrawalAddressStatus":
			fields := freeRequestFields(t, body)
			if fields["accountId"] != page.Destinations[0].AccountID || fields["assetId"] != page.Destinations[0].AssetID {
				t.Error("navigation checked a different owned withdrawal wallet", fields)
			}
			return answer(out, address)
		default:
			t.Errorf("automatic navigation requested unrelated or economic authority: %s", method)
			return fmt.Errorf("unexpected method %s", method)
		}
	}
	a.event(webui.Event{ID: "tab", Value: "group/0"})
	a.event(webui.Event{ID: "tab", Value: "exchange"})
	ui.apply(t)
	connection, _, valid := a.freeTrackingStatus()
	if !valid || !connection.Configured || connection.Connected {
		t.Fatal("local saved settings were promoted to a verified connection")
	}
	assertAutomaticNavigationControls(t, a, true)
	activity := a.lastActivity
	// Use the real screen scheduler: it must recover connection verification
	// before reading the selected received-asset route and exact address.
	for range 3 {
		a.tick()
		ui.apply(t)
	}
	if want := []string{"exchangeSettings", "exchangeStatus", "exchangeWithdrawOptions", "exchangeWithdrawalAddressStatus"}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("navigation read sequence=%v, want %v", calls, want)
	}
	assertAutomaticNavigationControls(t, a, false)
	destination, selected := a.automaticSwapDestination()
	if !selected || !a.automaticWithdrawalEligible(destination) || !reflect.DeepEqual(automaticNavigationDraft(a), draft) {
		t.Fatal("fresh observations did not restore the same selected withdrawal draft")
	}
	if a.busy || a.background || a.autoSwap.driving || a.autoSwap.result != nil || !a.lastActivity.Equal(activity) || ui.cancels.Load() != 0 || backend.killed.Load() != 0 || len(a.errorQueue) != 0 {
		t.Fatal("navigation observations changed workflow authority, session lifetime or foreground work")
	}
}

func TestBybitAutomaticNavigationFailedStatusStaysDisconnectedAndRetriesReadOnly(t *testing.T) {
	a, ui, backend := automaticNavigationFixture(t)
	draft := automaticNavigationDraft(a)
	var statusCalls atomic.Int32
	backend.handler = func(_ uint64, method string, _, out any) error {
		switch method {
		case "exchangeSettings":
			return answer(out, automaticNavigationStatus(a, false))
		case "exchangeStatus":
			if statusCalls.Add(1) == 1 {
				return ipc.NewRequestError("EXCHANGE_READ_KEY__BYBIT_10002")
			}
			return answer(out, automaticNavigationStatus(a, true))
		default:
			t.Errorf("status recovery read a hidden deposit or requested authority: %s", method)
			return fmt.Errorf("unexpected method %s", method)
		}
	}
	a.event(webui.Event{ID: "tab", Value: "group/0"})
	a.event(webui.Event{ID: "tab", Value: "exchange"})
	ui.apply(t)
	a.tick()
	ui.apply(t)
	connection, _, _ := a.freeTrackingStatus()
	if connection.Connected || !connection.Configured || !a.freeData().automatic.statusFailed || a.freeData().automatic.statusReason == "" {
		t.Fatal("failed verification lost saved configuration or granted a connection")
	}
	assertAutomaticNavigationControls(t, a, true)
	a.tick()
	if statusCalls.Load() != 1 || a.freeData().automatic.checking {
		t.Fatal("failed status ignored its bounded retry delay")
	}
	a.freeData().automatic.statusAt = time.Now().Add(-6 * time.Second)
	a.tick()
	ui.apply(t)
	connection, _, _ = a.freeTrackingStatus()
	if statusCalls.Load() != 2 || !connection.Connected || a.freeData().automatic.statusFailed || !reflect.DeepEqual(automaticNavigationDraft(a), draft) || a.view().ErrorNotice != nil {
		t.Fatal("read-only status retry failed or changed the user's draft")
	}
}

func TestBybitAutomaticNavigationReleasesCancelledWithdrawalReadsBeforeOldCallbacks(t *testing.T) {
	for _, kind := range []string{"routes", "address"} {
		for _, completion := range []string{"old-first", "new-first"} {
			t.Run(kind+"/"+completion, func(t *testing.T) {
				a, ui, backend := automaticNavigationFixture(t)
				r := a.autoSwap.withdrawal
				page, address := *r.page, *r.address
				if kind == "routes" {
					r.page, r.at = nil, time.Time{}
				} else {
					r.address, r.addressAt = nil, time.Time{}
				}
				ready := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
				release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
				var releaseOnce [2]sync.Once
				for index := range release {
					index := index
					t.Cleanup(func() { releaseOnce[index].Do(func() { close(release[index]) }) })
				}
				var reads atomic.Int32
				backend.handler = func(_ uint64, method string, _, out any) error {
					switch method {
					case "exchangeSettings":
						return answer(out, automaticNavigationStatus(a, false))
					case "exchangeStatus":
						return answer(out, automaticNavigationStatus(a, true))
					}
					wantMethod := "exchangeWithdrawOptions"
					if kind == "address" {
						wantMethod = "exchangeWithdrawalAddressStatus"
					}
					if method != wantMethod {
						t.Errorf("replacement observation acquired another method: %s", method)
						return fmt.Errorf("unexpected method %s", method)
					}
					index := int(reads.Add(1)) - 1
					if index >= len(ready) {
						t.Error("duplicate withdrawal observation started")
						return fmt.Errorf("duplicate observation")
					}
					close(ready[index])
					// Deliberately ignore cancellation: transport completion may
					// arrive after a replacement read has acquired the same slot.
					<-release[index]
					if kind == "routes" {
						result := page
						result.FundingAvailable = []string{"17", "23"}[index]
						return answer(out, result)
					}
					result := address
					result.Reason = []string{"stale-old-address", "fresh-replacement-address"}[index]
					return answer(out, result)
				}
				if !a.nextBybitAutomaticWithdrawal() {
					t.Fatal("initial withdrawal observation did not start")
				}
				waitAutomaticRequest(t, ready[0])
				oldContext := r.ctx
				if kind == "address" {
					oldContext = r.addressCtx
				}
				a.event(webui.Event{ID: "tab", Value: "group/0"})
				if oldContext.Err() == nil {
					t.Fatal("leaving Exchange did not cancel its observation context")
				}
				a.event(webui.Event{ID: "tab", Value: "exchange"})
				ui.apply(t)
				a.tick()
				ui.apply(t)
				if a.autoSwap.withdrawal != r || !a.nextBybitAutomaticWithdrawal() {
					t.Fatal("cancelled backend completion blocked an immediate replacement read")
				}
				waitAutomaticRequest(t, ready[1])
				order := []int{0, 1}
				if completion == "new-first" {
					order = []int{1, 0}
				}
				for position, index := range order {
					releaseOnce[index].Do(func() { close(release[index]) })
					ui.apply(t)
					if position == 0 && index == 0 {
						if kind == "routes" && (!r.loading || r.page != nil || r.ctx.Err() != nil) || kind == "address" && (!r.addressLoading || r.address != nil || r.addressCtx.Err() != nil) {
							t.Fatal("stale callback cleared or overwrote the replacement observation")
						}
					}
				}
				if reads.Load() != 2 || r.loading || r.addressLoading || kind == "routes" && (r.page == nil || r.page.FundingAvailable != "23") || kind == "address" && (r.address == nil || r.address.Reason != "fresh-replacement-address") {
					t.Fatal("late cancelled completion displaced the fresh withdrawal observation")
				}
			})
		}
	}
}

func TestBybitAutomaticNavigationPreservesActiveOriginalDestinationLocks(t *testing.T) {
	for _, state := range []string{"RUNNING", "WAITING", "starting", "uncertain"} {
		t.Run(state, func(t *testing.T) {
			a, ui, backend, _, target, original := automaticCrossNetworkFixture(t)
			r := a.autoSwap
			if state == "RUNNING" || state == "WAITING" {
				original.State = state
			}
			r.result, r.driving, r.starting, r.uncertain = &original, true, state == "starting", state == "uncertain"
			draft, serialized := automaticNavigationDraft(a), viewText(original)
			backend.handler = func(_ uint64, method string, _, out any) error {
				if method != "exchangeSettings" {
					t.Errorf("active destination navigation requested new authority: %s", method)
					return fmt.Errorf("unexpected method %s", method)
				}
				return answer(out, automaticNavigationStatus(a, false))
			}
			a.event(webui.Event{ID: "tab", Value: "group/0"})
			a.event(webui.Event{ID: "tab", Value: "exchange"})
			ui.apply(t)
			a.event(webui.Event{ID: "field/autoSwapWithdrawalNetwork", Value: "another-network"})
			a.event(webui.Event{ID: "field/autoSwapDestination", Value: "another-wallet"})
			a.event(webui.Event{ID: "autoSwapRefreshWithdrawal"})
			if a.autoSwap != r || r.result != &original || viewText(*r.result) != serialized || !r.driving || r.starting != (state == "starting") || r.uncertain != (state == "uncertain") || !automaticSwapActive(r) || !reflect.DeepEqual(automaticNavigationDraft(a), draft) || a.nextBybitAutomaticWithdrawal() {
				t.Fatal("navigation released an active original workflow or its immutable destination")
			}
			for _, id := range []string{"field/autoSwapWithdrawalNetwork", "field/autoSwapDestination"} {
				control, found := findNode(a.exchangePage(), id)
				if !found || !control.Disabled {
					t.Fatal("active original destination selector became editable", id)
				}
			}
			if refresh, found := findNode(a.exchangePage(), "autoSwapRefreshWithdrawal"); found && !refresh.Disabled {
				t.Fatal("active original destination acquired an enabled route refresh")
			}
			if address, found := findNode(a.exchangePage(), "autoSwapReturnAddress"); !found || address.Value != target.Address {
				t.Fatal("navigation hid the exact approved original withdrawal address")
			}
		})
	}
}

func TestBybitAutomaticNavigationRetriesCancelledPendingStatusImmediately(t *testing.T) {
	a, ui, backend := automaticNavigationFixture(t)
	ready := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	release := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
	var releaseOnce [2]sync.Once
	for index := range release {
		index := index
		t.Cleanup(func() { releaseOnce[index].Do(func() { close(release[index]) }) })
	}
	var reads atomic.Int32
	backend.handler = func(_ uint64, method string, _, out any) error {
		if method == "exchangeSettings" {
			// Keep the same tuple to isolate cancellation from scope changes.
			return answer(out, automaticNavigationStatus(a, true))
		}
		if method != "exchangeStatus" {
			t.Errorf("pending status recovery acquired unrelated authority: %s", method)
			return fmt.Errorf("unexpected method %s", method)
		}
		index := int(reads.Add(1)) - 1
		if index >= len(ready) {
			t.Error("duplicate pending status observation")
			return fmt.Errorf("duplicate status")
		}
		close(ready[index])
		<-release[index]
		status := automaticNavigationStatus(a, true)
		status["testRead"] = []string{"stale", "fresh"}[index]
		return answer(out, status)
	}
	a.tick()
	waitAutomaticRequest(t, ready[0])
	r := a.freeData().automatic
	a.event(webui.Event{ID: "tab", Value: "group/0"})
	a.event(webui.Event{ID: "tab", Value: "exchange"})
	ui.apply(t)
	a.tick()
	waitAutomaticRequest(t, ready[1])
	releaseOnce[0].Do(func() { close(release[0]) })
	ui.apply(t)
	if !r.checking || r.kind != "status" {
		t.Fatal("old status callback released the replacement read slot")
	}
	releaseOnce[1].Do(func() { close(release[1]) })
	ui.apply(t)
	var status struct{ TestRead string }
	if reads.Load() != 2 || r.checking || json.Unmarshal(a.exchange, &status) != nil || status.TestRead != "fresh" {
		t.Fatal("cancelled pending status was delayed or displaced the fresh verification")
	}
}

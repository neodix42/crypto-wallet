package nativewallet

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/webui"
)

func intentsLayoutWithoutDisabled(nodes []webui.Node) []webui.Node {
	out := make([]webui.Node, len(nodes))
	for i, n := range nodes {
		n.Disabled = false
		n.Children = intentsLayoutWithoutDisabled(n.Children)
		out[i] = n
	}
	return out
}

func TestIntentsStatusPollDoesNotInsertLoadingRowOrMoveFormContent(t *testing.T) {
	a, ui, core, flow := nativeIntentsFixture(t)
	flow.State, flow.SourceState, flow.ProviderStatus = "WAITING", "SUBMITTED", "PENDING_DEPOSIT"
	flow.DepositOperationID, flow.DepositTransaction = strings.Repeat("b", 64), strings.Repeat("c", 64)
	a.intents.result = &flow
	started, release := make(chan struct{}), make(chan struct{})
	core.handler = func(_ uint64, method string, _, out any) error {
		if method != "intentsStatus" {
			t.Error("poll requested authority", method)
			return errors.New("forbidden")
		}
		close(started)
		<-release
		return answer(out, flow)
	}
	before := intentsLayoutWithoutDisabled(a.intentsPage())
	a.event(webui.Event{ID: "intentsStatus"})
	<-started
	if !a.intents.loading {
		t.Fatal("fixture did not start status observation")
	}
	during := intentsLayoutWithoutDisabled(a.intentsPage())
	if strings.Contains(viewText(during), "Reading Near intents") || !reflect.DeepEqual(before, during) {
		t.Fatal("status poll inserted a row or moved existing form/progress content")
	}
	close(release)
	ui.apply(t)
	after := intentsLayoutWithoutDisabled(a.intentsPage())
	if a.intents.loading || !reflect.DeepEqual(before, after) {
		t.Fatal("completed unchanged status poll changed page layout")
	}
}

func TestIntentsLoadingDoesNotTemporarilyHideExistingRouteWarnings(t *testing.T) {
	a, _, _, flow := nativeIntentsFixture(t)
	a.intents.assets = nil
	a.intents.assetsChecked = time.Now()
	a.intents.result = &flow
	before := intentsLayoutWithoutDisabled(a.intentsPage())
	if !strings.Contains(viewText(before), "No reviewed sending") {
		t.Fatal("fixture lacks an existing unavailable-route warning")
	}
	a.intents.loading = true
	during := intentsLayoutWithoutDisabled(a.intentsPage())
	if !reflect.DeepEqual(before, during) || strings.Contains(viewText(during), "Reading Near intents") {
		t.Fatal("loading changed known route warnings or inserted dynamic-height content")
	}
}

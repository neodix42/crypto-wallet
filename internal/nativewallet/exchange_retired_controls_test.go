package nativewallet

import (
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func TestFreeDepositOnlyExposesAmountAndDepositWithoutMaximumAction(t *testing.T) {
	a, _, backend, source, saved := automaticNativeFixture(t)
	preview := freePreview(source, saved.SourceAsset)
	a.freeData().preview = &preview
	a.fields["freeDepositAmount"] = "1"
	page := a.exchangePage()
	controls, found := findNode(page, "freeDepositAmountRow")
	if !found || controls.Kind != "row" || len(controls.Children) != 2 || controls.Children[0].ID != "field/freeDepositAmount" || controls.Children[1].ID != "freeDeposit" {
		t.Fatal("Deposit does not expose exactly the amount and adjacent Deposit action", controls)
	}
	var inspect func([]webui.Node)
	inspect = func(nodes []webui.Node) {
		for _, node := range nodes {
			if node.ID == "freeDepositMax" || strings.Contains(strings.ToLower(node.Text), "deposit max") {
				t.Fatal("removed Deposit Max remains in the public view", node)
			}
			inspect(node.Children)
		}
	}
	inspect(page)
	before := map[string]string{}
	for key, value := range a.fields {
		before[key] = value
	}
	var calls atomic.Int32
	backend.handler = func(_ uint64, _ string, _, _ any) error {
		calls.Add(1)
		return ipc.NewRequestError("REQUEST_DENIED")
	}
	// Unknown free-prefixed IDs are deliberately consumed by the dispatcher;
	// consuming a stale event must not authorize a quote or payment request.
	a.freeExchangeAction("freeDepositMax")
	a.event(webui.Event{ID: "freeDepositMax"})
	if calls.Load() != 0 || len(a.freeData().operations) != 0 || a.busy || a.background || !reflect.DeepEqual(before, a.fields) {
		t.Fatal("retired action changed the deposit or requested backend authority", calls.Load(), a.fields)
	}
}

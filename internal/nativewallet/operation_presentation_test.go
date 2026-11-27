package nativewallet

import (
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/model"
)

func TestOperationResultsUseReadableStatusAndNeverRawJSON(t *testing.T) {
	for _, state := range []string{"SUBMITTED", "SUBMITTING", "PENDING", "ACCEPTED", "UNKNOWN", "CONFIRMED", "FINAL", "FAILED", "REJECTED", "CANCELLED"} {
		raw, _ := json.Marshal(model.Receipt{Identity: "public-original-identity", State: state, Detail: "provider detail must not become a raw response dump", Block: "public-block"})
		got := publicText(raw)
		if !strings.Contains(got, state) || strings.ContainsAny(got, "{}") || strings.Contains(got, "public-original-identity") || strings.Contains(got, "provider detail") {
			t.Fatal("operation response leaked a technical dump or lost its canonical state", state, got)
		}
	}
}

func TestFailedOperationUsesPersistentErrorDialogRatherThanJSON(t *testing.T) {
	a, ui, core := fixture(t)
	account := ethAccount(t, a)
	a.active = "wallet/" + account.ID
	core.handler = func(_ uint64, method string, body, out any) error {
		switch method {
		case "send":
			return answer(out, model.Receipt{Identity: "original-public-id", State: "FAILED", Detail: "raw diagnostics", Block: ""})
		case "history":
			return answer(out, journalPage{Complete: true, Revision: "1"})
		default:
			return answer(out, a.state)
		}
	}
	a.paymentAction("send", "original-public-id")
	ui.apply(t)
	if len(a.errorQueue) != 1 || a.errorQueue[0].Code != "TRANSACTION_FAILED" || strings.Contains(a.errorQueue[0].Message, "raw diagnostics") || a.result != "" {
		t.Fatal("failed chain result did not use a safe error dialog", a.errorQueue, a.result)
	}
}

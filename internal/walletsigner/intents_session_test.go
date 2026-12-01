package walletsigner

import (
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func TestIntentsPrivateDispatchCannotTurnOrdinarySendIntoPasswordlessSwap(t *testing.T) {
	e, ui := dispatchEngine(t, "mainnet", true)
	ui.inputs = append(ui.inputs, publicInput(publicPassword))
	if err := e.Unlock(); err != nil {
		t.Fatal(err)
	}
	var account model.Account
	for _, candidate := range e.Snapshot().Accounts {
		if candidate.Network == "ethereum-mainnet" {
			account = candidate
		}
	}
	p := publicPlan(account)
	p.Payload = []byte(strings.Replace(string(p.Payload), `"chainId":"11155111"`, `"chainId":"1"`, 1))
	p.ID = ""
	p.ID = "evm:" + journal.Digest(p)
	if _, err := handle(e, request("prepare", p), "mainnet"); err != nil {
		t.Fatal("could not prepare the ordinary exact wallet transfer", err)
	}
	inputs, confirms := ui.inputCalls, ui.confirmCalls
	for _, raw := range []string{
		`{"id":"` + p.ID + `","skipPassword":true}`,
		`{"id":"` + p.ID + `","currentSession":true}`,
		`{"id":"` + p.ID + `","workflowId":"foreign"}`,
		`{"id":"` + p.ID + `","id":"other"}`,
		`{"id":null}`,
		`{"id":"` + p.ID + `"}`,
	} {
		m := request("signIntents", struct{}{})
		m.Body = json.RawMessage(raw)
		if out, err := handle(e, m, "mainnet"); err == nil || len(out) != 0 || ui.inputCalls != inputs || ui.confirmCalls != confirms {
			t.Fatal("private signing accepted an unbound caller bypass or prompted for a password", err)
		}
	}
}

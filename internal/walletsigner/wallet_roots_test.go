package walletsigner

import (
	"bytes"
	"encoding/json"
	"testing"

	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

func TestWalletRootDispatchRequiresExplicitRootAndKeepsIndependentIndices(t *testing.T) {
	e, ui := dispatchEngine(t, "testnet", true)
	unlockFixture(t, e, ui)
	call := func(method, raw string) error {
		_, err := handle(e, ipc.Message{Method: method, Body: json.RawMessage(raw)}, "testnet")
		return err
	}
	before, _ := e.Files.Read("vault.lwv")
	inputs, confirms := ui.inputCalls, ui.confirmCalls
	for _, raw := range []string{`null`, `[]`, `false`, `{}`, `{"rootId":null}`, `{"rootId":-1}`, `{"rootId":"0"}`, `{"rootId":0,"rootId":0}`, `{"rootId":1}`, `{"rootId":0,"phrase":"PUBLIC-fixture"}`, `{"rootId":0,"password":"PUBLIC-fixture"}`} {
		if err := call("addWalletAccount", raw); err == nil {
			t.Fatal("add account accepted malformed, foreign or secret-bearing root", raw)
		}
	}
	for _, raw := range []string{`null`, `[]`, `false`, `{}`, `{"start":0,"end":0}`, `{"rootId":null,"start":0,"end":0}`, `{"rootId":0,"end":0}`, `{"rootId":0,"start":0}`, `{"rootId":0,"start":0,"end":null}`, `{"rootId":-1,"start":0,"end":0}`, `{"rootId":"0","start":0,"end":0}`, `{"rootId":0,"rootId":0,"start":0,"end":0}`, `{"rootId":1,"start":0,"end":0}`, `{"rootId":2147483668,"start":0,"end":0}`, `{"rootId":0,"start":0,"end":20}`, `{"rootId":0,"start":0,"end":0,"phrase":"PUBLIC-fixture"}`, `{"rootId":0,"start":0,"end":0,"password":"PUBLIC-fixture"}`} {
		if code := requestErrorCode(call("discoverWalletAccounts", raw)); code != "ACCOUNT_RECOVERY_INVALID_RANGE" {
			t.Fatal("malformed wallet-root recovery lost its safe category", raw, code)
		}
	}
	after, _ := e.Files.Read("vault.lwv")
	if !bytes.Equal(before, after) || ui.inputCalls != inputs || ui.confirmCalls != confirms {
		t.Fatal("invalid root requests prompted or changed encrypted storage")
	}
	ui.inputs = append(ui.inputs, publicInput(publicPassword, "legal winner thank year wave sausage worth useful legal winner thank yellow", "PUBLIC-root-passphrase"))
	dispatch(t, e, "importWallet", struct{}{})
	root := model.ImportedGroupStart
	dispatch(t, e, "addWalletAccount", map[string]uint32{"rootId": root})
	dispatch(t, e, "discoverWalletAccounts", map[string]uint32{"rootId": root, "start": 1, "end": 2})
	state := e.Snapshot()
	if state.NextAccountIndex == nil || *state.NextAccountIndex != 1 || state.NextAccountIndices["0"] != 1 || state.NextAccountIndices["2147483648"] != 3 {
		t.Fatal("public snapshot shared root counters or omitted compatible main counter")
	}
	for _, account := range state.Accounts {
		if account.ImportedGroup == 0 && account.Index != 0 || account.ImportedGroup != 0 && account.ImportedGroup != root {
			t.Fatal("root request derived a different wallet")
		}
	}
	inputs, confirms = ui.inputCalls, ui.confirmCalls
	if err := call("addWalletAccount", `{"rootId":2147483649}`); err == nil {
		t.Fatal("add account accepted an unstored imported root")
	}
	if code := requestErrorCode(call("discoverWalletAccounts", `{"rootId":2147483649,"start":0,"end":0}`)); code != "ACCOUNT_RECOVERY_INVALID_RANGE" || ui.inputCalls != inputs || ui.confirmCalls != confirms {
		t.Fatal("unstored-root recovery prompted or lost its safe reason", code)
	}
	dispatch(t, e, "addWalletAccount", map[string]uint32{"rootId": 0})
	if e.Snapshot().NextAccountIndices["0"] != 2 || e.Snapshot().NextAccountIndices["2147483648"] != 3 {
		t.Fatal("explicit main-root account creation changed imported counter")
	}
}

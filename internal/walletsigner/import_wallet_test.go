package walletsigner

import (
	"bytes"
	"encoding/json"
	"testing"

	"localwallet/internal/ipc"
)

func TestImportWalletDispatchRejectsSecretFieldsBeforePrompting(t *testing.T) {
	e, ui := dispatchEngine(t, "testnet", true)
	unlockFixture(t, e, ui)
	before, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	inputs, confirms := ui.inputCalls, ui.confirmCalls
	for _, raw := range []string{`null`, `[]`, `false`, `{"phrase":"PUBLIC-fixture"}`, `{"seed":"PUBLIC-fixture"}`, `{"password":"PUBLIC-fixture"}`, `{"passphrase":"PUBLIC-fixture"}`, `{"index":0}`, `{"words":12}`} {
		if out, err := handle(e, ipc.Message{Method: "importWallet", Body: json.RawMessage(raw)}, "testnet"); err == nil || out != nil {
			t.Fatal("signer import accepted caller-supplied secret/root arguments")
		}
	}
	for _, raw := range []string{`null`, `[]`, `{}`, `{"index":null}`, `{"index":-1}`, `{"index":"2147483648"}`, `{"index":2147483648,"phrase":"PUBLIC-fixture"}`, `{"index":2147483648,"index":2147483648}`} {
		if out, err := handle(e, ipc.Message{Method: "backupImportedPhrase", Body: json.RawMessage(raw)}, "testnet"); err == nil || out != nil {
			t.Fatal("signer imported backup accepted malformed or secret-bearing arguments")
		}
	}
	after, err := e.Files.Read("vault.lwv")
	if err != nil || !bytes.Equal(before, after) || ui.inputCalls != inputs || ui.confirmCalls != confirms {
		t.Fatal("malformed public import/backup prompted or mutated the encrypted vault", err)
	}
	e.Lock()
	denied(t, e, "importWallet", struct{}{})
}

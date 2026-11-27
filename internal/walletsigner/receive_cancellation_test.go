package walletsigner

import (
	"bytes"
	"encoding/json"
	"testing"

	"localwallet/internal/ipc"
)

func TestReceiveDismissalFramesAreNormalCancellationAndKeepVault(t *testing.T) {
	e, ui := dispatchEngine(t, "testnet", true)
	unlockFixture(t, e, ui)
	account := accountFor(t, e, "evm")
	before, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	ui.approve = false
	call := request("receive", map[string]string{"accountId": account.ID})
	response := func() ipc.Message {
		t.Helper()
		var wire bytes.Buffer
		if err := respond(&ipc.Channel{W: &wire}, call, func() (json.RawMessage, error) {
			return handle(e, call, "testnet")
		}); err != nil {
			t.Fatal(err)
		}
		frame, err := (&ipc.Channel{R: &wire}).Read()
		if err != nil {
			t.Fatal(err)
		}
		return frame
	}
	frame := response()
	if frame.Error != "REQUEST_CANCELLED" || string(frame.Body) != "null" {
		t.Fatal("closing receive must not become REQUEST_DENIED or return a QR payload", frame.Error)
	}
	after, err := e.Files.Read("vault.lwv")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("receive cancellation changed encrypted storage", err)
	}
	e.Lock()
	frame = response()
	if frame.Error != "REQUEST_DENIED" || string(frame.Body) != "null" {
		t.Fatal("locked receive lost its authorization denial", frame.Error)
	}
}

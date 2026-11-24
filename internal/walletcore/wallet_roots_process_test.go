package walletcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
)

func TestWalletRootRecoveryThroughActualCoordinatorAndSigner(t *testing.T) {
	dir, original, operation := tonProfileEncryptedFixture(t)
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
	c := &core{child: child, adapters: chains.All(), last: time.Now()}
	t.Cleanup(c.lock)
	var wire bytes.Buffer
	c.publicChannel = &ipc.Channel{W: &wire}
	inputs, confirmations := 0, 0
	child.OnPrompt = func(body json.RawMessage) error {
		if err := c.relayPrompt(body); err != nil {
			return err
		}
		frame, err := (&ipc.Channel{R: &wire}).Read()
		if err != nil || frame.Method != "prompt" {
			return fmt.Errorf("wallet-root prompt lost framing: %v", err)
		}
		prompt, err := uiprompt.DecodePrompt(frame.Body)
		if err != nil {
			return err
		}
		reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
		switch prompt.Kind {
		case "input":
			inputs++
			if prompt.Title == "Unlock local wallet" {
				reply.Values = []string{tonProfileTestPassword}
			} else if prompt.Title == "Import wallet by seed phrase" {
				reply.Values = []string{tonProfileTestPassword, importedPublicPhrase, "PUBLIC-wallet-root-passphrase"}
			} else {
				return fmt.Errorf("unexpected wallet-root credential request")
			}
		case "confirm":
			confirmations++
		default:
			return fmt.Errorf("unexpected wallet-root prompt kind")
		}
		raw, _ := json.Marshal(reply)
		return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: raw})
	}
	call := func(method string, body any) (snapshot, error) {
		request := message(method, body)
		request.Session = "actual-wallet-roots-session"
		out, err := c.handle(request)
		if err != nil {
			return snapshot{}, err
		}
		state, ok := out.(snapshot)
		if !ok {
			return snapshot{}, fmt.Errorf("wallet-root response was not a snapshot")
		}
		return state, nil
	}
	if _, err := call("unlock", struct{}{}); err != nil {
		t.Fatal(err)
	}
	if _, err := call("importWallet", struct{}{}); err != nil {
		t.Fatal(err)
	}
	root := model.ImportedGroupStart
	state, err := call("discoverWalletAccounts", map[string]uint32{"rootId": root, "start": 0, "end": 2})
	if err != nil || len(state.Accounts) != 4*len(original) || !reflect.DeepEqual(state.Accounts[:len(original)], original) || state.NextAccountIndices["0"] != 1 || state.NextAccountIndices["2147483648"] != 3 {
		t.Fatal("root recovery lost target, original identities, or per-root counters", err)
	}
	state, err = call("addWalletAccount", map[string]uint32{"rootId": root})
	if err != nil || len(state.Accounts) != 5*len(original) || state.NextAccountIndices["2147483648"] != 4 {
		t.Fatal("root add-account did not use the selected root's next index", err)
	}
	for _, account := range state.Accounts[len(original):] {
		if account.ImportedGroup != root || account.Index > 3 || !model.ValidAccountSource(account) {
			t.Fatal("root process response crossed its imported seed or range")
		}
	}
	if _, err := call("discoverWalletAccounts", map[string]uint32{"rootId": root + 1, "start": 0, "end": 0}); ipc.PublicErrorCode(err) != "ACCOUNT_RECOVERY_INVALID_RANGE" {
		t.Fatal("unknown root lost its safe reason across process boundaries", err)
	}
	if _, err := call("addWalletAccount", map[string]uint32{"rootId": root + 1}); err == nil {
		t.Fatal("unknown root could create an account through coordinator")
	}
	var actual journal.Operation
	if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": operation.Plan.ID}, &actual); err != nil || !reflect.DeepEqual(actual, operation) {
		t.Fatal("root recovery changed the original signed uncertain operation", err)
	}
	c.lock()
	reopened, err := call("unlock", struct{}{})
	if err != nil || !reflect.DeepEqual(reopened.Accounts, state.Accounts) || !reflect.DeepEqual(reopened.NextAccountIndices, state.NextAccountIndices) {
		t.Fatal("root identities or counters changed after encrypted signer restart", err)
	}
	if inputs != 3 || confirmations != 3 {
		t.Fatal("invalid root opened an authorization prompt", inputs, confirmations)
	}
}

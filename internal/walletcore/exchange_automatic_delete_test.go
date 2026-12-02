package walletcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

func TestAutomaticDeleteThroughActualSignerIPCRetainsEncryptedOriginals(t *testing.T) {
	for _, current := range []bool{false, true} {
		t.Run(fmt.Sprintf("current=%t", current), func(t *testing.T) {
			dir, record, signed := stageThreeEncryptedFixture(t, true)
			child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
			var chainIO atomic.Int32
			adapters := chains.All()
			for index, adapter := range adapters {
				adapters[index] = stageThreeOfflineAdapter{Adapter: adapter, calls: &chainIO}
			}
			c := &core{child: child, adapters: adapters, last: time.Now()}
			t.Cleanup(c.lock)
			c.newExchange = func(string, bybit.Authorizer) (exchangeAPI, error) {
				t.Error("delete/list/status attempted an exchange connection")
				return nil, fmt.Errorf("unexpected exchange connection")
			}
			var wire bytes.Buffer
			c.publicChannel = &ipc.Channel{W: &wire}
			approve, confirms := false, 0
			child.OnPrompt = func(body json.RawMessage) error {
				if err := c.relayPrompt(body); err != nil {
					return err
				}
				frame, err := (&ipc.Channel{R: &wire}).Read()
				if err != nil {
					return err
				}
				prompt, err := uiprompt.DecodePrompt(frame.Body)
				if err != nil {
					return err
				}
				reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
				if prompt.Kind == "input" {
					reply.Values = []string{tonProfileTestPassword}
				} else if prompt.Kind == "confirm" {
					if prompt.Title != "Delete pending automatic swap" || !strings.Contains(prompt.Summary, record.ID) || !strings.Contains(prompt.Summary, record.Policy.DepositID) {
						return fmt.Errorf("delete confirmation lost its exact signer-owned identity")
					}
					confirms++
					reply.Accepted = approve
				} else {
					return fmt.Errorf("unexpected delete prompt")
				}
				raw, _ := json.Marshal(reply)
				return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: raw})
			}
			call := func(method string, body any) (any, error) {
				request := message(method, body)
				request.Session = "automatic-delete-public-session"
				return c.handle(request)
			}
			if _, err := call("unlock", struct{}{}); err != nil {
				t.Fatal(err)
			}
			id := record.ID
			if current {
				// Install the saved session metadata without performing the
				// explicit Status action's newly authorized original API read.
				if _, err := c.restoreAutomaticSwapAt(c.epoch, id); err != nil {
					t.Fatal(err)
				}
				// A newly executed view keeps its quote ID while the saved
				// policy has a distinct durable workflow ID. Delete accepts
				// that current view without rewriting the signer's identity.
				id = strings.Repeat("f", 32)
				c.automaticSwap.view.ID = id
				c.automaticSwap.active.Store(true)
			}
			if current {
				c.setSwapIdleHold(c.epoch, "bybit/"+id, true)
			}
			if _, err := call("exchangeAutomaticSwapDelete", map[string]string{"id": id}); err == nil || confirms != 1 {
				t.Fatal("declined delete succeeded or omitted fresh confirmation", err, confirms)
			}
			if current && (c.automaticSwap.view.State != "CANCELLED" || c.automaticSwap.active.Load()) {
				t.Fatal("declined delete left an active or misleading current view")
			}
			if current && c.swapIdleHolds["bybit/"+id] {
				t.Fatal("declined delete stopped the flow but retained idle hold")
			}
			if current {
				c.setSwapIdleHold(c.epoch, "bybit/"+id, true)
			}
			approve = true
			out, err := call("exchangeAutomaticSwapDelete", map[string]string{"id": id})
			if err != nil || out.(automaticSwapDeleteResult) != (automaticSwapDeleteResult{ID: id, WorkflowID: record.ID, Deleted: true}) || confirms != 2 || c.automaticSwap != nil {
				t.Fatal("confirmed delete did not archive exact original", out, err, confirms)
			}
			if c.swapIdleHolds["bybit/"+id] {
				t.Fatal("deleting current quote alias retained invisible idle hold")
			}
			wireResult, err := publicJSON(out)
			if err != nil || string(wireResult) != `{"id":"`+id+`","workflowId":"`+record.ID+`","deleted":true}` {
				t.Fatal("delete response exposed private recovery metadata", string(wireResult), err)
			}
			for _, phase := range []string{"same-session", "reopen"} {
				if phase == "reopen" {
					c.lock()
					if _, err := call("unlock", struct{}{}); err != nil {
						t.Fatal(err)
					}
				}
				var retained []vault.AutomaticSwapRecord
				if err := c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &retained); err != nil || len(retained) != 1 || !retained[0].Archived {
					t.Fatal("encrypted archive tombstone disappeared", phase, retained, err)
				}
				retained[0].Archived = false
				want, _ := json.Marshal(record)
				got, _ := json.Marshal(retained[0])
				if !bytes.Equal(want, got) {
					t.Fatal("archive changed original checkpoint bytes or policy", phase)
				}
				var original journal.Operation
				if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": record.Policy.DepositID}, &original); err != nil || original.Signed == nil || !bytes.Equal(original.Signed.Bytes, signed.Bytes) || original.Signed.Identity != signed.Identity || original.Digest != record.DepositDigest {
					t.Fatal("archive lost original signed deposit", phase, err)
				}
				out, err := call("exchangeAutomaticSwapList", struct{}{})
				if err != nil || len(out.(automaticSwapList).Swaps) != 0 || len(out.(automaticSwapList).Deposits) != 0 {
					t.Fatal("archive reappeared as saved swap or reusable legacy deposit", phase, out, err)
				}
				for _, method := range []string{"exchangeAutomaticSwapStatus", "exchangeAutomaticSwapResume"} {
					if _, err := call(method, map[string]string{"id": record.ID}); err == nil {
						t.Fatal("archived workflow reopened", phase, method)
					}
				}
				if _, err := call("exchangeAutomaticSwapDelete", map[string]string{"id": record.ID}); err != nil || confirms != 2 {
					t.Fatal("archive repeat was not idempotent", phase, err, confirms)
				}
			}
			if chainIO.Load() != 0 {
				t.Fatal("deletion sent or reconciled a chain operation", chainIO.Load())
			}
		})
	}
}

func TestAutomaticDeleteRejectsPreviewAndMalformedAuthority(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	for _, body := range []any{map[string]string{"id": quote.ID}, map[string]any{"id": quote.ID, "skipConfirmation": true}, map[string]any{"id": nil}, map[string]string{"id": "foreign"}} {
		if _, err := c.handle(message("exchangeAutomaticSwapDelete", body)); err == nil {
			t.Fatal("preview or malformed deletion was accepted", body)
		}
	}
	if c.automaticSwap.view.State != "QUOTED" || c.automaticSwap.cancelled.Load() || api.posts != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
		t.Fatal("rejected deletion changed a preview or created an operation")
	}
}

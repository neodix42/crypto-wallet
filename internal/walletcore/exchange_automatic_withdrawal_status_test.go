package walletcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

type automaticWithdrawalStatusHTTP struct {
	*automaticRecoveryHTTP
	pending bool
	reads   int
}

func (w *automaticWithdrawalStatusHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	response, err := w.automaticRecoveryHTTP.RoundTrip(r)
	if err != nil || r.URL.Path != "/v5/asset/withdraw/query-record" {
		return response, err
	}
	w.reads++
	if r.Method != "GET" || r.URL.Query().Get("withdrawID") != "original-withdrawal" || r.URL.Query().Get("coin") != "APT" {
		w.t.Fatal("withdrawal status left its acknowledged original ID")
	}
	var wire map[string]any
	if err := json.NewDecoder(response.Body).Decode(&wire); err != nil {
		return nil, err
	}
	_ = response.Body.Close()
	result := wire["result"].(map[string]any)
	result["nextPageCursor"] = "eyJtaW5JRCI6MTMxNjAzNDU4LCJtYXhJRCI6MTMxNjI5MDc2fQ=="
	row := result["rows"].([]any)[0].(map[string]any)
	row["txID"] = "0x" + strings.Repeat("b", 64)
	if w.pending {
		row["status"] = "Pending"
	}
	raw, _ := json.Marshal(wire)
	response.Body = io.NopCloser(bytes.NewReader(raw))
	return response, nil
}

func TestAutomaticWithdrawalStatusFinalizesOriginalAfterStopOrRestartWithoutAnotherConsentOrPost(t *testing.T) {
	for _, lifecycle := range []string{"expired-stopped", "restart"} {
		t.Run(lifecycle, func(t *testing.T) {
			dir, originalRecord, signedDeposit := stageThreeEncryptedFixture(t)
			child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
			var chainIO atomic.Int32
			adapters := chains.All()
			for i, adapter := range adapters {
				adapters[i] = stageThreeOfflineAdapter{Adapter: adapter, calls: &chainIO}
			}
			c := &core{child: child, adapters: adapters, last: time.Now()}
			t.Cleanup(c.lock)
			base := &automaticRecoveryHTTP{t: t, c: c, record: originalRecord, visible: true, balances: map[string]string{"FUND:USDT": "1535.606", "UNIFIED:USDT": "100", "FUND:APT": "7", "UNIFIED:APT": "9"}}
			wire := &automaticWithdrawalStatusHTTP{automaticRecoveryHTTP: base, pending: true}
			var frames bytes.Buffer
			c.publicChannel = &ipc.Channel{W: &frames}
			child.OnPrompt = func(raw json.RawMessage) error {
				if err := c.relayPrompt(raw); err != nil {
					return err
				}
				frame, err := (&ipc.Channel{R: &frames}).Read()
				if err != nil {
					return err
				}
				prompt, err := uiprompt.DecodePrompt(frame.Body)
				if err != nil {
					return err
				}
				reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
				if prompt.Kind == "input" {
					base.inputs++
					reply.Values = []string{tonProfileTestPassword}
				} else if prompt.Kind == "confirm" && prompt.Title == "Resume automatic Bybit swap" {
					base.confirmations++
				} else {
					return fmt.Errorf("unexpected status confirmation")
				}
				body, _ := json.Marshal(reply)
				return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: body})
			}
			call := func(method string, body any) any {
				t.Helper()
				request := message(method, body)
				request.Session = "actual-withdrawal-status"
				out, err := c.handle(request)
				if err != nil {
					t.Fatal(method, err)
				}
				return out
			}
			view := func(method string) automaticSwapView {
				return call(method, map[string]string{"id": originalRecord.ID}).(automaticSwapView)
			}
			call("unlock", struct{}{})
			c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
				return bybit.NewWithTransport(endpoint, func(ctx context.Context, request bybit.AuthRequest) (bybit.Auth, error) {
					return authorize(ctx, request)
				}, wire)
			}
			view("exchangeAutomaticSwapResume")
			for range 3 {
				view("exchangeAutomaticSwapTick")
			}
			waiting := view("exchangeAutomaticSwapStatus")
			if waiting.Stage != 5 || waiting.Progress != 4 || waiting.State != "WAITING" || waiting.Steps[4].OperationID == "" || base.withdrawPosts != 1 || base.postHMACs != 3 || base.confirmations != 1 || base.inputs != 1 || chainIO.Load() != 0 {
				t.Fatal("original withdrawal was not retained as pending", waiting)
			}
			operationID := waiting.Steps[4].OperationID
			var pending vault.ExchangeOperation
			if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": operationID}, &pending); err != nil || pending.State != "PENDING" || pending.ExternalID != "original-withdrawal" {
				t.Fatal("withdrawal lost its immutable acknowledgement", err)
			}
			if lifecycle == "restart" {
				// Make the original genuinely eligible before testing malformed
				// private bodies. Otherwise any body would fail merely because
				// the operation was still pending, hiding a dispatcher regression.
				wire.pending = false
				client, _, err := c.exchangeClientAt(c.epoch)
				if err != nil {
					t.Fatal(err)
				}
				result, err := c.reconcileExchangeAt(c.epoch, client, pending)
				client.Close()
				if err != nil || result.State != "EXCHANGE_COMPLETED" {
					t.Fatal("valid original was not eligible for metadata-only completion", result, err)
				}
			}
			var checkpoint []vault.AutomaticSwapRecord
			if err := c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &checkpoint); err != nil {
				t.Fatal(err)
			}
			before, _ := json.Marshal(checkpoint)
			badBodies := []map[string]any{
				{"id": originalRecord.ID, "operationId": operationID, "stage": 5},
				{"id": originalRecord.ID, "operationId": operationID, "amount": "1"},
				{"id": originalRecord.ID, "operationId": operationID, "skipConfirmation": true},
				{"id": nil, "operationId": operationID}, {"id": originalRecord.ID, "operationId": nil},
				{"id": strings.Repeat("f", 32), "operationId": operationID}, {"id": originalRecord.ID, "operationId": strings.Repeat("f", 32)},
			}
			if lifecycle != "restart" {
				badBodies = nil
			}
			for _, bad := range badBodies {
				if err := c.childCallAt(c.epoch, "exchangeAutomaticCompleteWithdrawal", bad, nil); err == nil {
					t.Fatal("malformed or foreign private completion finalized a pending original")
				}
			}
			if err := c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &checkpoint); err != nil {
				t.Fatal(err)
			}
			after, _ := json.Marshal(checkpoint)
			if !bytes.Equal(before, after) {
				t.Fatal("rejected private completion changed the durable checkpoint")
			}
			if lifecycle == "restart" {
				c.lock()
				call("unlock", struct{}{})
			} else {
				c.automaticSwap.grantExpiry = time.Now().Add(-time.Minute)
				view("exchangeAutomaticSwapCancel")
			}
			inputs, confirmations, posts, reads := base.inputs, base.confirmations, base.postHMACs, wire.reads
			wire.pending = false
			wantReads := reads + 1
			if lifecycle == "restart" {
				wantReads = reads // The already durable exact result needs no API authority.
			}
			complete := view("exchangeAutomaticSwapStatus")
			if complete.State != "COMPLETED" || complete.Progress != 5 || complete.Stage != 5 || complete.Steps[4].OperationID != operationID || complete.Steps[0].OperationID != originalRecord.StageIDs[0] || complete.Steps[1].OperationID != originalRecord.StageIDs[1] || complete.MinimumOutput != waiting.MinimumOutput || base.inputs != inputs || base.confirmations != confirmations || base.postHMACs != posts || base.withdrawPosts != 1 || wire.reads != wantReads || chainIO.Load() != 0 {
				t.Fatal("read-only final status repeated consent/payment or lost original bounds", complete)
			}
			var finalOp vault.ExchangeOperation
			if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": operationID}, &finalOp); err != nil || finalOp.State != "CONFIRMED" || finalOp.Payload != pending.Payload || finalOp.Digest != pending.Digest || finalOp.ExternalID != pending.ExternalID {
				t.Fatal("completion changed the original withdrawal", err)
			}
			if err := c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &checkpoint); err != nil || len(checkpoint) != 1 || checkpoint[0].NextStage != 6 || checkpoint[0].StageIDs[4] != operationID || checkpoint[0].Policy != originalRecord.Policy {
				t.Fatal("readonly completion was not durably checkpointed", err)
			}
			var originalDeposit struct {
				Signed *struct {
					Bytes []byte `json:"bytes"`
				} `json:"signed"`
			}
			if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": originalRecord.DepositPlan.ID}, &originalDeposit); err != nil || originalDeposit.Signed == nil || !bytes.Equal(originalDeposit.Signed.Bytes, signedDeposit.Bytes) {
				t.Fatal("withdrawal status changed original signed deposit bytes", err)
			}
			ciphertext, _ := os.ReadFile(filepath.Join(dir, "vault.lwv"))
			view("exchangeAutomaticSwapStatus")
			repeated, _ := os.ReadFile(filepath.Join(dir, "vault.lwv"))
			if !bytes.Equal(ciphertext, repeated) || base.postHMACs != posts || wire.reads != wantReads || base.inputs != inputs || base.confirmations != confirmations {
				t.Fatal("repeated terminal Status wrote the vault or repeated a request/consent")
			}
		})
	}
}

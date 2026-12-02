package walletcore

import (
	"bytes"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func TestAutomaticDeleteUnstartedBlockedAttemptPreservesOriginalReservation(t *testing.T) {
	for _, state := range []string{"PREPARED", "AWAITING_CONFIRMATION", "SIGNED_NOT_SUBMITTED", "SUBMITTING", "SUBMITTED", "UNKNOWN", "REORGED"} {
		t.Run(state, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			quote := automaticQuote(t, c)
			adapter.receiptState = "UNKNOWN" // The original remains unresolved after its permitted read.
			flow := c.automaticSwap
			plan := flow.plan
			plan.ID, plan.Nonce = "older-original-payment", "42"
			original := journal.Operation{Plan: plan, Digest: journal.Digest(plan), State: state}
			if state != "PREPARED" && state != "AWAITING_CONFIRMATION" {
				original.Signed = &model.Signed{Identity: "public-original-transaction", Bytes: []byte("public-original-signed-artifact")}
			}
			private := readPublicState(t, path)
			private["ops"] = []journal.Operation{original}
			// This attempt has no private workflow to archive. Any unexpected
			// deletion IPC must fail rather than let the fixture invent one.
			private["reject"] = []string{"exchangeAutomaticDelete"}
			writePublicState(t, path, private)
			stopped := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			if stopped.State != "STOPPED" || stopped.Code != "PAYMENT_PENDING" || stopped.Stage != 1 || stopped.Progress != 0 || flow.workflowID != "" {
				t.Fatal("fixture did not reproduce a blocked unstarted attempt", stopped)
			}
			for _, step := range stopped.Steps {
				if step.OperationID != "" {
					t.Fatal("blocked attempt created an original operation", step)
				}
			}
			var checked journal.Operation
			if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": plan.ID}, &checked); err != nil {
				t.Fatal(err)
			}
			immutable := checked
			immutable.State, immutable.Receipt = original.State, original.Receipt
			wantOriginal, _ := json.Marshal(original)
			gotOriginal, _ := json.Marshal(immutable)
			if !bytes.Equal(wantOriginal, gotOriginal) {
				t.Fatal("explicit Execute's original-status check changed the plan, digest or signed bytes")
			}
			eligible := state == "SUBMITTING" || state == "SUBMITTED" || state == "UNKNOWN" || state == "REORGED"
			if eligible {
				if adapter.reconciles != 1 || checked.State != "UNKNOWN" || checked.Receipt == nil || checked.Receipt.Identity != original.Signed.Identity || checked.Receipt.State != "UNKNOWN" {
					t.Fatal("explicit Execute did not retain the checked unresolved original")
				}
			} else if adapter.reconciles != 0 || checked.State != original.State || checked.Receipt != nil {
				t.Fatal("unsigned or never-submitted original was automatically checked or changed")
			}
			if state == "REORGED" {
				if cancelled := automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID); cancelled.State != "CANCELLED" {
					t.Fatal("explicit Stop did not retain the unstarted attempt")
				}
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			out, err := c.handle(message("exchangeAutomaticSwapDelete", map[string]string{"id": quote.ID}))
			if err != nil || out != (automaticSwapDeleteResult{ID: quote.ID, WorkflowID: quote.ID, Deleted: true}) || c.automaticSwap != nil || !flow.deleted || flow.active.Load() || !flow.cancelled.Load() {
				t.Fatal("unstarted attempt could not be discarded", out, err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("discard touched the signer, original journal, credentials or settings", err)
			}
			for _, method := range []string{"exchangeAutomaticSwapTick", "exchangeAutomaticSwapExecute"} {
				if _, err = c.handle(message(method, map[string]string{"id": quote.ID})); ipc.PublicErrorCode(err) != "EXCHANGE_STATE_INVALID" {
					t.Fatal("stale attempt regained progression", method, err)
				}
			}
			fresh := automaticQuote(t, c)
			if _, err = c.handle(message("exchangeAutomaticSwapDelete", map[string]string{"id": quote.ID})); err == nil || c.automaticSwap == nil || c.automaticSwap.view.ID != fresh.ID {
				t.Fatal("repeated stale Delete removed a different attempt", err)
			}
			blocked := automaticCall(t, c, "exchangeAutomaticSwapExecute", fresh.ID)
			if blocked.Code != "PAYMENT_PENDING" || blocked.State != "STOPPED" || api.posts != 0 || adapter.submits != 0 || readPublicState(t, path)["automaticBegins"] != nil {
				t.Fatal("discard released the older reservation or gained payment authority", blocked)
			}
			var retained journal.Operation
			if err = c.childCallAt(c.epoch, "operation", map[string]string{"id": plan.ID}, &retained); err != nil {
				t.Fatal(err)
			}
			want, _ := json.Marshal(checked)
			got, _ := json.Marshal(retained)
			if !bytes.Equal(want, got) {
				t.Fatal("discard or fresh attempt rewrote the checked older signed/unsigned original")
			}
			if eligible && adapter.reconciles != 2 || !eligible && adapter.reconciles != 0 {
				t.Fatal("fresh Execute replayed an operation or skipped its exact original read")
			}
		})
	}
}

func TestAutomaticDeleteUnstartedRefusesAnyProgressOperationOrAuthority(t *testing.T) {
	for name, mutate := range map[string]func(*automaticSwapFlow){
		"deposit operation":          func(f *automaticSwapFlow) { f.view.Steps[0].OperationID = f.plan.ID },
		"later operation":            func(f *automaticSwapFlow) { f.view.Steps[3].OperationID = "original-transfer" },
		"original recovered deposit": func(f *automaticSwapFlow) { f.view.OriginalDepositID = f.plan.ID },
		"recovery attempt":           func(f *automaticSwapFlow) { f.recoverDeposit = true },
		"progress":                   func(f *automaticSwapFlow) { f.view.Progress = 1 },
		"later stage":                func(f *automaticSwapFlow) { f.view.Stage = 2 },
		"waiting":                    func(f *automaticSwapFlow) { f.view.State = "WAITING" },
		"running":                    func(f *automaticSwapFlow) { f.view.State = "RUNNING" },
		"preview":                    func(f *automaticSwapFlow) { f.view.State = "QUOTED" },
		"active":                     func(f *automaticSwapFlow) { f.active.Store(true) },
		"previous grant":             func(f *automaticSwapFlow) { f.grantExpiry = time.Now().Add(-time.Second) },
		"input budget":               func(f *automaticSwapFlow) { f.inputBudget = "200" },
		"output budget":              func(f *automaticSwapFlow) { f.outputBudget = "0.1" },
		"completed step":             func(f *automaticSwapFlow) { f.view.Steps[0].State = "completed" },
		"partial steps":              func(f *automaticSwapFlow) { f.view.Steps = f.view.Steps[:4] },
		"balance checkpoint": func(f *automaticSwapFlow) {
			f.view.BalanceChecks = []vault.AutomaticBalanceCheck{{Stage: 1, OperationID: f.plan.ID, Coin: f.source.Symbol, BeforeFunding: "200", BeforeUnified: "0", State: "BEFORE", ObservedAt: time.Now().Unix()}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			quote := automaticQuote(t, c)
			flow := c.automaticSwap
			flow.view.State, flow.view.Steps[0].State = "STOPPED", "stopped"
			mutate(flow)
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = c.handle(message("exchangeAutomaticSwapDelete", map[string]string{"id": quote.ID})); ipc.PublicErrorCode(err) != "EXCHANGE_STATE_INVALID" || c.automaticSwap != flow || flow.deleted {
				t.Fatal("operation-bearing, active or malformed attempt was discarded", err)
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(before, after) || api.posts != 0 || adapter.submits != 0 {
				t.Fatal("refused discard changed durable originals or sent funds", err)
			}
		})
	}
}

func TestAutomaticDeleteUnstartedCannotCompleteAcrossLock(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	flow := c.automaticSwap
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	defer unblock()
	api.onDepositAddress = func() { close(entered); <-release }
	executed, deleted := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := c.handle(message("exchangeAutomaticSwapExecute", map[string]string{"id": quote.ID}))
		executed <- err
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("preflight did not reach the controlled public read")
	}
	go func() {
		_, err := c.handle(message("exchangeAutomaticSwapDelete", map[string]string{"id": quote.ID}))
		deleted <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !flow.cancelled.Load() {
		if time.Now().After(deadline) {
			t.Fatal("Delete did not stop the in-flight preflight")
		}
		time.Sleep(time.Millisecond)
	}
	c.lock()
	unblock()
	select {
	case <-executed:
	case <-time.After(3 * time.Second):
		t.Fatal("locked preflight did not settle")
	}
	select {
	case err := <-deleted:
		if err == nil || flow.deleted {
			t.Fatal("old-session Delete succeeded or discarded the attempt after Lock", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("old-session Delete did not settle")
	}
	if c.automaticSwap != nil || api.posts != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
		t.Fatal("Delete or Lock created a payment or restored a stopped attempt")
	}
}

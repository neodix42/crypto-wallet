package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

var exchangeObservationMethods = []string{"exchangeInventory", "exchangeDepositPreview", "exchangeFundingBalances", "exchangeWithdrawOptions", "exchangeTransferOptions", "exchangeSpotCatalogue", "exchangeSpotQuote", "exchangeRecentSwaps"}

func TestExchangeReadCancellationPreservesSessionAndNextRequest(t *testing.T) {
	for _, method := range exchangeObservationMethods {
		t.Run(method, func(t *testing.T) {
			child := historyChild(t)
			generation := child.Generation()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := filepath.Join(t.TempDir(), "exchange-ready")
			result := make(chan error, 1)
			go func() {
				result <- child.CallExchangeReadAt(ctx, generation, method, map[string]any{"Block": true, "Ready": ready}, nil)
			}()
			waitHistoryPeer(t, ready)
			child.life.Lock()
			id, session := child.historyID, child.historySession
			child.life.Unlock()
			cancel()
			if err := historyResult(t, result); !errors.Is(err, context.Canceled) {
				t.Fatal("exchange observation did not return its cancellation", err)
			}
			var next struct{ OK bool }
			if err := child.CallAt(generation, "snapshot", struct{}{}, &next); err != nil || !next.OK || child.Generation() != generation {
				t.Fatal("cancelled observation restarted the signer or consumed the next response", err)
			}
			if child.cancelHistoryAt(generation, id, session) == nil || child.CancelHistory() == nil {
				t.Fatal("completed exchange observation retained cancellation authority")
			}
		})
	}
}

func TestExchangeReadWrapperRejectsWritesOtherReadsAndPrequeuedCancellation(t *testing.T) {
	child := historyChild(t)
	for _, method := range []string{"exchangeDeposit", "exchangeSwap", "exchangeWithdraw", "exchangeFundingTransfer", "exchangeFundingMove", "exchangeUnifiedMove", "exchangeReconcile", "exchangeAuthorize", "exchangeDepositCheck", "exchangeQuote", "exchangeStatus", "exchangeSpotOrder", "exchangeVenueTransfer", "sign", "send"} {
		if child.CallExchangeReadAt(context.Background(), child.Generation(), method, struct{}{}, nil) == nil || exchangeReadMethod(method) {
			t.Fatal("unapproved method acquired exchange read cancellation", method)
		}
	}
	if child.CallExchangeReadAt(nil, child.Generation(), "exchangeInventory", struct{}{}, nil) == nil {
		t.Fatal("exchange observation accepted a missing context")
	}
	foreign := &Child{SelfRole: "--internal-signer"}
	if foreign.CallExchangeReadAt(context.Background(), foreign.Generation(), "exchangeInventory", struct{}{}, nil) == nil {
		t.Fatal("signer role acquired public observation cancellation")
	}
	ctx, cancel := context.WithCancel(context.Background())
	child.mu.Lock()
	result := make(chan error, 1)
	go func() {
		result <- child.CallExchangeReadAt(ctx, child.Generation(), "exchangeInventory", struct{}{}, nil)
	}()
	cancel()
	child.mu.Unlock()
	if err := historyResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatal("prequeued cancellation was lost", err)
	}
	child.life.Lock()
	defer child.life.Unlock()
	if child.cmd != nil || child.counter != 0 {
		t.Fatal("forbidden/cancelled observation started a child or wrote a request")
	}
}

func TestExchangeReadCannotRequestValidPromptOrActivity(t *testing.T) {
	for _, method := range exchangeObservationMethods {
		for _, frame := range []string{"prompt", "activity"} {
			t.Run(method+"/"+frame, func(t *testing.T) {
				child := historyChild(t)
				prompts, activity := 0, 0
				child.OnPrompt = func(json.RawMessage) error { prompts++; return errors.New("forbidden fixture prompt") }
				child.OnActivity = func() { activity++ }
				generation := child.Generation()
				if err := child.CallExchangeReadAt(context.Background(), generation, method, map[string]string{"UnexpectedFrame": frame}, nil); err == nil || prompts != 0 || activity != 0 || child.Generation() == generation {
					t.Fatal("read-only observation acquired prompt or inactivity authority", err, prompts, activity)
				}
			})
		}
	}
}

func TestLateExchangeReadCancellationCannotInterruptSend(t *testing.T) {
	for _, method := range exchangeObservationMethods {
		t.Run(method, func(t *testing.T) {
			child := historyChild(t)
			old, cancel := context.WithCancel(context.Background())
			defer cancel()
			generation := child.Generation()
			if err := child.CallExchangeReadAt(old, generation, method, struct{}{}, nil); err != nil {
				t.Fatal(err)
			}
			directory := t.TempDir()
			ready, release := filepath.Join(directory, "send-ready"), filepath.Join(directory, "send-release")
			result := make(chan error, 1)
			go func() {
				result <- child.CallAt(generation, "send", map[string]string{"Ready": ready, "Release": release}, nil)
			}()
			waitHistoryPeer(t, ready)
			cancel()
			if child.CancelHistory() == nil {
				t.Fatal("send inherited observation cancellation authority")
			}
			select {
			case err := <-result:
				t.Fatal("late observation cancellation interrupted a send", err)
			case <-time.After(20 * time.Millisecond):
			}
			if err := os.WriteFile(release, []byte("public explicit fixture release"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := historyResult(t, result); err != nil || child.Generation() != generation {
				t.Fatal("later send response/session changed", err)
			}
		})
	}
}

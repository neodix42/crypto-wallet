package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestIntentsObservationsCancelOnlyTheirOriginalRead(t *testing.T) {
	for _, method := range []string{"intentsAssets", "intentsQuote", "intentsStatus", "intentsList"} {
		t.Run(method, func(t *testing.T) {
			child := historyChild(t)
			generation := child.Generation()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ready := filepath.Join(t.TempDir(), "intents-read-ready")
			result := make(chan error, 1)
			go func() {
				result <- child.CallIntentsReadAt(ctx, generation, method, map[string]any{"Block": true, "Ready": ready}, nil)
			}()
			waitHistoryPeer(t, ready)
			cancel()
			if err := historyResult(t, result); !errors.Is(err, context.Canceled) {
				t.Fatal("read did not cancel", err)
			}
			var next struct{ OK bool }
			if err := child.CallAt(generation, "snapshot", struct{}{}, &next); err != nil || !next.OK || child.Generation() != generation {
				t.Fatal("cancel discarded session/next response", err)
			}
			if child.CancelHistory() == nil {
				t.Fatal("finished read retained cancellation authority")
			}
		})
	}
}
func TestIntentsReadCannotPromptOrEmitActivity(t *testing.T) {
	for _, method := range []string{"intentsAssets", "intentsQuote", "intentsStatus", "intentsList"} {
		for _, frame := range []string{"prompt", "activity"} {
			t.Run(method+"/"+frame, func(t *testing.T) {
				child := historyChild(t)
				prompts, activities := 0, 0
				child.OnPrompt = func(json.RawMessage) error { prompts++; return errors.New("forbidden") }
				child.OnActivity = func() { activities++ }
				generation := child.Generation()
				if err := child.CallIntentsReadAt(context.Background(), generation, method, map[string]string{"UnexpectedFrame": frame}, nil); err == nil || prompts != 0 || activities != 0 || child.Generation() == generation {
					t.Fatal("observation gained approval/activity authority", err, prompts, activities)
				}
			})
		}
	}
}
func TestIntentsReadWrapperCannotCancelReviewOrOtherMethods(t *testing.T) {
	child := historyChild(t)
	for _, method := range []string{"intentsReview", "intentsExecute", "prepare", "sign", "broadcast", "exchangeAutomaticSwapExecute", "snapshot"} {
		if child.CallIntentsReadAt(context.Background(), child.Generation(), method, struct{}{}, nil) == nil || intentsReadMethod(method) {
			t.Fatal("write or unrelated read acquired intents read transport", method)
		}
	}
	if child.CallIntentsReadAt(nil, child.Generation(), "intentsAssets", struct{}{}, nil) == nil {
		t.Fatal("nil context accepted")
	}
	foreign := &Child{SelfRole: "--internal-signer"}
	if foreign.CallIntentsReadAt(context.Background(), 0, "intentsAssets", struct{}{}, nil) == nil {
		t.Fatal("signer acquired public observation transport")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := child.CallIntentsReadAt(ctx, child.Generation(), "intentsAssets", struct{}{}, nil); !errors.Is(err, context.Canceled) {
		t.Fatal("prequeued cancellation lost", err)
	}
	child.life.Lock()
	defer child.life.Unlock()
	if child.cmd != nil || child.counter != 0 {
		t.Fatal("forbidden/prequeued cancelled calls started child")
	}
}

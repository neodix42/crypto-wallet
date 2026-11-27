package supervisor

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
)

func TestStakingPortfolioReadPreemptsWithoutRestartOrFundsCancellation(t *testing.T) {
	child := historyChild(t)
	generation := child.Generation()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ready := filepath.Join(t.TempDir(), "portfolio-ready")
	result := make(chan error, 1)
	go func() {
		result <- child.CallStakingPortfolioAt(ctx, generation, map[string]any{"Block": true, "Ready": ready}, nil)
	}()
	waitHistoryPeer(t, ready)
	cancel()
	if err := historyResult(t, result); !errors.Is(err, context.Canceled) {
		t.Fatal("portfolio read did not return context cancellation", err)
	}
	var next struct{ OK bool }
	if err := child.CallAt(generation, "snapshot", struct{}{}, &next); err != nil || !next.OK || child.Generation() != generation {
		t.Fatal("read cancellation restarted the signer or consumed the next response", err)
	}
	for _, method := range []string{"prepareNearStaking", "prepare", "send", "retry", "sign"} {
		if cancellableReadMethod(method) {
			t.Fatal("staking observation granted cancellation of a funds operation", method)
		}
	}
	if child.CallStakingPortfolioAt(nil, generation, struct{}{}, nil) == nil {
		t.Fatal("context-free pool read acquired cancellation authority")
	}
	signer := &Child{SelfRole: "--internal-signer"}
	if signer.CallStakingPortfolioAt(context.Background(), signer.Generation(), struct{}{}, nil) == nil {
		t.Fatal("signer role acquired provider-read cancellation")
	}
}

func TestStakingPortfolioReadCannotRequestApprovalOrExtendInactivity(t *testing.T) {
	for _, frame := range []string{"prompt", "activity"} {
		t.Run(frame, func(t *testing.T) {
			child := historyChild(t)
			prompts := 0
			child.OnPrompt = func(json.RawMessage) error { prompts++; return nil }
			generation := child.Generation()
			if err := child.CallStakingPortfolioAt(context.Background(), generation, map[string]string{"UnexpectedFrame": frame}, nil); err == nil || prompts != 0 || child.Generation() == generation {
				t.Fatal("public staking read acquired a private prompt or inactivity extension", err)
			}
		})
	}
}

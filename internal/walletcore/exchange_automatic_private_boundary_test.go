package walletcore

import (
	"strings"
	"testing"
)

func TestAutomaticWithdrawalTerminalCheckpointIsNotAPublicAction(t *testing.T) {
	adapter := &publicAdapter{}
	c, path := fakeCoordinator(t, adapter, nil)
	if _, err := c.handle(message("exchangeAutomaticCompleteWithdrawal", map[string]string{"id": strings.Repeat("1", 32), "operationId": strings.Repeat("2", 32)})); err == nil {
		t.Fatal("renderer obtained the private terminal checkpoint API")
	}
	if calls, ok := readPublicState(t, path)["calls"].([]any); ok {
		for _, call := range calls {
			if call == "exchangeAutomaticCompleteWithdrawal" {
				t.Fatal("public action reached private signer completion dispatch")
			}
		}
	}
	if adapter.prepares != 0 || adapter.submits != 0 || adapter.reconciles != 0 {
		t.Fatal("private-only method caused a public wallet operation")
	}
}

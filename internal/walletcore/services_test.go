package walletcore

import (
	"errors"
	"testing"

	"localwallet/internal/intents/oneclick"
	"localwallet/internal/ipc"
	"localwallet/internal/supervisor"
)

func TestTrustedSessionUsesCoreLifecycleAndStrictPublicRequestBoundary(t *testing.T) {
	s := NewSession(&supervisor.Child{Environment: "mainnet"}, Services{})
	t.Cleanup(s.Close)
	generation := s.Generation()
	for _, test := range []struct {
		method string
		body   any
	}{
		{"lock", map[string]bool{"unexpected": true}},
		{"activity", map[string]string{"secret": "PUBLIC-FIXTURE"}},
		{"", struct{}{}},
		{"status", nil},
		{"status", make(chan int)},
	} {
		if err := s.Call(test.method, test.body, nil); ipc.ClassifyErrorCode(err) != "INVALID_ARGUMENT" || s.Generation() != generation {
			t.Fatal("in-process backend weakened public framing or changed lifecycle", err)
		}
	}
	if err := s.ReplyPrompt([]byte(`{"promptId":"unused","accepted":true}`)); err == nil {
		t.Fatal("reply without current core prompt capability succeeded")
	}
	if err := s.Call("lock", struct{}{}, nil); err != nil || s.Generation() != generation {
		t.Fatal("normal lock replaced the coordinator process generation", err)
	}
	s.Kill()
	if err := s.CallAt(generation, "networks", struct{}{}, nil); ipc.ClassifyErrorCode(err) != "REQUEST_CANCELLED" {
		t.Fatal("queued old-epoch request survived lock", err)
	}
	s.Close()
	s.Close()
	if err := s.Call("networks", struct{}{}, nil); ipc.ClassifyErrorCode(err) != "REQUEST_CANCELLED" {
		t.Fatal("closed backend accepted another call", err)
	}
}

func TestTrustedSessionDefaultVerifierRetainsProductionManagerPin(t *testing.T) {
	s := NewSession(&supervisor.Child{Environment: "mainnet"}, Services{})
	t.Cleanup(s.Close)
	raw, err := intentsFixtureSigned(oneclick.QuoteResponse{QuoteRequest: oneclick.QuoteRequest{}, Quote: oneclick.Quote{}})
	if err != nil {
		t.Fatal("could not construct detached signature", err)
	}
	_, err = s.core.storedIntentsQuote(raw)
	if !errors.Is(err, oneclick.ErrInvalidSignature) {
		t.Fatal("default trusted session accepted the fixture manager", err)
	}
	if s.core.verifyIntents != nil || s.core.newIntents != nil || s.core.intentsNow != nil {
		t.Fatal("zero services installed an alternate production dependency")
	}
}

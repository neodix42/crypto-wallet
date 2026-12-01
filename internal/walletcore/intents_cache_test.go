package walletcore

import (
	"context"
	"localwallet/internal/intents/oneclick"
	"testing"
	"time"
)

func TestIntentsObservationRetentionNeverDeletesStaticFundingEvidence(t *testing.T) {
	now := time.Now()
	s := &intentsSession{catalogue: []oneclick.Token{{AssetID: "old", Price: "1"}}, observed: now.Add(-6 * time.Minute), drafts: map[string]*intentsDraft{"old": {created: now.Add(-24 * time.Hour), started: true, quote: oneclick.QuoteResponse{Raw: []byte(`{"private":"not-retained"}`)}}, "recent": {created: now.Add(-6 * time.Minute), view: intentsFlow{State: "FAILED"}, quote: oneclick.QuoteResponse{Raw: []byte(`{"preview":1}`)}}, "fresh": {created: now, quote: oneclick.QuoteResponse{Raw: []byte(`{"preview":2}`)}}}}
	s.purge(now)
	if len(s.catalogue) != 0 || !s.observed.IsZero() || s.drafts["old"] != nil || len(s.drafts["recent"].quote.Raw) != 0 || s.drafts["recent"].view.State != "FAILED" || len(s.drafts["fresh"].quote.Raw) == 0 {
		t.Fatal("API cache retention dropped recovery or kept an expired observation")
	}
}

func TestIntentsSessionCancellationPurgesProviderObservations(t *testing.T) {
	s := &intentsSession{catalogue: []oneclick.Token{{AssetID: "observation"}}, drafts: map[string]*intentsDraft{"preview": {}}, poll: map[string]time.Time{"original": time.Now()}, attempts: map[string]int{"original": 1}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.cleanObservations(ctx); close(done) }()
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("session cancellation did not release observation cache")
	}
	if s.catalogue != nil || s.drafts != nil || len(s.poll) != 0 || len(s.attempts) != 0 {
		t.Fatal("closed session retained provider observations")
	}
}

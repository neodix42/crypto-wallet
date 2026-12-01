package walletcore

import (
	"context"
	"localwallet/internal/intents/oneclick"
	"time"
)

// Called with the session mutex held. API observations have bounded lifetimes;
// only immutable journaled operation evidence lives in the encrypted vault.
func (s *intentsSession) purge(now time.Time) {
	if !s.observed.IsZero() && now.Sub(s.observed) >= 5*time.Minute {
		clear(s.catalogue)
		s.catalogue = nil
		s.observed = time.Time{}
	}
	for id, draft := range s.drafts {
		if now.Sub(draft.created) >= 5*time.Minute {
			draft.quote = oneclick.QuoteResponse{}
		}
		if now.Sub(draft.created) >= 23*time.Hour {
			delete(s.drafts, id)
		}
	}
}

func (s *intentsSession) cleanObservations(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			s.mu.Lock()
			clear(s.catalogue)
			s.catalogue = nil
			clear(s.drafts)
			s.drafts = nil
			clear(s.poll)
			clear(s.attempts)
			clear(s.sourceObserved)
			s.mu.Unlock()
			return
		case now := <-ticker.C:
			s.mu.Lock()
			s.purge(now)
			s.mu.Unlock()
		}
	}
}

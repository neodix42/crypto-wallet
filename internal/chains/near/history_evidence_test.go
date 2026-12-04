package near

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestNEARHistoryCandidateSignerAvailabilityNeverRetriesAndMalformedBindingsFail(t *testing.T) {
	for _, mode := range []string{"rate-limit", "malformed-json", "missing-data", "wrong-hash", "invalid-signer", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			f := newHistoricalFixture(t, false)
			position, err := f.adapter.historyPosition(context.Background(), f.account, "")
			if err != nil {
				t.Fatal(err)
			}
			position.Phase = "receipts"
			var candidate historicalCandidate
			raw, _ := json.Marshal(f.candidate(31, "receipts"))
			_ = json.Unmarshal(raw, &candidate)
			reads := 0
			f.index = func(w http.ResponseWriter, r *http.Request) {
				reads++
				switch mode {
				case "rate-limit":
					w.WriteHeader(http.StatusTooManyRequests)
				case "malformed-json":
					_, _ = w.Write([]byte(`{"data":`))
				case "missing-data":
					_, _ = w.Write([]byte(`{"data":null}`))
				case "wrong-hash":
					_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"transaction_hash": historyHash(30), "signer_account_id": "sender.testnet"}})
				case "invalid-signer":
					_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"transaction_hash": candidate.Hash, "signer_account_id": "INVALID"}})
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if mode == "cancelled" {
				cancel()
			}
			cache := map[string]historicalObservation{}
			attempted := map[string]bool{}
			missing, err := f.adapter.historicalCandidateEvidence(ctx, f.adapter, f.account, candidate, position, cache, attempted)
			if mode == "rate-limit" {
				if err != nil || !missing || len(cache) != 0 {
					t.Fatal("rate limit became evidence or fatal instead of partial", missing, err)
				}
				missing, err = f.adapter.historicalCandidateEvidence(ctx, f.adapter, f.account, candidate, position, cache, attempted)
				if err != nil || !missing || reads != 1 {
					t.Fatal("another index replayed an unavailable exact lookup", reads, missing, err)
				}
			} else if mode == "cancelled" {
				if !errors.Is(err, context.Canceled) {
					t.Fatal("cancelled signer lookup continued", err)
				}
			} else if err == nil {
				t.Fatal("malformed signer binding became a partial/valid observation", mode)
			}
		})
	}
}

func TestNEARHistoryPreparedTokenMaskAndRuntimeFailuresRemainUnknownOrFailClosed(t *testing.T) {
	for _, mode := range []string{"unavailable-initial", "changed-pinned", "unverified-pinned", "out-of-mask", "duplicate-policy", "all32"} {
		t.Run(mode, func(t *testing.T) {
			f := newHistoricalFixture(t, true)
			position, err := f.adapter.historyPosition(context.Background(), f.account, "")
			if err != nil {
				t.Fatal(err)
			}
			policyIndex := 0
			for i, policy := range f.adapter.tokens {
				if policy.Network == f.account.Network {
					policyIndex = i
					break
				}
			}
			switch mode {
			case "unavailable-initial", "changed-pinned":
				f.adapter.tokens[policyIndex].CodeHash = historyHash(99)
				if mode == "changed-pinned" {
					position.Pinned = true
					position.Tokens = 1
				}
			case "unverified-pinned":
				position.Pinned = true
			case "out-of-mask":
				position.Tokens = 2
			case "duplicate-policy":
				f.adapter.tokens = append(f.adapter.tokens, f.adapter.tokens[policyIndex])
			case "all32":
				for i := 1; i < 32; i++ {
					f.adapter.tokens = append(f.adapter.tokens, tokenPolicy(fmt.Sprintf("token%d.testnet", i), 6))
				}
			}
			prepared, err := f.adapter.prepareHistoricalReader(context.Background(), f.account, &position)
			switch mode {
			case "changed-pinned", "out-of-mask", "duplicate-policy":
				if err == nil || prepared != nil {
					t.Fatal("changed pinned runtime/mask/policy was accepted", mode, position)
				}
			case "all32":
				if err != nil || position.Tokens != uint64(^uint32(0)) || !position.Pinned || len(prepared.reader.tokens) != 32 {
					t.Fatal("32-policy exact mask overflowed or skipped runtime verification", position, err)
				}
			default:
				if err != nil || prepared == nil || len(prepared.reader.tokens) != 0 || position.Tokens != 0 || !strings.Contains(prepared.scope, "remains unknown") {
					t.Fatal("unverified token gained prepared authority", position, prepared, err)
				}
			}
		})
	}
}

func TestNEARHistoryPreparedArchiveStillRequiresCurrentIdentityAndExactFrozenHead(t *testing.T) {
	for _, scenario := range []string{"archive-network", "archive-anchor"} {
		t.Run(scenario, func(t *testing.T) {
			f := newHistoricalFixture(t, false)
			local, _ := url.Parse(f.adapter.endpoints[f.account.Network])
			f.adapter.endpoints[f.account.Network] = "https://rpc.testnet.near.org"
			f.adapter.client.HTTP.Transport = incomingArchiveTransport{base: http.DefaultTransport, local: local, seen: map[string]int{}, scenario: scenario}
			position, err := f.adapter.historyPosition(context.Background(), f.account, "")
			if err != nil {
				t.Fatal(err)
			}
			if prepared, err := f.adapter.prepareHistoricalReader(context.Background(), f.account, &position); err == nil || prepared != nil {
				t.Fatal("shared reader accepted wrong archive chain/head", scenario)
			}
		})
	}
}

package ton

import (
	"context"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

// The configured URL activates the real unauthenticated TON Center scheduler;
// this transport sends every byte only to the existing disposable local RPC.
type intentsDelayedTONTransport struct {
	local *url.URL
	calls atomic.Int32
}

func (r *intentsDelayedTONTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	r.calls.Add(1)
	timer := time.NewTimer(300 * time.Millisecond)
	defer timer.Stop()
	select {
	case <-request.Context().Done():
		return nil, request.Context().Err()
	case <-timer.C:
	}
	copy := request.Clone(request.Context())
	copy.URL = new(url.URL)
	*copy.URL = *r.local
	copy.Host = r.local.Host
	return http.DefaultTransport.RoundTrip(copy)
}

func TestTONIntentsJettonReconcileHonorsContextAndPublicPacingBudget(t *testing.T) {
	for _, budget := range []time.Duration{8 * time.Second, 25 * time.Second} {
		t.Run(budget.String(), func(t *testing.T) {
			graph := jettonReceiptFixture(t)
			graph.store(t)
			local, err := url.Parse(graph.a.endpoints["ton-mainnet"].URL)
			if err != nil {
				t.Fatal(err)
			}
			transport := &intentsDelayedTONTransport{local: local}
			graph.a.publicScheduler = newPublicRateScheduler()
			if err := graph.a.Configure("ton-mainnet", Endpoint{URL: "https://toncenter.com/api/v2/jsonRPC", Client: &http.Client{Transport: transport}}); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), budget)
			defer cancel()
			started := time.Now()
			receipt, err := graph.a.Reconcile(ctx, graph.p, graph.s)
			elapsed := time.Since(started)
			t.Logf("local synthetic read: budget=%s elapsed=%s RPCs=%d receipt=%s", budget, elapsed, transport.calls.Load(), receipt.State)
			if budget == 8*time.Second {
				if err == nil || ctx.Err() != context.DeadlineExceeded || receipt.State == "CONFIRMED" || elapsed > 11*time.Second || transport.calls.Load() < 6 {
					t.Fatal("short source budget did not expose the paced multi-RPC bound", receipt, err, ctx.Err(), elapsed, transport.calls.Load())
				}
			} else if err != nil || receipt.State != "CONFIRMED" || receipt.Identity != graph.s.Identity || receipt.SourceTransaction == "" || receipt.SourceTokenTransaction == "" || receipt.Block == "" || elapsed > budget+3*time.Second || transport.calls.Load() < 7 {
				t.Fatal("bounded paced control lost exact canonical jetton delivery", receipt, err, elapsed, transport.calls.Load())
			}
			if graph.rpc.send != 0 {
				t.Fatal("reconciliation broadcast a replacement payment", graph.rpc.send)
			}
		})
	}
}

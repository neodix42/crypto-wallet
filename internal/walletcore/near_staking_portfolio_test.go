package walletcore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
)

func TestNEARStakingPortfolioCoordinatorIsReadOnlyOwnedAndStrictlyBound(t *testing.T) {
	c, path, calls := stakingCoordinator(t)
	hash := base58.Encode(make([]byte, 32))
	body := map[string]any{"accountId": "near-testnet:0", "blockHash": hash, "pools": []string{"test.pool.f863973.m0"}}
	before := readPublicState(t, path)
	observed, err := c.handle(message("nearStakingPortfolio", body))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := observed.(near.StakingPortfolio)
	if !ok || result.AccountID != "near-testnet:0" || result.BlockHash != hash || len(result.Pools) != 1 || result.Pools[0].State == nil || result.Pools[0].State.Staked != "10000000000000000000000000" || calls.Load() != 3 {
		t.Fatal("portfolio route lost its exact owned-account/block/pool binding", result, calls.Load())
	}
	after := readPublicState(t, path)
	for _, call := range after["calls"].([]any) {
		if call != "snapshot" {
			t.Fatal("read-only portfolio acquired a signer mutation", call)
		}
	}
	delete(before, "calls")
	delete(after, "calls")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("staking observation modified signer state")
	}
	for _, fields := range []map[string]any{
		{"accountId": "foreign", "blockHash": hash, "pools": []string{"test.pool.f863973.m0"}},
		{"accountId": "near-testnet:0", "blockHash": "unverified", "pools": []string{"test.pool.f863973.m0"}},
		{"accountId": "near-testnet:0", "blockHash": hash, "pools": []string{"astro-stakers.poolv1.near"}},
		{"accountId": "near-testnet:0", "blockHash": hash, "pools": []string{}},
		{"accountId": "near-testnet:0", "blockHash": hash, "pools": make([]string, near.StakingPortfolioPoolLimit+1)},
		{"accountId": "near-testnet:0", "blockHash": hash, "pools": []string{"test.pool.f863973.m0"}, "action": "withdraw_all"},
	} {
		count := calls.Load()
		if _, err := c.handle(message("nearStakingPortfolio", fields)); err == nil || calls.Load() != count {
			t.Fatal("invalid scope reached a provider or accepted transaction fields", fields, err)
		}
	}
}

func TestNEARStakingPortfolioCancellationStopsOnlyOriginalRead(t *testing.T) {
	c, _, _ := stakingCoordinator(t)
	started := make(chan struct{}, 1)
	stopped := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Method string }
		_ = json.NewDecoder(r.Body).Decode(&request)
		if request.Method == "status" {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "wallet", "result": map[string]any{"chain_id": "testnet", "sync_info": map[string]any{"syncing": false, "latest_block_time": time.Now().UTC().Format(time.RFC3339Nano)}}})
			return
		}
		if request.Method != "block" {
			t.Error("portfolio cancellation reached a funds method", request.Method)
			return
		}
		started <- struct{}{}
		<-r.Context().Done()
		stopped <- struct{}{}
	}))
	defer server.Close()
	if err := c.adapters[0].(*near.Adapter).SetEndpoint("near-testnet", server.URL); err != nil {
		t.Fatal(err)
	}
	request := message("nearStakingPortfolio", map[string]any{"accountId": "near-testnet:0", "blockHash": base58.Encode(make([]byte, 32)), "pools": []string{"test.pool.f863973.m0"}})
	defer func() { _ = c.cancelHistory(historyControlMessage(request)) }()
	other, stop := c.networkContext(time.Minute)
	defer stop()
	generation := c.child.Generation()
	result := make(chan error, 1)
	go func() { _, err := c.handle(request); result <- err }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("pool read did not reach the provider")
	}
	foreign := historyControlMessage(request)
	foreign.ID += "-foreign"
	if c.cancelHistory(foreign) == nil {
		t.Fatal("foreign request acquired read cancellation authority")
	}
	if err := c.cancelHistory(historyControlMessage(request)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if ipc.PublicErrorCode(err) != "REQUEST_CANCELLED" || other.Err() != nil || c.child.Generation() != generation {
			t.Fatal("pool cancellation locked the wallet or affected another operation", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("pool read did not honor exact-request cancellation")
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("provider request remained alive after cancellation")
	}
}

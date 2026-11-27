package near

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/model"
)

func portfolioAdapterFixture(t *testing.T, mode string) (*Adapter, model.Account, string, *atomic.Int32) {
	t.Helper()
	account, err := New().Derive(seed(), 0, "near-testnet")
	if err != nil {
		t.Fatal(err)
	}
	hash := base58.Encode(make([]byte, 32))
	calls := new(atomic.Int32)
	adapter, server := nearServer(t, func(method string, params map[string]json.RawMessage) (any, *rpcError) {
		calls.Add(1)
		switch method {
		case "status":
			return map[string]any{"chain_id": "testnet", "sync_info": map[string]any{"syncing": false, "latest_block_time": time.Now().UTC().Format(time.RFC3339Nano)}}, nil
		case "block":
			var requested string
			_ = json.Unmarshal(params["block_id"], &requested)
			if requested != hash {
				t.Error("portfolio did not resolve the native balance's exact block")
			}
			observed, stamp := hash, time.Now().UnixNano()
			if mode == "wrong-resolved-block" {
				observed = base58.Encode(bytes32(1))
			}
			if mode == "stale-block" {
				stamp = time.Now().Add(-3 * time.Minute).UnixNano()
			}
			return map[string]any{"header": map[string]any{"hash": observed, "height": 123, "timestamp_nanosec": stamp}}, nil
		case "query":
			var kind, pool, method, requested, args string
			for name, target := range map[string]*string{"request_type": &kind, "account_id": &pool, "method_name": &method, "block_id": &requested, "args_base64": &args} {
				_ = json.Unmarshal(params[name], target)
			}
			raw, _ := base64.StdEncoding.DecodeString(args)
			if kind != "call_function" || method != "get_account" || requested != hash || string(raw) != `{"account_id":"`+account.Address+`"}` {
				t.Error("pool read escaped its exact block/account/get_account binding")
			}
			data := `{"account_id":"` + account.Address + `","staked_balance":"2000000000000000000000000","unstaked_balance":"1000000000000000000000000","can_withdraw":true}`
			observed, height := hash, 123
			if pool == "bad.pool.f863973.m0" {
				switch mode {
				case "unavailable":
					return nil, &rpcError{Code: -32000}
				case "wrong-account":
					data = strings.Replace(data, account.Address, "foreign.testnet", 1)
				case "wrong-block":
					observed = base58.Encode(bytes32(1))
				case "wrong-height":
					height++
				case "negative":
					data = strings.Replace(data, `"2000000000000000000000000"`, `"-1"`, 1)
				case "overflow":
					data = strings.Replace(data, `"2000000000000000000000000"`, `"340282366920938463463374607431768211456"`, 1)
				case "sum-overflow":
					data = strings.Replace(data, `"2000000000000000000000000"`, `"340282366920938463463374607431768211455"`, 1)
				case "duplicate-field":
					data = strings.Replace(data, `"can_withdraw":true`, `"can_withdraw":true,"can_withdraw":false`, 1)
				}
			}
			values := make([]int, len(data))
			for index := range data {
				values[index] = int(data[index])
			}
			return map[string]any{"result": values, "block_hash": observed, "block_height": height}, nil
		default:
			t.Error("staking portfolio attempted a non-read method", method)
			return nil, &rpcError{Code: -1}
		}
	})
	t.Cleanup(server.Close)
	return adapter, account, hash, calls
}

func bytes32(first byte) []byte {
	value := make([]byte, 32)
	value[0] = first
	return value
}

func TestStakingPortfolioBindsAllPoolsToLiquidBlockAndIsolatesMalformedPool(t *testing.T) {
	for _, mode := range []string{"valid", "unavailable", "wrong-account", "wrong-block", "wrong-height", "negative", "overflow", "sum-overflow", "duplicate-field"} {
		t.Run(mode, func(t *testing.T) {
			adapter, account, hash, calls := portfolioAdapterFixture(t, mode)
			pools := []string{"good.pool.f863973.m0", "bad.pool.f863973.m0", "good.pool.f863973.m0"}
			result, err := adapter.StakingPortfolio(context.Background(), account, pools, hash)
			if err != nil || !ValidStakingPortfolio(result, account, pools, hash) || len(result.Pools) != 2 || calls.Load() != 4 {
				t.Fatal("portfolio lost exact binding, deduplication or bounded read scope", result, calls.Load(), err)
			}
			good := result.Pools[0]
			if good.State == nil || good.State.Staked != "2000000000000000000000000" || good.State.Unstaked != "1000000000000000000000000" || good.Error != "" {
				t.Fatal("one failed pool erased the successful observation")
			}
			if mode == "valid" {
				if result.Pools[1].State == nil || result.Pools[1].Error != "" {
					t.Fatal("second valid pool not observed")
				}
			} else if result.Pools[1].State != nil || result.Pools[1].Error != StakingPoolUnavailable {
				t.Fatal("malformed/unavailable pool became a verified zero or leaked its provider error")
			}
		})
	}
}

func TestStakingPortfolioRejectsInvalidScopeAndStaleLiquidBlocks(t *testing.T) {
	for _, mode := range []string{"no-pools", "too-many", "wrong-network", "bad-hash", "wrong-descriptor", "wrong-resolved-block", "stale-block", "cancelled"} {
		t.Run(mode, func(t *testing.T) {
			adapter, account, hash, calls := portfolioAdapterFixture(t, mode)
			pools := []string{"good.pool.f863973.m0"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch mode {
			case "no-pools":
				pools = nil
			case "too-many":
				pools = make([]string, StakingPortfolioPoolLimit+1)
			case "wrong-network":
				pools[0] = "good.poolv1.near"
			case "bad-hash":
				hash = "unverified-block"
			case "wrong-descriptor":
				account.Address = "foreign.testnet"
			case "cancelled":
				cancel()
			}
			if result, err := adapter.StakingPortfolio(ctx, account, pools, hash); err == nil || len(result.Pools) != 0 {
				t.Fatal("invalid portfolio request became observed funds", result)
			}
			if mode != "wrong-resolved-block" && mode != "stale-block" && calls.Load() != 0 {
				t.Fatal("invalid request reached a provider", calls.Load())
			}
		})
	}
}

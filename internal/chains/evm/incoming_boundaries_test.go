package evm

import (
	"encoding/json"
	"strings"
	"testing"
)

// These cases alter serialized transaction/receipt/call-tracer evidence at
// its read boundary. None may turn unavailable or inconsistent evidence into
// spendable delivery, query an account balance, or submit a transaction.
func TestKnownEVMIncomingRejectsUnavailableRuntimeAndChangedAnchors(t *testing.T) {
	for _, kind := range []string{"invalid-hash", "invalid-account", "missing-receipt", "canonical-read-failed", "native-code-unavailable", "delegated-owner", "historical-token-runtime", "self-token-transfer", "head-reorg", "head-read-failed"} {
		t.Run(kind, func(t *testing.T) {
			id := "ethereum-mainnet:native"
			if kind == "historical-token-runtime" || kind == "self-token-transfer" {
				id = USDTAsset
			}
			f := newIncomingFixture(t, "ethereum-mainnet", id, kind == "head-read-failed")
			switch kind {
			case "invalid-hash":
				f.hash = "0xnot-a-transaction-hash"
			case "invalid-account":
				f.h.account.Address = "0xnot-an-owned-address"
			case "missing-receipt":
				f.h.receipt = func(string) any { return nil }
			case "canonical-read-failed":
				old := f.h.block
				f.h.block = func(tag string) any {
					if tag == "finalized" {
						f.h.f.rpcError = "eth_getBlockByNumber"
					}
					return old(tag)
				}
			case "native-code-unavailable":
				f.h.f.rpcError = "eth_getCode"
			case "delegated-owner":
				f.h.f.override["eth_getCode"] = "0xef01001111111111111111111111111111111111111111"
			case "historical-token-runtime":
				old := f.h.f.intercept
				f.h.f.intercept = func(method string, args []json.RawMessage) (any, bool) {
					var tag string
					if method == "eth_getCode" && len(args) == 2 && json.Unmarshal(args[1], &tag) == nil && tag == "0x1" {
						return "0x6000", true
					}
					return old(method, args)
				}
			case "self-token-transfer":
				log := f.receipt["logs"].([]any)[0].(map[string]any)
				topics := log["topics"].([]any)
				topics[1] = topics[2]
			case "head-reorg":
				old, reads := f.h.block, 0
				f.h.block = func(tag string) any {
					if tag == "0x1000" {
						reads++
						if reads == 2 {
							return map[string]any{"number": tag, "hash": indexedID(777)}
						}
					}
					return old(tag)
				}
			case "head-read-failed":
				old := f.h.f.intercept
				f.h.f.intercept = func(method string, args []json.RawMessage) (any, bool) {
					if method == "debug_traceTransaction" {
						f.h.f.rpcError = "eth_getBlockByNumber"
					}
					return old(method, args)
				}
			}
			r, err := f.run()
			if err == nil || r.State != "UNKNOWN" || len(r.Transfers) != 0 {
				t.Fatal("unavailable or changed proof became final incoming delivery", r, err)
			}
			assertIncomingReadOnly(t, f)
		})
	}
}

func TestKnownEVMIncomingRejectsInvalidTraceBytesAndImpossibleWalletCalls(t *testing.T) {
	for _, kind := range []string{"invalid-root-data", "missing-data-prefix", "oversized-data", "short-child-address", "nonhex-child-address", "static-descendant-value", "selfdestruct-children", "owned-EOA-children", "reverted-descendant-overflow"} {
		t.Run(kind, func(t *testing.T) {
			f := newIncomingFixture(t, "ethereum-mainnet", "ethereum-mainnet:native", true)
			payment := f.trace["calls"].([]any)[0].(map[string]any)
			switch kind {
			case "invalid-root-data":
				f.trace["input"] = "0xzz"
			case "missing-data-prefix":
				f.trace["input"] = "12345678"
			case "oversized-data":
				f.trace["input"] = "0x" + strings.Repeat("00", 64<<10)
			case "short-child-address":
				payment["to"] = "0x1234"
			case "nonhex-child-address":
				payment["to"] = "0x" + strings.Repeat("z", 40)
			case "static-descendant-value":
				bridge := f.trace["to"]
				f.trace["calls"] = []any{map[string]any{"type": "STATICCALL", "from": bridge, "to": bridge, "value": "0x0", "calls": []any{payment}}}
			case "selfdestruct-children":
				payment["type"] = "SELFDESTRUCT"
				payment["calls"] = []any{map[string]any{"error": "reverted"}}
			case "owned-EOA-children":
				payment["calls"] = []any{map[string]any{"error": "reverted"}}
			case "reverted-descendant-overflow":
				payment["error"] = "reverted"
				payment["calls"] = []any{map[string]any{"error": strings.Repeat("x", 4097)}}
			}
			r, err := f.run()
			if err == nil || r.State != "UNKNOWN" || len(r.Transfers) != 0 {
				t.Fatal("malformed or impossible trace became spendable delivery", r, err)
			}
			assertIncomingReadOnly(t, f)
		})
	}
}

package evm

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
	"localwallet/internal/model"
)

type incomingFixture struct {
	h           *indexedHistoryFixture
	asset       model.Asset
	hash        string
	transaction map[string]any
	receipt     map[string]any
	trace       map[string]any
}

// Real locally signed EIP-1559 transaction bytes, decoded by go-ethereum, feed
// serialized JSON-RPC transaction/receipt/trace fixtures. No public node, keys,
// broadcast, balance delta, generated chain history or indexer is involved.
func newIncomingFixture(t *testing.T, network, assetID string, internal bool) *incomingFixture {
	t.Helper()
	h := newIndexedHistory(t, network)
	n, _ := h.f.a.network(network)
	selected, err := asset(n, assetID)
	if err != nil {
		t.Fatal(err)
	}
	key, err := crypto.HexToECDSA(strings.Repeat("1", 64))
	if err != nil {
		t.Fatal(err)
	}
	sender := crypto.PubkeyToAddress(key.PublicKey).Hex()
	to, value, input := common.HexToAddress(h.account.Address), big.NewInt(1000), []byte{}
	if selected.Contract != "" {
		to = common.HexToAddress(selected.Contract)
		value = new(big.Int)
		input, _ = hex.DecodeString(transferData(h.account.Address, big.NewInt(800000))[2:])
	}
	if internal {
		to = common.HexToAddress("0x3333333333333333333333333333333333333333")
		value = big.NewInt(32)
		input = []byte{0x12, 0x34, 0x56, 0x78}
	}
	chain, _ := new(big.Int).SetString(n.ChainID, 10)
	tx, err := types.SignTx(types.NewTx(&types.DynamicFeeTx{ChainID: chain, Nonce: 1, To: &to, Value: value, Gas: 100000, GasFeeCap: big.NewInt(2000000000), GasTipCap: big.NewInt(1), Data: input}), types.LatestSignerForChainID(chain), key)
	if err != nil {
		t.Fatal(err)
	}
	serialized, err := tx.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	var parsed types.Transaction
	if parsed.UnmarshalBinary(serialized) != nil || parsed.Hash() != tx.Hash() {
		t.Fatal("invalid serialized transaction fixture")
	}
	transactionJSON, _ := parsed.MarshalJSON()
	transaction := map[string]any{}
	_ = json.Unmarshal(transactionJSON, &transaction)
	transaction["from"] = sender
	transaction["blockHash"] = indexedID(500)
	transaction["blockNumber"] = "0x1"
	receipt := &types.Receipt{Type: tx.Type(), Status: types.ReceiptStatusSuccessful, TxHash: tx.Hash(), BlockHash: common.HexToHash(indexedID(500)), BlockNumber: big.NewInt(1), CumulativeGasUsed: 21000, GasUsed: 21000, Logs: []*types.Log{}}
	if selected.Contract != "" {
		receipt.Logs = []*types.Log{{Address: common.HexToAddress(selected.Contract), Topics: []common.Hash{crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")), common.BytesToHash(common.HexToAddress(sender).Bytes()), common.BytesToHash(common.HexToAddress(h.account.Address).Bytes())}, Data: word(big.NewInt(800000)), TxHash: tx.Hash(), BlockHash: receipt.BlockHash, BlockNumber: 1, Index: 5}}
	}
	receiptJSON, _ := receipt.MarshalJSON()
	receiptMap := map[string]any{}
	_ = json.Unmarshal(receiptJSON, &receiptMap)
	trace := map[string]any{"type": "CALL", "from": sender, "to": to.Hex(), "value": quantity(value), "input": "0x" + hex.EncodeToString(input), "calls": []any{}}
	if internal {
		trace["calls"] = []any{map[string]any{"type": "CALL", "from": to.Hex(), "to": h.account.Address, "value": "0x100", "input": "0x", "calls": []any{}}}
	}
	f := &incomingFixture{h: h, asset: selected, hash: tx.Hash().Hex(), transaction: transaction, receipt: receiptMap, trace: trace}
	h.tx = func(id string) any {
		if id != f.hash {
			t.Error("lookup changed original hash", id)
		}
		return f.transaction
	}
	h.receipt = func(id string) any {
		if id != f.hash {
			t.Error("receipt changed original hash", id)
		}
		return f.receipt
	}
	oldBlock := h.block
	h.block = func(tag string) any {
		if tag == "0x1" {
			return map[string]any{"number": "0x1", "hash": indexedID(500), "timestamp": "0x6553f100", "transactions": []string{f.hash}}
		}
		return oldBlock(tag)
	}
	oldIntercept := h.f.intercept
	h.f.intercept = func(method string, args []json.RawMessage) (any, bool) {
		if method == "debug_traceTransaction" {
			var id string
			var options struct {
				Tracer  string          `json:"tracer"`
				Timeout string          `json:"timeout"`
				Config  map[string]bool `json:"tracerConfig"`
			}
			if len(args) != 2 || json.Unmarshal(args[0], &id) != nil || id != f.hash || json.Unmarshal(args[1], &options) != nil || options.Tracer != "callTracer" || options.Timeout != "5s" || len(options.Config) != 1 || options.Config["onlyTopCall"] {
				t.Error("trace escaped fixed read-only bounds")
			}
			return f.trace, true
		}
		return oldIntercept(method, args)
	}
	return f
}

func (f *incomingFixture) run() (model.Receipt, error) {
	return f.h.f.a.VerifyIncoming(context.Background(), f.h.account, f.asset, f.hash)
}
func assertIncomingReadOnly(t *testing.T, f *incomingFixture) {
	t.Helper()
	if f.h.indexRequests != 0 || f.h.f.calls["eth_sendRawTransaction"] != 0 || f.h.f.calls["eth_getBalance"] != 0 || f.h.f.calls["eth_getTransactionCount"] != 0 {
		t.Fatal("incoming read scanned indexes, inferred balances or attempted spending", f.h.f.calls)
	}
}

func TestKnownEVMIncomingVerifiesSerializedNativeAndPinnedTokens(t *testing.T) {
	for _, test := range []struct{ network, token string }{{"ethereum-mainnet", USDTAsset}, {"base-mainnet", BaseUSDCAsset}, {"arbitrum-mainnet", ArbitrumUSDCAsset}, {"hyperevm-mainnet", HyperEVMUSDCAsset}} {
		for _, token := range []bool{false, true} {
			name := test.network + "/native"
			id := test.network + ":native"
			if token {
				name = test.network + "/token"
				id = test.token
			}
			t.Run(name, func(t *testing.T) {
				f := newIncomingFixture(t, test.network, id, false)
				r, err := f.run()
				if err != nil || r.State != "CONFIRMED" || r.Identity != f.hash || len(r.Transfers) != 1 || r.Transfers[0].Destination != f.h.account.Address || r.Transfers[0].Asset != f.asset || r.Timestamp != 1700000000 {
					t.Fatal("known serialized incoming proof failed", r, err)
				}
				want := "1000"
				if token {
					want = "800000"
				}
				if r.Transfers[0].Atomic != want {
					t.Fatal("received atomic amount changed", r.Transfers)
				}
				if f.h.f.calls["debug_traceTransaction"] != 0 {
					t.Fatal("plain transfer unexpectedly required a trace")
				}
				assertIncomingReadOnly(t, f)
			})
		}
	}
}

func TestKnownEVMIncomingInternalPayoutAndRefundTrace(t *testing.T) {
	for _, kind := range []string{"call", "delegate", "callcode", "selfdestruct", "reverted-extra"} {
		t.Run(kind, func(t *testing.T) {
			f := newIncomingFixture(t, "ethereum-mainnet", "ethereum-mainnet:native", true)
			bridge := f.trace["to"].(string)
			payment := f.trace["calls"].([]any)[0]
			switch kind {
			case "delegate", "callcode":
				typ := "DELEGATECALL"
				if kind == "callcode" {
					typ = "CALLCODE"
				}
				f.trace["calls"] = []any{map[string]any{"type": typ, "from": bridge, "to": "0x4444444444444444444444444444444444444444", "value": "0x20", "input": "0x", "calls": []any{payment}}}
			case "selfdestruct":
				payment.(map[string]any)["type"] = "SELFDESTRUCT"
			case "reverted-extra":
				f.trace["calls"] = []any{map[string]any{"type": "CALL", "from": bridge, "to": "0x4444444444444444444444444444444444444444", "value": "0x0", "error": "execution reverted", "calls": []any{map[string]any{"type": "CALL", "from": "0x4444444444444444444444444444444444444444", "to": f.h.account.Address, "value": "0xffff"}}}, payment}
			}
			r, err := f.run()
			if err != nil || r.State != "CONFIRMED" || len(r.Transfers) != 1 || r.Transfers[0].Atomic != "256" || r.Transfers[0].Asset != f.asset || !strings.HasPrefix(r.Transfers[0].ID, "evm-call:") {
				t.Fatal("internal exact payout/refund failed or nontransfer/reverted value counted", r, err)
			}
			if f.h.f.calls["debug_traceTransaction"] != 1 {
				t.Fatal("trace request budget changed")
			}
			assertIncomingReadOnly(t, f)
		})
	}
}

func TestKnownEVMIncomingTraceRejectsUnboundRevertedStaticAndOversizedEvidence(t *testing.T) {
	for _, kind := range []string{"root-from", "root-to", "root-value", "root-input", "root-error", "child-from", "child-value", "child-revert", "static-value", "unknown-call", "no-payout", "depth", "nodes", "bytes", "missing-trace"} {
		t.Run(kind, func(t *testing.T) {
			f := newIncomingFixture(t, "ethereum-mainnet", "ethereum-mainnet:native", true)
			payment := f.trace["calls"].([]any)[0].(map[string]any)
			switch kind {
			case "root-from":
				f.trace["from"] = "0x5555555555555555555555555555555555555555"
			case "root-to":
				f.trace["to"] = "0x5555555555555555555555555555555555555555"
			case "root-value":
				f.trace["value"] = "0x21"
			case "root-input":
				f.trace["input"] = "0xbeef"
			case "root-error":
				f.trace["error"] = "execution reverted"
			case "child-from":
				payment["from"] = "0x5555555555555555555555555555555555555555"
			case "child-value":
				payment["value"] = "-1"
			case "child-revert":
				payment["error"] = "execution reverted"
			case "static-value":
				payment["type"] = "STATICCALL"
			case "unknown-call":
				payment["type"] = "INVENTED"
			case "no-payout":
				payment["to"] = "0x5555555555555555555555555555555555555555"
			case "depth":
				call := payment
				for i := 0; i < incomingTraceDepth+1; i++ {
					call = map[string]any{"type": "CALL", "from": f.trace["to"], "to": f.trace["to"], "value": "0x0", "calls": []any{call}}
				}
				f.trace["calls"] = []any{call}
			case "nodes":
				calls := []any{}
				for i := 0; i < incomingTraceNodes+1; i++ {
					calls = append(calls, map[string]any{"error": "reverted"})
				}
				f.trace["calls"] = calls
			case "bytes":
				f.trace["padding"] = strings.Repeat("x", incomingTraceBytes)
			case "missing-trace":
				f.h.f.rpcError = "debug_traceTransaction"
			}
			r, err := f.run()
			if err == nil || r.State == "CONFIRMED" || len(r.Transfers) != 0 {
				t.Fatal("unbound internal native effects became delivery", kind, r, err)
			}
			assertIncomingReadOnly(t, f)
		})
	}
}

func TestKnownEVMIncomingRejectsCanonicalityAssetRuntimeAndUnfinalizedData(t *testing.T) {
	for _, kind := range []string{"chain", "asset", "transaction-hash", "block-inclusion", "receipt-hash", "reverted", "unfinalized", "final-missing", "final-future", "final-hash", "token-contract", "token-removed", "token-runtime", "token-decimals"} {
		t.Run(kind, func(t *testing.T) {
			token := strings.HasPrefix(kind, "token-")
			id := "ethereum-mainnet:native"
			if token {
				id = USDTAsset
			}
			f := newIncomingFixture(t, "ethereum-mainnet", id, false)
			switch kind {
			case "chain":
				f.h.f.override["eth_chainId"] = "0x2"
			case "asset":
				f.asset.Decimals++
			case "transaction-hash":
				f.transaction["hash"] = indexedID(99)
			case "block-inclusion":
				old := f.h.block
				f.h.block = func(tag string) any {
					if tag == "0x1" {
						return map[string]any{"number": "0x1", "hash": indexedID(500), "timestamp": "0x6553f100", "transactions": []string{indexedID(99)}}
					}
					return old(tag)
				}
			case "receipt-hash":
				f.receipt["transactionHash"] = indexedID(99)
			case "reverted":
				f.receipt["status"] = "0x0"
			case "unfinalized", "final-missing", "final-future", "final-hash":
				old := f.h.block
				f.h.block = func(tag string) any {
					if tag == "finalized" {
						switch kind {
						case "final-missing":
							return nil
						case "final-future":
							return map[string]any{"number": "0x1001", "hash": indexedID(600)}
						case "unfinalized":
							return map[string]any{"number": "0x0", "hash": indexedID(600)}
						default:
							return map[string]any{"number": "0x1000", "hash": indexedID(999)}
						}
					}
					if kind == "unfinalized" && tag == "0x0" {
						return map[string]any{"number": "0x0", "hash": indexedID(600)}
					}
					return old(tag)
				}
			case "token-contract":
				f.receipt["logs"].([]any)[0].(map[string]any)["address"] = "0x5555555555555555555555555555555555555555"
			case "token-removed":
				f.receipt["logs"].([]any)[0].(map[string]any)["removed"] = true
			case "token-runtime":
				f.h.f.override["eth_getCode"] = "0x6000"
			case "token-decimals":
				f.h.f.override["eth_call"] = "0x" + strings.Repeat("0", 63) + "1"
			}
			r, err := f.run()
			if kind == "unfinalized" && f.asset.Contract == "" {
				if err != nil || r.State != "AWAITING_FINALITY" || r.Identity != f.hash || len(r.Transfers) != 1 {
					t.Fatal("successfully mined transfer lost its explicit finality wait", r, err)
				}
				assertIncomingReadOnly(t, f)
				return
			}
			if r.State == "CONFIRMED" || len(r.Transfers) != 0 {
				t.Fatal("bad canonical/token evidence became received funds", kind, r, err)
			}
			if kind != "unfinalized" && kind != "final-missing" && kind != "reverted" && err == nil {
				t.Fatal("malformed evidence silently accepted", kind, r)
			}
			assertIncomingReadOnly(t, f)
		})
	}
}

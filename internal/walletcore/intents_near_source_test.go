package walletcore

import (
	"bytes"
	"context"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/chains/near"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

// The quote/IPC scaffold models authorization and submission, while native
// source preparation and USDT receiving-storage checks use the production NEAR
// adapter against an owned RPC. No signing key or live endpoint is involved.
type intentsNEARSourceAdapter struct {
	*intentsChainFixture
	chain         *near.Adapter
	storageChecks atomic.Int32
	prepared      model.Plan
}

func (a *intentsNEARSourceAdapter) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	if account.Network != "near-mainnet" {
		return a.intentsChainFixture.Prepare(ctx, account, transfer)
	}
	a.mu.Lock()
	a.prepares++
	a.lastTransfer = transfer
	a.mu.Unlock()
	plan, err := a.chain.Prepare(ctx, account, transfer)
	if err == nil {
		a.prepared = plan
	}
	return plan, err
}

func (a *intentsNEARSourceAdapter) ValidatePlan(plan model.Plan) error {
	if plan.Account.Network == "near-mainnet" {
		return a.chain.ValidatePlan(plan)
	}
	return a.intentsChainFixture.ValidatePlan(plan)
}

func (a *intentsNEARSourceAdapter) TokenStorage(ctx context.Context, account model.Account, asset string) (near.TokenStorageState, error) {
	if account.Network == "near-mainnet" {
		a.storageChecks.Add(1)
		return a.chain.TokenStorage(ctx, account, asset)
	}
	return a.intentsChainFixture.TokenStorage(ctx, account, asset)
}

type intentsNEARRPCState struct {
	mu                sync.Mutex
	balance           string
	malformedProtocol bool
	recipientExists   bool
	writes            atomic.Int32
}

func newIntentsNEARSourceFixture(t *testing.T) (*intentsCoordinatorFixture, *intentsNEARSourceAdapter, *intentsNEARRPCState) {
	t.Helper()
	f := newIntentsCoordinatorFixture(t)
	chain := near.New()
	account, err := chain.Derive(make([]byte, 64), 0, "near-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	f.accounts[account.Network] = account
	stored := readPublicState(t, f.path)
	for index, raw := range stored["accounts"].([]any) {
		if raw.(map[string]any)["network"] == account.Network {
			stored["accounts"].([]any)[index] = account
		}
	}
	writePublicState(t, f.path, stored)
	state := &intentsNEARRPCState{balance: "2000000000000000000000000", recipientExists: true}
	block := base58.Encode(bytes.Repeat([]byte{3}, 32))
	deposit := strings.Repeat("a", 64) // Standard NEAR implicit deposit address.
	f.api.quoteMutation = func(q *oneclick.QuoteResponse) {
		if !q.QuoteRequest.Dry {
			q.Quote.DepositAddress = deposit
		}
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Method string            `json:"method"`
			Params map[string]string `json:"params"`
		}
		// gas_price has an array argument, so decode its params independently.
		var wire struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.NewDecoder(r.Body).Decode(&wire) != nil {
			t.Error("invalid owned NEAR RPC request")
			return
		}
		request.Method = wire.Method
		_ = json.Unmarshal(wire.Params, &request.Params)
		state.mu.Lock()
		balance, malformed, recipientExists := state.balance, state.malformedProtocol, state.recipientExists
		state.mu.Unlock()
		respond := func(result any) {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "wallet", "result": result})
		}
		switch request.Method {
		case "status":
			respond(map[string]any{"chain_id": "mainnet", "sync_info": map[string]any{"syncing": false, "latest_block_time": time.Now().UTC().Format(time.RFC3339Nano)}})
		case "block":
			respond(map[string]any{"header": map[string]any{"hash": block, "height": 123, "timestamp_nanosec": time.Now().UnixNano()}})
		case "query":
			switch request.Params["request_type"] {
			case "view_account":
				if request.Params["account_id"] == deposit && !recipientExists {
					_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": "wallet", "error": map[string]any{"code": -32000, "name": "HANDLER_ERROR", "cause": map[string]any{"name": "UNKNOWN_ACCOUNT"}}})
					return
				}
				respond(map[string]any{"amount": balance, "locked": "0", "storage_usage": 100, "code_hash": near.USDTCodeHash, "block_hash": block, "block_height": 123})
			case "view_access_key":
				respond(map[string]any{"nonce": 41, "permission": "FullAccess", "block_hash": block, "block_height": 123})
			case "call_function":
				if request.Params["account_id"] != near.USDTContract {
					t.Error("storage observation changed the exact USDT contract")
				}
				var raw string
				switch request.Params["method_name"] {
				case "ft_metadata":
					raw = `{"spec":"ft-1.0.0","name":"Tether USD","symbol":"USDt","decimals":6}`
				case "storage_balance_bounds":
					raw = `{"min":"1250000000000000000000","max":"1250000000000000000000"}`
				case "storage_balance_of":
					raw = `{"total":"1250000000000000000000","available":"0"}`
				default:
					t.Error("unexpected token read", request.Params["method_name"])
					return
				}
				values := make([]int, len(raw))
				for index := range raw {
					values[index] = int(raw[index])
				}
				respond(map[string]any{"result": values, "block_hash": block, "block_height": 123})
			default:
				t.Error("unexpected NEAR state query", request.Params["request_type"])
			}
		case "EXPERIMENTAL_protocol_config":
			cost := func(gas int64) map[string]any {
				return map[string]any{"execution": gas, "send_not_sir": gas, "send_sir": gas}
			}
			actions := map[string]any{"transfer_cost": cost(115123062500), "create_account_cost": cost(3850000000000), "add_key_cost": map[string]any{"full_access_cost": cost(101765125000)}}
			if malformed {
				delete(actions, "transfer_cost")
			}
			respond(map[string]any{"chain_id": "mainnet", "protocol_version": 88, "runtime_config": map[string]any{"storage_amount_per_byte": "10000000000000000000", "min_gas_purchase_price": "100000000", "transaction_costs": map[string]any{"action_receipt_creation_config": cost(108059500000), "action_creation_config": actions}}})
		case "gas_price":
			respond(map[string]string{"gas_price": "100000000"})
		default:
			state.writes.Add(1)
			t.Error("read-only source preparation reached a write or unexpected RPC", request.Method)
		}
	}))
	t.Cleanup(server.Close)
	if err := chain.SetEndpoint(account.Network, server.URL); err != nil {
		t.Fatal(err)
	}
	adapter := &intentsNEARSourceAdapter{intentsChainFixture: f.adapter, chain: chain}
	f.adapter.beforeSubmit = func(plan model.Plan, signed model.Signed) {
		// Keep account Parameters as original raw JSON. Routing records through
		// generic fixture maps would sort their keys and alter their byte identity.
		op, err := f.c.intentsOperation(f.c.epoch, plan.ID)
		saved, savedErr := f.c.savedIntents(f.c.epoch)
		if err != nil || savedErr != nil || len(saved) != 1 {
			t.Fatal("native source lacks one durable operation/binding", err, savedErr)
		}
		if op.State != "SUBMITTING" || op.Signed == nil || op.Signed.Identity != signed.Identity || op.Digest != journal.Digest(plan) || !saved[0].Binding.MatchesPlan(plan) {
			t.Fatal("native source submitted without durable exact operation and binding")
		}
	}
	f.c.adapters = []model.Adapter{adapter}
	return f, adapter, state
}

func nearSourceQuote(t *testing.T, f *intentsCoordinatorFixture, amount string) intentsFlow {
	t.Helper()
	out, err := f.c.handle(message("intentsQuote", intentsQuoteRequest{SourceAccountID: f.accounts["near-mainnet"].ID, SourceAssetID: "near-mainnet:native", TargetAccountID: f.accounts["near-mainnet"].ID, TargetAssetID: near.USDTAsset, Amount: amount, Slippage: "0.5"}))
	if err != nil {
		t.Fatal("NEAR to USDT dry quote", err)
	}
	return out.(intentsFlow)
}

func TestIntentsNEARToUSDTUsesActualNativeSourcePreparation(t *testing.T) {
	for _, test := range []struct {
		name, amount, balance string
		recipientExists       bool
	}{
		{"smaller-than-balance", "0.1", "500000000000000000000000", true},
		{"one-plus-fees-and-storage", "1", "2000000000000000000000000", true},
		{"new-implicit-deposit", "1", "2000000000000000000000000", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, adapter, rpc := newIntentsNEARSourceFixture(t)
			rpc.mu.Lock()
			rpc.balance, rpc.recipientExists = test.balance, test.recipientExists
			rpc.mu.Unlock()
			quote := nearSourceQuote(t, f, test.amount)
			flow := f.call(t, "intentsReview", quote.ID)
			plan := adapter.prepared
			var payload near.Payload
			wantAccount, _ := json.Marshal(f.accounts["near-mainnet"])
			gotAccount, _ := json.Marshal(plan.Account)
			if json.Unmarshal(plan.Payload, &payload) != nil || payload.Token != nil || !bytes.Equal(wantAccount, gotAccount) || plan.Recipient != strings.Repeat("a", 64) || plan.FeeAsset != "near-mainnet:native" || plan.MaxFee == "0" || payload.StorageReserve != "1000000000000000000000" || payload.RecipientExists != test.recipientExists {
				t.Fatal("actual native source lost exact deposit, fees, reserves or identity", plan)
			}
			want, _ := new(big.Rat).SetString(test.amount)
			want.Mul(want, new(big.Rat).SetInt(new(big.Int).Exp(big.NewInt(10), big.NewInt(24), nil)))
			if plan.Amount != want.Num().String() || adapter.prepares != 1 || adapter.submits != 1 || adapter.storageChecks.Load() != 1 || flow.DepositOperationID == "" || rpc.writes.Load() != 0 {
				t.Fatal("NEAR source amount or one-use funding changed", plan, flow)
			}
		})
	}
}

func TestIntentsNEARToUSDTSourcePreflightFailureCreatesNoPaymentAndNeedsFreshQuote(t *testing.T) {
	for _, test := range []struct {
		name, balance, cause string
		malformed            bool
	}{
		{"amount-only", "1000000000000000000000000", "NEAR_NATIVE_FUNDS_INSUFFICIENT", false},
		{"amount-and-fee-without-storage", "1000089273025000000000000", "NEAR_NATIVE_FUNDS_INSUFFICIENT", false},
		{"amount-and-storage-without-fee", "1001000000000000000000000", "NEAR_NATIVE_FUNDS_INSUFFICIENT", false},
		{"malformed-protocol", "2000000000000000000000000", "CHAIN_DATA_INVALID", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			f, adapter, rpc := newIntentsNEARSourceFixture(t)
			rpc.mu.Lock()
			rpc.balance, rpc.malformedProtocol = test.balance, test.malformed
			rpc.mu.Unlock()
			quote := nearSourceQuote(t, f, "1")
			_, err := f.c.handle(message("intentsReview", map[string]string{"id": quote.ID}))
			if code := ipc.PublicErrorCode(err); code != "INTENTS_SOURCE_PREPARE__"+test.cause {
				t.Fatal("actual NEAR source error became an unavailable fee estimate or ambiguous original", code, err)
			}
			stored := readPublicState(t, f.path)
			if len(stored["ops"].([]any)) != 0 || len(stored["intents"].([]any)) != 0 || adapter.prepares != 1 || adapter.submits != 0 || rpc.writes.Load() != 0 || adapter.storageChecks.Load() != 1 {
				t.Fatal("failed source preparation created payment authority or lost target storage check", stored)
			}
			for _, call := range stored["calls"].([]any) {
				if call == "intentsPrepare" || call == "signIntents" || call == "update" {
					t.Fatal("preflight failure reached durable preparation/signing", call)
				}
			}
			rpc.mu.Lock()
			rpc.balance, rpc.malformedProtocol = "2000000000000000000000000", false
			rpc.mu.Unlock()
			if _, err := f.c.handle(message("intentsReview", map[string]string{"id": quote.ID})); ipc.PublicErrorCode(err) != "INTENTS_QUOTE_EXPIRED" || adapter.prepares != 1 || adapter.submits != 0 {
				t.Fatal("consumed executable quote was reused", err)
			}
			fresh := nearSourceQuote(t, f, "1")
			if fresh.ID == quote.ID {
				t.Fatal("fresh review reused the consumed quote identity")
			}
			flow := f.call(t, "intentsReview", fresh.ID)
			if flow.DepositOperationID == quote.ID || adapter.submits != 1 || adapter.prepares != 2 || len(readPublicState(t, f.path)["ops"].([]any)) != 1 {
				t.Fatal("fresh affordable quote repeated the failed original or lost new payment", flow)
			}
		})
	}
}

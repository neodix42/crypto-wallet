package walletcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/intents"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/signer"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

const intentsRealSignerProfile = "PUBLIC-intents-real-signer-fixture-54739"
const intentsRealLowercaseDeposit = "0xabcdefabcdefabcdefabcdefabcdefabcdefabcd"

// This factory is compiled only into the Go test executable. The released
// --internal-signer entry point always uses signer.New and the production pin.
func intentsRealSignerFactory(files *vault.Files, ui signer.UI, adapters []model.Adapter) *signer.Engine {
	return signer.NewWithServices(files, ui, adapters, signer.Services{VerifyIntentsQuote: intentsFixtureVerify, Now: time.Now})
}

type intentsRealAdapter struct {
	model.Adapter
	c               *core
	t               *testing.T
	source          model.Account
	target          model.Account
	now             *atomic.Int64
	submits         int
	prepares        int
	reconciles      int
	signed          model.Signed
	plan            model.Plan
	unexpectedCalls int
}

func (a *intentsRealAdapter) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	if account.ID != a.source.ID {
		a.unexpectedCalls++
		return model.Plan{}, fmt.Errorf("offline fixture refuses another source")
	}
	a.prepares++
	// This is the real adapter's RPC-backed fee/nonce/authority preparation.
	return a.Adapter.Prepare(ctx, account, transfer)
}
func (a *intentsRealAdapter) Balance(context.Context, model.Account) ([]model.Balance, error) {
	a.unexpectedCalls++
	return nil, fmt.Errorf("offline fixture refuses unrelated balance reads")
}
func (a *intentsRealAdapter) Submit(_ context.Context, p model.Plan, signed model.Signed) (model.Receipt, error) {
	a.submits++
	if a.submits != 1 || a.Adapter.ValidatePlan(p) != nil {
		a.t.Fatal("duplicate submit or noncanonical real EVM plan")
	}
	var tx types.Transaction
	if tx.UnmarshalBinary(signed.Bytes) != nil {
		a.t.Fatal("private signer did not produce a serialized EVM transaction")
	}
	from, err := types.Sender(types.NewLondonSigner(big.NewInt(1)), &tx)
	value, _ := new(big.Int).SetString(p.Amount, 10)
	if err != nil || from.Hex() != a.source.Address || tx.Type() != types.DynamicFeeTxType || tx.ChainId().Cmp(big.NewInt(1)) != 0 || tx.To() == nil || tx.To().Hex() != p.Recipient || tx.Value().Cmp(value) != 0 || tx.Nonce() != 7 || tx.Gas() != 25200 || tx.GasFeeCap().String() != "2000000001" || tx.GasTipCap().String() != "1" || len(tx.Data()) != 0 || tx.Hash().Hex() != signed.Identity || p.MaxFee != "50400000025200" {
		a.t.Fatal("actual private signature changed the exact reviewed EVM effects", err)
	}
	var op journal.Operation
	if err = a.c.childCallAt(a.c.epoch, "operation", map[string]string{"id": p.ID}, &op); err != nil || op.State != "SUBMITTING" || op.Signed == nil || !bytes.Equal(op.Signed.Bytes, signed.Bytes) || !reflect.DeepEqual(op.Plan, p) {
		a.t.Fatal("exact signature was not durable before submit", err)
	}
	records, err := a.c.savedIntents(a.c.epoch)
	if err != nil || len(records) != 1 || !records[0].Binding.MatchesPlan(p) || records[0].Binding.QuoteDigest != intents.Digest(records[0].Binding.Quote) || records[0].Binding.Request.RefundTo != a.source.Address || records[0].Binding.Request.Recipient != a.target.Address {
		a.t.Fatal("submit preceded durable immutable quote/payment binding", err)
	}
	a.plan, a.signed = p, signed
	return model.Receipt{Identity: signed.Identity, State: "SUBMITTED"}, nil
}
func (a *intentsRealAdapter) Reconcile(_ context.Context, p model.Plan, signed model.Signed) (model.Receipt, error) {
	a.reconciles++
	if p.ID != a.plan.ID || !bytes.Equal(signed.Bytes, a.signed.Bytes) {
		a.t.Fatal("status replaced the original signed EVM payment")
	}
	return model.Receipt{Identity: signed.Identity, State: "CONFIRMED", Timestamp: a.now.Load()}, nil
}
func (a *intentsRealAdapter) VerifyIncoming(_ context.Context, account model.Account, asset model.Asset, hash string) (model.Receipt, error) {
	if account.ID != a.target.ID || hash != intentsFixtureHash(account.Network) || asset.ID != evm.BaseUSDCAsset {
		a.t.Fatal("provider payout lookup lost original target identity")
	}
	return model.Receipt{Identity: hash, State: "CONFIRMED", Timestamp: a.now.Load(), Transfers: []model.HistoryTransfer{{ID: "modeled-finalized-payout", Source: intentsFixtureAddress(account.Network, false), Destination: account.Address, Asset: asset, Atomic: "2000000"}}}, nil
}

func TestIntentsNormalCoordinatorThroughRealSignerIPCAndEVMCrypto(t *testing.T) {
	for _, trustedFactory := range []bool{true, false} {
		name := "offline-real-signer"
		if !trustedFactory {
			name = "production-default-rejects-fixture-key"
		}
		t.Run(name, func(t *testing.T) {
			dir, accounts, _ := tonProfileEncryptedFixture(t)
			if trustedFactory {
				moved := filepath.Join(filepath.Dir(dir), intentsRealSignerProfile)
				if err := os.Rename(dir, moved); err != nil {
					t.Fatal(err)
				}
				dir = moved
			}
			var source, target model.Account
			for _, account := range accounts {
				if account.Network == "ethereum-mainnet" {
					source = account
				}
				if account.Network == "base-mainnet" {
					target = account
				}
			}
			clock := &atomic.Int64{}
			clock.Store(time.Now().UTC().Unix())
			var rpcMu sync.Mutex
			rpcCalls := map[string]int{}
			rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.NewDecoder(r.Body).Decode(&req) != nil {
					t.Error("invalid local EVM RPC request")
					return
				}
				rpcMu.Lock()
				rpcCalls[req.Method]++
				rpcMu.Unlock()
				var result any
				switch req.Method {
				case "eth_chainId":
					result = "0x1"
				case "eth_getBlockByNumber":
					result = map[string]string{"number": "0x10", "hash": "0x" + strings.Repeat("a", 64), "timestamp": fmt.Sprintf("0x%x", time.Now().Unix()), "baseFeePerGas": "0x3b9aca00"}
				case "eth_getCode", "eth_call":
					result = "0x"
				case "eth_getTransactionCount":
					result = "0x7"
				case "eth_maxPriorityFeePerGas":
					result = "0x1"
				case "eth_estimateGas":
					result = "0x5208"
				case "eth_getBalance":
					result = "0xde0b6b3a7640000"
				default:
					t.Error("unexpected RPC or actual broadcast", req.Method)
					w.WriteHeader(500)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
			}))
			defer rpc.Close()
			implementation, err := evm.NewWithEndpoints(map[string]string{source.Network: rpc.URL})
			if err != nil {
				t.Fatal(err)
			}
			child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
			c := &core{child: child, adapters: chains.All(), last: time.Now()}
			t.Cleanup(c.lock)
			var wire bytes.Buffer
			c.publicChannel = &ipc.Channel{W: &wire}
			inputs, confirms := 0, 0
			child.OnPrompt = func(body json.RawMessage) (err error) {
				defer func() {
					if err != nil {
						t.Error("actual Intents prompt relay", err)
					}
				}()
				if err := c.relayPrompt(body); err != nil {
					return err
				}
				frame, err := (&ipc.Channel{R: &wire}).Read()
				if err != nil || frame.Method != "prompt" {
					return fmt.Errorf("actual signer prompt frame missing")
				}
				prompt, err := uiprompt.DecodePrompt(frame.Body)
				if err != nil {
					return err
				}
				reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
				switch prompt.Kind {
				case "input":
					inputs++
					if prompt.Title == "Unlock local wallet" {
						if inputs != 1 && inputs != 3 {
							return fmt.Errorf("unlock prompt occurred in payment authorization")
						}
					} else if prompt.Title != "Reauthenticate this transfer" || inputs != 2 || confirms != 1 {
						return fmt.Errorf("unexpected secret prompt")
					}
					reply.Values = []string{tonProfileTestPassword}
				case "confirm":
					confirms++
					for _, exact := range []string{source.Address, target.Address, common.HexToAddress(intentsRealLowercaseDeposit).Hex(), "10000000000000000", "1.990000", intents.EndUserTerms} {
						if !strings.Contains(prompt.Summary, exact) {
							return fmt.Errorf("real native approval omitted original economic terms")
						}
					}
					if prompt.Title != "Authorize exact Near intents swap" {
						return fmt.Errorf("wrong private authorization dialog")
					}
					// Read only this disposable encrypted snapshot while the real
					// signer is blocked on native consent. No second vault writer is
					// opened and no private IPC is issued inside the prompt exchange.
					ciphertext, readErr := os.ReadFile(filepath.Join(dir, "vault.lwv"))
					if readErr != nil {
						return readErr
					}
					plain, openErr := vault.Open(ciphertext, []byte(tonProfileTestPassword))
					if openErr != nil {
						return openErr
					}
					defer clear(plain)
					stored, decodeErr := vault.Decode(plain)
					if decodeErr != nil {
						return decodeErr
					}
					defer stored.Destroy()
					if len(stored.Intents) != 1 {
						return fmt.Errorf("approval preceded atomic encrypted quote binding")
					}
					bound := false
					for _, operation := range stored.Operations {
						if stored.Intents[0].Binding.MatchesPlan(operation.Plan) {
							bound = operation.State == "AWAITING_CONFIRMATION" && operation.Signed == nil
						}
					}
					if !bound {
						return fmt.Errorf("native approval had no exact durable unsigned payment")
					}
				default:
					return fmt.Errorf("unexpected private prompt kind")
				}
				raw, _ := json.Marshal(reply)
				return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: raw})
			}
			call := func(method string, body any) (any, error) {
				req := message(method, body)
				req.Session = "actual-intents-test-session"
				return c.handle(req)
			}
			if _, err = call("unlock", struct{}{}); err != nil {
				t.Fatal("real encrypted fixture unlock", err)
			}
			adapter := &intentsRealAdapter{Adapter: implementation, c: c, t: t, source: source, target: target, now: clock}
			c.adapters = []model.Adapter{adapter}
			api := &intentsHTTPFixture{now: clock, status: "SUCCESS", assets: map[string]model.Asset{}, networks: map[string]string{}}
			api.quoteMutation = func(q *oneclick.QuoteResponse) {
				if !q.QuoteRequest.Dry {
					q.Quote.DepositAddress = intentsRealLowercaseDeposit
				}
			}
			raw, err := os.ReadFile("../intents/routes/testdata/tokens-20261201.json")
			if err != nil || json.Unmarshal(raw, &api.tokens) != nil {
				t.Fatal("synthetic reviewed route fixture", err)
			}
			for _, network := range adapter.Networks() {
				for _, asset := range network.Assets {
					for _, token := range api.tokens {
						if asset.ID == "ethereum-mainnet:native" && token.AssetID == "nep141:eth.omft.near" || asset.ID == evm.BaseUSDCAsset && strings.Contains(token.AssetID, "base-0x833589") {
							api.assets[token.AssetID], api.networks[token.AssetID] = asset, network.ID
						}
					}
				}
			}
			api.server = httptest.NewServer(api)
			defer api.server.Close()
			c.newIntents = func() intentsAPI { return api }
			c.intentsNow, c.verifyIntents = func() time.Time { return time.Unix(clock.Load(), 0) }, intentsFixtureVerify
			preview, err := call("intentsQuote", intentsQuoteRequest{SourceAccountID: source.ID, SourceAssetID: "ethereum-mainnet:native", TargetAccountID: target.ID, TargetAssetID: evm.BaseUSDCAsset, Amount: "0.01", Slippage: "0.5"})
			if err != nil || preview.(intentsFlow).State != "PREVIEW" || adapter.prepares != 0 || adapter.submits != 0 || inputs != 1 || confirms != 0 {
				t.Fatal("normal preview gained payment authority", err)
			}
			id := preview.(intentsFlow).ID
			review, err := call("intentsReview", map[string]string{"id": id})
			if !trustedFactory {
				if ipc.ClassifyErrorCode(err) != "REQUEST_DENIED" || adapter.prepares != 1 || adapter.submits != 0 || confirms != 0 || inputs != 1 {
					t.Fatal("released default verifier trusted the test quote key", err)
				}
				rows, readErr := c.savedIntents(c.epoch)
				if readErr != nil || len(rows) != 0 {
					t.Fatal("rejected default-key request created a durable swap", readErr)
				}
				return
			}
			if err != nil || review.(intentsFlow).State != "SOURCE_PENDING" || review.(intentsFlow).ID != id || review.(intentsFlow).DepositOperationID != adapter.plan.ID || adapter.plan.ID == id || !strings.HasPrefix(adapter.plan.ID, "evm:") || adapter.submits != 1 || adapter.prepares != 1 || inputs != 2 || confirms != 1 {
				t.Fatal("normal coordinator did not reach actual private EVM signature and one submit", err)
			}
			status, err := call("intentsStatus", map[string]string{"id": id})
			if err != nil || status.(intentsFlow).State != "CONFIRMED" || status.(intentsFlow).DepositTransaction != adapter.signed.Identity {
				t.Fatal("normal status did not retain signed original and exact modeled payout", err)
			}
			original, err := c.savedIntents(c.epoch)
			if err != nil || len(original) != 1 || original[0].Binding.ID != id || original[0].Binding.PaymentID != adapter.plan.ID {
				t.Fatal(err)
			}
			api.mu.Lock()
			originalQuote := bytes.Clone(api.live.Raw)
			api.mu.Unlock()
			if !bytes.Equal(original[0].Binding.Quote, originalQuote) || !bytes.Contains(originalQuote, []byte(intentsRealLowercaseDeposit)) || adapter.plan.Recipient != common.HexToAddress(intentsRealLowercaseDeposit).Hex() || adapter.plan.Recipient == intentsRealLowercaseDeposit {
				t.Fatal("funding address normalization rewrote signed quote evidence or changed address bytes")
			}
			if _, err = call("intentsReview", map[string]string{"id": id}); err == nil {
				t.Fatal("same preview created a second payment")
			}
			c.lock()
			if _, err = call("unlock", struct{}{}); err != nil {
				t.Fatal("real signer process encrypted restart", err)
			}
			c.adapters = []model.Adapter{adapter}
			status, err = call("intentsStatus", map[string]string{"id": id})
			reopened, savedErr := c.savedIntents(c.epoch)
			if err != nil || savedErr != nil || status.(intentsFlow).State != "CONFIRMED" || !reflect.DeepEqual(original, reopened) || adapter.submits != 1 || adapter.prepares != 1 || adapter.unexpectedCalls != 0 || inputs != 3 || confirms != 1 {
				t.Fatal("restart changed the immutable quote or repeated preparation/signing/submission", err, savedErr)
			}
			rpcMu.Lock()
			defer rpcMu.Unlock()
			if rpcCalls["eth_estimateGas"] != 1 || rpcCalls["eth_getTransactionCount"] != 1 || rpcCalls["eth_getBalance"] != 2 {
				t.Fatal("real EVM preparation RPC evidence incomplete or replayed", rpcCalls)
			}
		})
	}
}

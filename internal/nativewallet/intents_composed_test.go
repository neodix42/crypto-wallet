package nativewallet

// These tests compose real controller events, the real coordinator service and
// real private signer IPC/cryptography. Provider quotes and chain RPC/effects
// are modeled locally; no production quote key, user profile or funds are used.
import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/decred/base58"
	"github.com/ethereum/go-ethereum/core/types"
	"localwallet/internal/amount"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/derivation"
	"localwallet/internal/intents"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/signer"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
	"localwallet/internal/walletcore"
	"localwallet/internal/walletsigner"
	"localwallet/internal/webui"
)

const composedIntentsPassword = "PUBLIC-native-controller-intents-password-84753"
const composedIntentsProfile = "PUBLIC-native-intents-private-role-84753"

var composedIntentsSeed = sha256.Sum256([]byte("PUBLIC-native-controller-oneclick-key-84753"))
var composedIntentsKey = ed25519.NewKeyFromSeed(composedIntentsSeed[:])

func composedIntentsVerify(raw []byte) (oneclick.QuoteResponse, error) {
	var out oneclick.QuoteResponse
	if json.Unmarshal(raw, &out) != nil {
		return out, oneclick.ErrInvalidResponse
	}
	digest, err := oneclick.QuoteHash(raw)
	if err != nil || !ed25519.Verify(composedIntentsKey.Public().(ed25519.PublicKey), []byte(digest), base58.Decode(strings.TrimPrefix(out.Signature, "ed25519:"))) {
		return out, oneclick.ErrInvalidSignature
	}
	out.Raw = bytes.Clone(raw)
	return out, nil
}

// Only the Go test image has this role selector. Production MainPortable has
// no profile-based key override and keeps its fixed production manager key.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "--internal-signer" {
		if len(os.Args) != 6 || os.Args[2] != "--data" || os.Args[4] != "--environment" {
			os.Exit(2)
		}
		data := os.Args[3]
		os.Args = append(os.Args[:1], os.Args[2:]...)
		flag.CommandLine = flag.NewFlagSet("native-composed-test-signer", flag.ContinueOnError)
		if filepath.Base(data) == composedIntentsProfile {
			walletsigner.MainPortableWithEngineFactory(func(files *vault.Files, ui signer.UI, adapters []model.Adapter) *signer.Engine {
				return signer.NewWithServices(files, ui, adapters, signer.Services{VerifyIntentsQuote: composedIntentsVerify})
			})
		} else {
			walletsigner.MainPortable()
		}
		return
	}
	os.Exit(m.Run())
}

type composedIntentsAPI struct {
	mu               sync.Mutex
	tokens           []oneclick.Token
	live             oneclick.QuoteResponse
	quotes, statuses int
}

func (a *composedIntentsAPI) Tokens(context.Context) ([]oneclick.Token, error) {
	return append([]oneclick.Token(nil), a.tokens...), nil
}
func (a *composedIntentsAPI) Quote(_ context.Context, request oneclick.QuoteRequest) (oneclick.QuoteResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.quotes++
	formatted, _ := amount.Format(request.Amount, 18)
	q := oneclick.QuoteResponse{CorrelationID: "public-native-controller-quote-84753", Timestamp: time.Now().UTC().Format(time.RFC3339Nano), QuoteRequest: request, Quote: oneclick.Quote{AmountIn: request.Amount, AmountInFormatted: formatted, AmountInUSD: "1", MinAmountIn: request.Amount, AmountOut: "2000000", AmountOutFormatted: "2", AmountOutUSD: "2", MinAmountOut: "1990000"}}
	if !request.Dry {
		q.Quote.DepositAddress = "0x1111111111111111111111111111111111111111"
		q.Quote.Deadline = time.Now().Add(90 * time.Minute).UTC().Format(time.RFC3339Nano)
		q.Quote.RefundFee = "1"
		q.Quote.WithdrawFee = "1"
	}
	raw, _ := json.Marshal(q)
	digest, err := oneclick.QuoteHash(raw)
	if err != nil {
		return q, err
	}
	q.Signature = "ed25519:" + base58.Encode(ed25519.Sign(composedIntentsKey, []byte(digest)))
	raw, _ = json.Marshal(q)
	q, err = composedIntentsVerify(raw)
	if !request.Dry {
		a.live = q
	}
	return q, err
}
func (a *composedIntentsAPI) Status(_ context.Context, deposit, memo string) (oneclick.StatusResponse, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.statuses++
	if deposit != a.live.Quote.DepositAddress || memo != a.live.Quote.DepositMemo {
		return oneclick.StatusResponse{}, oneclick.ErrInvalidRequest
	}
	return oneclick.StatusResponse{Status: "SUCCESS", QuoteResponse: a.live, SwapDetails: oneclick.SwapDetails{DestinationChainTxHashes: []oneclick.TransactionDetails{{Hash: "0x" + strings.Repeat("5", 64)}}}}, nil
}

type composedIntentsAdapter struct {
	model.Adapter
	t                 *testing.T
	path              string
	source, target    model.Account
	prepares, submits int
	plan              model.Plan
	signed            model.Signed
}

func (a *composedIntentsAdapter) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	a.prepares++
	if account.ID != a.source.ID {
		return model.Plan{}, fmt.Errorf("fixture refuses another source")
	}
	p, err := a.Adapter.Prepare(ctx, account, transfer)
	a.plan = p
	return p, err
}
func (a *composedIntentsAdapter) Submit(_ context.Context, p model.Plan, signed model.Signed) (model.Receipt, error) {
	a.submits++
	if a.submits != 1 || a.Adapter.ValidatePlan(p) != nil {
		a.t.Error("duplicate or noncanonical source submit")
	}
	var tx types.Transaction
	if err := tx.UnmarshalBinary(signed.Bytes); err != nil {
		return model.Receipt{}, err
	}
	from, err := types.Sender(types.NewLondonSigner(big.NewInt(1)), &tx)
	value, _ := new(big.Int).SetString(p.Amount, 10)
	if err != nil || from.Hex() != a.source.Address || tx.ChainId().Cmp(big.NewInt(1)) != 0 || tx.To() == nil || tx.To().Hex() != p.Recipient || tx.Value().Cmp(value) != 0 || tx.Nonce() != 7 || tx.Gas() != 25200 || tx.GasFeeCap().String() != "2000000001" || tx.GasTipCap().String() != "1" || len(tx.Data()) != 0 || tx.Hash().Hex() != signed.Identity {
		a.t.Error("private signature changed exact native-approved EVM payment")
	}
	data := composedIntentsStored(a.t, a.path)
	defer data.Destroy()
	if len(data.Intents) != 1 || len(data.Operations) != 1 || data.Operations[0].State != "SUBMITTING" || data.Operations[0].Signed == nil || !bytes.Equal(data.Operations[0].Signed.Bytes, signed.Bytes) || !data.Intents[0].Binding.MatchesPlan(p) || data.Operations[0].Digest != journal.Digest(p) {
		a.t.Error("controller submit preceded durable signed quote/payment/SUBMITTING")
	}
	a.signed = signed
	return model.Receipt{Identity: signed.Identity, State: "SUBMITTED"}, nil
}
func (a *composedIntentsAdapter) Reconcile(_ context.Context, p model.Plan, signed model.Signed) (model.Receipt, error) {
	if p.ID != a.plan.ID || !bytes.Equal(signed.Bytes, a.signed.Bytes) {
		return model.Receipt{}, fmt.Errorf("original payment changed")
	}
	return model.Receipt{Identity: signed.Identity, State: "CONFIRMED", Timestamp: time.Now().Unix()}, nil
}
func (a *composedIntentsAdapter) VerifyIncoming(_ context.Context, account model.Account, asset model.Asset, hash string) (model.Receipt, error) {
	if account.ID != a.target.ID || asset.ID != evm.BaseUSDCAsset || hash != "0x"+strings.Repeat("5", 64) {
		return model.Receipt{}, fmt.Errorf("foreign payout")
	}
	return model.Receipt{Identity: hash, State: "CONFIRMED", Timestamp: time.Now().Unix(), Transfers: []model.HistoryTransfer{{ID: "modeled-original-owned-payout", Source: "0x1111111111111111111111111111111111111111", Destination: account.Address, Asset: asset, Atomic: "2000000"}}}, nil
}
func composedIntentsStored(t *testing.T, path string) *vault.Data {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(path, "vault.lwv"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Open(raw, []byte(composedIntentsPassword))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	data, err := vault.Decode(plain)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
func composedIntentsProfileData(t *testing.T) (string, model.Account, model.Account) {
	t.Helper()
	folder := filepath.Join(t.TempDir(), composedIntentsProfile)
	files, err := vault.NewFiles(folder)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	entropy, err := derivation.Import([]byte("abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(entropy)
	seed, err := derivation.Seed(entropy, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(seed)
	data := vault.Data{Version: 1, WalletID: strings.Repeat("b", 32), Generation: 1, Scheme: "bip39-english-v1", Entropy: entropy, Environment: "mainnet", RecoveryConfirmed: true, Birthday: time.Now().Unix(), Endpoints: map[string]vault.Endpoint{}}
	var source, target model.Account
	for _, adapter := range chains.All() {
		for _, network := range adapter.Networks() {
			if network.Testnet {
				continue
			}
			account, err := adapter.Derive(seed, 0, network.ID)
			if err != nil {
				t.Fatal(err)
			}
			data.Accounts = append(data.Accounts, account)
			if network.ID == "ethereum-mainnet" {
				source = account
			}
			if network.ID == "base-mainnet" {
				target = account
			}
		}
	}
	raw, err := data.Encode()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(raw)
	sealed, err := vault.Seal(raw, []byte(composedIntentsPassword), vault.Parameters{Memory: 64 * 1024, Passes: 3, Lanes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err = files.Write("vault.lwv", sealed, false); err != nil {
		t.Fatal(err)
	}
	return folder, source, target
}
func pumpComposedIntents(t *testing.T, ui *testFrontend, done func() bool) {
	t.Helper()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for !done() {
		select {
		case fn := <-ui.queue:
			fn()
		case <-timer.C:
			t.Fatal("composed controller/core/private-signer request stalled")
		}
	}
}

func TestIntentsControllerEventsThroughActualCoordinatorAndPrivateSigner(t *testing.T) {
	for _, mode := range []string{"accept", "cancel", "default-core-pin"} {
		t.Run(mode, func(t *testing.T) {
			folder, source, target := composedIntentsProfileData(t)
			rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var request struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.NewDecoder(r.Body).Decode(&request) != nil {
					t.Error("invalid local RPC")
					w.WriteHeader(400)
					return
				}
				var result any
				switch request.Method {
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
					t.Error("unexpected RPC or real broadcast", request.Method)
					w.WriteHeader(500)
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": request.ID, "result": result})
			}))
			defer rpc.Close()
			evmAdapter, err := evm.NewWithEndpoints(map[string]string{source.Network: rpc.URL})
			if err != nil {
				t.Fatal(err)
			}
			adapter := &composedIntentsAdapter{Adapter: evmAdapter, t: t, path: folder, source: source, target: target}
			adapters := []model.Adapter{adapter}
			for _, implementation := range chains.All() {
				if _, isEVM := implementation.(*evm.Adapter); !isEVM {
					adapters = append(adapters, implementation)
				}
			}
			provider := &composedIntentsAPI{}
			raw, err := os.ReadFile("../intents/routes/testdata/tokens-20261201.json")
			if err != nil || json.Unmarshal(raw, &provider.tokens) != nil {
				t.Fatal("reviewed public catalogue fixture", err)
			}
			services := walletcore.Services{Adapters: adapters, NewIntents: func() walletcore.IntentsClient { return provider }}
			if mode != "default-core-pin" {
				services.VerifyIntentsQuote = composedIntentsVerify
			}
			child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: folder, Environment: "mainnet"}
			session := walletcore.NewSession(child, services)
			defer session.Close()
			a, ui, _ := fixture(t)
			a.core = session
			a.coreGeneration = session.Generation()
			a.state = snapshot{Locked: true, WalletExists: true, VaultState: "present"}
			a.active = "group/0"
			a.networks = nil
			session.SetOnPrompt(a.privatePrompt)
			unlocks, confirms, passwords := 0, 0, 0
			ui.prompt = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
				reply := uiprompt.Reply{PromptID: p.ID, Accepted: true}
				switch p.Kind {
				case "input":
					if p.Title == "Unlock local wallet" {
						unlocks++
					} else if p.Title == "Reauthenticate this transfer" {
						passwords++
						if confirms != 1 {
							t.Error("password preceded exact confirmation")
						}
					} else {
						t.Error("unexpected secret prompt", p.Title)
					}
					reply.Values = []string{composedIntentsPassword}
				case "confirm":
					confirms++
					if !strings.HasPrefix(p.Title, "Review exact Near intents swap") {
						t.Error("wrong final confirmation title")
					}
					for _, term := range []string{source.Address, target.Address, "0x1111111111111111111111111111111111111111", "10000000000000000", "1.990000", intents.EndUserTerms} {
						if !strings.Contains(p.Summary, term) {
							t.Error("final actual signer prompt omitted economic terms")
						}
					}
					data := composedIntentsStored(t, folder)
					if len(data.Intents) != 1 || len(data.Operations) != 1 || data.Operations[0].State != "AWAITING_CONFIRMATION" || data.Operations[0].Signed != nil || !data.Intents[0].Binding.MatchesPlan(data.Operations[0].Plan) {
						t.Error("final confirmation preceded exact durable unsigned binding")
					}
					data.Destroy()
					reply.Accepted = mode != "cancel"
				default:
					t.Error("unexpected actual signer prompt kind", p.Kind)
				}
				return reply, nil
			}
			a.event(webui.Event{ID: "unlock"})
			pumpComposedIntents(t, ui, func() bool { return !a.busy })
			if a.state.Locked || unlocks != 1 || len(a.errorQueue) != 0 {
				t.Fatal("normal controller unlock failed")
			}
			a.event(webui.Event{ID: "nearIntents"})
			a.event(webui.Event{ID: "intentsRefreshAssets"})
			pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
			for _, field := range []struct{ key, value string }{{"intentsSourceAccount", source.ID}, {"intentsSourceAsset", "ethereum-mainnet:native"}, {"intentsTargetAccount", target.ID}, {"intentsTargetAsset", evm.BaseUSDCAsset}, {"intentsAmount", "0.01"}, {"intentsSlippage", "0.5"}} {
				a.event(webui.Event{ID: "field/" + field.key, Value: field.value})
			}
			a.event(webui.Event{ID: "intentsQuote"})
			pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
			if mode == "default-core-pin" {
				if a.intents.result != nil || adapter.prepares != 0 || adapter.submits != 0 || confirms != 0 || len(a.errorQueue) != 1 || a.errorQueue[0].Code != "INTENTS_SIGNATURE_INVALID" {
					t.Fatal("default coordinator constructor accepted non-production fixture quote key")
				}
				return
			}
			if a.intents.result == nil || a.intents.result.State != "PREVIEW" || adapter.prepares != 0 || adapter.submits != 0 || confirms != 0 {
				t.Fatal("normal UI quote prepared or authorized a payment")
			}
			workflow := a.intents.result.ID
			a.event(webui.Event{ID: "intentsReview"})
			pumpComposedIntents(t, ui, func() bool { return !a.busy })
			if confirms != 1 || adapter.prepares != 1 {
				t.Fatal("controller did not reach one real final signer confirmation")
			}
			if mode == "cancel" {
				// The common signer Sign path persists explicit cancellation and
				// returns REQUEST_DENIED. Acknowledge that real authored notice,
				// then resolve the original unsigned operation using Status.
				if passwords != 0 || adapter.submits != 0 || len(a.errorQueue) != 1 || a.errorQueue[0].Code != "REQUEST_DENIED" || !a.intents.uncertain {
					t.Fatal("cancel signed/submitted or lost the original outcome")
				}
				data := composedIntentsStored(t, folder)
				if len(data.Operations) != 1 || data.Operations[0].Signed != nil || data.Operations[0].State != "CANCELLED" {
					t.Error("native cancel did not preserve original unsigned cancelled payment")
				}
				data.Destroy()
				a.event(webui.Event{ID: "ackError", Value: a.errorQueue[0].ID})
			} else if passwords != 0 || adapter.submits != 1 || a.intents.uncertain || a.intents.result.ID != workflow || a.intents.result.DepositOperationID != adapter.plan.ID || a.intents.result.DepositOperationID == workflow {
				t.Fatal("normal controller/native approval did not produce one canonical source payment")
			}
			a.event(webui.Event{ID: "open/" + source.ID})
			a.queuePendingPayments(source.ID)
			if a.nextPendingPayments() {
				pumpComposedIntents(t, ui, func() bool { return !a.pendingInbox.Loading })
			}
			if confirms != 1 || passwords != 0 || len(a.errorQueue) != 0 {
				t.Fatal("returning to the paying wallet repeated approval or password")
			}
			a.event(webui.Event{ID: "nearIntents"})
			a.event(webui.Event{ID: "intentsStatus"})
			pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
			want := "CONFIRMED"
			if mode == "cancel" {
				want = "FAILED"
			}
			if a.intents.result == nil || a.intents.result.State != want || a.intents.uncertain {
				t.Fatal("original-only status failed after native consent decision")
			}
			a.event(webui.Event{ID: "intentsRefreshSaved"})
			pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
			a.event(webui.Event{ID: "intentsOpen/" + workflow})
			if a.intents.result == nil || a.intents.result.ID != workflow || confirms != 1 || mode == "accept" && adapter.submits != 1 || mode == "cancel" && adapter.submits != 0 {
				t.Fatal("saved reopen repeated approval/source payment")
			}
			sequence := a.errorSequence
			for i := 0; i < 2; i++ {
				a.event(webui.Event{ID: "intentsStatus"})
				pumpComposedIntents(t, ui, func() bool { return !a.intents.loading })
				a.event(webui.Event{ID: "intentsOpen/" + workflow})
				a.event(webui.Event{ID: "intentsReview"})
			}
			if a.errorSequence != sequence || len(a.errorQueue) != 0 || a.intents.uncertain || confirms != 1 || adapter.prepares != 1 || mode == "accept" && adapter.submits != 1 || mode == "cancel" && adapter.submits != 0 {
				t.Fatal("read-only recovery replayed a historical error or renewed payment authority")
			}
			if strings.Contains(viewText(ui.views), composedIntentsPassword) || strings.Contains(viewText(ui.views), "abandon abandon") {
				t.Fatal("private prompt input escaped into public controller view")
			}
		})
	}
}

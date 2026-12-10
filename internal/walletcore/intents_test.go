package walletcore

// Coordinator/HTTP/IPC integration evidence uses synthetic chain effects and a
// public test-only Ed25519 quote key. It does not certify funded execution or
// replace the independent pinned-key client and real chain-signer tests.
import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/decred/base58"
	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/amount"
	"localwallet/internal/chains"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/near"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/intents/routes"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

const intentsFixtureBranches = `
 elif method=='intentsPrepare':
  plan=body['plan'];binding=body['binding']
  digest=hashlib.sha256(json.dumps(plan,separators=(',',':'),ensure_ascii=False).encode()).hexdigest()
  if plan['id']!=binding['paymentId'] or digest!=binding['planDigest']:error='SYNTHETIC_DENIED'
  elif any(op['plan']['id']==plan['id'] for op in state.get('ops',[])):error='SYNTHETIC_DENIED'
  else:
   state.setdefault('ops',[]).append({'plan':plan,'state':'PREPARED','digest':digest})
   state.setdefault('intents',[]).append({'binding':binding,'state':'PREPARED','updatedAt':binding['createdAt']})
  output={}
 elif method=='intentsSaved':
  rows=state.get('intents',[]);offset=int(body.get('cursor','') or '0');page=rows[offset:offset+4]
  output={'swaps':page,'nextCursor':str(offset+len(page)) if offset+len(page)<len(rows) else ''}
 elif method=='intentsObserve':
  for row in state.get('intents',[]):
   if row['binding']['id']==body['id']:
    row['state']=body['state'];row['providerStatus']=body['provider'];row['deliveryHash']=body['deliveryHash'];row['refundHash']=body['refundHash'];row['receipt']=body.get('receipt')
  output={}
`

var intentsFixtureSeed = sha256.Sum256([]byte("PUBLIC-ONLY-coordinator-intents-quoted-fixture-54739"))
var intentsFixtureKey = ed25519.NewKeyFromSeed(intentsFixtureSeed[:])

func intentsFixtureVerify(raw []byte) (oneclick.QuoteResponse, error) {
	var q oneclick.QuoteResponse
	if json.Unmarshal(raw, &q) != nil {
		return q, oneclick.ErrInvalidResponse
	}
	hash, err := oneclick.QuoteHash(raw)
	if err != nil || !ed25519.Verify(intentsFixtureKey.Public().(ed25519.PublicKey), []byte(hash), base58.Decode(strings.TrimPrefix(q.Signature, "ed25519:"))) {
		return q, oneclick.ErrInvalidSignature
	}
	q.Raw = bytes.Clone(raw)
	return q, nil
}
func intentsFixtureSigned(q oneclick.QuoteResponse) ([]byte, error) {
	raw, err := json.Marshal(q)
	if err != nil {
		return nil, err
	}
	hash, err := oneclick.QuoteHash(raw)
	if err != nil {
		return nil, err
	}
	q.Signature = "ed25519:" + base58.Encode(ed25519.Sign(intentsFixtureKey, []byte(hash)))
	return json.Marshal(q)
}

type intentsHTTPFixture struct {
	mu              sync.Mutex
	server          *httptest.Server
	tokens          []oneclick.Token
	now             *atomic.Int64
	assets          map[string]model.Asset
	networks        map[string]string
	requests        []oneclick.QuoteRequest
	live            oneclick.QuoteResponse
	status          string
	statusReads     int
	quoteMutation   func(*oneclick.QuoteResponse)
	statusError     bool
	signatureBroken bool
	liveStarted     chan struct{}
	liveRelease     chan struct{}
	receipt         model.Receipt
}

func (h *intentsHTTPFixture) Tokens(ctx context.Context) ([]oneclick.Token, error) {
	var out []oneclick.Token
	err := h.get(ctx, "/v0/tokens", &out)
	return out, err
}
func (h *intentsHTTPFixture) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, h.server.URL+path, nil)
	if err != nil {
		return err
	}
	response, err := h.server.Client().Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return oneclick.ErrUnavailable
	}
	return json.NewDecoder(response.Body).Decode(out)
}
func (h *intentsHTTPFixture) Quote(ctx context.Context, request oneclick.QuoteRequest) (oneclick.QuoteResponse, error) {
	raw, _ := json.Marshal(request)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, h.server.URL+"/v0/quote", bytes.NewReader(raw))
	if err != nil {
		return oneclick.QuoteResponse{}, err
	}
	response, err := h.server.Client().Do(req)
	if err != nil {
		return oneclick.QuoteResponse{}, err
	}
	defer response.Body.Close()
	raw, err = io.ReadAll(response.Body)
	if err != nil {
		return oneclick.QuoteResponse{}, err
	}
	quote, err := intentsFixtureVerify(raw)
	if err == nil && (quote.QuoteRequest != request || quote.Quote.AmountIn != request.Amount) {
		return oneclick.QuoteResponse{}, oneclick.ErrInvalidResponse
	}
	return quote, err
}
func (h *intentsHTTPFixture) Status(ctx context.Context, deposit, memo string) (oneclick.StatusResponse, error) {
	var raw struct {
		Status  string               `json:"status"`
		Quote   json.RawMessage      `json:"quoteResponse"`
		Details oneclick.SwapDetails `json:"swapDetails"`
	}
	if err := h.get(ctx, "/v0/status", &raw); err != nil {
		return oneclick.StatusResponse{}, err
	}
	q, err := intentsFixtureVerify(raw.Quote)
	if err != nil || q.Quote.DepositAddress != deposit || q.Quote.DepositMemo != memo {
		return oneclick.StatusResponse{}, oneclick.ErrInvalidResponse
	}
	return oneclick.StatusResponse{Status: raw.Status, QuoteResponse: q, SwapDetails: raw.Details}, nil
}
func intentsFixtureAddress(network string, owned bool) string {
	switch network {
	case "bitcoin-mainnet":
		if owned {
			return "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu"
		}
		return "1BitcoinEaterAddressDontSendf59kuE"
	case "near-mainnet":
		if owned {
			return "public-owned-54739.near"
		}
		return "oneclick-deposit.near"
	case "ton-mainnet":
		octet := byte(0x33)
		if owned {
			octet = 0x22
		}
		return address.NewAddress(0, 0, bytes.Repeat([]byte{octet}, 32)).String()
	case "aptos-mainnet":
		digit := "3"
		if owned {
			digit = "2"
		}
		return "0x" + strings.Repeat(digit, 64)
	default:
		digit := "1"
		if owned {
			digit = "2"
		}
		return "0x" + strings.Repeat(digit, 40)
	}
}
func intentsFixtureHash(network string) string {
	if network == "near-mainnet" {
		return base58.Encode(bytes.Repeat([]byte{0x55}, 32))
	}
	if network == "ton-mainnet" || network == "bitcoin-mainnet" {
		return strings.Repeat("5", 64)
	}
	return "0x" + strings.Repeat("5", 64)
}
func (h *intentsHTTPFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	switch r.URL.Path {
	case "/v0/tokens":
		_ = json.NewEncoder(w).Encode(h.tokens)
	case "/v0/quote":
		var req oneclick.QuoteRequest
		if json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(400)
			return
		}
		h.requests = append(h.requests, req)
		if !req.Dry && h.liveStarted != nil {
			close(h.liveStarted)
			<-h.liveRelease
		}
		input, output := h.assets[req.OriginAsset], h.assets[req.DestinationAsset]
		network := h.networks[req.OriginAsset]
		out, _ := amount.Parse("2", output.Decimals)
		minimum, _ := amount.Parse("1.99", output.Decimals)
		formatted, _ := amount.Format(req.Amount, input.Decimals)
		q := oneclick.QuoteResponse{CorrelationID: "public-local-http-quote", Timestamp: time.Unix(h.now.Load(), 0).UTC().Format(time.RFC3339Nano), QuoteRequest: req, Quote: oneclick.Quote{AmountIn: req.Amount, AmountInFormatted: formatted, AmountInUSD: "1", MinAmountIn: req.Amount, AmountOut: out, AmountOutFormatted: "2", AmountOutUSD: "2", MinAmountOut: minimum, TimeEstimate: "60"}}
		if !req.Dry {
			q.Quote.DepositAddress = intentsFixtureAddress(network, false)
			if network == "ton-mainnet" {
				q.Quote.DepositMemo = "original-provider-memo-54739"
			}
			q.Quote.Deadline = time.Unix(h.now.Load(), 0).Add(90 * time.Minute).UTC().Format(time.RFC3339Nano)
			q.Quote.RefundFee = "1"
			q.Quote.WithdrawFee = "1"
		}
		if h.quoteMutation != nil {
			h.quoteMutation(&q)
		}
		raw, err := intentsFixtureSigned(q)
		if err != nil {
			http.Error(w, "fixture invalid", 500)
			return
		}
		q, err = intentsFixtureVerify(raw)
		if err != nil {
			http.Error(w, "fixture signature invalid", 500)
			return
		}
		if !req.Dry {
			h.live = q
		}
		if h.signatureBroken {
			var bad map[string]any
			_ = json.Unmarshal(raw, &bad)
			bad["signature"] = "ed25519:" + base58.Encode(make([]byte, 64))
			raw, _ = json.Marshal(bad)
		}
		_, _ = w.Write(raw)
	case "/v0/status":
		h.statusReads++
		if h.statusError {
			w.WriteHeader(503)
			return
		}
		network := h.networks[h.live.QuoteRequest.DestinationAsset]
		source := h.networks[h.live.QuoteRequest.OriginAsset]
		_ = json.NewEncoder(w).Encode(map[string]any{"status": h.status, "quoteResponse": json.RawMessage(h.live.Raw), "swapDetails": oneclick.SwapDetails{DestinationChainTxHashes: []oneclick.TransactionDetails{{Hash: intentsFixtureHash(network)}}, OriginChainTxHashes: []oneclick.TransactionDetails{{Hash: intentsFixtureHash(source)}}}})
	default:
		w.WriteHeader(404)
	}
}

type intentsChainFixture struct {
	storageMissing bool
	*publicAdapter
	clock        *atomic.Int64
	statePath    string
	beforeSubmit func(model.Plan, model.Signed)
	incoming     model.Receipt
}

func (a *intentsChainFixture) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	p, err := a.publicAdapter.Prepare(ctx, account, transfer)
	p.Expires = time.Unix(a.clock.Load(), 0).Add(5 * time.Minute).Unix()
	for _, network := range a.Networks() {
		if network.ID == account.Network {
			p.FeeAsset = network.Assets[0].ID
			break
		}
	}
	raw, _ := json.Marshal(p)
	digest := sha256.Sum256(raw)
	p.ID = hex.EncodeToString(digest[:])
	return p, err
}
func (a *intentsChainFixture) ValidatePlan(p model.Plan) error {
	candidate := p
	candidate.ID = ""
	raw, _ := json.Marshal(candidate)
	digest := sha256.Sum256(raw)
	if p.ID != hex.EncodeToString(digest[:]) {
		return fmt.Errorf("canonical synthetic source plan ID changed")
	}
	return nil
}
func (a *intentsChainFixture) TokenStorage(_ context.Context, account model.Account, assetID string) (near.TokenStorageState, error) {
	for _, network := range a.Networks() {
		if network.ID == account.Network {
			for _, asset := range network.Assets {
				if asset.ID == assetID {
					return near.TokenStorageState{Network: account.Network, Asset: asset.ID, Contract: asset.Contract, AccountID: account.Address, Registered: !a.storageMissing}, nil
				}
			}
		}
	}
	return near.TokenStorageState{}, fmt.Errorf("synthetic untracked asset")
}
func (a *intentsChainFixture) Submit(ctx context.Context, p model.Plan, s model.Signed) (model.Receipt, error) {
	if a.beforeSubmit != nil {
		a.beforeSubmit(p, s)
	}
	return a.publicAdapter.Submit(ctx, p, s)
}
func (a *intentsChainFixture) VerifyIncoming(context.Context, model.Account, model.Asset, string) (model.Receipt, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.incoming, nil
}

type intentsCoordinatorFixture struct {
	c        *core
	api      *intentsHTTPFixture
	adapter  *intentsChainFixture
	path     string
	clock    *atomic.Int64
	accounts map[string]model.Account
	wallets  []struct {
		network string
		asset   model.Asset
	}
}

func newIntentsCoordinatorFixture(t *testing.T) *intentsCoordinatorFixture {
	t.Helper()
	base := &publicAdapter{}
	c, path := fakeCoordinator(t, base, nil)
	c.child.Environment = "mainnet"
	script := strings.Replace(publicChild, " elif method in ['prepare','prepareBybitDeposit']:", intentsFixtureBranches+"\n elif method in ['prepare','prepareBybitDeposit']:", 1)
	if script == publicChild {
		t.Fatal("intents fixture insertion stale")
	}
	if err := os.WriteFile(c.child.Path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(script))
	manifest, _ := json.Marshal(map[string]string{"wallet-signer": hex.EncodeToString(sum[:])})
	if err := os.WriteFile(filepath.Join(filepath.Dir(c.child.Path), "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	clock := &atomic.Int64{}
	clock.Store(time.Now().UTC().Truncate(time.Second).Unix())
	api := &intentsHTTPFixture{now: clock, status: "SUCCESS", assets: map[string]model.Asset{}, networks: map[string]string{}}
	raw, err := os.ReadFile("../intents/routes/testdata/tokens-20261201.json")
	if err != nil || json.Unmarshal(raw, &api.tokens) != nil {
		t.Fatal("public reviewed token fixture", err)
	}
	f := &intentsCoordinatorFixture{c: c, api: api, path: path, clock: clock, accounts: map[string]model.Account{}}
	allaccounts := []model.Account{}
	for _, implementation := range chains.All() {
		for _, network := range implementation.Networks() {
			if network.Testnet {
				continue
			}
			if network.ID == "near-mainnet" {
				for _, stable := range []struct{ contract, symbol string }{{routes.NEARUSDCContract, "USDC"}} {
					network.Assets = append(network.Assets, model.Asset{ID: "near-mainnet:nep141:" + stable.contract, Symbol: stable.symbol, Decimals: 6, Contract: stable.contract})
				}
			}
			base.networks = append(base.networks, network)
			account := model.Account{ID: "public-intents-" + network.ID, Family: network.Family, Network: network.ID, Profile: "public-coordinator-fixture", Address: intentsFixtureAddress(network.ID, true), PublicKey: "public-fixture-only"}
			f.accounts[network.ID] = account
			allaccounts = append(allaccounts, account)
			for _, asset := range network.Assets {
				f.wallets = append(f.wallets, struct {
					network string
					asset   model.Asset
				}{network.ID, asset})
				route := routes.Resolve(network.ID, asset, api.tokens)
				if route.Source && route.Receive && route.Refund {
					api.assets[route.Token.AssetID] = asset
					api.networks[route.Token.AssetID] = network.ID
				}
			}
		}
	}
	adapter := &intentsChainFixture{publicAdapter: base, clock: clock, statePath: path}
	f.adapter = adapter
	c.adapters = []model.Adapter{adapter}
	c.newIntents = func() intentsAPI { return api }
	c.intentsNow = func() time.Time { return time.Unix(clock.Load(), 0) }
	c.verifyIntents = intentsFixtureVerify
	state := readPublicState(t, path)
	state["accounts"] = allaccounts
	state["intents"] = []vault.IntentsSwap{}
	writePublicState(t, path, state)
	api.server = httptest.NewServer(api)
	t.Cleanup(api.server.Close)
	adapter.beforeSubmit = func(p model.Plan, s model.Signed) {
		state := readPublicState(t, path)
		var ops []journal.Operation
		var saved []vault.IntentsSwap
		raw, _ := json.Marshal(state["ops"])
		_ = json.Unmarshal(raw, &ops)
		raw, _ = json.Marshal(state["intents"])
		_ = json.Unmarshal(raw, &saved)
		if len(ops) != 1 || len(saved) != 1 || ops[0].State != "SUBMITTING" || ops[0].Signed == nil || ops[0].Signed.Identity != s.Identity || !saved[0].Binding.MatchesPlan(p) || ops[0].Digest != journal.Digest(p) {
			t.Error("submit preceded atomic durable binding/signature/SUBMITTING evidence")
		}
	}
	return f
}
func (f *intentsCoordinatorFixture) quote(t *testing.T, source, target string) intentsFlow {
	t.Helper()
	var from, to model.Asset
	var sourceNetwork, targetNetwork string
	for _, wallet := range f.wallets {
		if wallet.asset.ID == source {
			from = wallet.asset
			sourceNetwork = wallet.network
		}
		if wallet.asset.ID == target {
			to = wallet.asset
			targetNetwork = wallet.network
		}
	}
	out, err := f.c.handle(message("intentsQuote", intentsQuoteRequest{SourceAccountID: f.accounts[sourceNetwork].ID, SourceAssetID: from.ID, TargetAccountID: f.accounts[targetNetwork].ID, TargetAssetID: to.ID, Amount: "1.2345", Slippage: "0.5"}))
	if err != nil {
		t.Fatal("dry quote", err)
	}
	return out.(intentsFlow)
}
func (f *intentsCoordinatorFixture) call(t *testing.T, method, id string) intentsFlow {
	t.Helper()
	out, err := f.c.handle(message(method, map[string]string{"id": id}))
	if err != nil {
		t.Fatal(method, err)
	}
	return out.(intentsFlow)
}
func (f *intentsCoordinatorFixture) proof(account model.Account, asset model.Asset, atomicAmount, state string) model.Receipt {
	return model.Receipt{Identity: intentsFixtureHash(account.Network), State: state, Timestamp: f.clock.Load(), Transfers: []model.HistoryTransfer{{ID: "public-local-matched-effect", Asset: asset, Source: intentsFixtureAddress(account.Network, false), Destination: account.Address, Atomic: atomicAmount}}}
}

func TestIntentsCoordinatorHTTPQuoteReviewAndOriginalReceipt(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	quote := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
	if quote.State != "PREVIEW" || f.adapter.prepares != 0 || f.adapter.submits != 0 || len(readPublicState(t, f.path)["ops"].([]any)) != 0 {
		t.Fatal("preview created an economic operation")
	}
	reviewed := f.call(t, "intentsReview", quote.ID)
	if reviewed.ID != quote.ID || reviewed.DepositOperationID == quote.ID || len(reviewed.DepositOperationID) != 64 || f.adapter.submits != 1 {
		t.Fatal("review lost original ID or duplicate submit", reviewed)
	}
	amountOut, _ := amount.Parse("2", 8)
	target := f.accounts["aptos-mainnet"]
	var targetAsset model.Asset
	for _, wallet := range f.wallets {
		if wallet.asset.ID == quote.TargetAssetID {
			targetAsset = wallet.asset
		}
	}
	f.adapter.incoming = f.proof(target, targetAsset, amountOut, "CONFIRMED")
	final := f.call(t, "intentsStatus", quote.ID)
	if final.State != "CONFIRMED" || f.adapter.submits != 1 || final.DepositTransaction != "synthetic-identity" {
		t.Fatal("matched original payout not confirmed", final)
	}
	if _, err := f.c.handle(message("intentsReview", map[string]string{"id": quote.ID})); err == nil || f.adapter.submits != 1 {
		t.Fatal("same preview replayed payment")
	}
}

var intentsExpectedUsable = map[string]bool{
	"ethereum-mainnet:native": true, evm.USDTAsset: true, evm.USDCAsset: true,
	"arbitrum-mainnet:native": true, evm.ARBAsset: true, evm.ArbitrumUSDCAsset: true, evm.ArbitrumUSDTAsset: true,
	"base-mainnet:native": true, evm.BaseUSDCAsset: true, "near-mainnet:native": true,
	"near-mainnet:nep141:" + routes.NEARUSDCContract: true, "near-mainnet:nep141:" + routes.NEARUSDTContract: true,
	"ton-mainnet:TON": true, "ton-mainnet:USDT": true, "bitcoin-mainnet:BTC": true, "aptos-mainnet:native": true,
}

func TestIntentsCoordinatorAll240ReviewedPairsKeepExactAtomicOwnedRoutes(t *testing.T) {
	catalogue := newIntentsCoordinatorFixture(t)
	wallets := catalogue.wallets
	if len(wallets) != 23 {
		t.Fatal("all 22 default assets and tracked NEAR USDC must remain in the integration matrix", len(wallets))
	}
	count := 0
	for _, source := range wallets {
		for _, target := range wallets {
			if !intentsExpectedUsable[source.asset.ID] || !intentsExpectedUsable[target.asset.ID] || source.asset.ID == target.asset.ID {
				continue
			}
			count++
			t.Run(source.asset.ID+"/to/"+target.asset.ID, func(t *testing.T) {
				f := newIntentsCoordinatorFixture(t)
				quote := f.quote(t, source.asset.ID, target.asset.ID)
				f.call(t, "intentsReview", quote.ID)
				expectedIn, _ := amount.Parse("1.2345", source.asset.Decimals)
				transfer := f.adapter.lastTransfer
				if transfer.AccountID != f.accounts[source.network].ID || transfer.Asset != source.asset.ID || transfer.Amount != expectedIn || transfer.Recipient != intentsFixtureAddress(source.network, false) || transfer.Memo != "" && source.network != "ton-mainnet" || source.network == "ton-mainnet" && transfer.Memo != "original-provider-memo-54739" {
					t.Fatal("source atomic units, memo or exact deposit changed", transfer)
				}
				f.api.mu.Lock()
				live := f.api.live
				requests := append([]oneclick.QuoteRequest(nil), f.api.requests...)
				f.api.mu.Unlock()
				if len(requests) != 2 || !requests[0].Dry || requests[1].Dry || live.QuoteRequest.Amount != expectedIn || live.QuoteRequest.Recipient != f.accounts[target.network].Address || live.QuoteRequest.RefundTo != f.accounts[source.network].Address {
					t.Fatal("fresh quote lost owned destination/refund or created extra request")
				}
				output, _ := amount.Parse("2", target.asset.Decimals)
				f.adapter.incoming = f.proof(f.accounts[target.network], target.asset, output, "CONFIRMED")
				result := f.call(t, "intentsStatus", quote.ID)
				if result.State != "CONFIRMED" || result.SourceAssetID != source.asset.ID || result.TargetAssetID != target.asset.ID || result.DepositOperationID == quote.ID || len(result.DepositOperationID) != 64 || f.adapter.submits != 1 {
					t.Fatal("exact independent modeled destination effect did not complete original", result)
				}
			})
		}
	}
	if count != 240 {
		t.Fatal("review coordinator pair count after route changes", count)
	}
}
func TestIntentsCoordinatorLostSubmitAckRestartsWithOriginalStatusWithoutResend(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	f.adapter.submitError = true
	quote := f.quote(t, "ton-mainnet:USDT", "aptos-mainnet:native")
	result := f.call(t, "intentsReview", quote.ID)
	state := readPublicState(t, f.path)
	var op journal.Operation
	raw, _ := json.Marshal(state["ops"].([]any)[0])
	_ = json.Unmarshal(raw, &op)
	if result.State != "SOURCE_PENDING" || op.State != "UNKNOWN" || op.Signed == nil || op.Plan.ID != result.DepositOperationID || op.Plan.ID == quote.ID || op.Plan.Memo != "original-provider-memo-54739" {
		t.Fatal("lost acknowledgement erased exact signed original", result, op.State)
	}
	f.c.lock()
	f.c.mu.Lock()
	f.c.active = true
	f.c.adapters = []model.Adapter{f.adapter}
	f.c.last = time.Now()
	f.c.mu.Unlock()
	status := f.call(t, "intentsStatus", quote.ID)
	if status.State != "PROVIDER_SUCCESS" || f.adapter.submits != 1 {
		t.Fatal("restart inferred completion or resent deposit", status)
	}
	var asset model.Asset
	for _, wallet := range f.wallets {
		if wallet.asset.ID == quote.TargetAssetID {
			asset = wallet.asset
		}
	}
	output, _ := amount.Parse("2", asset.Decimals)
	f.adapter.incoming = f.proof(f.accounts["aptos-mainnet"], asset, output, "CONFIRMED")
	f.clock.Add(120)
	final := f.call(t, "intentsStatus", quote.ID)
	if final.State != "CONFIRMED" || f.adapter.submits != 1 {
		t.Fatal("restart could not finish original without repost", final)
	}
	state = readPublicState(t, f.path)
	signs, prepares := 0, 0
	for _, call := range state["calls"].([]any) {
		if call == "signIntents" {
			signs++
		}
		if call == "intentsPrepare" {
			prepares++
		}
	}
	f.api.mu.Lock()
	quotes := len(f.api.requests)
	f.api.mu.Unlock()
	if signs != 1 || prepares != 1 || quotes != 2 {
		t.Fatal("status/restart generated replacement signing or quote", signs, prepares, quotes)
	}
}
func TestIntentsNEARToETHKeepsCheckingExactPayoutUntilFinalized(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	quote := f.quote(t, "near-mainnet:native", "ethereum-mainnet:native")
	initial := f.call(t, "intentsReview", quote.ID)
	f.api.status = "SUCCESS"
	f.adapter.receiptState = "CONFIRMED"
	asset := f.api.assets[f.api.live.QuoteRequest.DestinationAsset]
	paid, _ := amount.Parse("2", asset.Decimals)
	mined := f.proof(f.accounts["ethereum-mainnet"], asset, paid, "AWAITING_FINALITY")
	// A lookalike payout or an underpayment cannot set the finality message.
	underpaid := mined
	underpaid.Transfers = append([]model.HistoryTransfer(nil), underpaid.Transfers...)
	underpaid.Transfers[0].Atomic = "1"
	f.adapter.incoming = underpaid
	insufficient := f.call(t, "intentsStatus", quote.ID)
	if insufficient.AwaitingReceiptFinality || insufficient.State != "PROVIDER_SUCCESS" || insufficient.DeliveryTransaction != "" {
		t.Fatal("unmatched payout became finality evidence", insufficient)
	}
	f.clock.Add(60)
	f.adapter.incoming = mined
	awaiting := f.call(t, "intentsStatus", quote.ID)
	if !awaiting.AwaitingReceiptFinality || awaiting.State != "PROVIDER_SUCCESS" || awaiting.DeliveryTransaction != "" || awaiting.DepositOperationID != initial.DepositOperationID {
		t.Fatal("mined payout became settlement or lost its finality status", awaiting)
	}
	reads := f.api.statusReads
	if throttled := f.call(t, "intentsStatus", quote.ID); !throttled.AwaitingReceiptFinality || f.api.statusReads != reads {
		t.Fatal("throttled status lost the finality observation", throttled)
	}
	f.clock.Add(12)
	f.adapter.incoming.State = "CONFIRMED"
	final := f.call(t, "intentsStatus", quote.ID)
	if final.AwaitingReceiptFinality || final.State != "CONFIRMED" || final.DeliveryTransaction != f.adapter.incoming.Identity || final.DepositOperationID != initial.DepositOperationID || f.adapter.submits != 1 || f.adapter.prepares != 1 {
		t.Fatal("finalized payout did not settle the original exactly once", final)
	}
}

func TestIntentsProgressVerifiesDeliveryBeforeSourceFinalityAndRetiresOriginalReservation(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	quote := f.quote(t, "ethereum-mainnet:native", "near-mainnet:native")
	initial := f.call(t, "intentsReview", quote.ID)
	if initial.State != "SOURCE_PENDING" || initial.SourceState != "SUBMITTED" || initial.DeliveryTransaction != "" {
		t.Fatal("source submission became delivery", initial)
	}
	f.adapter.receiptState = "SUBMITTED"
	f.api.status = "PROCESSING"
	processing := f.call(t, "intentsStatus", quote.ID)
	if processing.State != "PROCESSING" || processing.SourceState != "SUBMITTED" || processing.SourceObservedAt != f.clock.Load() || processing.ProviderObservedAt != f.clock.Load() {
		t.Fatal("separate source/provider observations lost", processing)
	}
	// Saved status responses from the real API can omit this unsigned tracing
	// field. Retain the exact original signature and every economic field.
	var statusQuote map[string]any
	_ = json.Unmarshal(f.api.live.Raw, &statusQuote)
	statusQuote["correlationId"] = nil
	f.api.live.Raw, _ = json.Marshal(statusQuote)
	f.api.status = "SUCCESS"
	f.clock.Add(120)
	asset := f.api.assets[f.api.live.QuoteRequest.DestinationAsset]
	output, _ := amount.Parse("2", asset.Decimals)
	f.adapter.incoming = f.proof(f.accounts["near-mainnet"], asset, output, "CONFIRMED")
	delivered := f.call(t, "intentsStatus", quote.ID)
	if delivered.State != "CONFIRMED" || delivered.SourceState != "SUBMITTED" || delivered.ProviderStatus != "SUCCESS" || delivered.DeliveryTransaction != intentsFixtureHash("near-mainnet") || delivered.DepositOperationID != initial.DepositOperationID || delivered.ProviderObservedAt != f.clock.Load() {
		t.Fatal("verified payout was masked by source finality or missing tracing ID", delivered)
	}
	reads := f.api.statusReads
	f.clock.Add(120)
	f.adapter.receiptState = "CONFIRMED"
	f.api.statusError = true
	final := f.call(t, "intentsStatus", quote.ID)
	if final.State != "CONFIRMED" || final.SourceState != "CONFIRMED" || final.SourceObservedAt != f.clock.Load() || f.api.statusReads != reads || f.adapter.submits != 1 || f.adapter.prepares != 1 {
		t.Fatal("verified payout stopped original source reconciliation or duplicated payment", final)
	}
	op, err := f.c.accountPaymentReservationAt(f.c.epoch, f.accounts["ethereum-mainnet"])
	if err != nil || op != nil {
		t.Fatal("final source payment retained an unresolved reservation", op, err)
	}
}

func TestIntentsPendingPaymentRetainsManagedWorkflowAndRejectsInvalidPageAssociations(t *testing.T) {
	for _, kind := range []string{"original", "foreign-operation", "invalid-flow", "duplicate-flow"} {
		t.Run(kind, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			quote := f.quote(t, "ethereum-mainnet:native", "near-mainnet:native")
			reviewed := f.call(t, "intentsReview", quote.ID)
			if kind != "original" {
				state := readPublicState(t, f.path)
				var ops []journal.Operation
				raw, _ := json.Marshal(state["ops"])
				_ = json.Unmarshal(raw, &ops)
				for i := range ops {
					ops[i].Signed = nil
				}
				markers := map[string]string{reviewed.DepositOperationID: quote.ID}
				switch kind {
				case "foreign-operation":
					markers["foreign-payment"] = quote.ID
				case "invalid-flow":
					markers[reviewed.DepositOperationID] = "invalid"
				case "duplicate-flow":
					other := ops[0]
					other.Plan.ID = "completed-payment"
					other.State = "CONFIRMED"
					ops = append(ops, other)
					markers[other.Plan.ID] = quote.ID
				}
				state["journalOverride"] = map[string]any{"operations": ops, "complete": true, "revision": "fixture", "total": len(ops), "managedIntents": markers}
				writePublicState(t, f.path, state)
			}
			out, err := f.c.handle(message("pendingPayment", map[string]string{"accountId": reviewed.SourceAccountID}))
			if kind != "original" {
				if ipc.ClassifyErrorCode(err) != "PAYMENT_PENDING_UNAVAILABLE" {
					t.Fatal("invalid association accepted", out, err)
				}
				return
			}
			var result struct {
				Operation      journal.Operation `json:"operation"`
				ManagedIntents string            `json:"managedIntents"`
			}
			raw, _ := json.Marshal(out)
			if err != nil || json.Unmarshal(raw, &result) != nil || result.ManagedIntents != quote.ID || result.Operation.Plan.ID != reviewed.DepositOperationID || result.Operation.Signed != nil || f.adapter.submits != 1 {
				t.Fatal("read-only pending lookup orphaned or repeated managed source", result, err)
			}
		})
	}
}
func TestIntentsCoordinatorProviderSuccessNeedsExactFinalizedIncomingEffect(t *testing.T) {
	for _, bad := range []string{"missing", "unfinalized", "wrong-hash", "wrong-asset", "wrong-recipient", "under-minimum", "old", "outgoing-net"} {
		t.Run(bad, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			q := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
			f.call(t, "intentsReview", q.ID)
			asset := f.api.assets[f.api.live.QuoteRequest.DestinationAsset]
			output, _ := amount.Parse("2", asset.Decimals)
			receipt := f.proof(f.accounts["aptos-mainnet"], asset, output, "CONFIRMED")
			switch bad {
			case "missing":
				receipt = model.Receipt{}
			case "unfinalized":
				receipt.State = "SUBMITTED"
			case "wrong-hash":
				receipt.Identity = "0x" + strings.Repeat("6", 64)
			case "wrong-asset":
				receipt.Transfers[0].Asset.ID = "aptos-mainnet:foreign"
			case "wrong-recipient":
				receipt.Transfers[0].Destination = "0x" + strings.Repeat("9", 64)
			case "under-minimum":
				receipt.Transfers[0].Atomic = "1"
			case "old":
				receipt.Timestamp = f.clock.Load() - 1
			case "outgoing-net":
				out := receipt.Transfers[0]
				out.ID = "separate-outgoing"
				out.Source = f.accounts["aptos-mainnet"].Address
				out.Destination = intentsFixtureAddress("aptos-mainnet", false)
				receipt.Transfers = append(receipt.Transfers, out)
			}
			f.adapter.incoming = receipt
			status := f.call(t, "intentsStatus", q.ID)
			if status.State != "PROVIDER_SUCCESS" || f.adapter.submits != 1 {
				t.Fatal("provider/balance/ambiguous receipt became final", bad, status)
			}
		})
	}
}
func TestIntentsCoordinatorRefundAndIncompleteNeverTopUp(t *testing.T) {
	for _, provider := range []string{"INCOMPLETE_DEPOSIT", "REFUNDED"} {
		t.Run(provider, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			q := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
			f.call(t, "intentsReview", q.ID)
			f.api.mu.Lock()
			f.api.status = provider
			live := f.api.live
			f.api.mu.Unlock()
			if provider == "REFUNDED" {
				input := f.api.assets[live.QuoteRequest.OriginAsset]
				refund, _ := amount.Atomic(live.Quote.AmountIn)
				refund.Sub(refund, bigOneIntentsFixture())
				f.adapter.incoming = f.proof(f.accounts["ethereum-mainnet"], input, refund.String(), "CONFIRMED")
			}
			status := f.call(t, "intentsStatus", q.ID)
			want := "INCOMPLETE"
			if provider == "REFUNDED" {
				want = "REFUNDED"
			}
			if status.State != want || f.adapter.submits != 1 || f.adapter.prepares != 1 {
				t.Fatal("incomplete/refund caused topup or lost net refund bound", status)
			}
			f.clock.Add(120)
			_ = f.call(t, "intentsStatus", q.ID)
			if f.adapter.submits != 1 || f.adapter.prepares != 1 {
				t.Fatal("later read retried source deposit")
			}
		})
	}
}
func bigOneIntentsFixture() *big.Int { return big.NewInt(1) }
func TestIntentsCoordinatorListsQNTAsUnavailable(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	value, err := f.c.handle(message("intentsAssets", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, asset := range value.(intentsAssetsResult).Assets {
		if asset.AssetID == evm.QNTAsset {
			if asset.Network != "ethereum-mainnet" || asset.Symbol != "QNT" || asset.Decimals != 18 || asset.Enabled || asset.Send || asset.Receive || asset.Refund || asset.Reason != routes.NotListed.Message() {
				t.Fatal("QNT listing did not preserve wallet identity and route availability", asset)
			}
			return
		}
	}
	t.Fatal("QNT was missing from the wallet asset projection")
}

func TestIntentsCoordinatorUnavailableRoutesAndStorageNeverPrepare(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	for _, wallet := range f.wallets {
		if intentsExpectedUsable[wallet.asset.ID] {
			continue
		}
		t.Run(wallet.asset.ID, func(t *testing.T) {
			out, err := f.c.handle(message("intentsQuote", intentsQuoteRequest{SourceAccountID: f.accounts[wallet.network].ID, SourceAssetID: wallet.asset.ID, TargetAccountID: f.accounts["ethereum-mainnet"].ID, TargetAssetID: "ethereum-mainnet:native", Amount: "1", Slippage: "0.5"}))
			if err == nil || f.adapter.prepares != 0 || f.adapter.submits != 0 {
				t.Fatal("unsupported ledger acquired funding", out, err)
			}
		})
	}
	for _, role := range []string{"source", "target"} {
		t.Run("NEAR-storage-"+role, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			f.adapter.storageMissing = true
			source, target := "near-mainnet:nep141:"+routes.NEARUSDTContract, "ethereum-mainnet:native"
			if role == "target" {
				source, target = target, source
			}
			q := f.quote(t, source, target)
			_, err := f.c.handle(message("intentsReview", map[string]string{"id": q.ID}))
			if err == nil || ipc.ClassifyErrorCode(err) != "INTENTS_STORAGE_REQUIRED" || f.adapter.prepares != 0 || f.adapter.submits != 0 {
				t.Fatal("missing owned storage caused deposit prepare", err)
			}
		})
	}
}

func TestIntentsCoordinatorImmediateSourceConfirmationIsWaitingNotUnsigned(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	f.adapter.receiptState = "CONFIRMED"
	q := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
	reviewed := f.call(t, "intentsReview", q.ID)
	if reviewed.State != "WAITING" || strings.Contains(reviewed.Message, "unsigned") {
		t.Fatalf("confirmed original source payment displayed as %s: %s", reviewed.State, reviewed.Message)
	}
	if f.adapter.submits != 1 {
		t.Fatal("state display repeated payment")
	}
}

func TestIntentsCoordinatorExpiryAndMalformedQuotesStopBeforeSourcePrepare(t *testing.T) {
	for _, bad := range []string{"preview-expired", "executable-expired", "source-memo", "foreign-refund", "amount-mismatch", "signature", "preview-atomic"} {
		t.Run(bad, func(t *testing.T) {
			f := newIntentsCoordinatorFixture(t)
			if bad == "preview-atomic" {
				f.api.quoteMutation = func(q *oneclick.QuoteResponse) { q.Quote.MinAmountOut = "not-an-atomic-amount" }
			}
			if bad == "signature" {
				f.api.signatureBroken = true
			}
			request := intentsQuoteRequest{SourceAccountID: f.accounts["ethereum-mainnet"].ID, SourceAssetID: "ethereum-mainnet:native", TargetAccountID: f.accounts["aptos-mainnet"].ID, TargetAssetID: "aptos-mainnet:native", Amount: "1", Slippage: "0.5"}
			preview, err := f.c.handle(message("intentsQuote", request))
			if bad == "preview-atomic" || bad == "signature" {
				if err == nil || f.adapter.prepares != 0 || f.adapter.submits != 0 {
					t.Fatal("malformed preview acquired authority", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			q := preview.(intentsFlow)
			if bad == "preview-expired" {
				f.clock.Add(61)
			} else {
				f.api.mu.Lock()
				f.api.quoteMutation = func(q *oneclick.QuoteResponse) {
					if q.QuoteRequest.Dry {
						return
					}
					switch bad {
					case "executable-expired":
						q.Quote.Deadline = time.Unix(f.clock.Load(), 0).Add(time.Minute).UTC().Format(time.RFC3339Nano)
					case "source-memo":
						q.Quote.DepositMemo = "unsupported-evm-memo"
					case "foreign-refund":
						q.QuoteRequest.RefundTo = "0x" + strings.Repeat("9", 40)
					case "amount-mismatch":
						q.Quote.AmountIn = "999"
					}
				}
				f.api.mu.Unlock()
			}
			_, err = f.c.handle(message("intentsReview", map[string]string{"id": q.ID}))
			if err == nil || f.adapter.prepares != 0 || f.adapter.submits != 0 || len(readPublicState(t, f.path)["ops"].([]any)) != 0 {
				t.Fatal("expired or malformed executable quote prepared source payment", bad, err)
			}
		})
	}
}
func TestIntentsCoordinatorConcurrentReviewAndStatusCannotDuplicateSource(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	q := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
	f.api.mu.Lock()
	f.api.liveStarted = make(chan struct{})
	f.api.liveRelease = make(chan struct{})
	started, release := f.api.liveStarted, f.api.liveRelease
	f.api.mu.Unlock()
	type result struct {
		method string
		value  any
		err    error
	}
	done := make(chan result, 3)
	go func() {
		out, err := f.c.handle(message("intentsReview", map[string]string{"id": q.ID}))
		done <- result{"review", out, err}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("fresh review did not enter bounded HTTP fixture")
	}
	go func() {
		out, err := f.c.handle(message("intentsReview", map[string]string{"id": q.ID}))
		done <- result{"repeat", out, err}
	}()
	go func() {
		out, err := f.c.handle(message("intentsStatus", map[string]string{"id": q.ID}))
		done <- result{"status", out, err}
	}()
	close(release)
	successes, failures := 0, 0
	for i := 0; i < 3; i++ {
		select {
		case answer := <-done:
			if answer.err != nil {
				if answer.method == "status" {
					t.Error("status failed concurrent original read", answer.err)
				}
				failures++
			} else {
				successes++
				if answer.value.(intentsFlow).ID != q.ID {
					t.Error("concurrent response lost original identity")
				}
			}
		case <-time.After(5 * time.Second):
			t.Fatal("review/status serialization stalled")
		}
	}
	f.api.mu.Lock()
	quotes := len(f.api.requests)
	f.api.mu.Unlock()
	if successes != 2 || failures != 1 || quotes != 2 || f.adapter.submits != 1 || f.adapter.prepares != 1 {
		t.Fatal("concurrent calls repeated economic preparation", successes, failures, quotes, f.adapter.submits)
	}
}
func TestIntentsCoordinatorSavedListPagesReachAllOriginalRecords(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	q := f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
	f.call(t, "intentsReview", q.ID)
	state := readPublicState(t, f.path)
	raw, _ := json.Marshal(state["intents"])
	var records []vault.IntentsSwap
	_ = json.Unmarshal(raw, &records)
	raw, _ = json.Marshal(state["ops"])
	var ops []journal.Operation
	_ = json.Unmarshal(raw, &ops)
	original, operation := records[0], ops[0]
	for i := 1; i < 105; i++ {
		record := original
		op := operation
		id := fmt.Sprintf("%032x", i)
		record.Binding.ID = id
		record.Binding.PaymentID = "payment:" + fmt.Sprintf("%064x", i)
		op.Plan.ID = record.Binding.PaymentID
		record.Binding.PlanDigest = journal.Digest(op.Plan)
		op.Digest = record.Binding.PlanDigest
		records = append(records, record)
		ops = append(ops, op)
	}
	state["intents"], state["ops"] = records, ops
	writePublicState(t, f.path, state)
	page, err := f.c.handle(message("intentsList", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	var first struct {
		Swaps      []intentsFlow
		NextCursor string
	}
	raw, _ = json.Marshal(page)
	_ = json.Unmarshal(raw, &first)
	if len(first.Swaps) != 100 || first.NextCursor != "100" {
		t.Fatal("newest public saved page not bounded", len(first.Swaps), first.NextCursor)
	}
	page, err = f.c.handle(message("intentsList", map[string]string{"cursor": first.NextCursor}))
	if err != nil {
		t.Fatal(err)
	}
	var second struct {
		Swaps      []intentsFlow
		NextCursor string
	}
	raw, _ = json.Marshal(page)
	_ = json.Unmarshal(raw, &second)
	seen := map[string]bool{}
	for _, saved := range append(first.Swaps, second.Swaps...) {
		if seen[saved.ID] {
			t.Fatal("public list repeated an original")
		}
		seen[saved.ID] = true
	}
	if len(second.Swaps) != 5 || second.NextCursor != "" || len(seen) != 105 || !seen[q.ID] || f.adapter.submits != 1 {
		t.Fatal("older original records unreachable or list repeated payment")
	}
	for _, cursor := range []string{"01", "-1", "106", "x"} {
		if _, err := f.c.handle(message("intentsList", map[string]string{"cursor": cursor})); err == nil {
			t.Fatal("malformed/out-of-range saved cursor accepted", cursor)
		}
	}
}

func TestIntentsCoordinatorExpiredUnfundedReviewDraftsDoNotExhaustQuoteCache(t *testing.T) {
	f := newIntentsCoordinatorFixture(t)
	f.adapter.storageMissing = true
	for i := 0; i < 32; i++ {
		q := f.quote(t, "ethereum-mainnet:native", "near-mainnet:nep141:"+routes.NEARUSDTContract)
		if _, err := f.c.handle(message("intentsReview", map[string]string{"id": q.ID})); ipc.ClassifyErrorCode(err) != "INTENTS_STORAGE_REQUIRED" {
			t.Fatal("fixture did not stop before source prepare", err)
		}
	}
	f.clock.Add(120)
	_ = f.quote(t, "ethereum-mainnet:native", "aptos-mainnet:native")
	if f.adapter.prepares != 0 || f.adapter.submits != 0 {
		t.Fatal("cache cleanup funded an old failed draft")
	}
}

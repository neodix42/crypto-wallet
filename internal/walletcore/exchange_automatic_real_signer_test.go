package walletcore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"localwallet/internal/chains"
	"localwallet/internal/chains/ton"
	"localwallet/internal/derivation"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

// Seed an encrypted checkpoint from before this fix: the original TON USDT
// payment and Funding transfer are already confirmed, with no spot order sent.
// The payment bytes are actually signed with the public fixture seed. Resume
// and every later authorization run through the real signer executable/IPC.
func stageThreeEncryptedFixture(t *testing.T) (string, vault.AutomaticSwapRecord, model.Signed) {
	t.Helper()
	dir, _, _ := tonProfileEncryptedFixture(t)
	files, err := vault.NewFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	ciphertext, err := files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Open(ciphertext, []byte(tonProfileTestPassword))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	data, err := vault.Decode(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Destroy()
	seed, err := derivation.Seed(data.Entropy, data.Passphrase)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(seed)
	var source, target model.Account
	var sourceAsset, targetAsset model.Asset
	for _, account := range data.Accounts {
		if account.Network == "ton-mainnet" {
			source = account
		}
		if account.Network == "aptos-mainnet" {
			target = account
		}
	}
	for _, implementation := range chains.All() {
		for _, network := range implementation.Networks() {
			for _, asset := range network.Assets {
				if asset.ID == "ton-mainnet:USDT" {
					sourceAsset = asset
				}
				if asset.ID == "aptos-mainnet:native" {
					targetAsset = asset
				}
			}
		}
	}
	owner, err := address.ParseAddr(source.Address)
	if err != nil {
		t.Fatal(err)
	}
	recipient := address.NewAddress(0, 0, bytes.Repeat([]byte{0x22}, 32))
	master, err := address.ParseRawAddr(ton.USDTMaster)
	if err != nil {
		t.Fatal(err)
	}
	// Independently build the pinned library-cell StateInit address, rather
	// than replacing the production chain's signature/plan validation.
	library, _ := base64.StdEncoding.DecodeString("te6cckEBAQEAIwAIQgKPRS16Tf10BmtoI2UXclntBXNENb52tf1L1divK3w9aCBrv3Y=")
	code, err := cell.FromBOC(library)
	if err != nil || hex.EncodeToString(code.Hash()) != ton.USDTWalletCodeHash {
		t.Fatal("pinned USDT library", err)
	}
	jettonWallet := func(owner *address.Address) string {
		state, err := tlb.ToCell(&tlb.StateInit{Code: code, Data: cell.BeginCell().MustStoreUInt(0, 4).MustStoreCoins(0).MustStoreAddr(owner).MustStoreAddr(master).EndCell()})
		if err != nil {
			t.Fatal(err)
		}
		return address.NewAddress(0, 0, state.Hash()).StringRaw()
	}
	payload, _ := json.Marshal(ton.Payload{Kind: "jetton_transfer", Deploy: true, Bounce: true, SourceBalance: "1000000000", EstimatedFee: "1000000", StorageReserve: "10000000", MasterSeqno: 123,
		Jetton: &ton.JettonPayload{Master: ton.USDTMaster, Wallet: jettonWallet(owner), RecipientWallet: jettonWallet(recipient), Balance: "100000000", QueryID: "74318", Attached: "100000000", Forward: "1", CodeHash: ton.USDTWalletCodeHash}})
	plan := model.Plan{Account: source, Asset: sourceAsset.ID, Recipient: recipient.String(), Amount: "100000000", MaxFee: "103000000", FeeAsset: "ton-mainnet:TON", Nonce: "0", Expires: time.Now().Add(time.Minute).Unix(), Payload: payload}
	raw, _ := json.Marshal(plan)
	digest := sha256.Sum256(raw)
	plan.ID = hex.EncodeToString(digest[:])
	signed, err := ton.New().Sign(seed, plan)
	if err != nil {
		t.Fatal("actual original USDT signature", err)
	}
	credentials := &vault.ExchangeCredentials{Provider: "bybit", Endpoint: "https://api.bybit.com", APIKey: []byte("PUBLIC-stage-three-key-74318"), Secret: []byte("PUBLIC-stage-three-secret-74318")}
	transferID := strings.Repeat("d", 32)
	transfer := bybit.TransferRequest{TransferID: exchangeUUIDFixture(transferID), Coin: "USDT", Amount: "100", FromAccountType: "FUND", ToAccountType: "UNIFIED"}
	transferJSON, _ := json.Marshal(transfer)
	originalTransfer := vault.ExchangeOperation{CurrentFunds: true, ID: transferID, Kind: "transfer", Endpoint: credentials.Endpoint, CredentialID: vault.ExchangeCredentialID(credentials), AccountID: source.ID, AssetID: sourceAsset.ID,
		Payload: string(transferJSON), State: "CONFIRMED", ExternalID: "original-funding-transfer", CreatedAt: time.Now().Add(-time.Minute).Unix(), ExpiresAt: time.Now().Add(4 * time.Minute).Unix(), Fee: "0", FeeCoin: "USDT"}
	originalTransfer.Digest = vault.ExchangeDigest(originalTransfer)
	policy := vault.AutomaticSwapPolicy{DepositID: plan.ID, TargetAccountID: target.ID, TargetAssetID: targetAsset.ID, WithdrawalChain: "APTOS", WithdrawalChainType: "Aptos", Symbol: "APTUSDT", Side: "Buy", Slippage: "0.50", MinimumReceive: "26.45807428", MaxWithdrawalFee: "0.01"}
	record := vault.AutomaticSwapRecord{ID: strings.Repeat("c", 32), Policy: policy, DepositPlan: plan, DepositDigest: journal.Digest(plan), SourceAccount: source, TargetAccount: target, SourceAsset: sourceAsset, TargetAsset: targetAsset,
		Endpoint: credentials.Endpoint, CredentialID: vault.ExchangeCredentialID(credentials), StageIDs: [5]string{plan.ID, transferID}, StageAmounts: [5]string{"100", "100"}, NextStage: 3, Budget: "100"}
	data.Operations[0].State = "CONFIRMED" // A zero-value deployment stays recorded.
	data.Operations = append(data.Operations, journal.Operation{Plan: plan, Digest: record.DepositDigest, Signed: &signed, State: "CONFIRMED", CreatedAt: time.Now().Add(-time.Minute).Unix()})
	data.Exchange = &vault.ExchangeData{SelectedProvider: "bybit", Credentials: credentials, Operations: []vault.ExchangeOperation{originalTransfer}, AutomaticSwaps: []*vault.AutomaticSwapRecord{&record}}
	encoded, err := data.Encode()
	if err != nil {
		t.Fatal("valid encrypted stage-three checkpoint", err)
	}
	defer clear(encoded)
	sealed, err := vault.Seal(encoded, []byte(tonProfileTestPassword), vault.Parameters{Memory: 64 * 1024, Passes: 3, Lanes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err = files.Write("vault.lwv", sealed, true); err != nil {
		t.Fatal(err)
	}
	return dir, record, signed
}

func exchangeUUIDFixture(id string) string {
	return id[:8] + "-" + id[8:12] + "-" + id[12:16] + "-" + id[16:20] + "-" + id[20:]
}

// Even a regression that tries to repeat an earlier chain stage must stay on
// the local fixture: only address/plan/derivation validation is delegated.
type stageThreeOfflineAdapter struct {
	model.Adapter
	calls *atomic.Int32
}

func (a stageThreeOfflineAdapter) rejectIO() error {
	a.calls.Add(1)
	return fmt.Errorf("unexpected wallet network request during saved stage-three resume")
}
func (a stageThreeOfflineAdapter) Balance(context.Context, model.Account) ([]model.Balance, error) {
	return nil, a.rejectIO()
}
func (a stageThreeOfflineAdapter) Prepare(context.Context, model.Account, model.Transfer) (model.Plan, error) {
	return model.Plan{}, a.rejectIO()
}
func (a stageThreeOfflineAdapter) Submit(context.Context, model.Plan, model.Signed) (model.Receipt, error) {
	return model.Receipt{}, a.rejectIO()
}
func (a stageThreeOfflineAdapter) Reconcile(context.Context, model.Plan, model.Signed) (model.Receipt, error) {
	return model.Receipt{}, a.rejectIO()
}

func TestAutomaticAPTPriceDriftResumeThroughActualSignerIPC(t *testing.T) {
	dir, original, originalSigned := stageThreeEncryptedFixture(t)
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
	var chainIO atomic.Int32
	adapters := chains.All()
	for index, adapter := range adapters {
		adapters[index] = stageThreeOfflineAdapter{Adapter: adapter, calls: &chainIO}
	}
	c := &core{child: child, adapters: adapters, last: time.Now()}
	t.Cleanup(c.lock)
	var wire bytes.Buffer
	c.publicChannel = &ipc.Channel{W: &wire}
	inputs, confirmations := 0, 0
	child.OnPrompt = func(body json.RawMessage) (err error) {
		defer func() {
			if err != nil {
				t.Errorf("actual prompt relay: %v", err)
			}
		}()
		if err := c.relayPrompt(body); err != nil {
			return err
		}
		frame, err := (&ipc.Channel{R: &wire}).Read()
		if err != nil {
			return err
		}
		prompt, err := uiprompt.DecodePrompt(frame.Body)
		if err != nil {
			return err
		}
		reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
		switch prompt.Kind {
		case "input":
			inputs++
			if prompt.Title != "Unlock local wallet" {
				return fmt.Errorf("unexpected input prompt")
			}
			reply.Values = []string{tonProfileTestPassword}
		case "confirm":
			confirmations++
			if prompt.Title != "Resume automatic Bybit swap" || !strings.Contains(prompt.Summary, original.ID) || !strings.Contains(prompt.Summary, original.Policy.MinimumReceive) {
				return fmt.Errorf("fresh resume lost its exact original bounds")
			}
		default:
			return fmt.Errorf("unexpected signer prompt kind")
		}
		raw, _ := json.Marshal(reply)
		return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: raw})
	}
	call := func(method string, body any) (any, error) {
		request := message(method, body)
		request.Session = "actual-stage-three-public-session"
		return c.handle(request)
	}
	viewCall := func(method string) automaticSwapView {
		t.Helper()
		out, err := call(method, map[string]string{"id": original.ID})
		if err != nil {
			t.Fatal(method, err)
		}
		return out.(automaticSwapView)
	}
	if _, err := call("unlock", struct{}{}); err != nil {
		t.Fatal(err)
	}
	_, destinationAPI, _, _, _ := automaticDestinationCoordinator(t, "Buy")
	destinationAPI.source, destinationAPI.target = original.SourceAccount, original.TargetAccount
	destinationAPI.path = "" // Real encrypted signer storage replaces the Python fixture.
	destinationAPI.ticker = &bybit.Ticker{Symbol: "APTUSDT", LastPrice: "3.758", Bid1Price: "3.758", Ask1Price: "3.758"}
	api := &automaticNativeMatrixAPI{automaticDestinationAPI: destinationAPI, baseCoin: "APT", side: "Buy", baseQuantity: "26.60989888", quoteQuantity: "100", originalAmount: "100", tradeFee: "0.0266099", netOutput: "26.58328898"}
	api.balances = map[string]string{"FUND:USDT": "1535.606", "UNIFIED:USDT": "100", "FUND:APT": "7", "UNIFIED:APT": "9"}
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Buy", OrderType: "Market", Qty: api.order.Qty, MarketUnit: "quoteCoin", IsLeverage: "0", OrderStatus: "Filled", CumExecQty: api.baseQuantity, CumExecValue: api.quoteQuantity}, nil
	}
	api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Buy", OrderType: "Market", ExecID: "actual-signer-APT-fill", ExecQty: api.baseQuantity, ExecValue: api.quoteQuantity, ExecPrice: "3.758", ExecFee: api.tradeFee, FeeCurrency: "APT", ExtraFees: json.RawMessage(`""`)}}}, nil
	}
	postSignatures := 0
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint = endpoint
		api.authorize = func(ctx context.Context, request bybit.AuthRequest) (bybit.Auth, error) {
			auth, err := authorize(ctx, request)
			if err == nil && request.Method == "POST" {
				mac := hmac.New(sha256.New, []byte("PUBLIC-stage-three-secret-74318"))
				_, _ = fmt.Fprintf(mac, "%d%s%d%s", request.TimestampMS, auth.APIKey, request.ReceiveWindowMS, request.Payload)
				if auth.APIKey != "PUBLIC-stage-three-key-74318" || auth.Signature != hex.EncodeToString(mac.Sum(nil)) {
					t.Error("real signer did not bind the exact POST HMAC")
				}
				postSignatures++
			}
			return auth, err
		}
		return api, nil
	}
	out, err := call("exchangeAutomaticSwapList", struct{}{})
	if err != nil || len(out.(automaticSwapList).Swaps) != 1 || len(out.(automaticSwapList).Deposits) != 0 {
		t.Fatal("real saved stage-three record or zero deployment poisoned list", out, err)
	}
	resumed := viewCall("exchangeAutomaticSwapResume")
	if resumed.Stage != 3 || resumed.Progress != 2 || resumed.Steps[0].OperationID != original.StageIDs[0] || resumed.Steps[1].OperationID != original.StageIDs[1] || api.posts != 0 {
		t.Fatal("resume changed or repeated completed originals", resumed)
	}
	var final automaticSwapView
	for range 3 {
		final = viewCall("exchangeAutomaticSwapTick")
	}
	if final.State != "COMPLETED" || final.Progress != 5 || api.posts != 3 || postSignatures != 3 || inputs != 1 || confirmations != 1 || chainIO.Load() != 0 || api.order.SlippageTolerance != "0.47" || api.order.Qty != "100" || api.withdrawal.Amount != api.netOutput || api.withdrawal.Address != original.TargetAccount.Address || len(api.moves) != 1 || api.moves[0].FromAccountType != "UNIFIED" {
		t.Fatal("actual signer/core price-drift flow changed approval, budgets or original stage count", final, api.order, api.moves)
	}
	if api.balances["FUND:USDT"] != "1535.606" || api.balances["UNIFIED:USDT"] != "0" || api.balances["FUND:APT"] != "7" || api.balances["UNIFIED:APT"] != "9" {
		t.Fatal("resume consumed unrelated existing custody funds", api.balances)
	}
	var saved []vault.AutomaticSwapRecord
	if err = c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &saved); err != nil || len(saved) != 1 || saved[0].NextStage != 6 || saved[0].Policy != original.Policy || saved[0].StageIDs[0] != original.StageIDs[0] || saved[0].StageIDs[1] != original.StageIDs[1] {
		t.Fatal("real durable record lost its original policy or completed IDs", err)
	}
	var payment journal.Operation
	if err = c.childCallAt(c.epoch, "operation", map[string]string{"id": original.Policy.DepositID}, &payment); err != nil || payment.Signed == nil || !bytes.Equal(payment.Signed.Bytes, originalSigned.Bytes) {
		t.Fatal("resume re-signed or replaced original on-chain payment", err)
	}
	if again := viewCall("exchangeAutomaticSwapTick"); again.State != "COMPLETED" || api.posts != 3 || postSignatures != 3 {
		t.Fatal("completed real-signer flow replayed an original", again)
	}
}

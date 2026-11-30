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
	"math/big"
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
func stageThreeEncryptedFixture(t *testing.T, withConfirmedSpot ...bool) (string, vault.AutomaticSwapRecord, model.Signed) {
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
	if len(withConfirmedSpot) > 0 && withConfirmedSpot[0] {
		// A prior version already signed and confirmed this exact order, but
		// its below-minimum net fill prevented advancing the stage checkpoint.
		spotID := strings.Repeat("e", 32)
		order := bybit.SpotOrder{Category: "spot", Symbol: "APTUSDT", Side: "Buy", OrderType: "Market", Qty: "100", MarketUnit: "quoteCoin", SlippageToleranceType: "Percent", SlippageTolerance: "0.47", OrderLinkID: spotID}
		payload, _ := json.Marshal(order)
		spot := vault.ExchangeOperation{CurrentFunds: true, ID: spotID, Kind: "swap", Endpoint: credentials.Endpoint, CredentialID: vault.ExchangeCredentialID(credentials), AccountID: target.ID, AssetID: targetAsset.ID,
			Payload: string(payload), State: "CONFIRMED", ExternalID: "remote-order-1", CreatedAt: time.Now().Add(-time.Minute).Unix(), ExpiresAt: time.Now().Add(4 * time.Minute).Unix(), LastPrice: "3.757", Fee: "0.026616981634282672344956081980303433", FeeCoin: "APT"}
		spot.Digest = vault.ExchangeDigest(spot)
		data.Exchange.Operations = append(data.Exchange.Operations, spot)
		record.PendingStage, record.PreparedStage = 3, 3
		record.PendingID, record.PreparedID, record.StageIDs[2] = spotID, spotID, spotID
	}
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

// A quote-budget Buy can leave a small unspent quote remainder because APT
// executions use a 0.01 base lot. Custody changes follow actual executions,
// rather than treating the approved 100-USDT ceiling as an exact filled debit.
type stageThreeAPTAPI struct{ *automaticNativeMatrixAPI }

func (a *stageThreeAPTAPI) CreateOrder(ctx context.Context, order bybit.SpotOrder) (bybit.OrderAcknowledgement, error) {
	execution, err := stageThreeAPTBuyWorstFill(order.Qty, a.ticker.Ask1Price, order.SlippageTolerance)
	if err != nil {
		return bybit.OrderAcknowledgement{}, err
	}
	a.price, a.baseQuantity, a.quoteQuantity, a.tradeFee, a.netOutput = execution.price, execution.base, execution.value, execution.fee, execution.net
	ack, err := a.fixtureExchangeAPI.CreateOrder(ctx, order)
	if err == nil {
		err = a.adjust("USDT", "UNIFIED", a.quoteQuantity, false)
	}
	if err == nil {
		err = a.adjust("APT", "UNIFIED", a.netOutput, true)
	}
	return ack, err
}

type stageThreeAPTExecution struct{ price, base, value, fee, net, remainder string }

// This oracle uses exact rational arithmetic and actual APT tick/base lots. It
// executes at the highest valid tick within the submitted Buy tolerance; it
// does not call the coordinator's estimate, lot flooring or slippage helpers.
func stageThreeAPTBuyWorstFill(budget, ask, slippage string) (stageThreeAPTExecution, error) {
	values := make([]*big.Rat, 3)
	for i, text := range []string{budget, ask, slippage} {
		var ok bool
		values[i], ok = new(big.Rat).SetString(text)
		if !ok || values[i].Sign() <= 0 {
			return stageThreeAPTExecution{}, fmt.Errorf("invalid independent APT execution input")
		}
	}
	limit := new(big.Rat).Mul(values[1], new(big.Rat).Add(big.NewRat(1, 1), new(big.Rat).Quo(values[2], big.NewRat(100, 1))))
	priceTicks := new(big.Rat).Mul(limit, big.NewRat(10000, 1))
	price := new(big.Rat).SetFrac(new(big.Int).Quo(priceTicks.Num(), priceTicks.Denom()), big.NewInt(10000))
	lots := new(big.Rat).Mul(new(big.Rat).Quo(values[0], price), big.NewRat(100, 1))
	base := new(big.Rat).SetFrac(new(big.Int).Quo(lots.Num(), lots.Denom()), big.NewInt(100))
	value := new(big.Rat).Mul(base, price)
	fee := new(big.Rat).Quo(base, big.NewRat(1000, 1))
	return stageThreeAPTExecution{
		price: stageThreeAPTDecimal(price, 4, false), base: stageThreeAPTDecimal(base, 2, false),
		value: stageThreeAPTDecimal(value, 6, false), fee: stageThreeAPTDecimal(fee, 8, false),
		net:       stageThreeAPTDecimal(new(big.Rat).Sub(base, fee), 8, false),
		remainder: stageThreeAPTDecimal(new(big.Rat).Sub(values[0], value), 6, false),
	}, nil
}

func stageThreeAPTDecimal(value *big.Rat, precision int, ceiling bool) string {
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(precision)), nil)
	numerator := new(big.Int).Mul(value.Num(), scale)
	integer, remainder := new(big.Int).QuoRem(numerator, value.Denom(), new(big.Int))
	if ceiling && remainder.Sign() > 0 {
		integer.Add(integer, big.NewInt(1))
	}
	decimal := new(big.Rat).SetFrac(integer, scale).FloatString(precision)
	return strings.TrimRight(strings.TrimRight(decimal, "0"), ".")
}

type stageThreeAPTScenario struct {
	name, last, bid, ask, baseQuantity, quoteQuantity   string
	tradeFee, netOutput, unspent, slippage, feeEstimate string
	confirmedOriginal                                   bool
}

func TestAutomaticAPTPriceDriftResumeThroughActualSignerIPC(t *testing.T) {
	for _, scenario := range []stageThreeAPTScenario{
		{"bounded-adverse-move", "3.757", "3.757", "3.758", "26.49", "99.997101", "0.02649", "26.46351", "0.002899", "0.45", "0.026616981634282672344956081980303433", false},
		// Public ticker captured 2026-11-30 from Bybit's market/tickers;
		// the saved quote is older, and this Buy price is favorable.
		{"observed-favorable-market", "0.378", "0.3777", "0.378", "263.29", "99.997542", "0.26329", "263.02671", "0.002458", "0.50", "0.26455026455026455026455026455026455", false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			runAutomaticAPTPriceDriftResumeThroughActualSignerIPC(t, scenario)
		})
	}
}

func TestAutomaticAPTHistoricConfirmedBelowMinimumResumeNeverReplaysThroughActualSignerIPC(t *testing.T) {
	runAutomaticAPTPriceDriftResumeThroughActualSignerIPC(t, stageThreeAPTScenario{
		name: "historical-confirmed-below-minimum", last: "0.378", bid: "0.3777", ask: "0.378",
		baseQuantity: "26.48", quoteQuantity: "99.977888", tradeFee: "0.02648", netOutput: "26.45352", unspent: "0.022112",
		slippage: "0.47", feeEstimate: "0.026616981634282672344956081980303433", confirmedOriginal: true,
	})
}

func runAutomaticAPTPriceDriftResumeThroughActualSignerIPC(t *testing.T, scenario stageThreeAPTScenario) {
	dir, original, originalSigned := stageThreeEncryptedFixture(t, scenario.confirmedOriginal)
	// Reproduce the user's original quote separately from the later execution:
	// its trading fee is rounded up, and the 0.01-APT withdrawal fee is separate.
	legacyGross := new(big.Rat).Quo(big.NewRat(100, 1), big.NewRat(3757, 1000))
	legacyFee := new(big.Rat).Quo(legacyGross, big.NewRat(1000, 1))
	legacyWorst := new(big.Rat).Mul(new(big.Rat).Quo(legacyGross, big.NewRat(1005, 1000)), big.NewRat(999, 1000))
	receive := stageThreeAPTDecimal(new(big.Rat).Sub(new(big.Rat).Sub(legacyGross, legacyFee), big.NewRat(1, 100)), 8, false)
	minimum, estimatedFee := stageThreeAPTDecimal(legacyWorst, 8, false), stageThreeAPTDecimal(legacyFee, 36, true)
	if receive != "26.58036465" || minimum != original.Policy.MinimumReceive || estimatedFee != "0.026616981634282672344956081980303434" {
		t.Fatal("independent legacy quote did not reproduce the reported estimate, fee and minimum", receive, minimum, estimatedFee)
	}
	if scenario.name == "bounded-adverse-move" {
		unsafe, err := stageThreeAPTBuyWorstFill("100", scenario.ask, "0.47")
		if err != nil || unsafe.net != "26.45352" || exchangeAtLeast(unsafe.net, original.Policy.MinimumReceive) {
			t.Fatal("independent worst fill did not expose the old tolerance's output violation", unsafe, err)
		}
	}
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
	// Actual public APTUSDT rules from Bybit's instruments-info response on
	// 2026-11-30; deterministic tests never query the live venue. Last price
	// 3.757 reproduces the reported 36-place trading-fee estimate, while a fresh
	// ask 3.758 requires a tighter order after accounting for the 0.01 base lot.
	instrument := bybit.Instrument{Symbol: "APTUSDT", BaseCoin: "APT", QuoteCoin: "USDT", Status: "Trading"}
	instrument.LotSizeFilter.BasePrecision, instrument.LotSizeFilter.QuotePrecision = "0.01", "0.000001"
	instrument.LotSizeFilter.MinOrderAmt, instrument.LotSizeFilter.MaxMarketOrderQty, instrument.PriceFilter.TickSize = "5", "86800", "0.0001"
	destinationAPI.instrument = &instrument
	destinationAPI.ticker = &bybit.Ticker{Symbol: "APTUSDT", LastPrice: scenario.last, Bid1Price: scenario.bid, Ask1Price: scenario.ask}
	api := &stageThreeAPTAPI{&automaticNativeMatrixAPI{automaticDestinationAPI: destinationAPI, baseCoin: "APT", side: "Buy", baseQuantity: scenario.baseQuantity, quoteQuantity: scenario.quoteQuantity, originalAmount: "100", tradeFee: scenario.tradeFee, netOutput: scenario.netOutput}}
	api.balances = map[string]string{"FUND:USDT": "1535.606", "UNIFIED:USDT": "100", "FUND:APT": "7", "UNIFIED:APT": "9"}
	var confirmedOriginal vault.ExchangeOperation
	if scenario.confirmedOriginal {
		if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": original.StageIDs[2]}, &confirmedOriginal); err != nil || json.Unmarshal([]byte(confirmedOriginal.Payload), &api.order) != nil {
			t.Fatal("historic confirmed original could not be read", err)
		}
		api.price = "3.7756" // Actual historical fill, independent of today's ticker.
		api.balances["UNIFIED:USDT"], api.balances["UNIFIED:APT"] = scenario.unspent, "35.45352"
	}
	orderReads, executionReads := 0, 0
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		orderReads++
		if scenario.confirmedOriginal && (symbol != original.Policy.Symbol || link != confirmedOriginal.ID) {
			t.Error("historical reconciliation queried another order identity", symbol, link)
		}
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Buy", OrderType: "Market", Qty: api.order.Qty, MarketUnit: "quoteCoin", IsLeverage: "0", OrderStatus: "Filled", CumExecQty: api.baseQuantity, CumExecValue: api.quoteQuantity}, nil
	}
	api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
		executionReads++
		if scenario.confirmedOriginal && (symbol != original.Policy.Symbol || link != confirmedOriginal.ID) {
			t.Error("historical reconciliation queried another execution identity", symbol, link)
		}
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Buy", OrderType: "Market", ExecID: "actual-signer-APT-fill", ExecQty: api.baseQuantity, ExecValue: api.quoteQuantity, ExecPrice: api.price, ExecFee: api.tradeFee, FeeCurrency: "APT", ExtraFees: json.RawMessage(`""`)}}}, nil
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
	if resumed.Stage != 3 || resumed.Progress != 2 || resumed.MinimumOutput != "26.44807428" || original.Policy.MinimumReceive != "26.45807428" || resumed.Steps[0].OperationID != original.StageIDs[0] || resumed.Steps[1].OperationID != original.StageIDs[1] || api.posts != 0 {
		t.Fatal("resume changed or repeated completed originals", resumed)
	}
	if scenario.confirmedOriginal {
		balances, _ := json.Marshal(api.balances)
		stopped := viewCall("exchangeAutomaticSwapTick")
		afterBalances, _ := json.Marshal(api.balances)
		if stopped.State != "STOPPED" || stopped.Stage != 3 || stopped.Progress != 2 || stopped.Code != "EXCHANGE_AUTOMATIC_FILL_BELOW_MINIMUM" || stopped.Steps[2].OperationID != confirmedOriginal.ID || stopped.Steps[3].OperationID != "" || stopped.Steps[4].OperationID != "" || api.posts != 0 || postSignatures != 0 || len(api.moves) != 0 || chainIO.Load() != 0 || inputs != 1 || confirmations != 1 || orderReads != 1 || executionReads != 1 || !bytes.Equal(afterBalances, balances) {
			t.Fatal("historic below-minimum fill was repriced, replayed or advanced after fresh consent", stopped)
		}
		var saved []vault.AutomaticSwapRecord
		if err = c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &saved); err != nil || len(saved) != 1 || saved[0].NextStage != 3 || saved[0].Policy != original.Policy || saved[0].StageIDs != original.StageIDs || saved[0].StageAmounts != original.StageAmounts || saved[0].Budget != original.Budget {
			t.Fatal("historic below-minimum reconciliation altered frozen policy, budgets or original IDs", err)
		}
		var unchanged vault.ExchangeOperation
		if err = c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": confirmedOriginal.ID}, &unchanged); err != nil || unchanged != confirmedOriginal {
			t.Fatal("historic confirmed spot payload or digest was replaced", unchanged, err)
		}
		var payment journal.Operation
		if err = c.childCallAt(c.epoch, "operation", map[string]string{"id": original.Policy.DepositID}, &payment); err != nil || payment.Signed == nil || !bytes.Equal(payment.Signed.Bytes, originalSigned.Bytes) {
			t.Fatal("historic fill recovery changed the original TON signed bytes", err)
		}
		request := bybit.AuthRequest{Endpoint: confirmedOriginal.Endpoint, Method: "POST", Path: "/v5/order/create", Payload: confirmedOriginal.Payload, TimestampMS: time.Now().UnixMilli(), ReceiveWindowMS: 5000}
		if err = c.childCallAt(c.epoch, "exchangeAuth", request, nil); err == nil {
			t.Fatal("historic confirmed POST reacquired a signature")
		}
		if again := viewCall("exchangeAutomaticSwapTick"); again.State != "STOPPED" || again.Code != stopped.Code || api.posts != 0 || postSignatures != 0 || len(api.moves) != 0 {
			t.Fatal("stopped historic fill retried or advanced an original", again)
		}
		return
	}
	var final automaticSwapView
	for range 3 {
		final = viewCall("exchangeAutomaticSwapTick")
	}
	if final.State != "COMPLETED" || final.Progress != 5 || api.posts != 3 || postSignatures != 3 || inputs != 1 || confirmations != 1 || chainIO.Load() != 0 || api.order.SlippageTolerance != scenario.slippage || api.order.Qty != "100" || api.withdrawal.Amount != api.netOutput || api.withdrawal.Address != original.TargetAccount.Address || len(api.moves) != 1 || api.moves[0].FromAccountType != "UNIFIED" {
		t.Fatal("actual signer/core price-drift flow changed approval, budgets or original stage count", final, api.order, api.moves)
	}
	if api.baseQuantity != scenario.baseQuantity || api.quoteQuantity != scenario.quoteQuantity || api.tradeFee != scenario.tradeFee || api.netOutput != scenario.netOutput {
		t.Fatal("actual submitted tolerance changed the independently derived worst allowed lot-sized execution", api.baseQuantity, api.quoteQuantity, api.tradeFee, api.netOutput)
	}
	if api.balances["FUND:USDT"] != "1535.606" || api.balances["UNIFIED:USDT"] != scenario.unspent || api.balances["FUND:APT"] != "7" || api.balances["UNIFIED:APT"] != "9" {
		t.Fatal("resume consumed unrelated custody funds or lost the unspent quote remainder", api.balances)
	}
	var saved []vault.AutomaticSwapRecord
	if err = c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &saved); err != nil || len(saved) != 1 || saved[0].NextStage != 6 || saved[0].Policy != original.Policy || saved[0].StageIDs[0] != original.StageIDs[0] || saved[0].StageIDs[1] != original.StageIDs[1] {
		t.Fatal("real durable record lost its original policy or completed IDs", err)
	}
	var trade vault.ExchangeOperation
	// The generic spot fee estimate floors at 36 places; the automatic quote
	// above conservatively ceilings at the same scale. Both remain metadata;
	// the actual verified execution fee sets the later stage's budget.
	if err = c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": saved[0].StageIDs[2]}, &trade); err != nil || trade.AccountID != original.TargetAccount.ID || trade.AssetID != original.TargetAsset.ID || trade.FeeCoin != "APT" || trade.Fee != scenario.feeEstimate {
		t.Fatal("actual signer did not preserve the exact 36-place APT fee estimate and target identity", trade, err)
	}
	var payment journal.Operation
	if err = c.childCallAt(c.epoch, "operation", map[string]string{"id": original.Policy.DepositID}, &payment); err != nil || payment.Signed == nil || !bytes.Equal(payment.Signed.Bytes, originalSigned.Bytes) {
		t.Fatal("resume re-signed or replaced original on-chain payment", err)
	}
	if again := viewCall("exchangeAutomaticSwapTick"); again.State != "COMPLETED" || api.posts != 3 || postSignatures != 3 {
		t.Fatal("completed real-signer flow replayed an original", again)
	}
}

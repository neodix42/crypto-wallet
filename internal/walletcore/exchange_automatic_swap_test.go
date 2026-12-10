package walletcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

// Public-only child fixtures model the private capability transport. Actual
// capability matching, consent and signing are covered in signer tests.
const automaticChildBranches = `
 elif method=='exchangeAutomaticBalanceCheck':
  state.setdefault('automaticBalanceChecks',[]).append(body['check']);output={}
 elif method=='exchangeAutomaticSaved':output=state.get('automaticRecords',[])
 elif method=='exchangeAutomaticCompleteWithdrawal':
  record=next((r for r in state.get('automaticRecords',[]) if r['id']==body['id']),None)
  original=next((o for o in state.get('exchangeOps',[]) if o['id']==body['operationId']),None)
  if not record or not original or original['kind']!='withdraw' or original['state']!='CONFIRMED' or not original.get('externalId'):error='SYNTHETIC_DENIED'
  elif record['stageIds'][4]!=body['operationId']:error='SYNTHETIC_DENIED'
  elif record['nextStage']==6:output=record
  else:
   value=json.loads(original['payload'])['amount']
   record['nextStage']=6;record['stageAmounts'][4]=value;record['budget']=value
   record['pendingStage']=0;record['pendingId']='';record['pendingAmount']='';record['preparedStage']=0;record['preparedId']=''
   checks={c['stage']:c for c in state.get('automaticBalanceChecks',[])}
   if checks:record['balanceChecks']=list(checks.values())
   output=record
   state['automaticCompletions']=state.get('automaticCompletions',0)+1
  if output is not None and 'automaticCompletionOverrides' in state:
   output=dict(output);output.update(state['automaticCompletionOverrides'])
 elif method=='exchangeAutomaticResume':
  state['automaticResumes']=state.get('automaticResumes',0)+1
  output={'id':body['id'],'expiresAt':int(time.time())+1800}
 elif method=='exchangeAutomaticRecover':
  state['automaticRecoveries']=state.get('automaticRecoveries',0)+1
  state['automaticPolicy']=body['policy']
  output={'id':'cccccccccccccccccccccccccccccccc','expiresAt':int(time.time())+1800}
 elif method=='exchangeAutomaticBegin':
  state['automaticBegins']=state.get('automaticBegins',0)+1
  state['automaticPolicy']=body
  if state.get('automaticBeginCredentialChange',False):state['exchangeCredentialId']='changed-credential'
  output={'id':'bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb','expiresAt':int(time.time())+1800}
 elif method=='exchangeAutomaticAdvance':
  state.setdefault('automaticAdvances',[]).append(body);output={}
 elif method=='exchangeAutomaticCancel':output={}
`

type automaticFixtureAPI struct {
	*fixtureExchangeAPI
	credited              bool
	pending               bool
	depositAmount         string
	missingAddress        bool
	onDepositAddress      func()
	onWithdrawalAddresses func()
}

func (a *automaticFixtureAPI) DepositAddress(ctx context.Context, coin, chain string) (bybit.Deposit, error) {
	if a.onDepositAddress != nil {
		a.onDepositAddress()
	}
	deposit, err := a.fixtureExchangeAPI.DepositAddress(ctx, coin, chain)
	if coin == "USDT" {
		deposit.ContractAddress = "0xdAC17F958D2ee523a2206206994597C13D831ec7"
	}
	if coin == "USDC" {
		deposit.ContractAddress = evm.USDCContract
	}
	return deposit, err
}
func (a *automaticFixtureAPI) CoinInfo(ctx context.Context, coin string) (bybit.Coin, error) {
	result, err := a.fixtureExchangeAPI.CoinInfo(ctx, coin)
	if coin == "USDC" && len(result.Chains) == 1 {
		result.Chains[0].ContractAddress = evm.USDCContract
	}
	return result, err
}
func (a *automaticFixtureAPI) RecentSpotOrders(ctx context.Context, cursor string) (bybit.SpotHistoryPage, error) {
	rows := []bybit.Order{}
	if a.order.OrderLinkID != "" {
		order, err := a.fixtureExchangeAPI.FindOrder(ctx, a.order.Symbol, a.order.OrderLinkID)
		if err != nil {
			return bybit.SpotHistoryPage{}, err
		}
		if order != nil {
			order.AvgPrice, order.CreatedTime, order.UpdatedTime = "2000", "1793788800000", "1793788801000"
			rows = append(rows, *order)
		}
	}
	return bybit.SpotHistoryPage{Category: "spot", List: rows}, nil
}
func (a *automaticFixtureAPI) WithdrawalAddresses(context.Context, string, string) (bybit.WithdrawalAddressPage, error) {
	if a.onWithdrawalAddresses != nil {
		a.onWithdrawalAddresses()
	}
	rows := []bybit.WithdrawalAddress{}
	if !a.missingAddress {
		rows = append(rows, bybit.WithdrawalAddress{Coin: "baseCoin", Chain: "ETH", Address: "0x1111111111111111111111111111111111111111", AddressType: 0, Verified: 1})
	}
	return bybit.WithdrawalAddressPage{Rows: rows}, nil
}
func (a *automaticFixtureAPI) DepositRecords(_ context.Context, coin, identity, _ string) (bybit.DepositPage, error) {
	rows := []bybit.DepositRecord{}
	if a.credited {
		rows = append(rows, bybit.DepositRecord{Coin: coin, Chain: "ETH", TxID: identity, Amount: a.depositAmount, DepositFee: "0", Status: 3, DepositType: "0", ToAddress: a.deposit.Address, FromAddress: "0x1111111111111111111111111111111111111111", TravelRuleStatus: 0})
	}
	return bybit.DepositPage{Rows: rows}, nil
}
func (a *automaticFixtureAPI) TransferStatus(ctx context.Context, id string) (*bybit.TransferRecord, error) {
	if a.pending {
		return nil, nil
	}
	return a.fixtureExchangeAPI.TransferStatus(ctx, id)
}
func (a *automaticFixtureAPI) WithdrawalRecords(_ context.Context, coin, id, _ string) (bybit.WithdrawalPage, error) {
	value, err := automaticSwapSubtract(a.withdrawal.Amount, "0.0002")
	if err != nil {
		return bybit.WithdrawalPage{}, err
	}
	return bybit.WithdrawalPage{Rows: []bybit.WithdrawalRecord{{WithdrawID: id, Coin: coin, Chain: a.withdrawal.Chain, Amount: value, WithdrawFee: "0.0002", Status: "success", ToAddress: a.withdrawal.Address, WithdrawType: 0}}}, nil
}

func automaticCoordinator(t *testing.T) (*core, *automaticFixtureAPI, *publicAdapter, string) {
	t.Helper()
	c, base, adapter, path := fixtureExchangeCoordinator(t)
	raw, err := os.ReadFile(c.child.Path)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(raw), " elif method=='exchangeStatus':", automaticChildBranches+"\n elif method=='exchangeStatus':", 1)
	script = strings.Replace(script, "elif method in ['sign','signBybitDeposit','signIntents']:", "elif method in ['sign','signBybitDeposit','signIntents','signAutomaticDeposit']:", 1)
	script = strings.Replace(script, "elif method=='exchangeAuthorize':", "elif method in ['exchangeAuthorize','exchangeAutomaticAuthorize']:", 1)
	script = strings.Replace(script, "elif method in ['exchangePrepare','exchangePrepareCurrentFunds']:", "elif method in ['exchangePrepare','exchangePrepareCurrentFunds','exchangeAutomaticPrepare']:\n  if method=='exchangeAutomaticPrepare':body=body['intent'];method='exchangePrepareCurrentFunds'", 1)
	script = strings.Replace(script, "  state.setdefault('exchangeOps',[]).append(output)", "  state.setdefault('exchangeOps',[]).append(output)\n  if request['method']=='exchangeAutomaticPrepare':\n   saved=next((r for r in state.get('automaticRecords',[]) if r['id']==request['body']['workflowId']),None)\n   if saved and request['body']['stage']==5:\n    saved['stageIds'][4]=ident;saved['pendingStage']=5;saved['pendingId']=ident;saved['pendingAmount']=payload['amount']", 1)
	script = strings.Replace(script, "'method':method,'body':output", "'method':request['method'],'body':output", 1)
	if err := os.WriteFile(c.child.Path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(script))
	manifest, _ := json.Marshal(map[string]string{"wallet-signer": hex.EncodeToString(digest[:])})
	if err := os.WriteFile(filepath.Join(filepath.Dir(c.child.Path), "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	api := &automaticFixtureAPI{fixtureExchangeAPI: base, credited: true, depositAmount: "200"}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		base.endpoint, base.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	return c, api, adapter, path
}

func checkpointAutomaticFixture(t *testing.T, c *core, path string) {
	t.Helper()
	if flow := c.automaticSwap; flow != nil && flow.view.Stage == 5 && flow.view.Steps[4].OperationID == "" {
		// Model the durable stage-5 checkpoint the real signer already
		// maintains, before the synthetic original withdrawal is prepared.
		saveAutomaticFixtureRecord(t, c, path)
	}
}

func automaticQuote(t *testing.T, c *core) automaticSwapView {
	t.Helper()
	out, err := c.handle(message("exchangeAutomaticSwapQuote", map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": "ethereum-mainnet:usdt", "targetAssetId": "ethereum-mainnet:native", "amount": "200", "slippage": "0.5"}))
	if err != nil {
		t.Fatal(err)
	}
	return out.(automaticSwapView)
}
func automaticCall(t *testing.T, c *core, method, id string) automaticSwapView {
	t.Helper()
	out, err := c.handle(message(method, map[string]string{"id": id}))
	if err != nil {
		t.Fatal(err)
	}
	return out.(automaticSwapView)
}

func TestAutomaticSwapQuoteIsReadOnlyAndEntireFlowUsesOnlyOriginalNetOutput(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	if quote.State != "QUOTED" || quote.EstimatedOutput == "" || quote.MinimumOutput == "" || quote.ReturnAddress != "0x1111111111111111111111111111111111111111" || api.posts != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("quote created an economic operation or lost its bounds", quote)
	}
	first := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	replay := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	if first.State != "WAITING" || replay.Steps[0].OperationID != first.Steps[0].OperationID || adapter.submits != 1 || readPublicState(t, path)["automaticBegins"] != float64(1) {
		t.Fatal("Execute replay repeated consent/deposit", first, replay)
	}
	var final automaticSwapView
	for index := 0; index < 5; index++ {
		final = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
		if final.State == "STOPPED" {
			t.Fatal("fixture flow stopped", final)
		}
	}
	if final.State != "COMPLETED" || final.Progress != 5 || adapter.submits != 1 || api.posts != 4 || api.withdrawal.Amount != "0.0999" || api.withdrawal.Address != quote.ReturnAddress || api.transfer.Amount != "0.0999" || api.transfer.FromAccountType != "UNIFIED" || independentExchangeOperationCount(t, path) != 4 {
		t.Fatal("workflow failed to use only exact net fills and source return address", final, api.withdrawal, api.transfer, api.posts)
	}
	for _, step := range final.Steps {
		if step.State != "completed" || step.OperationID == "" {
			t.Fatal("stage lost exact original identity", step)
		}
	}
	if again := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID); again.State != "COMPLETED" || api.posts != 4 || adapter.submits != 1 {
		t.Fatal("completed workflow replayed", again)
	}
	historyOut, err := c.handle(message("exchangeRecentSwaps", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	history := historyOut.(exchangeSwapHistory)
	if history.ReadError != "" || len(history.Rows) != 1 || history.Rows[0].OrderID != "remote-order-1" || history.Rows[0].Amount != "0.1" || history.Rows[0].Value != "200" || history.Rows[0].Side != "Buy" || api.posts != 4 {
		t.Fatal("automatic swap did not appear in read-only original-provider history", history)
	}
}

type automaticQNTFixtureAPI struct {
	*automaticFixtureAPI
}

func (a *automaticQNTFixtureAPI) CoinInfo(ctx context.Context, coin string) (bybit.Coin, error) {
	info, err := a.automaticFixtureAPI.CoinInfo(ctx, coin)
	if err == nil && len(info.Chains) == 1 {
		switch coin {
		case "USDT":
			info.Chains[0].Chain, info.Chains[0].ChainType, info.Chains[0].ContractAddress = "BASE", "Base", evm.BaseUSDTContract
		case "QNT":
			info.Chains[0].ContractAddress, info.Chains[0].MinAccuracy = strings.ToLower(evm.QNTContract), "8"
		}
	}
	return info, err
}

func (a *automaticQNTFixtureAPI) DepositAddress(ctx context.Context, coin, chain string) (bybit.Deposit, error) {
	deposit, err := a.automaticFixtureAPI.DepositAddress(ctx, coin, chain)
	if coin == "USDT" && chain == "BASE" {
		deposit.Chain, deposit.ChainType, deposit.ContractAddress = "BASE", "Base", evm.BaseUSDTContract
	}
	return deposit, err
}

func (a *automaticQNTFixtureAPI) DepositRecords(ctx context.Context, coin, identity, cursor string) (bybit.DepositPage, error) {
	page, err := a.automaticFixtureAPI.DepositRecords(ctx, coin, identity, cursor)
	if coin == "USDT" && len(page.Rows) == 1 {
		page.Rows[0].Chain = "BASE"
	}
	return page, err
}

func TestAutomaticSwapBuysQNTAndWithdrawsToOwnedEthereumWallet(t *testing.T) {
	c, api, source, path := automaticCoordinator(t)
	const address = "0x1111111111111111111111111111111111111111"
	from := model.Account{ID: "exchange-account", Family: "evm", Network: "base-mainnet", Profile: "synthetic-fixture", Address: address}
	to := model.Account{ID: "ethereum-withdrawal-account", Family: "evm", Network: "ethereum-mainnet", Profile: "synthetic-fixture", Address: address}
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{from, to}
	writePublicState(t, path, state)
	source.networks = []model.Network{{ID: from.Network, Family: "evm", Assets: []model.Asset{{ID: evm.BaseUSDTAsset, Symbol: "USDT", Decimals: 6, Contract: evm.BaseUSDTContract}}}}
	c.mu.Lock()
	c.adapters = []model.Adapter{source, evm.New()}
	c.mu.Unlock()
	fixtureClient := c.newExchange
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		if _, err := fixtureClient(endpoint, authorize); err != nil {
			return nil, err
		}
		return &automaticQNTFixtureAPI{api}, nil
	}
	out, err := c.handle(message("exchangeAutomaticSwapQuote", map[string]string{
		"sourceAccountId": from.ID, "sourceAssetId": evm.BaseUSDTAsset,
		"targetAccountId": to.ID, "targetAssetId": evm.QNTAsset, "withdrawalChain": "ETH",
		"amount": "200", "slippage": "0.5", "symbol": "QNTUSDT", "side": "Buy",
	}))
	if err != nil {
		t.Fatal(err)
	}
	quote := out.(automaticSwapView)
	if quote.State != "QUOTED" || quote.Symbol != "QNTUSDT" || quote.TargetAssetID != evm.QNTAsset || quote.WithdrawalNetwork != to.Network || quote.WithdrawalChain != "ETH" || quote.ReturnAddress != to.Address || api.posts != 0 || source.submits != 0 {
		t.Fatal("QNT quote failed to bind the exact owned route or created an operation", quote)
	}
	first := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	if first.State != "WAITING" {
		t.Fatal("approved QNT flow did not start", first)
	}
	approved := readPublicState(t, path)["automaticPolicy"].(map[string]any)
	if approved["withdrawalContract"] != strings.ToLower(evm.QNTContract) || approved["withdrawalChain"] != "ETH" || approved["targetAccountId"] != to.ID || approved["targetAssetId"] != evm.QNTAsset {
		t.Fatal("QNT flow consent lost its destination or contract", approved)
	}
	var final automaticSwapView
	for range 5 {
		final = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
		if final.State == "STOPPED" {
			t.Fatal("QNT flow stopped", final)
		}
	}
	if final.State != "COMPLETED" || final.Progress != 5 || api.posts != 4 || source.submits != 1 || api.order.Symbol != "QNTUSDT" || api.transfer.Coin != "QNT" || api.transfer.FromAccountType != "UNIFIED" || api.transfer.ToAccountType != "FUND" || api.withdrawal.Coin != "QNT" || api.withdrawal.AccountType != "FUND" || api.withdrawal.Chain != "ETH" || api.withdrawal.Tag != "" || api.withdrawal.Address != to.Address || api.withdrawal.Amount != "0.0999" {
		t.Fatal("QNT flow did not withdraw its exact net output from Funding", final, api.transfer, api.withdrawal)
	}
}

func TestAutomaticSwapStablecoinDirectionsUseCanonicalUSDCUSDT(t *testing.T) {
	for _, source := range []string{"USDT", "USDC"} {
		t.Run(source, func(t *testing.T) {
			c, api, adapter, _ := automaticCoordinator(t)
			adapter.networks[0].Assets = append(adapter.networks[0].Assets, model.Asset{ID: evm.USDCAsset, Symbol: "USDC", Decimals: 6, Contract: evm.USDCContract})
			api.chain.WithdrawMax = "100000"
			instrument, _ := api.fixtureExchangeAPI.SpotInstrument(context.Background(), "USDCUSDT")
			api.instrument = &instrument
			api.ticker = &bybit.Ticker{Symbol: "USDCUSDT", LastPrice: "1", Bid1Price: "1", Ask1Price: "1"}
			from, to, side := "ethereum-mainnet:usdt", evm.USDCAsset, "Buy"
			if source == "USDC" {
				from, to, side = evm.USDCAsset, "ethereum-mainnet:usdt", "Sell"
			}
			out, err := c.handle(message("exchangeAutomaticSwapQuote", map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": from, "targetAssetId": to, "amount": "10", "slippage": "0.5"}))
			if err != nil {
				t.Fatal(err)
			}
			if out.(automaticSwapView).State != "QUOTED" || c.automaticSwap.side != side || c.automaticSwap.quoteCoin != "USDT" || api.posts != 0 {
				t.Fatal("stablecoin conversion chose inverse or unsupported pair", out, c.automaticSwap.side)
			}
		})
	}
}

func TestAutomaticSwapExplicitMarketAndDirectionReachConsentAndOriginalOrder(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			c, api, _, path := automaticCoordinator(t)
			api.chain.WithdrawMax = "100000"
			source, target, value, unit := "ethereum-mainnet:usdt", "ethereum-mainnet:native", "200", "quoteCoin"
			if side == "Sell" {
				source, target, value, unit = target, source, "0.1", "baseCoin"
			}
			api.depositAmount = value
			out, err := c.handle(message("exchangeAutomaticSwapQuote", map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": source, "targetAssetId": target, "amount": value, "slippage": "0.5", "symbol": "ETHUSDT", "side": side}))
			if err != nil {
				t.Fatal(err)
			}
			quote := out.(automaticSwapView)
			if quote.Symbol != "ETHUSDT" || quote.Side != side || quote.State != "QUOTED" || api.posts != 0 {
				t.Fatal("explicit selection was not bound to its read-only estimate", quote)
			}
			automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			policy := readPublicState(t, path)["automaticPolicy"].(map[string]any)
			if policy["symbol"] != quote.Symbol || policy["side"] != quote.Side {
				t.Fatal("workflow approval changed the selected market or direction", policy)
			}
			for range 3 {
				result := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if result.State == "STOPPED" || result.Symbol != quote.Symbol || result.Side != quote.Side {
					t.Fatal("selected market/direction did not survive progression", result)
				}
			}
			if api.order.Symbol != quote.Symbol || api.order.Side != side || api.order.Qty != value || api.order.MarketUnit != unit || api.posts != 2 {
				t.Fatal("original market order changed selection or spending units", api.order, api.posts)
			}
		})
	}
}

func TestAutomaticSwapExplicitMarketCannotChangeSpendOrReceiveIdentity(t *testing.T) {
	for _, scenario := range []string{"missing-side", "missing-symbol", "empty-selection", "null-symbol", "number-side", "lowercase-side", "foreign-market", "base-deposit-buy", "quote-deposit-sell", "symbol-alias", "side-alias", "foreign-instrument"} {
		t.Run(scenario, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			body := map[string]any{"sourceAccountId": "exchange-account", "sourceAssetId": "ethereum-mainnet:usdt", "targetAssetId": "ethereum-mainnet:native", "amount": "200", "slippage": "0.5", "symbol": "ETHUSDT", "side": "Buy"}
			switch scenario {
			case "missing-side":
				delete(body, "side")
			case "missing-symbol":
				delete(body, "symbol")
			case "empty-selection":
				body["symbol"], body["side"] = "", ""
			case "null-symbol":
				body["symbol"] = nil
			case "number-side":
				body["side"] = 1
			case "lowercase-side":
				body["side"] = "buy"
			case "foreign-market":
				body["symbol"] = "ETHUSDC"
			case "base-deposit-buy":
				body["sourceAssetId"], body["targetAssetId"], body["amount"] = "ethereum-mainnet:native", "ethereum-mainnet:usdt", "0.1"
			case "quote-deposit-sell":
				body["side"] = "Sell"
			case "symbol-alias":
				delete(body, "symbol")
				body["Symbol"] = "ETHUSDT"
			case "side-alias":
				delete(body, "side")
				body["Side"] = "Buy"
			case "foreign-instrument":
				row, _ := api.SpotInstrument(context.Background(), "BTCUSDT")
				api.instrument = &row
			}
			if _, err := c.handle(message("exchangeAutomaticSwapQuote", body)); err == nil {
				t.Fatal("invalid market/direction supplied an executable estimate", scenario)
			}
			if c.automaticSwap != nil || api.posts != 0 || adapter.prepares != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("rejected selection prepared or submitted an operation")
			}
		})
	}
}

func TestAutomaticSwapExplicitInverseStablecoinMarketIsNeverSilentlyReplaced(t *testing.T) {
	c, api, adapter, _ := automaticCoordinator(t)
	adapter.networks[0].Assets = append(adapter.networks[0].Assets, model.Asset{ID: evm.USDCAsset, Symbol: "USDC", Decimals: 6, Contract: evm.USDCContract})
	api.chain.WithdrawMax = "100000"
	instrument, _ := api.SpotInstrument(context.Background(), "USDCUSDT")
	instrument.Symbol, instrument.BaseCoin, instrument.QuoteCoin = "USDTUSDC", "USDT", "USDC"
	api.instrument = &instrument
	api.ticker = &bybit.Ticker{Symbol: "USDTUSDC", LastPrice: "1", Bid1Price: "1", Ask1Price: "1"}
	out, err := c.handle(message("exchangeAutomaticSwapQuote", map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": "ethereum-mainnet:usdt", "targetAssetId": evm.USDCAsset, "amount": "10", "slippage": "0.5", "symbol": "USDTUSDC", "side": "Sell"}))
	if err != nil {
		t.Fatal(err)
	}
	quote := out.(automaticSwapView)
	if quote.Symbol != "USDTUSDC" || quote.Side != "Sell" || c.automaticSwap.side != "Sell" || c.automaticSwap.quoteCoin != "USDC" || api.posts != 0 {
		t.Fatal("explicit inverse market was silently replaced by the legacy default", quote)
	}
}

func TestAutomaticSwapConcurrentExecuteAndTicksKeepOneOriginalRequest(t *testing.T) {
	c, api, adapter, _ := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	var group sync.WaitGroup
	results := make(chan error, 2)
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := c.handle(message("exchangeAutomaticSwapExecute", map[string]string{"id": quote.ID}))
			results <- err
		}()
	}
	group.Wait()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if adapter.submits != 1 {
		t.Fatal("concurrent Execute sent two deposits", adapter.submits)
	}
	automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	api.pending = true
	for range 2 {
		group.Add(1)
		go func() {
			defer group.Done()
			_, err := c.handle(message("exchangeAutomaticSwapTick", map[string]string{"id": quote.ID}))
			results <- err
		}()
	}
	group.Wait()
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	if api.posts != 1 || c.automaticSwap.view.Steps[1].OperationID == "" || c.automaticSwap.view.State != "WAITING" {
		t.Fatal("concurrent ticks repeated a pending original", api.posts, c.automaticSwap.view)
	}
}

func TestAutomaticSwapPendingPollsOnlyOriginalAndUnknownStopsWrites(t *testing.T) {
	for _, scenario := range []string{"pending", "unknown", "drift", "cancel"} {
		t.Run(scenario, func(t *testing.T) {
			c, api, adapter, _ := automaticCoordinator(t)
			quote := automaticQuote(t, c)
			automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
			if scenario == "pending" {
				api.pending = true
			}
			if scenario == "unknown" {
				api.fail["/v5/asset/transfer/inter-transfer"] = errors.New("synthetic lost acknowledgement")
			}
			first := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
			if scenario == "pending" {
				for range 3 {
					next := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
					if next.State != "WAITING" || next.Steps[1].OperationID != first.Steps[1].OperationID || api.posts != 1 {
						t.Fatal("pending check replaced/repeated original", next)
					}
				}
				api.pending = false
				automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
			} else if scenario == "unknown" {
				if first.State != "STOPPED" || first.Steps[1].OperationID == "" {
					t.Fatal("unknown action did not stop retaining identity", first)
				}
				for range 3 {
					automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				}
				if api.posts != 1 {
					t.Fatal("unknown transfer was replayed")
				}
			} else if scenario == "drift" {
				api.ticker = &bybit.Ticker{Symbol: "ETHUSDT", LastPrice: "4000", Bid1Price: "3999", Ask1Price: "4001"}
				result := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if result.State != "STOPPED" || api.posts != 1 {
					t.Fatal("price drift spent beyond original output bound", result)
				}
			} else {
				result := automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
				automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if result.State != "CANCELLED" || api.posts != 1 {
					t.Fatal("cancelled flow sent next stage", result)
				}
			}
			if adapter.submits != 1 {
				t.Fatal("status check repeated deposit")
			}
		})
	}
}

func TestAutomaticSwapConcurrentTickAndCancelCannotSubmitAnotherStage(t *testing.T) {
	c, api, _, _ := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	api.balanceHook = func(kind, coin string) (bybit.Balance, error) {
		once.Do(func() { close(started); <-release })
		return ownTransferBalance(kind, coin), nil
	}
	results := make(chan any, 2)
	go func() {
		out, err := c.handle(message("exchangeAutomaticSwapTick", map[string]string{"id": quote.ID}))
		results <- []any{out, err}
	}()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("stage balance read did not start")
	}
	go func() {
		out, err := c.handle(message("exchangeAutomaticSwapCancel", map[string]string{"id": quote.ID}))
		results <- []any{out, err}
	}()
	deadline := time.Now().Add(3 * time.Second)
	for !c.automaticSwap.cancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !c.automaticSwap.cancelled.Load() {
		t.Fatal("cancel waited for network observation before stopping future authority")
	}
	close(release)
	for range 2 {
		select {
		case result := <-results:
			if result.([]any)[1] != nil {
				t.Fatal(result)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("concurrent cancellation deadlocked")
		}
	}
	if api.posts != 0 {
		t.Fatal("cancel during fresh balance read still submitted a new transfer", api.posts)
	}
}

func TestAutomaticSwapQuoteRejectsUnsupportedReturnRouteRegionAndExpiredExecution(t *testing.T) {
	for _, scenario := range []string{"unlisted", "region", "same-asset", "expired"} {
		t.Run(scenario, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			if scenario == "unlisted" {
				api.missingAddress = true
			}
			if scenario == "region" {
				state := readPublicState(t, path)
				state["exchangeEndpoint"] = "https://api.bybit.tr"
				writePublicState(t, path, state)
			}
			body := map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": "ethereum-mainnet:usdt", "targetAssetId": "ethereum-mainnet:native", "amount": "200", "slippage": "0.5"}
			if scenario == "same-asset" {
				body["targetAssetId"] = "ethereum-mainnet:usdt"
			}
			out, err := c.handle(message("exchangeAutomaticSwapQuote", body))
			if scenario != "expired" {
				if err == nil {
					t.Fatal("unsafe route reached executable quote", out)
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				c.automaticSwap.quoteExpiry = time.Now().Add(-time.Second)
				view := automaticCall(t, c, "exchangeAutomaticSwapExecute", out.(automaticSwapView).ID)
				if view.State != "STOPPED" {
					t.Fatal("expired quote executed", view)
				}
			}
			if api.posts != 0 || adapter.submits != 0 || independentExchangeOperationCount(t, path) != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("failed quote/expiry created authority")
			}
		})
	}
}

func TestAutomaticSwapNetResultUsesOnlyExecutedOutputLessMatchingFees(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		result := exchangeResult{FilledBase: "1.23456789", FilledQuote: "9.87654321", Fees: map[string]string{"USDT": "0.07654321", "ETH": "0.03456789"}}
		target, want := "USDT", "9.8"
		if side == "Buy" {
			target, want = "ETH", "1.2"
		}
		got, err := automaticSwapNetResult(result, side, target, 6)
		if err != nil || got != want {
			t.Fatal("net output borrowed balances or used another fee currency", side, got, err)
		}
	}
}

func assertAutomaticDepositNeverSigned(t *testing.T, c *core, api *automaticFixtureAPI, adapter *publicAdapter, path string, wantPrepared bool) {
	t.Helper()
	state := readPublicState(t, path)
	if api.posts != 0 || adapter.submits != 0 {
		t.Fatal("stopped preflight/approval sent funds", api.posts, adapter.submits)
	}
	for _, method := range state["calls"].([]any) {
		if method == "signAutomaticDeposit" {
			t.Fatal("stopped preflight/approval signed deposit")
		}
	}
	operations := state["ops"].([]any)
	if wantPrepared {
		if len(operations) != 1 || operations[0].(map[string]any)["state"] != "CANCELLED" || operations[0].(map[string]any)["signed"] != nil {
			t.Fatal("unsigned automatic deposit was not retained as cancelled", operations)
		}
	} else if len(operations) != 0 {
		t.Fatal("changed preflight prepared a deposit", operations)
	}
	reservation, err := c.accountPaymentReservationAt(c.epoch, c.automaticSwap.plan.Account)
	if err != nil || reservation != nil {
		t.Fatal("stopped unsigned automatic deposit retained account reservation", reservation, err)
	}
}

func TestAutomaticSwapDeclinedConsentCancelsOnlyKnownUnsignedDeposit(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	state := readPublicState(t, path)
	state["reject"] = []string{"exchangeAutomaticBegin"}
	writePublicState(t, path, state)
	view := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	if view.State != "STOPPED" || view.Steps[0].OperationID == "" {
		t.Fatal("declined workflow lost original prepared identity", view)
	}
	assertAutomaticDepositNeverSigned(t, c, api, adapter, path, true)
}

func TestAutomaticSwapCancelDuringConsentReleasesOnlyUnsignedReservation(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	state := readPublicState(t, path)
	state["delayMethod"] = "exchangeAutomaticBegin"
	writePublicState(t, path, state)
	results := make(chan error, 2)
	go func() {
		_, err := c.handle(message("exchangeAutomaticSwapExecute", map[string]string{"id": quote.ID}))
		results <- err
	}()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(filepath.Dir(path), "native-ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("workflow did not reach consent")
		}
		time.Sleep(time.Millisecond)
	}
	go func() {
		_, err := c.handle(message("exchangeAutomaticSwapCancel", map[string]string{"id": quote.ID}))
		results <- err
	}()
	for !c.automaticSwap.cancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !c.automaticSwap.cancelled.Load() {
		t.Fatal("cancel did not stop future signing during consent")
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(path), "native-release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("cancellation during consent deadlocked")
		}
	}
	assertAutomaticDepositNeverSigned(t, c, api, adapter, path, true)
}

func TestAutomaticSwapCredentialChangesDuringPreflightOrConsentCannotSignOldDeposit(t *testing.T) {
	for _, where := range []string{"deposit-address", "whitelist", "consent"} {
		t.Run(where, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			quote := automaticQuote(t, c)
			change := func() {
				state := readPublicState(t, path)
				state["exchangeCredentialId"] = "changed-credential"
				writePublicState(t, path, state)
			}
			switch where {
			case "deposit-address":
				api.onDepositAddress = change
			case "whitelist":
				api.onWithdrawalAddresses = change
			case "consent":
				state := readPublicState(t, path)
				state["automaticBeginCredentialChange"] = true
				writePublicState(t, path, state)
			}
			view := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			if view.State != "STOPPED" {
				t.Fatal("changed credential retained executable workflow", where, view)
			}
			assertAutomaticDepositNeverSigned(t, c, api, adapter, path, where == "consent")
		})
	}
}

package walletcore

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/chains"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

// This matrix exercises the actual coordinator and reviewed registered asset
// routes with deterministic custody arithmetic. Its inherited-pipe signer and
// chain adapter are synthetic; no provider, secret or funded chain is used.
type automaticNativeMatrixAPI struct {
	*automaticDestinationAPI
	baseCoin, side, baseQuantity, quoteQuantity, price string
	tradeFee, netOutput, originalAmount                string
	credited, foreignCredit, wrongFeeCoin              bool
	moves                                              []bybit.TransferRequest
}

func (a *automaticNativeMatrixAPI) adjust(coin, account, quantity string, add bool) error {
	current, err := exchangeAtomic(a.balances[account+":"+coin])
	if err != nil {
		return err
	}
	value, err := exchangeAtomic(quantity)
	if err != nil {
		return err
	}
	if add {
		current.Add(current, value)
	} else {
		current.Sub(current, value)
	}
	if current.Sign() < 0 {
		return fmt.Errorf("synthetic %s %s custody underflow", account, coin)
	}
	a.balances[account+":"+coin], err = exchangeDecimal(current)
	return err
}

func (a *automaticNativeMatrixAPI) creditOriginal() error {
	a.credited = true
	coin := a.baseCoin
	if a.side == "Buy" {
		coin = "USDT"
	}
	return a.adjust(coin, "FUND", a.originalAmount, true)
}

func (a *automaticNativeMatrixAPI) DepositRecords(_ context.Context, coin, identity, _ string) (bybit.DepositPage, error) {
	if !a.credited {
		return bybit.DepositPage{Rows: []bybit.DepositRecord{}}, nil
	}
	if a.foreignCredit {
		identity = "unrelated-chain-transaction"
	}
	deposit := a.deposits[coin]
	return bybit.DepositPage{Rows: []bybit.DepositRecord{{ID: "matrix-original-credit", Coin: coin, Chain: deposit.Chain, TxID: identity, Amount: a.originalAmount, DepositFee: "0", Status: 10012, DepositType: "0", ToAddress: deposit.Address, FromAddress: a.source.Address, Tag: deposit.Tag}}}, nil
}

func (a *automaticNativeMatrixAPI) Transfer(ctx context.Context, request bybit.TransferRequest) (bybit.TransferAcknowledgement, error) {
	ack, err := a.fixtureExchangeAPI.Transfer(ctx, request)
	if err == nil {
		err = a.adjust(request.Coin, request.FromAccountType, request.Amount, false)
	}
	if err == nil {
		err = a.adjust(request.Coin, request.ToAccountType, request.Amount, true)
		a.moves = append(a.moves, request)
	}
	return ack, err
}

func (a *automaticNativeMatrixAPI) TransferStatus(_ context.Context, id string) (*bybit.TransferRecord, error) {
	if a.pending {
		return nil, nil
	}
	for _, request := range a.moves {
		if request.TransferID == id {
			return &bybit.TransferRecord{TransferID: id, Coin: request.Coin, Amount: request.Amount, FromAccountType: request.FromAccountType, ToAccountType: request.ToAccountType, Status: "SUCCESS"}, nil
		}
	}
	return nil, nil
}

func (a *automaticNativeMatrixAPI) CreateOrder(ctx context.Context, order bybit.SpotOrder) (bybit.OrderAcknowledgement, error) {
	ack, err := a.fixtureExchangeAPI.CreateOrder(ctx, order)
	spend, receive := a.baseCoin, "USDT"
	if order.Side == "Buy" {
		spend, receive = receive, spend
	}
	if err == nil {
		err = a.adjust(spend, "UNIFIED", order.Qty, false)
	}
	if err == nil {
		err = a.adjust(receive, "UNIFIED", a.netOutput, true)
	}
	return ack, err
}

func (a *automaticNativeMatrixAPI) Withdraw(ctx context.Context, request bybit.WithdrawalRequest) (bybit.WithdrawalAcknowledgement, error) {
	ack, err := a.fixtureExchangeAPI.Withdraw(ctx, request)
	if err == nil {
		err = a.adjust(request.Coin, "FUND", request.Amount, false)
	}
	return ack, err
}

func automaticNativeMatrixCoordinator(t *testing.T, baseCoin, side string) (*core, *automaticNativeMatrixAPI, *publicAdapter, string, map[string]string) {
	t.Helper()
	c, original, adapter, path := automaticCoordinator(t)
	var bitcoin, ethereum model.Network
	for _, implementation := range chains.All() {
		for _, network := range implementation.Networks() {
			switch network.ID {
			case "bitcoin-mainnet":
				bitcoin = network
			case "ethereum-mainnet":
				ethereum = network
			}
		}
	}
	asset := func(network model.Network, symbol string) model.Asset {
		for _, asset := range network.Assets {
			if asset.Symbol == symbol {
				return asset
			}
		}
		t.Fatalf("registered %s %s asset absent", network.ID, symbol)
		return model.Asset{}
	}
	nativeNetwork := ethereum
	nativeWallet := model.Account{ID: "matrix-ethereum", Family: "evm", Network: ethereum.ID, Address: "0x1111111111111111111111111111111111111111", Profile: "public-fixture"}
	if baseCoin == "BTC" {
		nativeNetwork = bitcoin
		nativeWallet = model.Account{ID: "matrix-bitcoin", Family: "bitcoin", Network: bitcoin.ID, Address: "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu", Profile: "public-fixture"}
	}
	stableWallet := model.Account{ID: "matrix-ethereum", Family: "evm", Network: ethereum.ID, Address: "0x1111111111111111111111111111111111111111", Profile: "public-fixture"}
	baseAsset, stableAsset := asset(nativeNetwork, baseCoin), asset(ethereum, "USDT")
	adapter.networks = []model.Network{ethereum}
	accounts := []model.Account{stableWallet}
	if baseCoin == "BTC" {
		adapter.networks = append(adapter.networks, bitcoin)
		accounts = append(accounts, nativeWallet)
	}
	state := readPublicState(t, path)
	state["accounts"] = accounts
	writePublicState(t, path, state)
	c.adapters = []model.Adapter{adapter}
	chain := func(id, name, contract, precision, fee string) bybit.Chain {
		return bybit.Chain{Chain: id, ChainType: name, ContractAddress: contract, ChainDeposit: "1", ChainWithdraw: "1", DepositMin: "0.00000001", WithdrawMin: "0.00000001", WithdrawMax: "100000", WithdrawFee: fee, WithdrawPercentageFee: "0", MinAccuracy: precision}
	}
	nativeChain := chain("ETH", "Ethereum", "", "18", "0.00001")
	nativeDeposit := bybit.Deposit{Chain: "ETH", ChainType: "Ethereum", Address: "0x2222222222222222222222222222222222222222", BatchReleaseLimit: "-1", MemoPresent: true}
	if baseCoin == "BTC" {
		nativeChain = chain("BTC", "Bitcoin", "", "8", "0.000001")
		nativeDeposit = bybit.Deposit{Chain: "BTC", ChainType: "Bitcoin", Address: "bc1q8c6fshw2dlwun7ekn9qwf37cu2rn755upcp6el", BatchReleaseLimit: "-1", MemoPresent: true}
	}
	api := &automaticNativeMatrixAPI{automaticDestinationAPI: &automaticDestinationAPI{automaticFixtureAPI: original, source: nativeWallet, target: stableWallet, addressVerified: 1,
		coins: map[string]bybit.Coin{
			baseCoin: {Coin: baseCoin, Chains: []bybit.Chain{nativeChain}},
			"USDT":   {Coin: "USDT", Chains: []bybit.Chain{chain("ETH", "Ethereum", stableAsset.Contract, "6", "0.1")}},
		}, deposits: map[string]bybit.Deposit{
			baseCoin: nativeDeposit,
			"USDT":   {Chain: "ETH", ChainType: "Ethereum", ContractAddress: stableAsset.Contract, Address: "0x2222222222222222222222222222222222222222", BatchReleaseLimit: "-1", MemoPresent: true},
		}}, baseCoin: baseCoin, side: side, baseQuantity: "0.123456789", quoteQuantity: "246.913578", price: "2000", tradeFee: "0.246914", netOutput: "246.666664"}
	if baseCoin == "BTC" {
		api.baseQuantity, api.quoteQuantity, api.price, api.tradeFee, api.netOutput = "0.01234567", "123.4567", "10000", "0.123457", "123.333243"
	}
	sourceAsset, targetAsset := baseAsset, stableAsset
	api.originalAmount = api.baseQuantity
	if side == "Buy" {
		api.source, api.target, sourceAsset, targetAsset, api.originalAmount = stableWallet, nativeWallet, stableAsset, baseAsset, api.quoteQuantity
		api.tradeFee, api.netOutput = "0.000123456789123456", "0.123333332210876544"
		if baseCoin == "BTC" {
			api.tradeFee, api.netOutput = "0.00001235", "0.01233332"
		}
	}
	api.balances = map[string]string{"FUND:" + baseCoin: "5.25", "UNIFIED:" + baseCoin: "2.001", "FUND:USDT": "1535.606", "UNIFIED:USDT": "7.25"}
	instrument := bybit.Instrument{Symbol: baseCoin + "USDT", BaseCoin: baseCoin, QuoteCoin: "USDT", Status: "Trading"}
	instrument.LotSizeFilter.BasePrecision, instrument.LotSizeFilter.QuotePrecision = "0.000000000000000001", "0.000001"
	if baseCoin == "BTC" {
		instrument.LotSizeFilter.BasePrecision = "0.00000001"
	}
	instrument.LotSizeFilter.MinOrderAmt, instrument.LotSizeFilter.MaxMarketOrderQty, instrument.PriceFilter.TickSize = "5", "100", "0.01"
	api.instrument, api.ticker = &instrument, &bybit.Ticker{Symbol: instrument.Symbol, LastPrice: api.price, Bid1Price: api.price, Ask1Price: api.price}
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", Qty: api.order.Qty, MarketUnit: api.order.MarketUnit, IsLeverage: "0", OrderStatus: "Filled", CumExecQty: api.baseQuantity, CumExecValue: api.quoteQuantity}, nil
	}
	api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
		feeCoin := targetAsset.Symbol
		if api.wrongFeeCoin {
			feeCoin = sourceAsset.Symbol
		}
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", ExecID: "matrix-single-fill", ExecQty: api.baseQuantity, ExecValue: api.quoteQuantity, ExecPrice: api.price, ExecFee: api.tradeFee, FeeCurrency: feeCoin, ExtraFees: json.RawMessage(`""`)}}}, nil
	}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	request := map[string]string{"sourceAccountId": api.source.ID, "sourceAssetId": sourceAsset.ID, "targetAccountId": api.target.ID, "targetAssetId": targetAsset.ID, "withdrawalChain": api.coins[targetAsset.Symbol].Chains[0].Chain, "amount": api.originalAmount, "slippage": "0.5", "symbol": baseCoin + "USDT", "side": side}
	return c, api, adapter, path, request
}

func TestAutomaticBTCAndETHFiveStagesPreserveExistingHoldingsBothDirections(t *testing.T) {
	for _, coin := range []string{"BTC", "ETH"} {
		for _, side := range []string{"Buy", "Sell"} {
			t.Run(coin+"/"+side, func(t *testing.T) {
				c, api, adapter, path, request := automaticNativeMatrixCoordinator(t, coin, side)
				out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
				if err != nil {
					t.Fatal("registered exact native/stablecoin route refused", err)
				}
				quote := out.(automaticSwapView)
				if quote.Symbol != request["symbol"] || quote.Side != side || quote.Amount != api.originalAmount || quote.ReturnAddress != api.target.Address || api.posts != 0 || adapter.submits != 0 || independentExchangeOperationCount(t, path) != 0 {
					t.Fatal("read-only estimate changed market, direction, amount or destination", quote)
				}
				automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
				if err := api.creditOriginal(); err != nil {
					t.Fatal(err)
				}
				// The full credit is visible before its exact deposit record is
				// indexed. Existing balances cannot authorize the first transfer.
				api.credited = false
				waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if waiting.Stage != 1 || waiting.State != "WAITING" || api.posts != 0 || adapter.submits != 1 {
					t.Fatal("a balance increase replaced exact original credit", waiting)
				}
				api.credited = true
				var final automaticSwapView
				for range 5 {
					final = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
					if final.State == "STOPPED" {
						t.Fatal("native full flow stopped", final)
					}
				}
				if final.State != "COMPLETED" || final.Progress != 5 || adapter.prepares != 1 || adapter.submits != 1 || api.posts != 4 || len(api.moves) != 2 || api.moves[0].Amount != api.originalAmount || api.moves[1].Amount != api.netOutput || api.withdrawal.Amount != api.netOutput || api.order.Qty != api.originalAmount || api.order.IsLeverage != 0 || api.withdrawal.Address != api.target.Address || api.withdrawal.Chain != request["withdrawalChain"] {
					t.Fatal("native flow lost exact input, net output, route or single-use stages", final, api.moves, api.order, api.withdrawal)
				}
				if api.moves[0].Coin != quote.SourceCoin || api.moves[0].FromAccountType != "FUND" || api.moves[0].ToAccountType != "UNIFIED" || api.moves[1].Coin != quote.TargetCoin || api.moves[1].FromAccountType != "UNIFIED" || api.moves[1].ToAccountType != "FUND" || api.withdrawal.Coin != quote.TargetCoin || api.withdrawal.AccountType != "FUND" || api.withdrawal.FeeType != 1 || api.withdrawal.ForceChain != 1 {
					t.Fatal("internal custody pools or inclusive Funding-only on-chain withdrawal changed", api.moves, api.withdrawal)
				}
				unit := "baseCoin"
				if side == "Buy" {
					unit = "quoteCoin"
				}
				if api.order.MarketUnit != unit || api.balances["FUND:"+coin] != "5.25" || api.balances["UNIFIED:"+coin] != "2.001" || api.balances["FUND:USDT"] != "1535.606" || api.balances["UNIFIED:USDT"] != "7.25" || len(final.BalanceChecks) != 4 {
					t.Fatal("original Funding/Unified holdings or amount denomination changed", api.balances, api.order)
				}
				for _, step := range final.Steps {
					if step.State != "completed" || step.OperationID == "" {
						t.Fatal("completed stage lost its original operation identity", step)
					}
				}
				for _, check := range final.BalanceChecks {
					if check.State != "MATCHED" || check.OperationID != final.Steps[check.Stage-1].OperationID {
						t.Fatal("custody comparison lost exact original stage linkage", check)
					}
				}
				completed := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if completed.State != "COMPLETED" || api.posts != 4 || adapter.submits != 1 || independentExchangeOperationCount(t, path) != 4 {
					t.Fatal("completed original was submitted again", completed)
				}
			})
		}
	}
}

func TestAutomaticBTCAndETHResumeOnlyOriginalPendingTransfer(t *testing.T) {
	for _, coin := range []string{"BTC", "ETH"} {
		for _, side := range []string{"Buy", "Sell"} {
			t.Run(coin+"/"+side, func(t *testing.T) {
				c, api, adapter, path, request := automaticNativeMatrixCoordinator(t, coin, side)
				out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
				if err != nil {
					t.Fatal(err)
				}
				quote := out.(automaticSwapView)
				automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
				if err := api.creditOriginal(); err != nil {
					t.Fatal(err)
				}
				automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				api.pending = true
				waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if waiting.State != "WAITING" || waiting.Stage != 2 || api.posts != 1 || waiting.Steps[1].OperationID == "" {
					t.Fatal("pending transfer identity was not retained", waiting)
				}
				record := saveAutomaticFixtureRecord(t, c, path)
				automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
				c.automaticSwap = nil
				automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
				automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
				still := automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
				if still.State != "WAITING" || still.Steps[0].OperationID != waiting.Steps[0].OperationID || still.Steps[1].OperationID != waiting.Steps[1].OperationID || api.posts != 1 || adapter.submits != 1 {
					t.Fatal("resuming reposted the original deposit or pending transfer", still)
				}
				api.pending = false
				var final automaticSwapView
				for range 4 {
					final = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
				}
				if final.State != "COMPLETED" || api.posts != 4 || adapter.prepares != 1 || adapter.submits != 1 || len(api.moves) != 2 || api.withdrawal.Amount != api.netOutput || readPublicState(t, path)["automaticResumes"] != float64(1) {
					t.Fatal("resumed native workflow repeated or lost its remaining stages", final)
				}
			})
		}
	}
}

func TestAutomaticBTCAndETHRejectWrongRoutesPrecisionCreditsAndFees(t *testing.T) {
	for _, coin := range []string{"BTC", "ETH"} {
		for _, side := range []string{"Buy", "Sell"} {
			for _, failure := range []string{"wrong-native-ledger", "excess-input-precision", "withdrawal-address-locked", "foreign-credit", "wrong-fill-fee-currency", "withdrawal-fee-increased"} {
				t.Run(coin+"/"+side+"/"+failure, func(t *testing.T) {
					c, api, adapter, path, request := automaticNativeMatrixCoordinator(t, coin, side)
					switch failure {
					case "wrong-native-ledger":
						api.coins[coin].Chains[0].Chain = "ARBI"
						if coin == "BTC" {
							api.coins[coin].Chains[0].Chain, api.coins[coin].Chains[0].ChainType = "LIGHTNING", "Lightning"
						}
					case "excess-input-precision":
						precision := 18
						if coin == "BTC" {
							precision = 8
						}
						if side == "Buy" {
							precision = 6
						}
						request["amount"] = "0." + strings.Repeat("0", precision) + "1"
					case "withdrawal-address-locked":
						api.addressStatus = 1
					}
					out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
					if failure == "wrong-native-ledger" || failure == "excess-input-precision" || failure == "withdrawal-address-locked" {
						if err == nil || api.posts != 0 || adapter.submits != 0 || independentExchangeOperationCount(t, path) != 0 {
							t.Fatal("invalid route, decimal amount or owned-address eligibility reached spending", err)
						}
						return
					}
					if err != nil {
						t.Fatal(err)
					}
					quote := out.(automaticSwapView)
					automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
					if err := api.creditOriginal(); err != nil {
						t.Fatal(err)
					}
					if failure == "foreign-credit" {
						api.foreignCredit = true
						for range 3 {
							waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
							if waiting.Stage != 1 || waiting.State != "WAITING" || api.posts != 0 || adapter.submits != 1 {
								t.Fatal("preexisting holdings or a different transaction authorized a transfer", waiting)
							}
						}
						return
					}
					automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
					automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
					if failure == "wrong-fill-fee-currency" {
						api.wrongFeeCoin = true
						waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
						id := waiting.Steps[2].OperationID
						for range 2 {
							waiting = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
						}
						if waiting.Stage != 3 || id == "" || waiting.Steps[2].OperationID != id || api.posts != 2 || adapter.submits != 1 || api.withdrawal.RequestID != "" {
							t.Fatal("unverified fill fees moved unrelated proceeds or replayed the order", waiting)
						}
						return
					}
					automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
					before := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
					if before.Stage != 5 || api.posts != 3 {
						t.Fatal("fixture did not reach withdrawal using the original net fill", before)
					}
					fee, _ := exchangeAtomic(api.coins[before.TargetCoin].Chains[0].WithdrawFee)
					fee.Add(fee, fee)
					api.coins[before.TargetCoin].Chains[0].WithdrawFee, _ = exchangeDecimal(fee)
					stopped := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
					if stopped.State != "STOPPED" || api.posts != 3 || adapter.submits != 1 || stopped.Steps[3].OperationID != before.Steps[3].OperationID || api.withdrawal.RequestID != "" {
						t.Fatal("withdrawal repriced beyond approval or lost original return transfer", stopped)
					}
				})
			}
		}
	}
}

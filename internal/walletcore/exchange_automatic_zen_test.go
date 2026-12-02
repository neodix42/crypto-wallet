package walletcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

// Public inherited-pipe/provider fixtures exercise all five coordinator stages.
// Actual pinned ZEN bytecode, Go signing and token/gas balances are independently
// exercised by TestTP050LocalEVMProtocolAcceptance on the owned Base EVM oracle.
type automaticZENAdapter struct{ *publicAdapter }

type automaticZENNoCredit struct{ *automaticNativeMatrixAPI }

func (a *automaticZENNoCredit) DepositRecords(context.Context, string, string, string) (bybit.DepositPage, error) {
	return bybit.DepositPage{Rows: []bybit.DepositRecord{}}, nil
}

func (a *automaticZENAdapter) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	plan, err := a.publicAdapter.Prepare(ctx, account, transfer)
	plan.FeeAsset, plan.MaxFee = "base-mainnet:native", "5000000000000"
	return plan, err
}

func automaticZENCoordinator(t *testing.T, side string) (*core, *automaticNativeMatrixAPI, *publicAdapter, string, map[string]string) {
	t.Helper()
	c, old, adapter, path := automaticCoordinator(t)
	var base model.Network
	var zen, usdt model.Asset
	for _, network := range evm.New().Networks() {
		if network.ID == "base-mainnet" {
			base = network
			for _, asset := range network.Assets {
				if asset.Symbol == "ZEN" {
					zen = asset
				} else if asset.Symbol == "USDT" {
					usdt = asset
				}
			}
		}
	}
	if zen.Contract != "0xf43eB8De897Fbc7F2502483B2Bef7Bb9EA179229" || zen.Decimals != 18 || usdt.Decimals != 6 {
		t.Fatal("canonical Base ZEN or USDT fixture identity changed")
	}
	owner := model.Account{ID: "owned-base-zen", Family: "evm", Network: base.ID, Address: "0x1111111111111111111111111111111111111111"}
	adapter.networks, adapter.receiptState = []model.Network{base}, "CONFIRMED"
	c.adapters = []model.Adapter{&automaticZENAdapter{adapter}}
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{owner}
	writePublicState(t, path, state)
	chain := func(contract, precision, fee string) bybit.Chain {
		return bybit.Chain{Chain: "BASE", ChainType: "Base", ContractAddress: contract, ChainDeposit: "1", ChainWithdraw: "1", DepositMin: "0.001", WithdrawMin: "0.01", WithdrawMax: "100000", WithdrawFee: fee, WithdrawPercentageFee: "0", MinAccuracy: precision}
	}
	baseAPI := &automaticDestinationAPI{automaticFixtureAPI: old, source: owner, target: owner, addressVerified: 1,
		coins: map[string]bybit.Coin{
			"ZEN":  {Coin: "ZEN", Chains: []bybit.Chain{chain(zen.Contract, "18", "0.001")}},
			"USDT": {Coin: "USDT", Chains: []bybit.Chain{chain(usdt.Contract, "6", "0.1")}},
		},
		deposits: map[string]bybit.Deposit{
			"ZEN":  {Chain: "BASE", ChainType: "Base", ContractAddress: zen.Contract, Address: "0x2222222222222222222222222222222222222222", MemoPresent: true},
			"USDT": {Chain: "BASE", ChainType: "Base", ContractAddress: usdt.Contract, Address: "0x2222222222222222222222222222222222222222", MemoPresent: true},
		},
	}
	api := &automaticNativeMatrixAPI{automaticDestinationAPI: baseAPI, baseCoin: "ZEN", side: side, baseQuantity: "10", quoteQuantity: "50", price: "5", originalAmount: "10", tradeFee: "0.05", netOutput: "49.95"}
	api.ticker = &bybit.Ticker{Symbol: "ZENUSDT", LastPrice: "5", Bid1Price: "5", Ask1Price: "5"}
	api.balances["FUND:ZEN"], api.balances["UNIFIED:ZEN"] = "5010", "3000"
	api.balances["FUND:USDT"], api.balances["UNIFIED:USDT"] = "1550", "9000"
	request := map[string]string{"sourceAccountId": owner.ID, "sourceAssetId": zen.ID, "targetAccountId": owner.ID, "targetAssetId": usdt.ID, "withdrawalChain": "BASE", "amount": "10", "slippage": "0.5", "symbol": "ZENUSDT", "side": side}
	api.depositAmount = "10"
	if side == "Buy" {
		request["sourceAssetId"], request["targetAssetId"], request["amount"] = usdt.ID, zen.ID, "50"
		api.depositAmount = "50"
		api.originalAmount, api.tradeFee, api.netOutput = "50", "0.01", "9.99"
	}
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", Qty: api.order.Qty, MarketUnit: api.order.MarketUnit, IsLeverage: "0", OrderStatus: "Filled", CumExecQty: "10", CumExecValue: "50", CumExecFee: "0.01"}, nil
	}
	api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
		fee, coin := "0.01", "ZEN"
		if side == "Sell" {
			fee, coin = "0.05", "USDT"
		}
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", ExecID: "base-zen-fill", ExecQty: "10", ExecValue: "50", ExecPrice: "5", ExecFee: fee, FeeCurrency: coin, ExtraFees: json.RawMessage(`""`)}}}, nil
	}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	return c, api, adapter, path, request
}

func TestAutomaticBaseZENFiveStagesKeepETHGasAndUnrelatedFundsSeparate(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			c, api, adapter, path, request := automaticZENCoordinator(t, side)
			out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
			if err != nil {
				t.Fatal(err)
			}
			quote := out.(automaticSwapView)
			baseline := map[string]string{}
			for key, value := range api.balances {
				baseline[key] = value
			}
			if api.posts != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 || c.automaticSwap.plan.FeeAsset != "base-mainnet:native" || !strings.Contains(quote.DepositFee, "ETH") {
				t.Fatal("token quote spent funds or confused ZEN with Base ETH gas", quote)
			}
			view := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			originalDeposit := view.Steps[0].OperationID
			if err := api.creditOriginal(); err != nil {
				t.Fatal(err)
			}
			for stage := 1; stage <= 5; stage++ {
				view = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if view.State == "STOPPED" {
					t.Fatal("exact Base ZEN flow stopped", stage, view)
				}
				if stage == 2 && (api.transfer.Amount != request["amount"] || api.transfer.FromAccountType != "FUND" || api.transfer.ToAccountType != "UNIFIED") {
					t.Fatal("old Funding holdings supplemented the original deposit", api.transfer)
				}
			}
			wantNet, wantInput := "49.95", "10"
			if side == "Buy" {
				wantNet, wantInput = "9.99", "50"
			}
			if view.State != "COMPLETED" || view.Progress != 5 || api.posts != 4 || adapter.submits != 1 || api.order.Qty != wantInput || api.order.Symbol != "ZENUSDT" || api.order.IsLeverage != 0 || api.transfer.Amount != wantNet || api.withdrawal.Amount != wantNet || api.withdrawal.Chain != "BASE" || api.withdrawal.Address != api.target.Address {
				t.Fatal("ZEN workflow changed original identities or net proceeds", view, api.order, api.transfer, api.withdrawal)
			}
			for _, step := range view.Steps {
				if step.State != "completed" || step.OperationID == "" {
					t.Fatal("completed Base ZEN stage lost original identity", step)
				}
			}
			if len(view.BalanceChecks) != 4 || len(api.moves) != 2 {
				t.Fatal("Base ZEN flow lost exact custody observations", view.BalanceChecks, api.moves)
			}
			for _, check := range view.BalanceChecks {
				if check.State != "MATCHED" || check.OperationID != view.Steps[check.Stage-1].OperationID {
					t.Fatal("Base ZEN custody comparison lost its original stage", check)
				}
			}
			for key, value := range baseline {
				if api.balances[key] != value {
					t.Fatal("preexisting Base ZEN/USDT Funding or Unified holdings changed", key, value, api.balances[key])
				}
			}
			if automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID).Steps[0].OperationID != originalDeposit || automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID).State != "COMPLETED" || api.posts != 4 || adapter.submits != 1 || independentExchangeOperationCount(t, path) != 4 {
				t.Fatal("repeated controls replayed a ZEN deposit or exchange POST")
			}
			operations := readPublicState(t, path)["exchangeOps"].([]any)
			withdraw := operations[len(operations)-1].(map[string]any)
			exactContract := api.coins[quote.TargetCoin].Chains[0].ContractAddress
			if withdraw["chainType"] != "Base" || withdraw["contractAddress"] != exactContract {
				t.Fatal("withdrawal approval lost pinned Base token identity", withdraw)
			}
		})
	}
}

func TestAutomaticBaseZENResumeReconcilesPendingTransferWithoutReplayingDeposit(t *testing.T) {
	c, api, adapter, path, request := automaticZENCoordinator(t, "Sell")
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
	if waiting.Stage != 2 || api.posts != 1 {
		t.Fatal("ZEN transfer did not retain its pending original", waiting)
	}
	record := saveAutomaticFixtureRecord(t, c, path)
	automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
	c.automaticSwap = nil
	view := automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
	view = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
	if view.Stage != 2 || view.Steps[1].OperationID != record.StageIDs[1] || api.posts != 1 || adapter.submits != 1 {
		t.Fatal("resumed ZEN workflow replayed its original payment or transfer", view)
	}
	api.pending = false
	for range 4 {
		view = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
	}
	if view.State != "COMPLETED" || api.posts != 4 || adapter.submits != 1 || api.withdrawal.Amount != "49.95" {
		t.Fatal("resumed ZEN workflow changed exact net output", view)
	}
}

func TestAutomaticBaseZENRejectsWrongContractAndNetworkBeforeSpending(t *testing.T) {
	for _, failure := range []string{"source-contract", "target-contract", "wrong-network", "wrong-chain-code", "wrong-selected-chain", "withdraw-disabled"} {
		t.Run(failure, func(t *testing.T) {
			c, api, adapter, path, request := automaticZENCoordinator(t, "Sell")
			coin := api.coins["ZEN"]
			switch failure {
			case "source-contract":
				coin.Chains[0].ContractAddress = "0x3333333333333333333333333333333333333333"
				api.coins["ZEN"] = coin
			case "target-contract":
				coin = api.coins["USDT"]
				coin.Chains[0].ContractAddress = evm.USDTContract
				api.coins["USDT"] = coin
			case "wrong-network":
				coin.Chains[0].Chain, coin.Chains[0].ChainType = "ETH", "Ethereum"
				api.coins["ZEN"] = coin
			case "wrong-chain-code":
				coin.Chains[0].Chain = "ETH"
				api.coins["ZEN"] = coin
				deposit := api.deposits["ZEN"]
				deposit.Chain = "ETH"
				api.deposits["ZEN"] = deposit
			case "wrong-selected-chain":
				request["withdrawalChain"] = "ETH"
			case "withdraw-disabled":
				coin = api.coins["USDT"]
				coin.Chains[0].ChainWithdraw = "0"
				api.coins["USDT"] = coin
			}
			if _, err := c.handle(message("exchangeAutomaticSwapQuote", request)); err == nil || api.posts != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("unverified Base ZEN identity gained spending authority", failure, err)
			}
		})
	}
}

func TestAutomaticBaseZENExistingBalancesCannotReplaceOriginalDepositCredit(t *testing.T) {
	c, api, adapter, _, request := automaticZENCoordinator(t, "Sell")
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		return &automaticZENNoCredit{api}, nil
	}
	out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
	if err != nil {
		t.Fatal(err)
	}
	quote := out.(automaticSwapView)
	view := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	depositID := view.Steps[0].OperationID
	if err := api.creditOriginal(); err != nil {
		t.Fatal(err)
	}
	api.credited = false
	for range 3 {
		view = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	}
	if view.State != "WAITING" || view.Stage != 1 || view.Steps[0].OperationID != depositID || api.posts != 0 || adapter.submits != 1 || api.balances["FUND:ZEN"] != "5020" || api.balances["UNIFIED:ZEN"] != "3000" {
		t.Fatal("old Base ZEN holdings supplied credit or repeated the deposit", view, api.posts)
	}
}

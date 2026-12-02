package walletcore

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/chains/hypercore"
	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

// Synthetic exchange arithmetic exercises all five real coordinator stages.
// The fixture contains no account credentials or network connections.
type automaticHYPEAPI struct {
	*automaticDestinationAPI
	credited, pending                             bool
	sourceCoin, targetCoin, input, netOutput, fee string
	moves                                         []bybit.TransferRequest
}

func (a *automaticHYPEAPI) change(coin, kind, value string, subtract bool) error {
	old, e := exchangeAtomic(a.balances[kind+":"+coin])
	n, f := exchangeAtomic(value)
	if e != nil || f != nil {
		return fmt.Errorf("invalid synthetic custody value")
	}
	if subtract {
		old.Sub(old, n)
	} else {
		old.Add(old, n)
	}
	if old.Sign() < 0 {
		return fmt.Errorf("synthetic custody debit exceeded original budget")
	}
	encoded, err := exchangeDecimal(old)
	if err == nil {
		a.balances[kind+":"+coin] = encoded
	}
	return err
}

func (a *automaticHYPEAPI) DepositRecords(_ context.Context, coin, identity, _ string) (bybit.DepositPage, error) {
	if !a.credited {
		return bybit.DepositPage{Rows: []bybit.DepositRecord{}}, nil
	}
	d := a.deposits[coin]
	return bybit.DepositPage{Rows: []bybit.DepositRecord{{Coin: coin, Chain: d.Chain, TxID: identity, Amount: a.input, DepositFee: "0", Status: 3, DepositType: "0", ToAddress: d.Address, FromAddress: a.source.Address, Tag: d.Tag, TravelRuleStatus: 0}}}, nil
}

func (a *automaticHYPEAPI) Transfer(ctx context.Context, r bybit.TransferRequest) (bybit.TransferAcknowledgement, error) {
	ack, err := a.automaticDestinationAPI.Transfer(ctx, r)
	if err == nil {
		err = a.change(r.Coin, r.FromAccountType, r.Amount, true)
	}
	if err == nil {
		err = a.change(r.Coin, r.ToAccountType, r.Amount, false)
	}
	a.moves = append(a.moves, r)
	return ack, err
}
func (a *automaticHYPEAPI) TransferStatus(_ context.Context, id string) (*bybit.TransferRecord, error) {
	if a.pending || a.transfer.TransferID == "" {
		return nil, nil
	}
	return &bybit.TransferRecord{TransferID: id, Coin: a.transfer.Coin, Amount: a.transfer.Amount, FromAccountType: a.transfer.FromAccountType, ToAccountType: a.transfer.ToAccountType, Status: "SUCCESS"}, nil
}
func (a *automaticHYPEAPI) CreateOrder(ctx context.Context, r bybit.SpotOrder) (bybit.OrderAcknowledgement, error) {
	ack, err := a.automaticDestinationAPI.CreateOrder(ctx, r)
	if err == nil {
		err = a.change(a.sourceCoin, "UNIFIED", r.Qty, true)
	}
	if err == nil {
		err = a.change(a.targetCoin, "UNIFIED", a.netOutput, false)
	}
	return ack, err
}
func (a *automaticHYPEAPI) Withdraw(ctx context.Context, r bybit.WithdrawalRequest) (bybit.WithdrawalAcknowledgement, error) {
	ack, err := a.automaticDestinationAPI.Withdraw(ctx, r)
	if err == nil {
		err = a.change(r.Coin, "FUND", r.Amount, true)
	}
	return ack, err
}

func automaticHYPECoordinator(t *testing.T, side string) (*core, *automaticHYPEAPI, *publicAdapter, string, map[string]string, map[string]string) {
	t.Helper()
	c, old, adapter, path := automaticCoordinator(t)
	hype := model.Account{ID: "owned-hyperevm", Family: "evm", Network: "hyperevm-mainnet", Address: "0x1111111111111111111111111111111111111111"}
	stable := model.Account{ID: "owned-ton-usdt", Family: "ton", Network: "ton-mainnet", Address: "UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ"}
	adapter.networks = []model.Network{
		{ID: hype.Network, Family: hype.Family, Assets: []model.Asset{{ID: hype.Network + ":native", Symbol: "HYPE", Decimals: 18}}},
		{ID: stable.Network, Family: stable.Family, Assets: []model.Asset{{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}, {ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}}},
	}
	c.adapters = []model.Adapter{&automaticDestinationAdapter{adapter}}
	adapter.receiptState = "CONFIRMED"
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{hype, stable}
	writePublicState(t, path, state)
	chain := func(code, label, contract, fee, precision string) bybit.Chain {
		return bybit.Chain{Chain: code, ChainType: label, ContractAddress: contract, ChainDeposit: "1", ChainWithdraw: "1", DepositMin: "0.001", WithdrawMin: "0.001", WithdrawMax: "100000", WithdrawFee: fee, WithdrawPercentageFee: "0", MinAccuracy: precision}
	}
	base := &automaticDestinationAPI{automaticFixtureAPI: old, source: hype, target: stable, addressVerified: 1,
		coins:    map[string]bybit.Coin{"HYPE": {Coin: "HYPE", Chains: []bybit.Chain{chain("HYPEREVM", "HyperEVM", "", "0.01", "8")}}, "USDT": {Coin: "USDT", Chains: []bybit.Chain{chain("TON", "TON", ton.USDTMaster, "0.1", "6")}}},
		deposits: map[string]bybit.Deposit{"HYPE": {Chain: "HYPEREVM", ChainType: "HyperEVM", Address: "0x2222222222222222222222222222222222222222", MemoPresent: true}, "USDT": {Chain: "TON", ChainType: "TON", ContractAddress: ton.USDTMaster, Address: address.NewAddress(0, 0, []byte(strings.Repeat("\x02", 32))).String(), Tag: "1234567", MemoPresent: true}},
	}
	api := &automaticHYPEAPI{automaticDestinationAPI: base, sourceCoin: "HYPE", targetCoin: "USDT", input: "4", netOutput: "199.8", fee: "0.2"}
	request := map[string]string{"sourceAccountId": hype.ID, "sourceAssetId": "hyperevm-mainnet:native", "targetAccountId": stable.ID, "targetAssetId": "ton-mainnet:USDT", "withdrawalChain": "TON", "amount": api.input, "slippage": "0.5", "symbol": "HYPEUSDT", "side": side}
	if side == "Buy" {
		api.source, api.target = stable, hype
		api.sourceCoin, api.targetCoin, api.input, api.netOutput, api.fee = "USDT", "HYPE", "200", "3.996", "0.004"
		request["sourceAccountId"], request["sourceAssetId"], request["targetAccountId"], request["targetAssetId"], request["withdrawalChain"], request["amount"] = stable.ID, "ton-mainnet:USDT", hype.ID, "hyperevm-mainnet:native", "HYPEREVM", api.input
	}
	api.balances = map[string]string{"FUND:HYPE": "7", "UNIFIED:HYPE": "2", "FUND:USDT": "1535.606", "UNIFIED:USDT": "11"}
	initial := map[string]string{}
	for key, value := range api.balances {
		initial[key] = value
	}
	instrument := bybit.Instrument{Symbol: "HYPEUSDT", BaseCoin: "HYPE", QuoteCoin: "USDT", Status: "Trading"}
	instrument.LotSizeFilter.BasePrecision = "0.00000001"
	instrument.LotSizeFilter.QuotePrecision = "0.000001"
	instrument.LotSizeFilter.MinOrderAmt = "5"
	instrument.LotSizeFilter.MaxMarketOrderQty = "100000"
	instrument.PriceFilter.TickSize = "0.01"
	api.instrument = &instrument
	api.ticker = &bybit.Ticker{Symbol: "HYPEUSDT", LastPrice: "50", Bid1Price: "50", Ask1Price: "50"}
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", Qty: api.order.Qty, MarketUnit: api.order.MarketUnit, IsLeverage: "0", OrderStatus: "Filled", CumExecQty: "4", CumExecValue: "200", CumExecFee: api.fee}, nil
	}
	api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", ExecID: "original-hype-fill", ExecQty: "4", ExecValue: "200", ExecPrice: "50", ExecFee: api.fee, FeeCurrency: api.targetCoin, ExtraFees: json.RawMessage(`""`)}}}, nil
	}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	return c, api, adapter, path, request, initial
}

func TestAutomaticHYPEHyperEVMLedgerCannotAcceptHyperCoreServiceChain(t *testing.T) {
	account := model.Account{Network: "hyperevm-mainnet", Family: "evm"}
	asset := model.Asset{ID: "hyperevm-mainnet:native", Symbol: "HYPE", Decimals: 18}
	for _, label := range []string{"HyperEVM", "Hyperliquid HyperEVM", "HYPEREVM", "Hyperliquid"} {
		if exchange.ValidateProviderRoute("bybit", account, asset, "HYPERCORE", label, "") == nil {
			t.Fatal("HyperCore service chain was silently treated as HyperEVM", label)
		}
	}
}

func TestAutomaticHYPEHyperEVMFullBuySellKeepPriorHoldingsAndResumeOriginal(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			c, api, adapter, path, request, initial := automaticHYPECoordinator(t, side)
			out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
			if err != nil {
				t.Fatal(err)
			}
			quote := out.(automaticSwapView)
			if quote.Symbol != "HYPEUSDT" || quote.Side != side || api.posts != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("HYPE quote gained spending authority or changed direction")
			}
			executed := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			if executed.State != "WAITING" || adapter.submits != 1 {
				t.Fatal("original HYPE workflow deposit failed", executed)
			}
			if err = api.change(api.sourceCoin, "FUND", api.input, false); err != nil {
				t.Fatal(err)
			}
			waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
			if waiting.Stage != 1 || waiting.State != "WAITING" || api.posts != 0 {
				t.Fatal("balance growth replaced exact original credit", waiting)
			}
			api.credited = true
			ready := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
			if ready.Stage != 2 {
				t.Fatal("original HYPE deposit credit did not advance", ready)
			}
			api.pending = true
			pending := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
			if pending.Stage != 2 || pending.Steps[1].OperationID == "" || api.posts != 1 {
				t.Fatal("original Funding transfer was not retained", pending)
			}
			transferID := pending.Steps[1].OperationID
			record := saveAutomaticFixtureRecord(t, c, path)
			automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
			c.automaticSwap = nil
			automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
			resumed := automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
			if resumed.Steps[1].OperationID != transferID || api.posts != 1 || adapter.submits != 1 {
				t.Fatal("resume changed an original identity or redeposited", resumed)
			}
			for range 2 {
				pending = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
				if pending.Stage != 2 || pending.Steps[1].OperationID != transferID || api.posts != 1 || adapter.submits != 1 {
					t.Fatal("pending original transfer was replayed", pending)
				}
			}
			api.pending = false
			var completed automaticSwapView
			for range 4 {
				completed = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
			}
			if completed.State != "COMPLETED" || completed.Progress != 5 || adapter.submits != 1 || api.posts != 4 || len(api.moves) != 2 {
				t.Fatal("HYPE flow failed or duplicated economic stages", completed)
			}
			if api.moves[0].Coin != api.sourceCoin || api.moves[0].Amount != api.input || api.order.Qty != api.input || api.order.Side != side || api.order.Symbol != "HYPEUSDT" || api.order.IsLeverage != 0 || api.moves[1].Coin != api.targetCoin || api.moves[1].Amount != api.netOutput || api.withdrawal.Amount != api.netOutput || api.withdrawal.Coin != api.targetCoin || api.withdrawal.Address != api.target.Address || api.withdrawal.Chain != request["withdrawalChain"] {
				t.Fatal("HYPE debit, fees or owned withdrawal route changed", api.moves, api.order, api.withdrawal)
			}
			for key, value := range initial {
				if api.balances[key] != value {
					t.Fatal("existing Funding or Unified holdings were spent", key, api.balances[key], value)
				}
			}
			if len(completed.BalanceChecks) != 4 {
				t.Fatal("HYPE movement snapshots incomplete", completed.BalanceChecks)
			}
			for _, check := range completed.BalanceChecks {
				if check.State != "MATCHED" || check.OperationID != completed.Steps[check.Stage-1].OperationID {
					t.Fatal("HYPE custody deltas did not corroborate original operations", check)
				}
			}
			ops := readPublicState(t, path)["exchangeOps"].([]any)
			if len(ops) != 4 {
				t.Fatal("HYPE journal has duplicate or missing remote stages")
			}
			ids := map[string]bool{}
			for _, raw := range ops {
				op := raw.(map[string]any)
				id := op["id"].(string)
				if ids[id] || op["state"] != "CONFIRMED" {
					t.Fatal("HYPE operation ID reused or unconfirmed", op)
				}
				ids[id] = true
			}
			fee, err := exchangeAtomic(api.fee)
			if err != nil {
				t.Fatal(err)
			}
			gross := new(big.Int)
			gross, _ = exchangeAtomic("4")
			if side == "Sell" {
				gross, _ = exchangeAtomic("200")
			}
			net, _ := exchangeAtomic(api.netOutput)
			if new(big.Int).Sub(gross, fee).Cmp(net) != 0 {
				t.Fatal("fixture no longer checks exact actual net fills")
			}
		})
	}
}

func TestAutomaticHYPERejectsHyperCoreWalletAndForeignLedgerBeforeDeposit(t *testing.T) {
	for _, mode := range []string{"hypercore-source", "hypercore-target", "foreign-service-chain", "disabled-deposit", "disabled-withdrawal", "wrong-native-contract"} {
		t.Run(mode, func(t *testing.T) {
			side := "Sell"
			if mode == "hypercore-target" || mode == "disabled-withdrawal" {
				side = "Buy"
			}
			c, api, adapter, path, request, _ := automaticHYPECoordinator(t, side)
			switch mode {
			case "hypercore-source", "hypercore-target":
				var network model.Network
				for _, candidate := range hypercore.New().Networks() {
					if candidate.ID == "hypercore-mainnet" {
						network = candidate
					}
				}
				var hypeAsset model.Asset
				for _, asset := range network.Assets {
					if asset.Symbol == "HYPE" {
						hypeAsset = asset
					}
				}
				if hypeAsset.ID == "" {
					t.Fatal("registered Core HYPE fixture missing")
				}
				owned := model.Account{ID: "owned-hypercore", Network: network.ID, Family: network.Family, Address: "0x1111111111111111111111111111111111111111"}
				state := readPublicState(t, path)
				state["accounts"] = []model.Account{api.source, api.target, owned}
				writePublicState(t, path, state)
				adapter.networks = append(adapter.networks, network)
				if mode == "hypercore-source" {
					request["sourceAccountId"], request["sourceAssetId"] = owned.ID, hypeAsset.ID
				} else {
					request["targetAccountId"], request["targetAssetId"] = owned.ID, hypeAsset.ID
				}
			case "foreign-service-chain":
				coin := api.coins["HYPE"]
				coin.Chains[0].Chain = "HYPERCORE"
				api.coins["HYPE"] = coin
				deposit := api.deposits["HYPE"]
				deposit.Chain = "HYPERCORE"
				api.deposits["HYPE"] = deposit
			case "disabled-deposit":
				coin := api.coins["HYPE"]
				coin.Chains[0].ChainDeposit = "0"
				api.coins["HYPE"] = coin
			case "disabled-withdrawal":
				coin := api.coins["HYPE"]
				coin.Chains[0].ChainWithdraw = "0"
				api.coins["HYPE"] = coin
			case "wrong-native-contract":
				coin := api.coins["HYPE"]
				coin.Chains[0].ContractAddress = "0x3333333333333333333333333333333333333333"
				api.coins["HYPE"] = coin
			}
			if _, err := c.handle(message("exchangeAutomaticSwapQuote", request)); err == nil {
				t.Fatal("unreviewed, suspended or foreign HYPE route was quoted", mode)
			}
			if adapter.prepares != 0 || adapter.submits != 0 || api.posts != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("unsupported HYPE route gained deposit or exchange authority", mode)
			}
		})
	}
}

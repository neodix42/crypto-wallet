package walletcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

// These fixtures exercise real route matching, original-ID reconciliation and
// exact decimal budgets across different wallet ledgers. They never connect to
// a venue, hold a secret or send an actual chain transaction.
type automaticDestinationAPI struct {
	*automaticFixtureAPI
	source, target  model.Account
	coins           map[string]bybit.Coin
	deposits        map[string]bybit.Deposit
	addressStatus   int
	addressVerified int
}

func (a *automaticDestinationAPI) CoinInfo(_ context.Context, coin string) (bybit.Coin, error) {
	return a.coins[coin], nil
}

func (a *automaticDestinationAPI) DepositAddress(_ context.Context, coin, _ string) (bybit.Deposit, error) {
	return a.deposits[coin], nil
}

func (a *automaticDestinationAPI) DepositRecords(_ context.Context, coin, identity, _ string) (bybit.DepositPage, error) {
	deposit := a.deposits[coin]
	return bybit.DepositPage{Rows: []bybit.DepositRecord{{Coin: coin, Chain: deposit.Chain, TxID: identity, Amount: a.depositAmount, DepositFee: "0", Status: 3, DepositType: "0", ToAddress: deposit.Address, FromAddress: a.source.Address, Tag: deposit.Tag, TravelRuleStatus: 0}}}, nil
}

func (a *automaticDestinationAPI) WithdrawalAddresses(_ context.Context, chain, _ string) (bybit.WithdrawalAddressPage, error) {
	return bybit.WithdrawalAddressPage{Rows: []bybit.WithdrawalAddress{{Coin: "baseCoin", Chain: chain, Address: a.target.Address, AddressType: 0, Status: a.addressStatus, Verified: a.addressVerified}}}, nil
}

func (a *automaticDestinationAPI) WithdrawalRecords(_ context.Context, coin, id, _ string) (bybit.WithdrawalPage, error) {
	fee := a.coins[coin].Chains[0].WithdrawFee
	value, err := automaticSwapSubtract(a.withdrawal.Amount, fee)
	if err != nil {
		return bybit.WithdrawalPage{}, err
	}
	return bybit.WithdrawalPage{Rows: []bybit.WithdrawalRecord{{WithdrawID: id, Coin: coin, Chain: a.withdrawal.Chain, Amount: value, WithdrawFee: fee, Status: "success", ToAddress: a.withdrawal.Address, WithdrawType: 0}}}, nil
}

type automaticDestinationAdapter struct{ *publicAdapter }

func (a *automaticDestinationAdapter) Reconcile(ctx context.Context, plan model.Plan, signed model.Signed) (model.Receipt, error) {
	receipt, err := a.publicAdapter.Reconcile(ctx, plan, signed)
	if plan.Account.Family == "ton" {
		receipt.Block = strings.Repeat("a", 64)
	}
	return receipt, err
}

func automaticDestinationCoordinator(t *testing.T, side string) (*core, *automaticDestinationAPI, *publicAdapter, string, map[string]string) {
	t.Helper()
	c, old, adapter, path := automaticCoordinator(t)
	tonWallet := model.Account{ID: "owned-ton", Family: "ton", Network: "ton-mainnet", Address: "UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ"}
	aptWallet := model.Account{ID: "owned-apt", Family: "aptos", Network: "aptos-mainnet", Address: "0x" + strings.Repeat("3", 64)}
	adapter.networks = []model.Network{
		{ID: "ton-mainnet", Family: "ton", Assets: []model.Asset{{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}, {ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}}},
		{ID: "aptos-mainnet", Family: "aptos", Assets: []model.Asset{{ID: "aptos-mainnet:native", Symbol: "APT", Decimals: 8}}},
	}
	c.adapters = []model.Adapter{&automaticDestinationAdapter{adapter}}
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{tonWallet, aptWallet}
	writePublicState(t, path, state)
	chain := func(id, name, contract, precision, fee string) bybit.Chain {
		return bybit.Chain{Chain: id, ChainType: name, ContractAddress: contract, ChainDeposit: "1", ChainWithdraw: "1", DepositMin: "0.001", WithdrawMin: "0.01", WithdrawMax: "100000", WithdrawFee: fee, WithdrawPercentageFee: "0", MinAccuracy: precision}
	}
	api := &automaticDestinationAPI{automaticFixtureAPI: old, source: tonWallet, target: aptWallet, addressVerified: 1,
		coins: map[string]bybit.Coin{
			"USDT": {Coin: "USDT", Chains: []bybit.Chain{chain("TON", "TON", ton.USDTMaster, "6", "0.1")}},
			"APT":  {Coin: "APT", Chains: []bybit.Chain{chain("APTOS", "Aptos", "", "8", "0.01")}},
		},
		deposits: map[string]bybit.Deposit{
			"USDT": {Chain: "TON", ChainType: "TON", ContractAddress: ton.USDTMaster, Address: address.NewAddress(0, 0, []byte(strings.Repeat("\x02", 32))).String(), Tag: "1234567", MemoPresent: true},
			"APT":  {Chain: "APTOS", ChainType: "Aptos", Address: "0x" + strings.Repeat("4", 64), MemoPresent: true},
		},
	}
	request := map[string]string{"sourceAccountId": tonWallet.ID, "sourceAssetId": "ton-mainnet:USDT", "targetAccountId": aptWallet.ID, "targetAssetId": "aptos-mainnet:native", "withdrawalChain": "APTOS", "amount": "200", "slippage": "0.5", "symbol": "APTUSDT", "side": side}
	api.depositAmount = "200"
	if side == "Sell" {
		api.source, api.target = aptWallet, tonWallet
		request["sourceAccountId"], request["sourceAssetId"] = aptWallet.ID, "aptos-mainnet:native"
		request["targetAccountId"], request["targetAssetId"], request["withdrawalChain"] = tonWallet.ID, "ton-mainnet:USDT", "TON"
		request["amount"], api.depositAmount = "40", "40"
	}
	api.ticker = &bybit.Ticker{Symbol: "APTUSDT", LastPrice: "5", Bid1Price: "5", Ask1Price: "5"}
	api.balances["FUND:APT"] = "1000"
	if side == "Buy" {
		api.balances["FUND:APT"] = "0"
	} else {
		api.balances["FUND:USDT"] = "0"
	} // Withdrawal eligibility is independent of current funding.
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", Qty: api.order.Qty, MarketUnit: api.order.MarketUnit, IsLeverage: "0", OrderStatus: "Filled", CumExecQty: "40", CumExecValue: "200", CumExecFee: "0.2"}, nil
	}
	api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
		fee, coin := "0.04", "APT"
		if side == "Sell" {
			fee, coin = "0.2", "USDT"
		}
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", ExecID: "fill-1", ExecQty: "40", ExecValue: "200", ExecPrice: "5", ExecFee: fee, FeeCurrency: coin, ExtraFees: json.RawMessage(`""`)}}}, nil
	}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	return c, api, adapter, path, request
}

func TestAutomaticSwapSelectedCrossNetworkWalletUsesExactDestinationAndNetProceeds(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			c, api, adapter, path, request := automaticDestinationCoordinator(t, side)
			out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
			if err != nil {
				t.Fatal("different-network owned withdrawal wallet was refused", err)
			}
			quote := out.(automaticSwapView)
			if quote.ReturnAddress != api.target.Address || quote.TargetAccountID != api.target.ID || quote.WithdrawalNetwork != api.target.Network || quote.WithdrawalChain != request["withdrawalChain"] || quote.SourceAccountID != api.source.ID || adapter.prepares != 1 || api.posts != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("read-only quote lost selected source/destination scope", quote)
			}
			automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			policy := readPublicState(t, path)["automaticPolicy"].(map[string]any)
			if policy["targetAccountId"] != api.target.ID || policy["withdrawalChain"] != quote.WithdrawalChain || policy["withdrawalChainType"] != api.coins[quote.TargetCoin].Chains[0].ChainType {
				t.Fatal("workflow approval changed the selected destination", policy)
			}
			var result automaticSwapView
			for range 5 {
				result = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if result.State == "STOPPED" {
					t.Fatal("selected-wallet workflow stopped", result)
				}
			}
			wantDebit := "39.96"
			if side == "Sell" {
				wantDebit = "199.8"
			}
			if result.State != "COMPLETED" || result.Progress != 5 || api.withdrawal.Address != api.target.Address || api.withdrawal.Chain != quote.WithdrawalChain || api.withdrawal.Amount != wantDebit || api.transfer.Amount != wantDebit || api.posts != 4 || adapter.submits != 1 {
				t.Fatal("withdrawal did not use selected wallet and actual net proceeds", result, api.withdrawal, api.transfer)
			}
			operations := readPublicState(t, path)["exchangeOps"].([]any)
			for index, raw := range operations {
				op := raw.(map[string]any)
				want := api.target.ID
				if index == 0 || index == 1 && side == "Sell" {
					want = api.source.ID
				}
				if op["accountId"] != want {
					t.Fatal("stage was attributed to another wallet", index, op)
				}
			}
		})
	}
}

func TestAutomaticSwapSelectedDestinationRefusesForeignGroupChainAndEligibilityBeforeDeposit(t *testing.T) {
	for _, failure := range []string{"foreign-group", "hidden-wallet", "wrong-chain", "wrong-asset", "withdraw-disabled", "address-locked", "address-unverified"} {
		t.Run(failure, func(t *testing.T) {
			c, api, adapter, path, request := automaticDestinationCoordinator(t, "Buy")
			switch failure {
			case "foreign-group", "hidden-wallet":
				state := readPublicState(t, path)
				var accounts []model.Account
				raw, _ := json.Marshal(state["accounts"])
				_ = json.Unmarshal(raw, &accounts)
				if failure == "foreign-group" {
					accounts[1].Index = 1
				} else {
					accounts[1].Hidden = true
				}
				state["accounts"] = accounts
				writePublicState(t, path, state)
			case "wrong-chain":
				request["withdrawalChain"] = "TON"
			case "wrong-asset":
				request["targetAssetId"] = "ton-mainnet:USDT"
			case "withdraw-disabled":
				coin := api.coins["APT"]
				coin.Chains[0].ChainWithdraw = "0"
				api.coins["APT"] = coin
			case "address-locked":
				api.addressStatus = 1
			case "address-unverified":
				api.addressVerified = 0
			}
			if _, err := c.handle(message("exchangeAutomaticSwapQuote", request)); err == nil {
				t.Fatal("ineligible selection supplied an executable quote", failure)
			}
			if api.posts != 0 || adapter.prepares != 0 || adapter.submits != 0 || len(readPublicState(t, path)["ops"].([]any)) != 0 {
				t.Fatal("ineligible selected destination prepared or sent a deposit")
			}
		})
	}
}

func TestAutomaticSwapSelectedDestinationChangesStopBeforeDepositOrWithdrawal(t *testing.T) {
	for _, stage := range []string{"deposit", "withdrawal"} {
		for _, change := range []string{"disabled", "fee", "precision", "address", "locked"} {
			t.Run(stage+"/"+change, func(t *testing.T) {
				c, api, adapter, path, request := automaticDestinationCoordinator(t, "Buy")
				out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
				if err != nil {
					t.Fatal(err)
				}
				quote := out.(automaticSwapView)
				if stage == "withdrawal" {
					automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
					for range 4 {
						if result := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID); result.State == "STOPPED" {
							t.Fatal(result)
						}
					}
				}
				coin := api.coins["APT"]
				switch change {
				case "disabled":
					coin.Chains[0].ChainWithdraw = "0"
				case "fee":
					coin.Chains[0].WithdrawFee = "1"
				case "precision":
					coin.Chains[0].MinAccuracy = "6"
				case "address":
					state := readPublicState(t, path)
					var accounts []model.Account
					raw, _ := json.Marshal(state["accounts"])
					_ = json.Unmarshal(raw, &accounts)
					accounts[1].Address = "0x" + strings.Repeat("5", 64)
					state["accounts"] = accounts
					writePublicState(t, path, state)
				case "locked":
					api.addressStatus = 1
				}
				api.coins["APT"] = coin
				method, wantPosts, wantSubmits := "exchangeAutomaticSwapExecute", 0, 0
				if stage == "withdrawal" {
					method, wantPosts, wantSubmits = "exchangeAutomaticSwapTick", 3, 1
				}
				result := automaticCall(t, c, method, quote.ID)
				if result.State != "STOPPED" || api.posts != wantPosts || adapter.submits != wantSubmits || api.withdrawal.RequestID != "" || result.ReturnAddress != quote.ReturnAddress {
					t.Fatal("changed route sent funds or replaced selected destination", result, api.posts, adapter.submits)
				}
			})
		}
	}
}

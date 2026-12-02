package walletcore

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

// All identities, amounts and provider state here are synthetic. The TON
// adapter's independent BOC/TVM tests establish the provenance of these typed
// receipt fields; these tests exercise the actual five-stage coordinator.
type automaticTONCreditAPI struct {
	*automaticDestinationAPI
	credited   bool
	creditHash string
	queries    []string
	moves      []bybit.TransferRequest
}

func (a *automaticTONCreditAPI) DepositRecords(_ context.Context, coin, identity, cursor string) (bybit.DepositPage, error) {
	a.queries = append(a.queries, identity)
	if !a.credited || identity != "" && identity != a.creditHash {
		return bybit.DepositPage{Rows: []bybit.DepositRecord{}}, nil
	}
	deposit := a.deposits[coin]
	return bybit.DepositPage{Rows: []bybit.DepositRecord{{ID: "synthetic-original-1000-credit", Coin: coin, Chain: deposit.Chain, TxID: a.creditHash, Amount: "1000", DepositFee: "0", Status: 10012, DepositType: "0", ToAddress: deposit.Address, FromAddress: a.source.Address, Tag: deposit.Tag}}}, nil
}

func (a *automaticTONCreditAPI) shift(coin, from, to, quantity string) error {
	value, err := exchangeAtomic(quantity)
	if err != nil {
		return err
	}
	source, err := exchangeAtomic(a.balances[from+":"+coin])
	if err != nil {
		return err
	}
	target := new(big.Int)
	if to != "" {
		target, err = exchangeAtomic(a.balances[to+":"+coin])
		if err != nil {
			return err
		}
	}
	if source.Cmp(value) < 0 {
		return fmt.Errorf("synthetic custody budget exceeded")
	}
	a.balances[from+":"+coin], err = exchangeDecimal(new(big.Int).Sub(source, value))
	if err != nil {
		return err
	}
	if to != "" {
		a.balances[to+":"+coin], err = exchangeDecimal(new(big.Int).Add(target, value))
	}
	return err
}

func (a *automaticTONCreditAPI) Transfer(ctx context.Context, request bybit.TransferRequest) (bybit.TransferAcknowledgement, error) {
	ack, err := a.automaticDestinationAPI.Transfer(ctx, request)
	if err == nil {
		err = a.shift(request.Coin, request.FromAccountType, request.ToAccountType, request.Amount)
		a.moves = append(a.moves, request)
	}
	return ack, err
}
func (a *automaticTONCreditAPI) TransferStatus(_ context.Context, id string) (*bybit.TransferRecord, error) {
	// This fixture models actual debit/credit arithmetic. The generic fixture
	// deliberately seeds a large destination balance for unrelated scenarios.
	if a.transfer.TransferID == "" {
		return nil, nil
	}
	return &bybit.TransferRecord{TransferID: id, Coin: a.transfer.Coin, Amount: a.transfer.Amount, FromAccountType: a.transfer.FromAccountType, ToAccountType: a.transfer.ToAccountType, Status: "SUCCESS"}, nil
}
func (a *automaticTONCreditAPI) CreateOrder(ctx context.Context, order bybit.SpotOrder) (bybit.OrderAcknowledgement, error) {
	ack, err := a.automaticDestinationAPI.CreateOrder(ctx, order)
	if err == nil {
		err = a.shift("USDT", "UNIFIED", "", order.Qty)
		a.balances["UNIFIED:APT"] = "199.8"
	}
	return ack, err
}
func (a *automaticTONCreditAPI) Withdraw(ctx context.Context, request bybit.WithdrawalRequest) (bybit.WithdrawalAcknowledgement, error) {
	ack, err := a.automaticDestinationAPI.Withdraw(ctx, request)
	if err == nil {
		err = a.shift(request.Coin, "FUND", "", request.Amount)
	}
	return ack, err
}

func automaticTON1000Coordinator(t *testing.T, leg string) (*core, *automaticTONCreditAPI, *publicAdapter, string, map[string]string) {
	t.Helper()
	c, base, adapter, path, request := automaticDestinationCoordinator(t, "Buy")
	request["amount"] = "1000"
	api := &automaticTONCreditAPI{automaticDestinationAPI: base}
	api.balances = map[string]string{"FUND:USDT": "1535.606", "UNIFIED:USDT": "0", "FUND:APT": "0", "UNIFIED:APT": "0"}
	api.depositAmount = "1000"
	instrument := bybit.Instrument{Symbol: "APTUSDT", BaseCoin: "APT", QuoteCoin: "USDT", Status: "Trading"}
	instrument.LotSizeFilter.BasePrecision = "0.00000001"
	instrument.LotSizeFilter.QuotePrecision = "0.000001"
	instrument.LotSizeFilter.MinOrderAmt = "5"
	instrument.LotSizeFilter.MaxMarketOrderQty = "100000"
	instrument.PriceFilter.TickSize = "0.001"
	api.instrument = &instrument
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Buy", OrderType: "Market", Qty: api.order.Qty, MarketUnit: "quoteCoin", IsLeverage: "0", OrderStatus: "Filled", CumExecQty: "200", CumExecValue: "1000", CumExecFee: "0.2"}, nil
	}
	api.executions = func(symbol, link, cursor string) (bybit.ExecutionPage, error) {
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Buy", OrderType: "Market", ExecID: "synthetic-fill-1000", ExecQty: "200", ExecValue: "1000", ExecPrice: "5", ExecFee: "0.2", FeeCurrency: "APT", ExtraFees: json.RawMessage(`""`)}}}, nil
	}
	receipt := model.Receipt{State: "CONFIRMED", Block: strings.Repeat("a", 64), SourceTransaction: strings.Repeat("b", 64), SourceTokenTransaction: strings.Repeat("c", 64)}
	api.creditHash = receipt.SourceTokenTransaction
	if leg == "notification" {
		receipt.NotificationTransaction = strings.Repeat("d", 64)
		api.creditHash = receipt.NotificationTransaction
	}
	if leg == "raw-base64" {
		raw, _ := hex.DecodeString(receipt.SourceTokenTransaction)
		api.creditHash = base64.RawURLEncoding.EncodeToString(raw)
	}
	if leg == "foreign" {
		api.creditHash = strings.Repeat("e", 64)
	}
	c.adapters = []model.Adapter{&wizardTONReceiptAdapter{publicAdapter: adapter, receipt: receipt}}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	return c, api, adapter, path, request
}

func TestAutomatic1000USDTFromTONBuysAPTWithoutSpendingExistingFunding(t *testing.T) {
	for _, leg := range []string{"source-token", "notification", "raw-base64"} {
		t.Run(leg, func(t *testing.T) {
			c, api, adapter, path, request := automaticTON1000Coordinator(t, leg)
			out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
			if err != nil {
				t.Fatal(err)
			}
			quote := out.(automaticSwapView)
			if quote.Amount != "1000" || quote.Symbol != "APTUSDT" || quote.Side != "Buy" || api.posts != 0 {
				t.Fatal("quote changed the approved1000USDT input", quote)
			}
			automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			api.balances["FUND:USDT"] = "2535.606" // Credit visible, exact provider record not indexed yet.
			for range 2 {
				waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if waiting.Stage != 1 || waiting.State != "WAITING" || api.posts != 0 || adapter.submits != 1 {
					t.Fatal("balance growth substituted for original credit or repeated deposit", waiting)
				}
				check, found := automaticBalanceForStage(c.automaticSwap, 1)
				if !found || check.State != "WAITING" || check.BeforeFunding != "1535.606" || check.AfterFunding != "2535.606" || check.BeforeUnified != "0" || check.AfterUnified != "0" {
					t.Fatal("deposit balance corroboration lost its original baseline or invented credit", check)
				}
			}
			if leg == "source-token" {
				// Stop, lose the old coordinator, reopen and explicitly approve
				// the saved original. The already received deposit stays single.
				record := saveAutomaticFixtureRecord(t, c, path)
				automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
				c.automaticSwap = nil
				automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
				automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
				quote.ID = record.ID
			}
			api.credited = true
			firstCreditQuery := len(api.queries)
			var result automaticSwapView
			for range 5 {
				result = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
				if result.State == "STOPPED" {
					t.Fatal("exact source-token/notification credit could not advance", result)
				}
			}
			if result.State != "COMPLETED" || adapter.submits != 1 || api.posts != 4 || len(api.moves) != 2 || api.moves[0].Amount != "1000" || api.moves[0].Coin != "USDT" || api.order.Qty != "1000" || api.order.MarketUnit != "quoteCoin" || api.order.Symbol != "APTUSDT" {
				t.Fatal("workflow repeated a stage or spent unrelated funds", result, api.moves, api.order)
			}
			if api.balances["FUND:USDT"] != "1535.606" || api.balances["UNIFIED:USDT"] != "0" || api.moves[1].Amount != "199.8" || api.withdrawal.Amount != "199.8" || api.withdrawal.Address != api.target.Address || api.withdrawal.Chain != "APTOS" {
				t.Fatal("original holdings or actual net proceeds changed", api.balances, api.moves, api.withdrawal)
			}
			if api.queries[firstCreditQuery] != strings.Repeat("c", 64) {
				t.Fatal("checked sender token-wallet transaction was not queried first", api.queries)
			}
			if len(result.BalanceChecks) != 4 {
				t.Fatal("completed flow lost requested custody comparisons", result.BalanceChecks)
			}
			for _, expected := range []struct {
				stage                                  int
				coin, beforeF, beforeU, afterF, afterU string
			}{
				{1, "USDT", "1535.606", "0", "2535.606", "0"},
				{2, "USDT", "2535.606", "0", "1535.606", "1000"},
				{4, "APT", "0", "199.8", "199.8", "0"},
				{5, "APT", "199.8", "0", "0", "0"},
			} {
				check, found := automaticBalanceForStage(c.automaticSwap, expected.stage)
				if !found || check.State != "MATCHED" || check.Coin != expected.coin || check.BeforeFunding != expected.beforeF || check.BeforeUnified != expected.beforeU || check.AfterFunding != expected.afterF || check.AfterUnified != expected.afterU || check.OperationID != result.Steps[expected.stage-1].OperationID {
					t.Fatal("balance comparison changed its original stage, amount or custody account", expected, check)
				}
			}
		})
	}
}

func TestAutomaticTONFundingIncreaseCannotCreditAForeignTransaction(t *testing.T) {
	c, api, adapter, _, request := automaticTON1000Coordinator(t, "foreign")
	out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
	if err != nil {
		t.Fatal(err)
	}
	quote := out.(automaticSwapView)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	api.balances["FUND:USDT"], api.credited = "2535.606", true
	for range 3 {
		view := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
		if view.Stage != 1 || view.State != "WAITING" || api.posts != 0 || adapter.submits != 1 {
			t.Fatal("unrelated deposit claimed as the original", view)
		}
	}
}

package walletcore

import (
	"context"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
)

// These independent rational calculations check economic bounds through the
// complete coordinator. They do not call the execution-slippage selector.
func automaticSlipRat(t *testing.T, text string) *big.Rat {
	t.Helper()
	value, ok := new(big.Rat).SetString(text)
	if !ok {
		t.Fatal("invalid synthetic decimal", text)
	}
	return value
}

func automaticSlipRound(value *big.Rat, precision uint8, up bool) *big.Rat {
	scale := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(precision)), nil)
	numerator := new(big.Int).Mul(value.Num(), scale)
	whole, remainder := new(big.Int), new(big.Int)
	whole.QuoRem(numerator, value.Denom(), remainder)
	if up && remainder.Sign() != 0 {
		whole.Add(whole, big.NewInt(1))
	}
	return new(big.Rat).SetFrac(whole, scale)
}

func automaticSlipDecimal(value *big.Rat) string {
	return strings.TrimRight(strings.TrimRight(value.FloatString(18), "0"), ".")
}

func automaticSlipWorst(t *testing.T, side, input, price, rate string, basisPoints int, precision uint8) *big.Rat {
	t.Helper()
	quantity, mark := automaticSlipRat(t, input), automaticSlipRat(t, price)
	if side == "Buy" {
		quantity.Quo(quantity, new(big.Rat).Mul(mark, big.NewRat(int64(10000+basisPoints), 10000)))
	} else {
		quantity.Mul(quantity, new(big.Rat).Mul(mark, big.NewRat(int64(10000-basisPoints), 10000)))
	}
	quantity.Mul(quantity, new(big.Rat).Sub(big.NewRat(1, 1), automaticSlipRat(t, rate)))
	return automaticSlipRound(quantity, precision, false)
}

func automaticSlipPriceWithin(t *testing.T, side, reference, current string, basisPoints, approved int) bool {
	t.Helper()
	if reference == "" {
		return true
	}
	limit, worst := automaticSlipRat(t, reference), automaticSlipRat(t, current)
	if side == "Buy" {
		limit.Mul(limit, big.NewRat(int64(10000+approved), 10000))
		worst.Mul(worst, big.NewRat(int64(10000+basisPoints), 10000))
		return worst.Cmp(limit) <= 0
	}
	limit.Mul(limit, big.NewRat(int64(10000-approved), 10000))
	worst.Mul(worst, big.NewRat(int64(10000-basisPoints), 10000))
	return worst.Cmp(limit) >= 0
}

func automaticSlipExpectedGrid(t *testing.T, side, input, price, rate, minimum string, precision uint8, reference ...string) int {
	t.Helper()
	floor := automaticSlipRat(t, minimum)
	quotedPrice := ""
	if len(reference) > 0 {
		quotedPrice = reference[0]
	}
	for basisPoints := 50; basisPoints >= 1; basisPoints-- {
		if automaticSlipPriceWithin(t, side, quotedPrice, price, basisPoints, 50) && automaticSlipWorst(t, side, input, price, rate, basisPoints, precision).Cmp(floor) >= 0 {
			return basisPoints
		}
	}
	return 0
}

type automaticSlipAPI struct {
	*automaticNativeMatrixAPI
	pendingOrder bool
}

func (a *automaticSlipAPI) FindOrder(ctx context.Context, symbol, link string) (*bybit.Order, error) {
	if a.pendingOrder {
		return nil, nil
	}
	return a.fixtureExchangeAPI.FindOrder(ctx, symbol, link)
}

func automaticSlipCoordinator(t *testing.T, side string, precision uint8) (*core, *automaticSlipAPI, *publicAdapter, string, map[string]string) {
	t.Helper()
	c, base, adapter, path, request := automaticDestinationCoordinator(t, side)
	input := "100"
	if side == "Sell" {
		input = "40"
	}
	api := &automaticSlipAPI{automaticNativeMatrixAPI: &automaticNativeMatrixAPI{automaticDestinationAPI: base, baseCoin: "APT", side: side, originalAmount: input}}
	api.balances = map[string]string{"FUND:USDT": "1535.606", "UNIFIED:USDT": "11", "FUND:APT": "7", "UNIFIED:APT": "2"}
	request["amount"] = input
	request["slippage"] = "0.50"
	api.coins["APT"].Chains[0].MinAccuracy = fmt.Sprint(precision)
	if side == "Sell" && precision < 6 {
		api.coins["USDT"].Chains[0].MinAccuracy = fmt.Sprint(precision)
	}
	instrument := bybit.Instrument{Symbol: "APTUSDT", BaseCoin: "APT", QuoteCoin: "USDT", Status: "Trading"}
	instrument.LotSizeFilter.BasePrecision, instrument.LotSizeFilter.QuotePrecision = "0.00000001", "0.000001"
	instrument.LotSizeFilter.MinOrderAmt, instrument.LotSizeFilter.MaxMarketOrderQty, instrument.PriceFilter.TickSize = "5", "100000", "0.0001"
	api.instrument = &instrument
	api.ticker = &bybit.Ticker{Symbol: "APTUSDT", LastPrice: "3.757", Bid1Price: "3.757", Ask1Price: "3.757"}
	api.fee = &bybit.FeeRate{Symbol: "APTUSDT", TakerFeeRate: "0.001", MakerFeeRate: "0.001"}
	api.findOrder = func(symbol, link string) (*bybit.Order, error) {
		return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", Qty: api.order.Qty, MarketUnit: api.order.MarketUnit, IsLeverage: "0", OrderStatus: "Filled", CumExecQty: api.baseQuantity, CumExecValue: api.quoteQuantity}, nil
	}
	api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: side, OrderType: "Market", ExecID: "slippage-actual-fill", ExecQty: api.baseQuantity, ExecValue: api.quoteQuantity, ExecPrice: api.price, ExecFee: api.tradeFee, FeeCurrency: c.automaticSwap.target.Symbol, ExtraFees: json.RawMessage(`""`)}}}, nil
	}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	return c, api, adapter, path, request
}

func automaticSlipFreshFill(t *testing.T, api *automaticSlipAPI, price, rate string) {
	t.Helper()
	api.price = price
	api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = price, price, price
	api.fee.TakerFeeRate = rate
	input := automaticSlipRat(t, api.originalAmount)
	gross, precision := new(big.Rat), uint8(6)
	if api.side == "Buy" {
		gross = automaticSlipRound(new(big.Rat).Quo(input, automaticSlipRat(t, price)), 8, false)
		api.baseQuantity, api.quoteQuantity, precision = automaticSlipDecimal(gross), api.originalAmount, 8
	} else {
		gross.Mul(input, automaticSlipRat(t, price))
		api.baseQuantity, api.quoteQuantity = api.originalAmount, automaticSlipDecimal(gross)
	}
	fee := automaticSlipRound(new(big.Rat).Mul(gross, automaticSlipRat(t, rate)), precision, true)
	api.tradeFee, api.netOutput = automaticSlipDecimal(fee), automaticSlipDecimal(new(big.Rat).Sub(gross, fee))
}

func automaticSlipReachTrade(t *testing.T, c *core, api *automaticSlipAPI, request map[string]string) automaticSwapView {
	t.Helper()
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
	ready := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	if ready.Stage != 3 || ready.Progress != 2 || api.posts != 1 || ready.Steps[0].OperationID == "" || ready.Steps[1].OperationID == "" {
		t.Fatal("fixture did not retain confirmed original deposit and Funding transfer", ready)
	}
	return ready
}

func TestAutomaticTradeSmallPriceMovesPreserveAbsoluteFloorWithBoundedSlippage(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, change := range []string{"tiny-adverse", "favorable", "unchanged", "higher-fee", "coarse-withdrawal-precision"} {
			t.Run(side+"/"+change, func(t *testing.T) {
				precision := uint8(8)
				if change == "coarse-withdrawal-precision" {
					precision = 3
				}
				c, api, adapter, path, request := automaticSlipCoordinator(t, side, precision)
				ready := automaticSlipReachTrade(t, c, api, request)
				minimum, approved := c.automaticSwap.minimumTradeOutput, c.automaticSwap.slippage
				price, rate := "3.757", "0.001"
				if change == "tiny-adverse" || change == "coarse-withdrawal-precision" {
					price = "3.758"
					if side == "Sell" {
						price = "3.756"
					}
				} else if change == "favorable" {
					price = "3.756"
					if side == "Sell" {
						price = "3.758"
					}
				} else if change == "higher-fee" {
					rate = "0.0011"
				}
				automaticSlipFreshFill(t, api, price, rate)
				outputPrecision := c.automaticSwap.withdrawPrecision
				expected := automaticSlipExpectedGrid(t, side, api.originalAmount, price, rate, minimum, outputPrecision, c.automaticSwap.view.QuotePrice)
				if expected == 0 {
					t.Fatal("positive control does not fit its original absolute floor")
				}
				traded := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
				if traded.State == "STOPPED" || traded.Stage != 4 || api.posts != 2 || api.order.OrderLinkID == "" {
					t.Fatal("small acceptable market movement incorrectly stopped the funded workflow", traded)
				}
				actual, parsed := new(big.Rat).SetString(api.order.SlippageTolerance)
				if !parsed || actual.Cmp(big.NewRat(int64(expected), 100)) != 0 || actual.Sign() <= 0 || actual.Cmp(automaticSlipRat(t, approved)) > 0 {
					t.Fatal("execution did not choose the largest permitted percent step", api.order.SlippageTolerance, expected)
				}
				if automaticSlipWorst(t, side, api.originalAmount, price, rate, expected, outputPrecision).Cmp(automaticSlipRat(t, minimum)) < 0 || c.automaticSwap.minimumTradeOutput != minimum || c.automaticSwap.slippage != approved {
					t.Fatal("execution widened slippage or lowered the frozen minimum")
				}
				policy := readPublicState(t, path)["automaticPolicy"].(map[string]any)
				if policy["minimumReceive"] != minimum || policy["slippage"] != approved {
					t.Fatal("execution rewrote the privately approved workflow bounds", policy)
				}
				final := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
				final = automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
				budget := automaticSlipRound(automaticSlipRat(t, api.netOutput), outputPrecision, false)
				if final.State != "COMPLETED" || adapter.submits != 1 || api.posts != 4 || api.withdrawal.Amount != automaticSlipDecimal(budget) || final.Steps[0].OperationID != ready.Steps[0].OperationID || final.Steps[1].OperationID != ready.Steps[1].OperationID {
					t.Fatal("accepted market movement changed original operations or actual net-fill budget", final)
				}
			})
		}
	}
}

func TestAutomaticTradeRefusesMovesBelowAbsoluteFloorOrPositivePercentGrid(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, change := range []string{"price-outside-floor", "no-positive-grid", "fee-outside-floor"} {
			t.Run(side+"/"+change, func(t *testing.T) {
				c, api, adapter, path, request := automaticSlipCoordinator(t, side, 8)
				ready := automaticSlipReachTrade(t, c, api, request)
				price, rate := "3.8", "0.001"
				if side == "Sell" {
					price = "3.73"
				}
				if change == "no-positive-grid" {
					price = "3.7756"
					if side == "Sell" {
						price = "3.7384"
					}
				} else if change == "fee-outside-floor" {
					price, rate = "3.757", "0.01"
				}
				minimum := c.automaticSwap.minimumTradeOutput
				automaticSlipFreshFill(t, api, price, rate)
				if automaticSlipExpectedGrid(t, side, api.originalAmount, price, rate, minimum, c.automaticSwap.withdrawPrecision) != 0 {
					t.Fatal("negative control still admits a positive percent step")
				}
				stopped := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
				if stopped.State != "STOPPED" || stopped.Code != "EXCHANGE_AUTOMATIC_PRICE_LIMIT" || stopped.Stage != 3 || stopped.Steps[2].OperationID != "" || api.posts != 1 || adapter.submits != 1 || independentExchangeOperationCount(t, path) != 1 || c.automaticSwap.minimumTradeOutput != minimum {
					t.Fatal("out-of-bound market created an order or changed its original floor", stopped)
				}
			})
		}
	}
}

func TestAutomaticTradeStageThreeResumePreservesFundedOriginalsAndPendingOrder(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, state := range []string{"before-order", "pending-original-order"} {
			t.Run(side+"/"+state, func(t *testing.T) {
				c, api, adapter, path, request := automaticSlipCoordinator(t, side, 8)
				ready := automaticSlipReachTrade(t, c, api, request)
				minimum, approved := c.automaticSwap.minimumTradeOutput, c.automaticSwap.slippage
				price := "3.758"
				if side == "Sell" {
					price = "3.756"
				}
				automaticSlipFreshFill(t, api, price, "0.001")
				pendingID, sentTolerance, posts := "", "", 1
				if state == "pending-original-order" {
					api.pendingOrder = true
					waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
					pendingID, sentTolerance, posts = waiting.Steps[2].OperationID, api.order.SlippageTolerance, 2
					if waiting.State != "WAITING" || waiting.Stage != 3 || pendingID == "" || api.posts != posts {
						t.Fatal("market-order acknowledgement did not retain its original pending identity", waiting)
					}
				}
				record := saveAutomaticFixtureRecord(t, c, path)
				// Preserve the actual stage2 checkpoint and the stage3 pending
				// request shape used by the real signer recovery record.
				record.StageAmounts[1] = c.automaticSwap.inputBudget
				if record.PendingStage == 3 {
					record.PendingAmount = ""
				}
				data := readPublicState(t, path)
				data["automaticRecords"] = []any{record}
				writePublicState(t, path, data)
				automaticCall(t, c, "exchangeAutomaticSwapCancel", ready.ID)
				c.automaticSwap = nil
				opened := automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
				resumed := automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
				if opened.State != "STOPPED" || resumed.Stage != 3 || api.posts != posts || adapter.submits != 1 || c.automaticSwap.minimumTradeOutput != minimum || c.automaticSwap.slippage != approved || resumed.Steps[0].OperationID != ready.Steps[0].OperationID || resumed.Steps[1].OperationID != ready.Steps[1].OperationID {
					t.Fatal("resume replayed funded stages or rewrote the approved bounds", opened, resumed)
				}
				if state == "pending-original-order" {
					// Current prices can move after submission. Resume checks the
					// submitted order's actual fills and never builds a replacement.
					api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = "10", "10", "10"
					waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
					if waiting.Steps[2].OperationID != pendingID || api.posts != posts || waiting.Stage != 3 {
						t.Fatal("resume repriced or reposted an already acknowledged order", waiting)
					}
					api.pendingOrder = false
				}
				var final automaticSwapView
				for range 3 {
					final = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
				}
				if final.State != "COMPLETED" || api.posts != 4 || adapter.prepares != 1 || adapter.submits != 1 || len(api.moves) != 2 || final.Steps[0].OperationID != ready.Steps[0].OperationID || final.Steps[1].OperationID != ready.Steps[1].OperationID || c.automaticSwap.minimumTradeOutput != minimum {
					t.Fatal("resumed stage3 did not finish only the original bounded workflow", final)
				}
				if state == "pending-original-order" && (final.Steps[2].OperationID != pendingID || api.order.SlippageTolerance != sentTolerance) {
					t.Fatal("resumed order payload or identity changed after submission", final, api.order)
				}
			})
		}
	}
}

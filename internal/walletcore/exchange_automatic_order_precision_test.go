package walletcore

import (
	"context"
	"math/big"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
)

// The venue's order increments and the wallet's on-chain decimals are separate
// constraints. These fixtures retain the original credited amount while making
// the real coordinator reserve any amount a spot order cannot spend.
type automaticOrderPrecisionAPI struct {
	*automaticSlipAPI
	depositFee string
}

func (a *automaticOrderPrecisionAPI) DepositRecords(ctx context.Context, coin, identity, cursor string) (bybit.DepositPage, error) {
	page, err := a.automaticSlipAPI.DepositRecords(ctx, coin, identity, cursor)
	for i := range page.Rows {
		page.Rows[i].DepositFee = a.depositFee
	}
	return page, err
}

func (a *automaticOrderPrecisionAPI) CreateOrder(ctx context.Context, order bybit.SpotOrder) (bybit.OrderAcknowledgement, error) {
	ack, err := a.fixtureExchangeAPI.CreateOrder(ctx, order)
	spendCoin, receiveCoin, spent := "APT", "USDT", a.baseQuantity
	if order.Side == "Buy" {
		spendCoin, receiveCoin, spent = "USDT", "APT", a.quoteQuantity
	}
	if err == nil {
		err = a.adjust(spendCoin, "UNIFIED", spent, false)
	}
	if err == nil {
		err = a.adjust(receiveCoin, "UNIFIED", a.netOutput, true)
	}
	return ack, err
}

func automaticOrderPrecisionCoordinator(t *testing.T, side, fee string) (*core, *automaticOrderPrecisionAPI, *publicAdapter, string, map[string]string) {
	t.Helper()
	c, base, adapter, path, request := automaticSlipCoordinator(t, side, 8)
	api := &automaticOrderPrecisionAPI{automaticSlipAPI: base, depositFee: fee}
	// APT's current public lot is 0.01; its withdrawal precision is eight.
	// The coarser synthetic quote lot also exercises other supported pairs
	// whose quote order increment is coarser than six-decimal on-chain USDT.
	api.instrument.LotSizeFilter.BasePrecision = "0.01"
	api.instrument.LotSizeFilter.QuotePrecision = "0.01"
	if side == "Sell" {
		api.instrument.LotSizeFilter.QuotePrecision = "0.000001"
	}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return api, nil
	}
	return c, api, adapter, path, request
}

func automaticOrderPrecisionFloor(t *testing.T, value *big.Rat, increment string) *big.Rat {
	t.Helper()
	step := automaticSlipRat(t, increment)
	units := new(big.Rat).Quo(value, step)
	whole := new(big.Int).Quo(units.Num(), units.Denom())
	return new(big.Rat).Mul(new(big.Rat).SetInt(whole), step)
}

// This rational oracle deliberately does not use the production amount or
// slippage helpers. A Buy first receives a whole base lot, then pays its fee.
func automaticOrderPrecisionWorst(t *testing.T, api *automaticOrderPrecisionAPI, input, price string, basisPoints int, precision uint8) *big.Rat {
	t.Helper()
	quantity, mark := automaticSlipRat(t, input), automaticSlipRat(t, price)
	if api.side == "Buy" {
		quantity.Quo(quantity, new(big.Rat).Mul(mark, big.NewRat(int64(10000+basisPoints), 10000)))
		quantity = automaticOrderPrecisionFloor(t, quantity, api.instrument.LotSizeFilter.BasePrecision)
	} else {
		quantity.Mul(quantity, new(big.Rat).Mul(mark, big.NewRat(int64(10000-basisPoints), 10000)))
	}
	quantity.Mul(quantity, big.NewRat(999, 1000))
	return automaticSlipRound(quantity, precision, false)
}

func automaticOrderPrecisionFill(t *testing.T, api *automaticOrderPrecisionAPI, spend, price string) {
	t.Helper()
	api.price = price
	api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = price, price, price
	quantity, mark := automaticSlipRat(t, spend), automaticSlipRat(t, price)
	gross, precision := new(big.Rat), uint8(6)
	if api.side == "Buy" {
		gross = automaticOrderPrecisionFloor(t, new(big.Rat).Quo(quantity, mark), api.instrument.LotSizeFilter.BasePrecision)
		api.baseQuantity = automaticSlipDecimal(gross)
		// A whole base lot can consume less than the market Buy's quote cap.
		api.quoteQuantity = automaticSlipDecimal(new(big.Rat).Mul(gross, mark))
		precision = 8
	} else {
		api.baseQuantity = spend
		gross.Mul(quantity, mark)
		api.quoteQuantity = automaticSlipDecimal(gross)
	}
	fee := automaticSlipRound(new(big.Rat).Mul(gross, big.NewRat(1, 1000)), precision, true)
	api.tradeFee = automaticSlipDecimal(fee)
	api.netOutput = automaticSlipDecimal(new(big.Rat).Sub(gross, fee))
}

func automaticOrderPrecisionReachTrade(t *testing.T, c *core, api *automaticOrderPrecisionAPI, request map[string]string) automaticSwapView {
	t.Helper()
	out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
	if err != nil {
		t.Fatal("valid initial amount cannot be estimated", err)
	}
	quote := out.(automaticSwapView)
	price := api.ticker.Bid1Price
	if api.side == "Buy" {
		price = api.ticker.Ask1Price
	}
	expected := automaticOrderPrecisionWorst(t, api, api.originalAmount, price, 50, c.automaticSwap.withdrawPrecision)
	if automaticSlipRat(t, c.automaticSwap.minimumTradeOutput).Cmp(expected) != 0 {
		t.Fatal("preview did not reserve the venue's base receive lot before the fee", c.automaticSwap.minimumTradeOutput, expected.RatString())
	}
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	if err := api.creditOriginal(); err != nil {
		t.Fatal(err)
	}
	coin := "APT"
	if api.side == "Buy" {
		coin = "USDT"
	}
	if err := api.adjust(coin, "FUND", api.depositFee, false); err != nil {
		t.Fatal(err)
	}
	automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	ready := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	if ready.Stage != 3 || ready.Progress != 2 || api.posts != 1 || ready.Steps[0].OperationID == "" || ready.Steps[1].OperationID == "" || len(api.moves) != 1 || api.moves[0].Amount != c.automaticSwap.inputBudget {
		t.Fatal("fixture did not preserve exact net credit and original Funding transfer", ready)
	}
	return ready
}

func TestAutomaticOrderPrecisionUsesOnlyLegalCreditedLotsAndReservesDust(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, fee := range []string{"0", "0.000001"} {
			quoteLots := []string{"0.000001"}
			if side == "Buy" {
				quoteLots = append(quoteLots, "0.01")
			}
			for _, quoteLot := range quoteLots {
				t.Run(side+"/deposit-fee-"+fee+"/quote-lot-"+quoteLot, func(t *testing.T) {
					c, api, adapter, path, request := automaticOrderPrecisionCoordinator(t, side, fee)
					api.instrument.LotSizeFilter.QuotePrecision = quoteLot
					ready := automaticOrderPrecisionReachTrade(t, c, api, request)
					minimum, approved, credited := c.automaticSwap.minimumTradeOutput, c.automaticSwap.slippage, c.automaticSwap.inputBudget
					step, source, target, sourceBaseline := api.instrument.LotSizeFilter.BasePrecision, "APT", "USDT", "2"
					price := "3.758"
					if side == "Buy" {
						step, source, target, sourceBaseline, price = api.instrument.LotSizeFilter.QuotePrecision, "USDT", "APT", "11", "3.756"
						if quoteLot == "0.000001" {
							// The user's real APT market has six-decimal quote spend,
							// two-decimal base receive, and eight-decimal withdrawal.
							price = "3.758"
						}
					}
					spend := automaticSlipDecimal(automaticOrderPrecisionFloor(t, automaticSlipRat(t, credited), step))
					automaticOrderPrecisionFill(t, api, spend, price)
					traded := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
					if traded.Stage != 4 || traded.State == "STOPPED" || api.posts != 2 || api.order.Qty != spend || api.order.OrderLinkID == "" || c.automaticSwap.inputBudget != credited {
						t.Fatal("spot execution did not bound its spend to a legal original-credit lot", traded, api.order)
					}
					tolerance := automaticSlipRat(t, api.order.SlippageTolerance)
					if tolerance.Sign() <= 0 || tolerance.Cmp(automaticSlipRat(t, approved)) > 0 || c.automaticSwap.minimumTradeOutput != minimum || c.automaticSwap.slippage != approved || automaticSlipRat(t, api.netOutput).Cmp(automaticSlipRat(t, minimum)) < 0 {
						t.Fatal("precision reservation lowered the frozen minimum or widened authority", api.order, minimum)
					}
					expectedGrid := 0
					for grid := 50; grid > 0; grid-- {
						if automaticSlipPriceWithin(t, side, c.automaticSwap.view.QuotePrice, price, grid, 50) && automaticOrderPrecisionWorst(t, api, spend, price, grid, c.automaticSwap.withdrawPrecision).Cmp(automaticSlipRat(t, minimum)) >= 0 {
							expectedGrid = grid
							break
						}
					}
					if expectedGrid == 0 || tolerance.Cmp(big.NewRat(int64(expectedGrid), 100)) != 0 {
						t.Fatal("order did not use the largest base-lot-safe allowed slippage", api.order.SlippageTolerance, expectedGrid)
					}
					policy := readPublicState(t, path)["automaticPolicy"].(map[string]any)
					if policy["minimumReceive"] != minimum || policy["slippage"] != approved {
						t.Fatal("order precision changed the approved policy", policy)
					}
					final := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
					final = automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
					spent := api.baseQuantity
					if side == "Buy" {
						spent = api.quoteQuantity
					}
					reserved := new(big.Rat).Sub(automaticSlipRat(t, credited), automaticSlipRat(t, spent))
					expectedSource := new(big.Rat).Add(automaticSlipRat(t, sourceBaseline), reserved)
					if final.State != "COMPLETED" || api.posts != 4 || adapter.prepares != 1 || adapter.submits != 1 || len(api.moves) != 2 || final.Steps[0].OperationID != ready.Steps[0].OperationID || final.Steps[1].OperationID != ready.Steps[1].OperationID || api.withdrawal.Amount != api.netOutput {
						t.Fatal("precision handling replayed an original stage or spent more than actual net fills", final)
					}
					if automaticSlipRat(t, api.balances["UNIFIED:"+source]).Cmp(expectedSource) != 0 || api.balances["FUND:"+source] != map[string]string{"USDT": "1535.606", "APT": "7"}[source] || api.balances["FUND:"+target] != map[string]string{"USDT": "1535.606", "APT": "7"}[target] || api.balances["UNIFIED:"+target] != map[string]string{"USDT": "11", "APT": "2"}[target] {
						t.Fatal("precision dust or prior holdings escaped their original custody", api.balances, reserved.RatString())
					}
					if len(final.BalanceChecks) != 4 {
						t.Fatal("precision workflow lost independent balance comparisons", final.BalanceChecks)
					}
					for _, check := range final.BalanceChecks {
						if check.State != "MATCHED" {
							t.Fatal("exact original amount did not match its balance movement", check)
						}
					}
				})
			}
		}
	}
}

func TestAutomaticOrderPrecisionRefusesInvalidLotsOrFrozenFloorWithoutAnOrder(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, failure := range []string{"zero-lots", "below-minimum", "above-maximum", "rounding-breaks-frozen-floor"} {
			t.Run(side+"/"+failure, func(t *testing.T) {
				c, api, adapter, path, request := automaticOrderPrecisionCoordinator(t, side, "0.000001")
				ready := automaticOrderPrecisionReachTrade(t, c, api, request)
				minimum, credited := c.automaticSwap.minimumTradeOutput, c.automaticSwap.inputBudget
				code := "EXCHANGE_AUTOMATIC_ORDER_LIMIT"
				switch failure {
				case "zero-lots":
					if side == "Buy" {
						api.instrument.LotSizeFilter.QuotePrecision = "100"
					} else {
						api.instrument.LotSizeFilter.BasePrecision = "40"
					}
				case "below-minimum":
					api.instrument.LotSizeFilter.MinOrderAmt = "1000"
				case "above-maximum":
					api.instrument.LotSizeFilter.MaxMarketOrderQty = "1"
				case "rounding-breaks-frozen-floor":
					code = "EXCHANGE_AUTOMATIC_PRICE_LIMIT"
					if side == "Buy" {
						api.instrument.LotSizeFilter.QuotePrecision = "10"
					} else {
						api.instrument.LotSizeFilter.BasePrecision = "10"
					}
				}
				stopped := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
				if stopped.State != "STOPPED" || stopped.Stage != 3 || stopped.Code != code || stopped.Steps[2].OperationID != "" || api.posts != 1 || adapter.submits != 1 || independentExchangeOperationCount(t, path) != 1 || c.automaticSwap.minimumTradeOutput != minimum || c.automaticSwap.inputBudget != credited || stopped.Steps[0].OperationID != ready.Steps[0].OperationID || stopped.Steps[1].OperationID != ready.Steps[1].OperationID {
					t.Fatal("unexecutable precision created an order, changed authority or lost original identities", stopped)
				}
			})
		}
	}
}

func TestAutomaticOrderPrecisionPendingResumeReconcilesOriginalPayloadDespiteNewRules(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			c, api, adapter, path, request := automaticOrderPrecisionCoordinator(t, side, "0.000001")
			ready := automaticOrderPrecisionReachTrade(t, c, api, request)
			minimum, credited, step, price := c.automaticSwap.minimumTradeOutput, c.automaticSwap.inputBudget, api.instrument.LotSizeFilter.BasePrecision, "3.758"
			if side == "Buy" {
				step, price = api.instrument.LotSizeFilter.QuotePrecision, "3.756"
			}
			spend := automaticSlipDecimal(automaticOrderPrecisionFloor(t, automaticSlipRat(t, credited), step))
			automaticOrderPrecisionFill(t, api, spend, price)
			api.pendingOrder = true
			waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
			original := api.order
			if waiting.State != "WAITING" || waiting.Stage != 3 || waiting.Steps[2].OperationID == "" || api.posts != 2 || original.Qty != spend {
				t.Fatal("fixture did not retain an original legal pending order", waiting)
			}
			record := saveAutomaticFixtureRecord(t, c, path)
			record.StageAmounts[1], record.PendingAmount = credited, ""
			state := readPublicState(t, path)
			state["automaticRecords"] = []any{record}
			writePublicState(t, path, state)
			automaticCall(t, c, "exchangeAutomaticSwapCancel", ready.ID)
			c.automaticSwap = nil
			api.instrument.LotSizeFilter.BasePrecision = "1000"
			api.instrument.LotSizeFilter.QuotePrecision = "1000"
			api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = "100", "100", "100"
			opened := automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
			resumed := automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
			waiting = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
			if opened.State != "STOPPED" || resumed.Stage != 3 || waiting.State != "WAITING" || api.posts != 2 || api.order != original || adapter.prepares != 1 || adapter.submits != 1 || c.automaticSwap.inputBudget != credited || c.automaticSwap.minimumTradeOutput != minimum {
				t.Fatal("new venue rules repriced or replayed the saved original order", opened, resumed, waiting)
			}
			api.pendingOrder = false
			var final automaticSwapView
			for range 3 {
				final = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
			}
			if final.State != "COMPLETED" || final.Steps[2].OperationID != record.PendingID || api.order != original || api.posts != 4 || len(api.moves) != 2 || adapter.submits != 1 || final.Steps[0].OperationID != ready.Steps[0].OperationID || final.Steps[1].OperationID != ready.Steps[1].OperationID || c.automaticSwap.minimumTradeOutput != minimum {
				t.Fatal("resumed order did not complete solely from original execution evidence", final)
			}
		})
	}
}

func TestAutomaticOrderPrecisionTightensToleranceWhenWorstDropsBelowOneBaseLot(t *testing.T) {
	c, api, adapter, _, request := automaticOrderPrecisionCoordinator(t, "Buy", "0")
	api.instrument.LotSizeFilter.BasePrecision = "1"
	api.instrument.LotSizeFilter.QuotePrecision = "0.000001"
	api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = "99.5", "99.5", "99.5"
	ready := automaticOrderPrecisionReachTrade(t, c, api, request)
	minimum := c.automaticSwap.minimumTradeOutput
	if minimum != "0.999" {
		t.Fatal("one-lot fixture did not preserve its exact net minimum", minimum)
	}
	automaticOrderPrecisionFill(t, api, "100", "99.51")
	if automaticOrderPrecisionWorst(t, api, "100", "99.51", 50, 8).Sign() != 0 || automaticOrderPrecisionWorst(t, api, "100", "99.51", 49, 8).Cmp(automaticSlipRat(t, minimum)) != 0 {
		t.Fatal("fixture does not straddle the exact positive base-lot boundary")
	}
	traded := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
	if traded.State == "STOPPED" || traded.Stage != 4 || api.posts != 2 || api.order.SlippageTolerance != "0.48" || api.order.Qty != "100" || api.netOutput != minimum || c.automaticSwap.minimumTradeOutput != minimum || c.automaticSwap.slippage != "0.50" || traded.Steps[0].OperationID != ready.Steps[0].OperationID || traded.Steps[1].OperationID != ready.Steps[1].OperationID || adapter.submits != 1 {
		t.Fatal("zero worst at the old cap prevented a tighter valid one-lot order", traded, api.order)
	}
	final := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
	final = automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
	if final.State != "COMPLETED" || api.posts != 4 || api.withdrawal.Amount != minimum || adapter.submits != 1 || len(api.moves) != 2 {
		t.Fatal("one-lot execution did not complete from only its actual net fill", final)
	}
}

func TestAutomaticOrderPrecisionOriginalQuoteCapsTotalAdverseMovement(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, movement := range []string{"unchanged", "favorable", "adverse-inside", "adverse-at-cap", "adverse-outside"} {
			t.Run(side+"/"+movement, func(t *testing.T) {
				c, api, adapter, path, request := automaticOrderPrecisionCoordinator(t, side, "0")
				ready := automaticOrderPrecisionReachTrade(t, c, api, request)
				minimum, reference := c.automaticSwap.minimumTradeOutput, c.automaticSwap.view.QuotePrice
				if reference != "3.757" {
					t.Fatal("workflow did not bind its original executable quote", reference)
				}
				price := reference
				switch movement {
				case "favorable":
					price = map[string]string{"Buy": "3.71943", "Sell": "3.79457"}[side]
				case "adverse-inside":
					price = map[string]string{"Buy": "3.772028", "Sell": "3.741972"}[side]
				case "adverse-at-cap":
					price = map[string]string{"Buy": "3.775785", "Sell": "3.738215"}[side]
				case "adverse-outside":
					price = map[string]string{"Buy": "3.776", "Sell": "3.738"}[side]
				}
				input := c.automaticSwap.inputBudget
				automaticOrderPrecisionFill(t, api, input, price)
				// A last-traded price is not the executable ask/bid. Persist the
				// latter for the private cumulative-price policy check.
				api.ticker.LastPrice = "3.75"
				expected := 0
				for grid := 50; grid > 0; grid-- {
					if automaticSlipPriceWithin(t, side, reference, price, grid, 50) && automaticOrderPrecisionWorst(t, api, input, price, grid, c.automaticSwap.withdrawPrecision).Cmp(automaticSlipRat(t, minimum)) >= 0 {
						expected = grid
						break
					}
				}
				traded := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
				if expected == 0 {
					if traded.State != "STOPPED" || traded.Code != "EXCHANGE_AUTOMATIC_PRICE_LIMIT" || traded.Stage != 3 || api.posts != 1 || traded.Steps[2].OperationID != "" || independentExchangeOperationCount(t, path) != 1 {
						t.Fatal("exhausted original price allowance created an order", traded)
					}
				} else {
					if traded.State == "STOPPED" || traded.Stage != 4 || api.posts != 2 || automaticSlipRat(t, api.order.SlippageTolerance).Cmp(big.NewRat(int64(expected), 100)) != 0 {
						t.Fatal("live execution did not retain the largest remaining allowed percentage", traded, api.order, expected)
					}
					operation := readPublicState(t, path)["exchangeOps"].([]any)[1].(map[string]any)
					if operation["lastPrice"] != price || operation["lastPrice"] == api.ticker.LastPrice {
						t.Fatal("private price policy received last-traded price instead of executable bid/ask", operation)
					}
				}
				policy := readPublicState(t, path)["automaticPolicy"].(map[string]any)
				if policy["quotePrice"] != reference || policy["minimumReceive"] != minimum || policy["slippage"] != "0.50" || c.automaticSwap.view.QuotePrice != reference || c.automaticSwap.minimumTradeOutput != minimum || adapter.submits != 1 || traded.Steps[0].OperationID != ready.Steps[0].OperationID || traded.Steps[1].OperationID != ready.Steps[1].OperationID {
					t.Fatal("market movement rewrote approval or replayed original funded stages", traded, policy)
				}
			})
		}
	}
}

func TestAutomaticOrderPrecisionCoarseLotsCannotHideNewPriceLimitAndLegacyRemainsUnchanged(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, legacy := range []bool{false, true} {
			name := "quoted-reference"
			if legacy {
				name = "legacy-without-reference"
			}
			t.Run(side+"/"+name, func(t *testing.T) {
				c, api, adapter, path, request := automaticOrderPrecisionCoordinator(t, side, "0")
				live := "3.8"
				if side == "Buy" {
					api.instrument.LotSizeFilter.BasePrecision = "1"
				} else {
					request["amount"], api.originalAmount, live = "1", "1", "99.6"
					api.coins["USDT"].Chains[0].MinAccuracy = "0"
					api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = "100.25", "100.25", "100.25"
				}
				ready := automaticOrderPrecisionReachTrade(t, c, api, request)
				minimum := c.automaticSwap.minimumTradeOutput
				record := saveAutomaticFixtureRecord(t, c, path)
				record.StageAmounts[1] = c.automaticSwap.inputBudget
				if legacy {
					// The old encrypted record format did not approve/store a
					// reference price. Recovery must not invent one retroactively.
					record.Policy.QuotePrice = ""
				}
				state := readPublicState(t, path)
				state["automaticRecords"] = []any{record}
				writePublicState(t, path, state)
				automaticCall(t, c, "exchangeAutomaticSwapCancel", ready.ID)
				c.automaticSwap = nil
				automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
				automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
				if c.automaticSwap.view.QuotePrice != record.Policy.QuotePrice {
					t.Fatal("saved workflow's original reference metadata was changed during recovery")
				}
				input := c.automaticSwap.inputBudget
				automaticOrderPrecisionFill(t, api, input, live)
				if automaticOrderPrecisionWorst(t, api, input, live, 50, c.automaticSwap.withdrawPrecision).Cmp(automaticSlipRat(t, minimum)) < 0 {
					t.Fatal("coarse-lot fixture does not expose the original minimum's rounded slack")
				}
				if automaticSlipPriceWithin(t, side, record.Policy.QuotePrice, live, 1, 50) && !legacy {
					t.Fatal("coarse-lot fixture is still inside the original price limit")
				}
				traded := automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
				if legacy {
					if traded.State == "STOPPED" || traded.Stage != 4 || api.posts != 2 || api.order.SlippageTolerance != "0.50" {
						t.Fatal("legacy recovery silently acquired a new unapproved price constraint", traded)
					}
				} else if traded.State != "STOPPED" || traded.Code != "EXCHANGE_AUTOMATIC_PRICE_LIMIT" || api.posts != 1 || traded.Steps[2].OperationID != "" {
					t.Fatal("rounded output minimum concealed excessive adverse price drift", traded)
				}
				if adapter.prepares != 1 || adapter.submits != 1 || len(api.moves) != 1 || c.automaticSwap.minimumTradeOutput != minimum || traded.Steps[0].OperationID != ready.Steps[0].OperationID || traded.Steps[1].OperationID != ready.Steps[1].OperationID {
					t.Fatal("price-policy recovery replayed original deposit/transfer or changed the frozen floor", traded)
				}
			})
		}
	}
}

func TestAutomaticSlippageReferenceUsesExactAtomicBoundaryAndOptionalLegacySemantics(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			factor := big.NewRat(10001, 10000)
			limit := big.NewRat(201, 2)
			if side == "Sell" {
				factor, limit = big.NewRat(9999, 10000), big.NewRat(199, 2)
			}
			boundary := automaticSlipRound(new(big.Rat).Quo(limit, factor), 36, side == "Sell")
			atomic := new(big.Rat).SetFrac(big.NewInt(1), new(big.Int).Exp(big.NewInt(10), big.NewInt(36), nil))
			outside := new(big.Rat).Add(boundary, atomic)
			if side == "Sell" {
				outside.Sub(boundary, atomic)
			}
			quote := exchangeQuote{Side: side, BidPrice: boundary.FloatString(36), AskPrice: boundary.FloatString(36), FeeRate: "0.001", BasePrecision: "0.00000001"}
			actual, err := automaticSwapExecutionSlippage(quote, "10000", "0.50", "1", 8, "100")
			if err != nil || actual != "0.01" {
				t.Fatal("last positive exact price allowance was lost", actual, err)
			}
			quote.BidPrice, quote.AskPrice = outside.FloatString(36), outside.FloatString(36)
			if _, err = automaticSwapExecutionSlippage(quote, "10000", "0.50", "1", 8, "100"); ipc.PublicErrorCode(err) != "EXCHANGE_AUTOMATIC_PRICE_LIMIT" {
				t.Fatal("one atomic price tick outside the original limit was accepted", err)
			}
			for _, reference := range [][]string{nil, {""}} {
				if actual, err := automaticSwapExecutionSlippage(quote, "10000", "0.50", "1", 8, reference...); err != nil || actual != "0.50" {
					t.Fatal("legacy absent/empty reference changed its previously approved semantics", actual, err)
				}
			}
			for _, reference := range [][]string{{"0"}, {"-1"}, {"not-a-price"}, {"100", "100"}} {
				if _, err := automaticSwapExecutionSlippage(quote, "10000", "0.50", "1", 8, reference...); err == nil {
					t.Fatal("invalid new reference metadata was accepted", reference)
				}
			}
		})
	}
}

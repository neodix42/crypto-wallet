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
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

// This inherited-pipe fixture uses the actual immutable operation JSON field
// order and digest, including its typed private venue identity. Network POSTs
// still assert that SUBMITTING was durably saved before HMAC release.
const venueChildBranches = `
 elif method=='exchangePrepareVenue':
  kind=body['kind'];key={'swap':'order','transfer':'transfer'}[kind]
  ident=format(len(state.get('exchangeOps',[]))+1,'032x');payload=dict(body[key])
  if kind=='swap':payload['orderLinkId']=ident
  else:payload['transferId']=ident[:8]+'-'+ident[8:12]+'-'+ident[12:16]+'-'+ident[16:20]+'-'+ident[20:]
  output={'currentFunds':True,'id':ident,'kind':kind,'endpoint':state.get('exchangeEndpoint','https://api.bybit.com'),'credentialId':'fixture-credential','accountId':'','assetId':'','payload':json.dumps(payload,separators=(',',':')),'digest':'','state':'','createdAt':int(time.time()),'expiresAt':int(time.time())+300}
  for field in ['lastPrice','fee','feeCoin']:
   if body.get(field):output[field]=body[field]
  output['venue']=body['venue']
  output['digest']=hashlib.sha256(json.dumps(output,separators=(',',':')).encode()).hexdigest();output['state']='PREPARED'
  state.setdefault('exchangeOps',[]).append(output)
 elif method=='exchangeCancel':
  output=next(o for o in state.get('exchangeOps',[]) if o['id']==body['id'])
  if output['state'] not in ['PREPARED','AUTHORIZED']:error='SYNTHETIC_DENIED'
  else:output['state']='CANCELLED'
`

type venueFixtureAPI struct {
	*fixtureExchangeAPI
	markets         []bybit.SpotMarket
	instrumentReads int
	onInstrument    func(int)
}

func (a *venueFixtureAPI) SpotCatalogue(context.Context) ([]bybit.SpotMarket, error) {
	return a.markets, a.fail["catalogue"]
}
func (a *venueFixtureAPI) VenueSpotInstrument(ctx context.Context, symbol string) (bybit.Instrument, error) {
	a.instrumentReads++
	if a.onInstrument != nil {
		a.onInstrument(a.instrumentReads)
	}
	return a.fixtureExchangeAPI.SpotInstrument(ctx, symbol)
}
func (a *venueFixtureAPI) VenueSpotTicker(ctx context.Context, symbol string) (bybit.Ticker, error) {
	return a.fixtureExchangeAPI.SpotTicker(ctx, symbol)
}
func (a *venueFixtureAPI) VenueSpotFeeRate(ctx context.Context, symbol string) (bybit.FeeRate, error) {
	return a.fixtureExchangeAPI.SpotFeeRate(ctx, symbol)
}
func (a *venueFixtureAPI) CreateVenueSpotOrder(ctx context.Context, o bybit.SpotOrder, base, quote string) (bybit.OrderAcknowledgement, error) {
	if bybit.ValidateVenueSpotOrder(o, base, quote) != nil {
		return bybit.OrderAcknowledgement{}, bybit.ErrInvalidRequest
	}
	return a.fixtureExchangeAPI.CreateOrder(ctx, o)
}
func (a *venueFixtureAPI) VenueFindOrder(ctx context.Context, symbol, link string) (*bybit.Order, error) {
	if a.findOrder != nil || a.fail["find"] != nil {
		return a.fixtureExchangeAPI.FindOrder(ctx, symbol, link)
	}
	if a.order.OrderLinkID == "" {
		return nil, nil
	}
	return &bybit.Order{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: a.order.Side, OrderType: "Market", Qty: a.order.Qty, MarketUnit: a.order.MarketUnit, IsLeverage: "0", OrderStatus: "Filled", CumExecQty: "10", CumExecValue: "0.001"}, nil
}
func (a *venueFixtureAPI) VenueExecutions(ctx context.Context, symbol, link, cursor string) (bybit.ExecutionPage, error) {
	if a.executions != nil || a.fail["executions"] != nil {
		return a.fixtureExchangeAPI.Executions(ctx, symbol, link, cursor)
	}
	coin, fee := "BTC", "0.000001"
	if a.order.Side == "Buy" {
		coin, fee = "DOGE", "0.01"
	}
	return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: a.order.Side, OrderType: "Market", ExecID: "venue-fill-1", ExecQty: "10", ExecValue: "0.001", ExecPrice: "0.0001", ExecFee: fee, FeeCurrency: coin, ExtraFees: json.RawMessage(`""`)}}}, nil
}

func venueCoordinator(t *testing.T) (*core, *venueFixtureAPI, *publicAdapter, string) {
	t.Helper()
	c, base, adapter, path := fixtureExchangeCoordinator(t)
	raw, err := os.ReadFile(c.child.Path)
	if err != nil {
		t.Fatal(err)
	}
	script := strings.Replace(string(raw), " elif method=='exchangeStatus':", venueChildBranches+"\n elif method=='exchangeStatus':", 1)
	if script == string(raw) {
		t.Fatal("venue fixture injection failed")
	}
	if err = os.WriteFile(c.child.Path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256([]byte(script))
	manifest, _ := json.Marshal(map[string]string{"wallet-signer": hex.EncodeToString(h[:])})
	if err = os.WriteFile(filepath.Join(filepath.Dir(c.child.Path), "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	api := &venueFixtureAPI{fixtureExchangeAPI: base, markets: []bybit.SpotMarket{{Symbol: "DOGEBTC", BaseCoin: "DOGE", QuoteCoin: "BTC", Status: "Trading", Tradable: true}, {Symbol: "BTCEUR", BaseCoin: "BTC", QuoteCoin: "EUR", Status: "Trading", Tradable: true}}}
	i := bybit.Instrument{Symbol: "DOGEBTC", BaseCoin: "DOGE", QuoteCoin: "BTC", Status: "Trading"}
	i.LotSizeFilter.BasePrecision = "0.01"
	i.LotSizeFilter.QuotePrecision = "0.00000001"
	i.LotSizeFilter.MinOrderAmt = "0.00001"
	i.LotSizeFilter.MaxMarketOrderQty = "1000000"
	i.PriceFilter.TickSize = "0.00000001"
	api.instrument = &i
	api.ticker = &bybit.Ticker{Symbol: "DOGEBTC", LastPrice: "0.0001", Bid1Price: "0.0001", Ask1Price: "0.0001"}
	api.fee = &bybit.FeeRate{Symbol: "DOGEBTC", TakerFeeRate: "0.001", MakerFeeRate: "-0.0001"}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		return api, nil
	}
	// No source wallet, token catalogue or chain adapter can provide identity.
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{}
	writePublicState(t, path, state)
	return c, api, adapter, path
}

func TestVenueCatalogueAndQuoteIgnoreWalletHoldingsAndPublishNoPrivateIdentity(t *testing.T) {
	c, api, adapter, path := venueCoordinator(t)
	out, err := c.handle(message("exchangeSpotCatalogue", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	cat := out.(exchangeSpotCatalogue)
	if !cat.Complete || len(cat.Markets) != 2 || cat.Markets[1].QuoteCoin != "EUR" {
		t.Fatal(cat)
	}
	for _, side := range []string{"Buy", "Sell"} {
		out, err = c.handle(message("exchangeSpotQuote", map[string]string{"symbol": "DOGEBTC", "side": side}))
		if err != nil {
			t.Fatal(err)
		}
		q := out.(exchangeSpotQuote)
		spend, receive := "DOGE", "BTC"
		if side == "Buy" {
			spend, receive = receive, spend
		}
		if q.BaseCoin != "DOGE" || q.QuoteCoin != "BTC" || q.SpendCoin != spend || q.ReceiveCoin != receive || q.FeeCoin != receive || q.UnifiedAvailable != "1000" {
			t.Fatal(q)
		}
		encoded, _ := json.Marshal(q)
		for _, secret := range []string{`"uid"`, `"credentialId"`, `"accountId"`, `"assetId"`, `"route"`} {
			if strings.Contains(string(encoded), secret) {
				t.Fatal("quote exposed private/fabricated identity", string(encoded))
			}
		}
	}
	if api.posts != 0 || adapter.prepares != 0 || adapter.submits != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("observation changed funds or ledger")
	}
}

func TestVenuePublicCatalogueDoesNotRequireOrAuthorizePrivateCredentials(t *testing.T) {
	for _, endpoint := range []string{"", "https://api.bybit.ae"} {
		t.Run(endpoint, func(t *testing.T) {
			c, api, _, path := venueCoordinator(t)
			state := readPublicState(t, path)
			state["exchangeConnected"], state["exchangeEndpoint"] = false, endpoint
			writePublicState(t, path, state)
			api.fail["key"] = &bybit.APIError{Code: 10002}
			factory := c.newExchange
			c.newExchange = func(actual string, authorize bybit.Authorizer) (exchangeAPI, error) {
				want := endpoint
				if want == "" {
					want = "https://api.bybit.com"
				}
				if actual != want || authorize != nil {
					t.Fatal("public discovery acquired credentials or changed venue", actual)
				}
				return factory(actual, authorize)
			}
			out, err := c.handle(message("exchangeSpotCatalogue", struct{}{}))
			if err != nil || len(out.(exchangeSpotCatalogue).Markets) != len(api.markets) || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("missing or rejected credentials blocked public discovery", out, err)
			}
			c.newExchange = factory
			if _, err := c.handle(message("exchangeSpotQuote", map[string]string{"symbol": "DOGEBTC", "side": "Sell"})); err == nil {
				t.Fatal("public discovery granted authenticated quote authority")
			}
		})
	}
}

func TestVenueSpotOrderExactSettlementAndRestartProjection(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			c, api, adapter, path := venueCoordinator(t)
			qty := "10"
			feeCoin := "BTC"
			if side == "Buy" {
				qty, feeCoin = "0.001", "DOGE"
			}
			out, err := c.handle(message("exchangeSpotOrder", map[string]string{"symbol": "DOGEBTC", "side": side, "amount": qty, "slippage": "0.5"}))
			if err != nil {
				t.Fatal(err)
			}
			r := out.(exchangeResult)
			if r.State != "CONFIRMED" || r.Symbol != "DOGEBTC" || r.BaseCoin != "DOGE" || r.QuoteCoin != "BTC" || r.FilledBase != "10" || r.FilledQuote != "0.001" || r.Fees[feeCoin] == "" || api.posts != 1 || api.instrumentReads != 2 || adapter.prepares != 0 || adapter.submits != 0 {
				t.Fatal(r, api.posts, api.instrumentReads)
			}
			state := readExchangeFixtureState(path)
			raw, _ := json.Marshal(state["exchangeOps"])
			var ops []vault.ExchangeOperation
			if json.Unmarshal(raw, &ops) != nil || len(ops) != 1 || ops[0].Digest != vault.ExchangeDigest(ops[0]) || ops[0].AccountID != "" || ops[0].AssetID != "" {
				t.Fatal("durable venue operation invalid", string(raw))
			}
			rows := exchangePublicOperations(ops)
			if len(rows) != 1 || !rows[0].Venue || rows[0].Coin != "DOGE" || rows[0].Symbol != "DOGEBTC" {
				t.Fatal(rows)
			}
			encoded, _ := json.Marshal(rows)
			if strings.Contains(string(encoded), `"uid"`) || strings.Contains(string(encoded), `"venue":{`) {
				t.Fatal("private authority exposed")
			}
			ops[0].Venue.UID = "999"
			if len(exchangePublicOperations(ops)) != 0 {
				t.Fatal("invalid durable marker published")
			}
			// A resumed exact original order uses stored venue identity, not a wallet
			// lookup or guessed stablecoin suffix, and never sends it again.
			out, err = c.handle(message("exchangeReconcile", map[string]string{"id": r.ID, "provider": "bybit"}))
			if err != nil || out.(exchangeResult).State != "CONFIRMED" || api.posts != 1 {
				t.Fatal("original venue reconcile", out, err)
			}
		})
	}
}

func TestVenueSpotPostConfirmationChangesCancelBeforePost(t *testing.T) {
	for _, scenario := range []string{"uid", "balance", "instrument", "precision", "fee", "fee increase", "price"} {
		t.Run(scenario, func(t *testing.T) {
			c, api, _, path := venueCoordinator(t)
			api.onInstrument = func(n int) {
				if n != 2 {
					return
				}
				switch scenario {
				case "uid":
					api.info.UserID = 999
				case "balance":
					api.balances["UNIFIED:DOGE"] = "1"
				case "instrument":
					api.instrument.BaseCoin = "DOGEB"
					api.instrument.QuoteCoin = "TC"
				case "precision":
					api.instrument.LotSizeFilter.BasePrecision = "3"
				case "fee":
					api.fee.TakerFeeRate = "1"
				case "fee increase":
					api.fee.TakerFeeRate = "0.002"
				case "price":
					api.ticker.Bid1Price = "0"
				}
			}
			if _, err := c.handle(message("exchangeSpotOrder", map[string]string{"symbol": "DOGEBTC", "side": "Sell", "amount": "10", "slippage": "0.5"})); err == nil {
				t.Fatal("changed fresh authority accepted", scenario)
			}
			state := readExchangeFixtureState(path)
			ops := state["exchangeOps"].([]any)
			if api.posts != 0 || len(ops) != 1 || ops[0].(map[string]any)["state"] != "CANCELLED" {
				t.Fatal("unsubmitted stale approval not cancelled", state)
			}
		})
	}
}

func TestVenueSpotUnknownOrUnverifiableFeesNeverRepostOrComplete(t *testing.T) {
	for _, scenario := range []string{"timeout", "third fee", "extra fee", "mismatch"} {
		t.Run(scenario, func(t *testing.T) {
			c, api, _, _ := venueCoordinator(t)
			if scenario == "timeout" {
				api.fail["/v5/order/create"] = errors.New("synthetic timeout")
				api.findOrder = func(string, string) (*bybit.Order, error) { return nil, nil }
			} else {
				api.executions = func(symbol, link, _ string) (bybit.ExecutionPage, error) {
					fill := bybit.Execution{OrderID: "remote-order-1", OrderLinkID: link, Symbol: symbol, Side: "Sell", OrderType: "Market", ExecID: "fill-1", ExecQty: "10", ExecValue: "0.001", ExecPrice: "0.0001", ExecFee: "0.000001", FeeCurrency: "BTC", ExtraFees: json.RawMessage(`""`)}
					switch scenario {
					case "third fee":
						fill.FeeCurrency = "MNT"
					case "extra fee":
						fill.ExtraFees = json.RawMessage(`[{"feeCoin":"EUR","feeType":"VAT","subFeeType":"VAT","feeRate":"0.01","fee":"0.000001"}]`)
					case "mismatch":
						fill.Symbol = "DOGEUSDT"
					}
					return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{fill}}, nil
				}
			}
			out, err := c.handle(message("exchangeSpotOrder", map[string]string{"symbol": "DOGEBTC", "side": "Sell", "amount": "10", "slippage": "0.5"}))
			if err != nil {
				t.Fatal(err)
			}
			r := out.(exchangeResult)
			expected := "PENDING"
			if scenario == "timeout" {
				expected = "UNKNOWN"
			}
			if r.State != expected || r.FilledBase != "" || r.Fees != nil {
				t.Fatal("unverified settlement completed", r)
			}
			out, err = c.handle(message("exchangeReconcile", map[string]string{"id": r.ID, "provider": "bybit"}))
			if err != nil || out.(exchangeResult).State != expected || api.posts != 1 {
				t.Fatal("original operation reposted", out, api.posts, err)
			}
		})
	}
}

func TestVenueTransfersAndInvalidPublicAuthority(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		t.Run(from, func(t *testing.T) {
			c, api, _, _ := venueCoordinator(t)
			out, err := c.handle(message("exchangeVenueTransfer", map[string]string{"coin": "DOGE", "amount": "12.3456789", "fromAccountType": from}))
			if err != nil || out.(exchangeResult).State != "CONFIRMED" || api.posts != 1 || api.transfer.Coin != "DOGE" || api.transfer.FromAccountType != from {
				t.Fatal(out, err)
			}
		})
	}
	for _, method := range []string{"exchangeSpotCatalogue", "exchangeSpotQuote", "exchangeSpotOrder", "exchangeVenueTransfer"} {
		for _, field := range []string{"uid", "venue", "accountId", "assetId", "skipConfirm", "orderLinkId"} {
			t.Run(method+field, func(t *testing.T) {
				c, api, _, path := venueCoordinator(t)
				request := map[string]any{"symbol": "DOGEBTC", "side": "Sell", "amount": "10", "slippage": "0.5", field: "forbidden"}
				if method == "exchangeSpotCatalogue" {
					request = map[string]any{field: "forbidden"}
				}
				if method == "exchangeVenueTransfer" {
					request = map[string]any{"coin": "DOGE", "amount": "1", "fromAccountType": "FUND", field: "forbidden"}
				}
				if _, err := c.handle(message(method, request)); ipc.PublicErrorCode(err) != "INVALID_ARGUMENT" {
					t.Fatal("caller selected private authority", err)
				}
				if api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
					t.Fatal("invalid public authority changed ledger")
				}
			})
		}
	}
}

func TestVenueActionsRejectForeignOrUnsafeAvailableFundsBeforePreparing(t *testing.T) {
	for _, method := range []string{"exchangeSpotOrder", "exchangeVenueTransfer"} {
		for _, scenario := range []string{"foreign uid", "wrong pool", "wrong coin", "safe insufficient", "wallet insufficient", "permission"} {
			t.Run(method+"/"+scenario, func(t *testing.T) {
				c, api, _, path := venueCoordinator(t)
				if scenario == "permission" {
					api.info.Permissions.Spot = nil
					api.info.Permissions.Wallet = nil
				} else {
					api.balanceHook = func(pool, coin string) (bybit.Balance, error) {
						api.balanceHook = nil
						b, err := api.fixtureExchangeAPI.AccountBalance(context.Background(), pool, coin)
						api.balanceHook = nil
						switch scenario {
						case "foreign uid":
							b.MemberID = "999"
						case "wrong pool":
							b.AccountType = "CONTRACT"
						case "wrong coin":
							b.Balance.Coin = "ETH"
						case "safe insufficient":
							b.Balance.TransferBalance = "0.1"
						case "wallet insufficient":
							b.Balance.WalletBalance = "0.1"
						}
						return b, err
					}
				}
				request := map[string]string{"symbol": "DOGEBTC", "side": "Sell", "amount": "10", "slippage": "0.5"}
				if method == "exchangeVenueTransfer" {
					request = map[string]string{"coin": "DOGE", "amount": "10", "fromAccountType": "FUND"}
				}
				if _, err := c.handle(message(method, request)); err == nil {
					t.Fatal("unsafe source accepted", scenario)
				}
				if api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
					t.Fatal("unsafe funds reached durable preparation", scenario)
				}
			})
		}
	}
}

func TestVenueBuyMaximumMatchesConservativeBidBoundary(t *testing.T) {
	for _, value := range []string{"1.99", "1.99000001"} {
		t.Run(value, func(t *testing.T) {
			c, api, _, path := venueCoordinator(t)
			api.instrument.LotSizeFilter.MaxMarketOrderQty = "1"
			api.ticker.LastPrice, api.ticker.Bid1Price, api.ticker.Ask1Price = "2", "1.99", "2.01"
			api.findOrder = func(string, string) (*bybit.Order, error) { return nil, nil }
			out, err := c.handle(message("exchangeSpotOrder", map[string]string{"symbol": "DOGEBTC", "side": "Buy", "amount": value, "slippage": "0.5"}))
			if value == "1.99" {
				if err != nil || api.posts != 1 || out.(exchangeResult).State != "PENDING" {
					t.Fatal("exact conservative maximum rejected", out, err)
				}
			} else if err == nil || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("amount above conservative maximum reached approval or POST", out, err)
			}
		})
	}
}

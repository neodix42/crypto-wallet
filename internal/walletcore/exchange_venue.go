package walletcore

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

type exchangeVenueSpotAPI interface {
	SpotCatalogue(context.Context) ([]bybit.SpotMarket, error)
	VenueSpotInstrument(context.Context, string) (bybit.Instrument, error)
	VenueSpotTicker(context.Context, string) (bybit.Ticker, error)
	VenueSpotFeeRate(context.Context, string) (bybit.FeeRate, error)
	CreateVenueSpotOrder(context.Context, bybit.SpotOrder, string, string) (bybit.OrderAcknowledgement, error)
	VenueFindOrder(context.Context, string, string) (*bybit.Order, error)
	VenueExecutions(context.Context, string, string, string) (bybit.ExecutionPage, error)
}

type exchangeSpotMarket struct {
	Symbol    string `json:"symbol"`
	BaseCoin  string `json:"baseCoin"`
	QuoteCoin string `json:"quoteCoin"`
	Status    string `json:"status"`
	Tradable  bool   `json:"tradable"`
	Reason    string `json:"reason,omitempty"`
}

type exchangeSpotCatalogue struct {
	Provider   string               `json:"provider"`
	ObservedAt string               `json:"observedAt"`
	Complete   bool                 `json:"complete"`
	Markets    []exchangeSpotMarket `json:"markets"`
}

type exchangeSpotQuote struct {
	Provider         string `json:"provider"`
	Symbol           string `json:"symbol"`
	BaseCoin         string `json:"baseCoin"`
	QuoteCoin        string `json:"quoteCoin"`
	Side             string `json:"side"`
	SpendCoin        string `json:"spendCoin"`
	ReceiveCoin      string `json:"receiveCoin"`
	UnifiedAvailable string `json:"unifiedAvailable"`
	LastPrice        string `json:"lastPrice"`
	BidPrice         string `json:"bidPrice"`
	AskPrice         string `json:"askPrice"`
	BasePrecision    string `json:"basePrecision"`
	QuotePrecision   string `json:"quotePrecision"`
	MinOrderAmount   string `json:"minOrderAmount"`
	MaxOrderQty      string `json:"maxOrderQty"`
	FeeRate          string `json:"feeRate"`
	FeeCoin          string `json:"feeCoin"`
	ObservedAt       string `json:"observedAt"`
}

func (q exchangeSpotQuote) legacyLimits() exchangeQuote {
	return exchangeQuote{Provider: q.Provider, Coin: q.BaseCoin, QuoteCoin: q.QuoteCoin, Symbol: q.Symbol, Side: q.Side, LastPrice: q.LastPrice, BidPrice: q.BidPrice, AskPrice: q.AskPrice, BasePrecision: q.BasePrecision, QuotePrecision: q.QuotePrecision, MinOrderAmount: q.MinOrderAmount, MaxOrderQty: q.MaxOrderQty, FeeRate: q.FeeRate}
}

// The catalogue is public discovery, so a missing or rejected private API key
// must not hide markets. No authorizer is supplied to this client; quote and
// execution paths continue to require their authenticated exchange client.
func (c *core) exchangeSpotCatalogueAt(message ipc.Message, epoch uint64) (any, error) {
	if c.child.Environment != "mainnet" {
		return nil, errExchange
	}
	wallet, err := c.current()
	if err != nil || wallet.Locked || !wallet.RecoveryConfirmed {
		return nil, errExchange
	}
	var status exchangePrivateStatus
	if err := c.childCallAt(epoch, "exchangeStatus", struct{}{}, &status); err != nil || !exchangeProviderMatches("bybit", status.Provider) {
		return nil, errExchange
	}
	endpoint := status.Endpoint
	if endpoint == "" && !status.Connected {
		endpoint = bybit.Endpoints()[0]
	}
	if bybit.ValidateEndpoint(endpoint) != nil {
		return nil, errExchange
	}
	var client exchangeAPI
	if c.newExchange != nil {
		client, err = c.newExchange(endpoint, nil)
	} else {
		client, err = bybit.New(endpoint, nil)
	}
	if err != nil {
		return nil, err
	}
	defer client.Close()
	api, ok := client.(interface {
		SpotCatalogue(context.Context) ([]bybit.SpotMarket, error)
	})
	if !ok {
		return nil, errExchange
	}
	ctx, cancel := c.exchangeReadContextAt(90*time.Second, epoch, message.Method)
	defer cancel()
	if strictjson.Decode(message.Body, &struct{}{}) != nil {
		return nil, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	markets, err := api.SpotCatalogue(ctx)
	if err != nil {
		return nil, exchangeReadFailure("INSTRUMENT", err)
	}
	if len(markets) == 0 || len(markets) > bybit.MaxSpotMarkets {
		return nil, exchangeReadFailure("INSTRUMENT", bybit.ErrInvalidResponse)
	}
	response := exchangeSpotCatalogue{Provider: "bybit", Complete: true, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Markets: make([]exchangeSpotMarket, 0, len(markets))}
	seen := map[string]bool{}
	for _, market := range markets {
		if !bybit.VenueSpotIdentity(market.Symbol, market.BaseCoin, market.QuoteCoin) || seen[market.Symbol] {
			return nil, exchangeReadFailure("INSTRUMENT", bybit.ErrInvalidResponse)
		}
		seen[market.Symbol] = true
		reason, state := "METADATA_UNAVAILABLE", "Unavailable"
		if market.Tradable && market.Status == "Trading" {
			reason, state = "", "Trading"
		}
		response.Markets = append(response.Markets, exchangeSpotMarket{Symbol: market.Symbol, BaseCoin: market.BaseCoin, QuoteCoin: market.QuoteCoin, Status: state, Tradable: reason == "", Reason: reason})
	}
	return response, nil
}

func (c *core) exchangeVenueAt(message ipc.Message, epoch uint64) (any, error) {
	if message.Method == "exchangeSpotCatalogue" {
		return c.exchangeSpotCatalogueAt(message, epoch)
	}
	client, status, err := c.exchangeClientAt(epoch)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	provider, known := exchange.ProviderForEndpoint(client.Endpoint())
	if !known || provider.ID != "bybit" || status.Provider != "" && status.Provider != "bybit" {
		return nil, errExchange
	}
	ctx, cancel := c.exchangeReadContextAt(90*time.Second, epoch, message.Method)
	defer cancel()
	if message.Method == "exchangeVenueTransfer" {
		var request struct {
			Coin            strictjson.Text `json:"coin"`
			Amount          strictjson.Text `json:"amount"`
			FromAccountType strictjson.Text `json:"fromAccountType"`
		}
		if strictjson.Decode(message.Body, &request) != nil || !bybit.ValidCoin(string(request.Coin)) || request.FromAccountType != "FUND" && request.FromAccountType != "UNIFIED" {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		info, err := client.APIKeyInfo(ctx)
		if err != nil {
			return nil, exchangeReadFailure("KEY", err)
		}
		balances, err := exchangeOwnTransferBalances(ctx, client, string(request.Coin))
		if err != nil {
			return nil, exchangeReadFailure("BALANCE", err)
		}
		to := "UNIFIED"
		if request.FromAccountType == "UNIFIED" {
			to = "FUND"
		}
		identity := exchange.VenueLedger{UID: strconv.FormatInt(info.UserID, 10), AccountType: string(request.FromAccountType), Coin: string(request.Coin)}
		transfer := bybit.TransferRequest{Coin: string(request.Coin), Amount: string(request.Amount), FromAccountType: string(request.FromAccountType), ToAccountType: to}
		intent := exchangeIntent{Kind: "transfer", Transfer: &transfer, Fee: "0", FeeCoin: transfer.Coin, venue: &identity, transferObservation: ownTransferObservation(epoch, client, info, balances)}
		return c.executeExchangeCurrentFundsAt(epoch, client, intent)
	}
	api, ok := client.(exchangeVenueSpotAPI)
	if !ok {
		return nil, errExchange
	}

	var request struct {
		Symbol   strictjson.Text `json:"symbol"`
		Side     strictjson.Text `json:"side"`
		Amount   strictjson.Text `json:"amount,omitempty"`
		Slippage strictjson.Text `json:"slippage,omitempty"`
	}
	if strictjson.Decode(message.Body, &request) != nil || !bybit.VenueSpotSymbol(string(request.Symbol)) || request.Side != "Buy" && request.Side != "Sell" || message.Method == "exchangeSpotQuote" && (request.Amount != "" || request.Slippage != "") {
		return nil, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	quote, uid, err := c.venueSpotQuoteAt(ctx, client, api, string(request.Symbol), string(request.Side))
	if err != nil {
		return nil, err
	}
	if message.Method == "exchangeSpotQuote" {
		return quote, nil
	}
	if message.Method != "exchangeSpotOrder" || validateExchangeOrder(quote.legacyLimits(), string(request.Amount), string(request.Slippage)) != nil {
		return nil, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if !exchangeAtLeast(quote.UnifiedAvailable, string(request.Amount)) {
		return nil, ipc.NewRequestError("EXCHANGE_UNIFIED_INSUFFICIENT")
	}
	fee, feeCoin, err := exchangeFeeEstimate(quote.legacyLimits(), string(request.Amount), string(request.Side))
	if err != nil {
		return nil, err
	}
	unit := "baseCoin"
	if request.Side == "Buy" {
		unit = "quoteCoin"
	}
	order := bybit.SpotOrder{Category: "spot", Symbol: quote.Symbol, Side: quote.Side, OrderType: "Market", Qty: string(request.Amount), MarketUnit: unit, IsLeverage: 0, SlippageToleranceType: "Percent", SlippageTolerance: string(request.Slippage)}
	identity := exchange.VenueLedger{UID: uid, AccountType: "UNIFIED", Symbol: quote.Symbol, BaseCoin: quote.BaseCoin, QuoteCoin: quote.QuoteCoin}
	return c.executeExchangeCurrentFundsAt(epoch, client, exchangeIntent{Kind: "swap", Order: &order, LastPrice: quote.LastPrice, Fee: fee, FeeCoin: feeCoin, venue: &identity})
}

func (c *core) venueSpotQuoteAt(ctx context.Context, client exchangeAPI, api exchangeVenueSpotAPI, symbol, side string) (exchangeSpotQuote, string, error) {
	q := exchangeSpotQuote{Provider: "bybit", Symbol: symbol, Side: side}
	instrument, err := api.VenueSpotInstrument(ctx, symbol)
	if err != nil {
		return q, "", exchangeReadFailure("INSTRUMENT", err)
	}
	if !validVenueInstrument(instrument) || instrument.Symbol != symbol {
		return q, "", exchangeReadFailure("INSTRUMENT", bybit.ErrInvalidResponse)
	}
	q.BaseCoin, q.QuoteCoin = instrument.BaseCoin, instrument.QuoteCoin
	q.SpendCoin, q.ReceiveCoin = q.BaseCoin, q.QuoteCoin
	if side == "Buy" {
		q.SpendCoin, q.ReceiveCoin = q.ReceiveCoin, q.SpendCoin
	}
	ticker, err := api.VenueSpotTicker(ctx, symbol)
	if err != nil {
		return q, "", exchangeReadFailure("TICKER", err)
	}
	if ticker.Symbol != symbol || !exchangeAtLeast(ticker.Ask1Price, ticker.Bid1Price) || !positiveVenueDecimal(ticker.LastPrice) || !positiveVenueDecimal(ticker.Bid1Price) || !positiveVenueDecimal(ticker.Ask1Price) {
		return q, "", exchangeReadFailure("TICKER", bybit.ErrInvalidResponse)
	}
	rate, err := api.VenueSpotFeeRate(ctx, symbol)
	if err != nil {
		return q, "", exchangeReadFailure("FEES", err)
	}
	if rate.Symbol != symbol {
		return q, "", exchangeReadFailure("FEES", bybit.ErrInvalidResponse)
	}
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		return q, "", exchangeReadFailure("KEY", err)
	}
	if info.UserID <= 0 || info.UTA != 1 || !exchangePermission(info, "SpotTrade") {
		return q, "", ipc.NewRequestError("EXCHANGE_UNIFIED_REQUIRED")
	}
	balance, err := exchangeBalanceForPurpose(ctx, client, "UNIFIED", q.SpendCoin, bybit.BalancePurposeSpot)
	if err != nil {
		return q, "", exchangeReadFailure("BALANCE", err)
	}
	uid := strconv.FormatInt(info.UserID, 10)
	if err := exchangeBalanceIdentityError(balance, info, client.Endpoint(), "UNIFIED", q.SpendCoin); err != nil {
		return q, "", exchangeReadFailure("BALANCE", err)
	}
	q.UnifiedAvailable, err = exchangeCustodyAvailable(balance, exchangeSpotNoBorrow)
	if err != nil {
		return q, "", exchangeReadFailure("BALANCE", err)
	}
	q.LastPrice, q.BidPrice, q.AskPrice = ticker.LastPrice, ticker.Bid1Price, ticker.Ask1Price
	q.BasePrecision, q.QuotePrecision, q.MinOrderAmount, q.MaxOrderQty = instrument.LotSizeFilter.BasePrecision, instrument.LotSizeFilter.QuotePrecision, instrument.LotSizeFilter.MinOrderAmt, instrument.LotSizeFilter.MaxMarketOrderQty
	q.FeeRate, q.FeeCoin, q.ObservedAt = rate.TakerFeeRate, q.ReceiveCoin, time.Now().UTC().Format(time.RFC3339Nano)
	if _, _, err := exchangeFeeEstimate(q.legacyLimits(), "1", side); err != nil {
		return q, "", exchangeReadFailure("FEES", bybit.ErrInvalidResponse)
	}
	return q, uid, nil
}

func positiveVenueDecimal(value string) bool {
	n, err := exchangeAtomic(value)
	return err == nil && n.Sign() > 0
}

func validVenueInstrument(instrument bybit.Instrument) bool {
	if !bybit.VenueSpotIdentity(instrument.Symbol, instrument.BaseCoin, instrument.QuoteCoin) || instrument.Status != "Trading" {
		return false
	}
	for _, value := range []string{instrument.LotSizeFilter.BasePrecision, instrument.LotSizeFilter.QuotePrecision, instrument.LotSizeFilter.MinOrderAmt, instrument.LotSizeFilter.MaxMarketOrderQty, instrument.PriceFilter.TickSize} {
		if !positiveVenueDecimal(value) {
			return false
		}
	}
	return true
}

func venuePrepareBody(intent exchangeIntent) any {
	return struct {
		Kind      string                 `json:"kind"`
		Venue     *exchange.VenueLedger  `json:"venue"`
		Order     *bybit.SpotOrder       `json:"order,omitempty"`
		Transfer  *bybit.TransferRequest `json:"transfer,omitempty"`
		LastPrice string                 `json:"lastPrice,omitempty"`
		Fee       string                 `json:"fee"`
		FeeCoin   string                 `json:"feeCoin"`
	}{intent.Kind, intent.venue, intent.Order, intent.Transfer, intent.LastPrice, intent.Fee, intent.FeeCoin}
}

func validPreparedVenue(operation vault.ExchangeOperation, intent exchangeIntent, endpoint string) bool {
	if intent.venue == nil || operation.Venue == nil || *operation.Venue != *intent.venue || operation.Endpoint != endpoint || !operation.CurrentFunds || operation.Kind != intent.Kind || operation.AccountID != "" || operation.AssetID != "" || operation.ChainType != "" || operation.ContractAddress != "" || operation.Fee != intent.Fee || operation.FeeCoin != intent.FeeCoin || operation.LastPrice != intent.LastPrice || operation.Digest != vault.ExchangeDigest(operation) || !operation.Venue.ValidPayload(operation.Kind, operation.ID, operation.Payload) || operation.ExpiresAt <= time.Now().Unix() || operation.CreatedAt <= 0 || operation.ExpiresAt-operation.CreatedAt > 600 || operation.ExternalID != "" || operation.RejectionCode != 0 || operation.State != "PREPARED" && operation.State != "AUTHORIZED" {
		return false
	}
	var expected any
	if intent.Kind == "swap" && intent.Order != nil {
		order := *intent.Order
		order.OrderLinkID = operation.ID
		expected = order
	} else if intent.Kind == "transfer" && intent.Transfer != nil {
		transfer := *intent.Transfer
		transfer.TransferID = operation.ID[:8] + "-" + operation.ID[8:12] + "-" + operation.ID[12:16] + "-" + operation.ID[16:20] + "-" + operation.ID[20:]
		expected = transfer
	} else {
		return false
	}
	encoded, err := json.Marshal(expected)
	return err == nil && string(encoded) == operation.Payload
}

func (c *core) recheckVenueBeforeSubmit(epoch uint64, client exchangeAPI, operation vault.ExchangeOperation) error {
	if operation.Kind == "transfer" {
		return nil
	} // No dialog; its current-stack own-UID balance proof was just checked.
	api, ok := client.(exchangeVenueSpotAPI)
	if !ok || operation.Venue == nil {
		return errExchange
	}
	var order bybit.SpotOrder
	if strictjson.Decode([]byte(operation.Payload), &order) != nil {
		return errExchange
	}
	ctx, cancel := c.networkContextAt(60*time.Second, epoch)
	defer cancel()
	quote, uid, err := c.venueSpotQuoteAt(ctx, client, api, order.Symbol, order.Side)
	if err != nil {
		return err
	}
	if uid != operation.Venue.UID || quote.BaseCoin != operation.Venue.BaseCoin || quote.QuoteCoin != operation.Venue.QuoteCoin {
		return exchangeReadFailure("INSTRUMENT", bybit.ErrInvalidResponse)
	}
	if validateExchangeOrder(quote.legacyLimits(), order.Qty, order.SlippageTolerance) != nil {
		return ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if !exchangeAtLeast(quote.UnifiedAvailable, order.Qty) {
		return ipc.NewRequestError("EXCHANGE_UNIFIED_INSUFFICIENT")
	}
	// Compare the fresh taker fee at the indicative price used for consent.
	// Price changes alone must not invalidate an otherwise exact market order,
	// but an increased fee cannot silently replace its approved estimate.
	limits := quote.legacyLimits()
	limits.LastPrice = operation.LastPrice
	fee, coin, err := exchangeFeeEstimate(limits, order.Qty, order.Side)
	if err != nil || coin != operation.FeeCoin || !exchangeAtLeast(operation.Fee, fee) {
		return exchangeReadFailure("FEES", bybit.ErrInvalidResponse)
	}
	return nil
}

type venueTradeClient struct {
	exchangeAPI
	api      exchangeVenueSpotAPI
	identity exchange.VenueLedger
}

func (v *venueTradeClient) CreateOrder(ctx context.Context, order bybit.SpotOrder) (bybit.OrderAcknowledgement, error) {
	return v.api.CreateVenueSpotOrder(ctx, order, v.identity.BaseCoin, v.identity.QuoteCoin)
}
func (v *venueTradeClient) FindOrder(ctx context.Context, symbol, link string) (*bybit.Order, error) {
	return v.api.VenueFindOrder(ctx, symbol, link)
}
func (v *venueTradeClient) Executions(ctx context.Context, symbol, link, cursor string) (bybit.ExecutionPage, error) {
	return v.api.VenueExecutions(ctx, symbol, link, cursor)
}

func venueTradeClientFor(client exchangeAPI, operation vault.ExchangeOperation) (exchangeAPI, error) {
	if operation.Venue == nil || !operation.Venue.ValidPayload(operation.Kind, operation.ID, operation.Payload) {
		return nil, errExchange
	}
	if operation.Kind == "transfer" {
		return client, nil
	}
	if existing, ok := client.(*venueTradeClient); ok {
		if existing.identity != *operation.Venue {
			return nil, errExchange
		}
		return existing, nil
	}
	api, ok := client.(exchangeVenueSpotAPI)
	if !ok {
		return nil, errExchange
	}
	return &venueTradeClient{exchangeAPI: client, api: api, identity: *operation.Venue}, nil
}

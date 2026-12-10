package signer

import (
	"encoding/json"
	"fmt"
	"math/big"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

type VenueExchangeIntent struct {
	Kind      string                 `json:"kind"`
	Venue     exchange.VenueLedger   `json:"venue"`
	Order     *bybit.SpotOrder       `json:"order,omitempty"`
	Transfer  *bybit.TransferRequest `json:"transfer,omitempty"`
	LastPrice string                 `json:"lastPrice,omitempty"`
	Fee       string                 `json:"fee"`
	FeeCoin   string                 `json:"feeCoin"`
}

func copyExchangeOperation(operation vault.ExchangeOperation) vault.ExchangeOperation {
	if operation.ReceivingAsset != nil {
		asset := *operation.ReceivingAsset
		operation.ReceivingAsset = &asset
	}
	if operation.Venue != nil {
		identity := *operation.Venue
		operation.Venue = &identity
	}
	return operation
}

func venueExchangePolicy(operation vault.ExchangeOperation) bool {
	provider, known := exchange.ProviderForEndpoint(operation.Endpoint)
	if !known || provider.ID != "bybit" || operation.Venue == nil || !operation.CurrentFunds || operation.AccountID != "" || operation.AssetID != "" || operation.ChainType != "" || operation.ContractAddress != "" || !operation.Venue.ValidPayload(operation.Kind, operation.ID, operation.Payload) || !exchangeDecimal(operation.Fee, false) {
		return false
	}
	if operation.Kind == "transfer" {
		return operation.Fee == "0" && operation.FeeCoin == operation.Venue.Coin && operation.LastPrice == ""
	}
	var order bybit.SpotOrder
	if strictjson.Decode([]byte(operation.Payload), &order) != nil || !exchangeDecimal(operation.LastPrice, true) {
		return false
	}
	slippage, err := amount.Parse(order.SlippageTolerance, 2)
	limit, _ := new(big.Int).SetString(slippage, 10)
	if err != nil || limit == nil || limit.Cmp(big.NewInt(100)) > 0 {
		return false
	}
	feeCoin := operation.Venue.QuoteCoin
	if order.Side == "Buy" {
		feeCoin = operation.Venue.BaseCoin
	}
	return operation.FeeCoin == feeCoin
}

// PrepareVenueExchange is private to the trusted core/signer channel. Venue
// custody trades/transfers have their own typed identity; no wallet account or
// fabricated on-chain asset is accepted as a substitute.
func (e *Engine) PrepareVenueExchange(intent VenueExchangeIntent) (vault.ExchangeOperation, error) {
	x, err := e.exchangeData()
	if err != nil || e.data.Environment != "mainnet" || x.Selected() != "bybit" || x.Credential("bybit") == nil || len(x.Operations) >= 1000 || !intent.Venue.Valid(intent.Kind) {
		return vault.ExchangeOperation{}, ErrDenied
	}
	for _, operation := range x.Operations {
		if e.exchangePreparationBlocked(operation, true) {
			return vault.ExchangeOperation{}, ErrDenied
		}
	}
	id := ID()
	var payload any
	switch intent.Kind {
	case "swap":
		if intent.Order == nil || intent.Transfer != nil {
			return vault.ExchangeOperation{}, ErrDenied
		}
		order := *intent.Order
		order.OrderLinkID = id
		payload = order
	case "transfer":
		if intent.Transfer == nil || intent.Order != nil {
			return vault.ExchangeOperation{}, ErrDenied
		}
		transfer := *intent.Transfer
		transfer.TransferID = exchangeUUID(id)
		payload = transfer
	default:
		return vault.ExchangeOperation{}, ErrDenied
	}
	encoded, _ := json.Marshal(payload)
	identity := intent.Venue
	credential := x.Credential("bybit")
	now := time.Now().Unix()
	operation := vault.ExchangeOperation{CurrentFunds: true, ID: id, Kind: intent.Kind, Endpoint: credential.Endpoint, CredentialID: vault.ExchangeCredentialID(credential), Venue: &identity, Payload: string(encoded), State: "PREPARED", CreatedAt: now, ExpiresAt: now + 300, LastPrice: intent.LastPrice, Fee: intent.Fee, FeeCoin: intent.FeeCoin}
	if !venueExchangePolicy(operation) {
		return vault.ExchangeOperation{}, ErrDenied
	}
	if _, err := exchangeOperationRequest(operation, time.Now().UnixMilli()); err != nil {
		return vault.ExchangeOperation{}, ErrDenied
	}
	operation.Digest = vault.ExchangeDigest(operation)
	x.Operations = append(x.Operations, copyExchangeOperation(operation))
	if err := e.persist(); err != nil {
		return vault.ExchangeOperation{}, err
	}
	return operation, nil
}

func venueExchangeApproval(operation vault.ExchangeOperation) (string, error) {
	if !venueExchangePolicy(operation) {
		return "", ErrDenied
	}
	identity := operation.Venue
	summary := fmt.Sprintf("Service: Bybit\nEndpoint: %s\nOperation ID: %s\nVenue custody funds only; no on-chain wallet or token is involved.\n", operation.Endpoint, operation.ID)
	if operation.Kind == "transfer" {
		var request bybit.TransferRequest
		_ = strictjson.Decode([]byte(operation.Payload), &request)
		return summary + fmt.Sprintf("Transfer inside your own Bybit account\nExact amount: %s %s\nFrom account: %s\nTo account: %s\nOnly this exact new transfer is authorized.", request.Amount, request.Coin, request.FromAccountType, request.ToAccountType), nil
	}
	var order bybit.SpotOrder
	_ = strictjson.Decode([]byte(operation.Payload), &order)
	spend, receive := identity.BaseCoin, identity.QuoteCoin
	if order.Side == "Buy" {
		spend, receive = receive, spend
	}
	return summary + fmt.Sprintf("From account: UNIFIED\nSpot market order: %s %s\nBase asset: %s\nQuote asset: %s\nExact spending quantity: %s %s\nReceived asset: %s\nMaximum slippage: %s%% from Bybit's current best ask/bid\nMargin and borrowing: disabled\nLatest observed price (indicative): %s %s per %s\nEstimated trading fee: %s %s, deducted from received funds\nPartial fills and cancellation are possible. Actual verified executions and fees determine the received amount. Only this exact new order is authorized.", order.Side, order.Symbol, identity.BaseCoin, identity.QuoteCoin, order.Qty, spend, receive, order.SlippageTolerance, operation.LastPrice, identity.QuoteCoin, identity.BaseCoin, operation.Fee, operation.FeeCoin), nil
}

package signer

import (
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

func bybitOwnAccountTransfer(operation vault.ExchangeOperation) bool {
	provider, known := exchange.ProviderForEndpoint(operation.Endpoint)
	if !known || provider.ID != "bybit" || operation.Kind != "transfer" {
		return false
	}
	var request bybit.TransferRequest
	return strictjson.Decode([]byte(operation.Payload), &request) == nil && bybit.ValidateTransfer(request) == nil &&
		request.TransferID == exchangeUUID(operation.ID) &&
		(request.FromAccountType == "FUND" && request.ToAccountType == "UNIFIED" || request.FromAccountType == "UNIFIED" && request.ToAccountType == "FUND")
}

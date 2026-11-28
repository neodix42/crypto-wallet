package walletcore

import (
	"strconv"
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
)

// This proof exists only on the current trusted core stack. It is neither a
// public flag nor persisted authority; it retains identity from fresh reads
// already performed by the action instead of repeating those requests.
type exchangeTransferObservation struct {
	epoch    uint64
	endpoint string
	info     bybit.APIKeyInformation
	balances []exchangeBalance
}

func ownTransferObservation(epoch uint64, client exchangeAPI, info bybit.APIKeyInformation, balances []exchangeBalance) *exchangeTransferObservation {
	return &exchangeTransferObservation{epoch: epoch, endpoint: client.Endpoint(), info: info, balances: balances}
}

func (c *core) verifyOwnBybitTransferAt(epoch uint64, client exchangeAPI, intent exchangeIntent) error {
	provider, known := exchange.ProviderForEndpoint(client.Endpoint())
	if intent.Kind != "transfer" || !known || provider.ID != "bybit" {
		return nil
	}
	request := intent.Transfer
	if request == nil || !(request.FromAccountType == "FUND" && request.ToAccountType == "UNIFIED" || request.FromAccountType == "UNIFIED" && request.ToAccountType == "FUND") {
		return ipc.NewRequestError("INVALID_ARGUMENT")
	}
	value, err := exchangeAtomic(request.Amount)
	if err != nil || value.Sign() <= 0 {
		return ipc.NewRequestError("INVALID_ARGUMENT")
	}
	observation := intent.transferObservation
	if observation == nil {
		ctx, cancel := c.networkContextAt(30*time.Second, epoch)
		defer cancel()
		info, err := client.APIKeyInfo(ctx)
		if err != nil {
			return exchangeReadFailure("KEY", err)
		}
		balances, err := exchangeBalances(ctx, client, request.Coin)
		if err != nil {
			return exchangeReadFailure("BALANCE", err)
		}
		observation = ownTransferObservation(epoch, client, info, balances)
	}
	if observation.epoch != epoch || observation.endpoint != client.Endpoint() || observation.info.UserID <= 0 {
		return exchangeReadFailure("BALANCE", bybit.ErrInvalidResponse)
	}
	if observation.info.UTA != 1 {
		return ipc.NewRequestError("EXCHANGE_UNIFIED_REQUIRED")
	}
	if !exchangePermission(observation.info, "AccountTransfer") {
		return ipc.NewRequestError("EXCHANGE_TRANSFER_PERMISSION")
	}
	uid := strconv.FormatInt(observation.info.UserID, 10)
	if intent.venue != nil && (intent.venue.UID != uid || !intent.venue.Valid("transfer") || intent.venue.Coin != request.Coin || intent.venue.AccountType != request.FromAccountType) {
		return exchangeReadFailure("BALANCE", bybit.ErrInvalidResponse)
	}
	seen := map[string]bool{}
	available := ""
	for _, balance := range observation.balances {
		if balance.Coin != request.Coin {
			continue
		}
		if balance.memberID != uid || balance.accountID == "" || balance.AccountType != "FUND" && balance.AccountType != "UNIFIED" || seen[balance.AccountType] {
			return exchangeReadFailure("BALANCE", bybit.ErrInvalidResponse)
		}
		seen[balance.AccountType] = true
		if balance.AccountType == request.FromAccountType {
			available = balance.Available
		}
	}
	if !seen["FUND"] || !seen["UNIFIED"] {
		return exchangeReadFailure("BALANCE", bybit.ErrInvalidResponse)
	}
	if !exchangeAtLeast(available, request.Amount) {
		code := "EXCHANGE_FUNDING_INSUFFICIENT"
		if request.FromAccountType == "UNIFIED" {
			code = "EXCHANGE_UNIFIED_INSUFFICIENT"
		}
		return ipc.NewRequestError(code)
	}
	return nil
}

package walletcore

import (
	"context"
	"strconv"
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
)

type exchangeCustodyPurpose uint8

const (
	exchangeTransferToUnified exchangeCustodyPurpose = iota
	exchangeTransferToFunding
	exchangeSpotNoBorrow
)

// Bybit distinguishes funds movable within the UID from funds withdrawable
// outside it. A valid withdrawal-safe zero must not block an internal move or
// an ordinary spot trade. Only an outgoing UNIFIED→FUND transfer consumes the
// institutional LTV exit cap. All reported cap values must still be well formed.
func exchangeCustodyAvailable(balance bybit.Balance, purpose exchangeCustodyPurpose) (string, error) {
	values := []string{balance.Balance.WalletBalance, balance.Balance.TransferBalance}
	for _, cap := range []struct {
		field bybit.BalanceResponseField
		value string
	}{{bybit.BalanceResponseSafe, balance.Balance.TransferSafeAmount}, {bybit.BalanceResponseLTV, balance.Balance.LtvTransferSafeAmount}} {
		if cap.value != "" {
			if _, err := exchangeAtomic(cap.value); err != nil {
				return "", &bybit.BalanceResponseError{Field: cap.field}
			}
		}
	}
	if purpose == exchangeTransferToFunding && balance.Balance.LtvTransferSafeAmount != "" {
		values = append(values, balance.Balance.LtvTransferSafeAmount)
	}
	var safe = balance.Balance.WalletBalance
	for index, raw := range values {
		value, err := exchangeAtomic(raw)
		current, currentErr := exchangeAtomic(safe)
		if err != nil || currentErr != nil {
			field := []bybit.BalanceResponseField{bybit.BalanceResponseWallet, bybit.BalanceResponseTransfer, bybit.BalanceResponseLTV}[index]
			return "", &bybit.BalanceResponseError{Field: field}
		}
		if value.Cmp(current) < 0 {
			safe = raw
		}
	}
	value, _ := exchangeAtomic(safe)
	return exchangeDecimal(value)
}

func exchangeOwnTransferBalances(ctx context.Context, client exchangeAPI, coins ...string) ([]exchangeBalance, error) {
	return exchangeBalancesForPurpose(ctx, client, exchangeTransferToUnified, coins...)
}

func exchangeSpotBalances(ctx context.Context, client exchangeAPI, coins ...string) ([]exchangeBalance, error) {
	return exchangeBalancesForPurpose(ctx, client, exchangeSpotNoBorrow, coins...)
}

func exchangeBalancesForPurpose(ctx context.Context, client exchangeAPI, purpose exchangeCustodyPurpose, coins ...string) ([]exchangeBalance, error) {
	provider, known := exchange.ProviderForEndpoint(client.Endpoint())
	if !known || provider.ID != "bybit" {
		return exchangeBalances(ctx, client, coins...)
	}
	out := []exchangeBalance{}
	seen := map[string]bool{}
	for _, coin := range coins {
		if seen[coin] {
			continue
		}
		seen[coin] = true
		for _, kind := range []string{"FUND", "UNIFIED"} {
			wirePurpose := bybit.BalancePurposeTransfer
			if purpose == exchangeSpotNoBorrow && kind == "UNIFIED" {
				wirePurpose = bybit.BalancePurposeSpot
			}
			balance, err := exchangeBalanceForPurpose(ctx, client, kind, coin, wirePurpose)
			if err != nil {
				return nil, err
			}
			if balance.AccountType != kind {
				return nil, &bybit.BalanceResponseError{Field: "ACCOUNT_TYPE"}
			}
			if balance.Balance.Coin != coin {
				return nil, &bybit.BalanceResponseError{Field: "COIN"}
			}
			poolPurpose := purpose
			if purpose != exchangeSpotNoBorrow && kind == "UNIFIED" {
				poolPurpose = exchangeTransferToFunding
			}
			available, err := exchangeCustodyAvailable(balance, poolPurpose)
			if err != nil {
				return nil, err
			}
			out = append(out, exchangeBalance{AccountType: kind, Coin: coin, Available: available, WalletBalance: balance.Balance.WalletBalance, parsedBalance: balance})
		}
	}
	return out, nil
}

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
		balances, err := exchangeOwnTransferBalances(ctx, client, request.Coin)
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
		if err := exchangeBalanceIdentityError(balance.parsedBalance, observation.info, client.Endpoint(), balance.AccountType, request.Coin); err != nil {
			return exchangeReadFailure("BALANCE", err)
		}
		if balance.AccountType != "FUND" && balance.AccountType != "UNIFIED" || seen[balance.AccountType] {
			return exchangeReadFailure("BALANCE", &bybit.BalanceResponseError{Field: bybit.BalanceResponseShape})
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

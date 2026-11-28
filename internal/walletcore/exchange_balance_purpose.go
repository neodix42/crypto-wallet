package walletcore

import (
	"context"
	"strconv"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
)

type exchangePurposeBalanceAPI interface {
	AccountBalanceForPurpose(context.Context, string, string, bybit.BalancePurpose) (bybit.Balance, error)
}

// Production Bybit reads use the exact custody purpose. Other providers and
// retained compatibility backends keep their existing balance API.
func exchangeBalanceForPurpose(ctx context.Context, client exchangeAPI, kind, coin string, purpose bybit.BalancePurpose) (bybit.Balance, error) {
	if provider, known := exchange.ProviderForEndpoint(client.Endpoint()); known && provider.ID == "bybit" {
		if api, ok := client.(exchangePurposeBalanceAPI); ok {
			return api.AccountBalanceForPurpose(ctx, kind, coin, purpose)
		}
	}
	return client.AccountBalance(ctx, kind, coin)
}

func exchangeBalancesUIDError(client exchangeAPI, info bybit.APIKeyInformation, balances []exchangeBalance) error {
	if provider, known := exchange.ProviderForEndpoint(client.Endpoint()); !known || provider.ID != "bybit" {
		return nil
	}
	if info.UserID <= 0 {
		return &bybit.BalanceResponseError{Field: bybit.BalanceResponseMemberIDMissing}
	}
	for _, balance := range balances {
		if err := exchangeBalanceIdentityError(balance.parsedBalance, info, client.Endpoint(), balance.AccountType, balance.Coin); err != nil {
			return err
		}
	}
	return nil
}

func exchangeBalanceIdentityError(balance bybit.Balance, info bybit.APIKeyInformation, endpoint, kind, coin string) error {
	if info.UserID <= 0 {
		return &bybit.BalanceResponseError{Field: bybit.BalanceResponseMemberIDMissing}
	}
	if balance.MemberID == "" {
		// Only the real signed own-query path can prove an implicit UID. A
		// plain compatibility response cannot manufacture this provenance.
		if !balance.OwnQueryMatches(info, endpoint, kind, coin) {
			return &bybit.BalanceResponseError{Field: bybit.BalanceResponseMemberIDMissing}
		}
	} else if balance.MemberID != strconv.FormatInt(info.UserID, 10) {
		return &bybit.BalanceResponseError{Field: bybit.BalanceResponseMemberIDMismatch}
	}
	// Explicit repeated UID values cannot downgrade a real signed read to the
	// compatibility path when the API credential or original snapshot changed.
	if balance.RequiresOwnQueryProof(info) && !balance.OwnQueryMatches(info, endpoint, kind, coin) {
		return &bybit.BalanceResponseError{Field: bybit.BalanceResponseMemberIDMissing}
	}
	if balance.AccountType != kind {
		return &bybit.BalanceResponseError{Field: "ACCOUNT_TYPE"}
	}
	if balance.Balance.Coin != coin {
		return &bybit.BalanceResponseError{Field: "COIN"}
	}
	return nil
}

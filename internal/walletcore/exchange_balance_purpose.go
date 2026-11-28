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
		return &bybit.BalanceResponseError{Field: "MEMBER_ID"}
	}
	uid := strconv.FormatInt(info.UserID, 10)
	for _, balance := range balances {
		if balance.memberID != uid {
			return &bybit.BalanceResponseError{Field: "MEMBER_ID"}
		}
	}
	return nil
}

func exchangeBalanceIdentityError(balance bybit.Balance, kind, coin, uid string) error {
	if uid == "" || balance.MemberID != uid {
		return &bybit.BalanceResponseError{Field: "MEMBER_ID"}
	}
	if balance.AccountType != kind {
		return &bybit.BalanceResponseError{Field: "ACCOUNT_TYPE"}
	}
	if balance.Balance.Coin != coin {
		return &bybit.BalanceResponseError{Field: "COIN"}
	}
	return nil
}

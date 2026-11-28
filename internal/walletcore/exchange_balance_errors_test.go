package walletcore

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
)

func TestBalanceValidationDiagnosticsKeepOnlyReviewedFieldCategories(t *testing.T) {
	for _, field := range []bybit.BalanceResponseField{
		bybit.BalanceResponseShape, bybit.BalanceResponseAccountType, bybit.BalanceResponseAccountID,
		bybit.BalanceResponseMemberID, bybit.BalanceResponseCoin, bybit.BalanceResponseWallet,
		bybit.BalanceResponseMemberIDMissing, bybit.BalanceResponseMemberIDType, bybit.BalanceResponseMemberIDMismatch,
		bybit.BalanceResponseTransfer, bybit.BalanceResponseSafe, bybit.BalanceResponseLTV,
	} {
		t.Run(string(field), func(t *testing.T) {
			err := fmt.Errorf("PRIVATE_CANARY payload={credentials:never-show}: %w", &bybit.BalanceResponseError{Field: field})
			classified := exchangeReadFailure("BALANCE", err)
			code := ipc.PublicErrorCode(classified)
			if code != "EXCHANGE_READ_BALANCE__BALANCE_"+string(field) || strings.Contains(classified.Error(), "PRIVATE") || strings.Contains(classified.Error(), "credentials") {
				t.Fatal("balance validation lost its safe field category or leaked response text", code, classified)
			}
			_, cause, ok := ipc.ExchangeReadErrorParts(ipc.PublicErrorCode(exchangeReadFailure("COIN", err)))
			if !ok || strings.HasPrefix(cause, "BALANCE_") {
				t.Fatal("balance category acquired an unrelated stage identity", cause)
			}
		})
	}
	unknown := &bybit.BalanceResponseError{Field: bybit.BalanceResponseField("PRIVATE_CANARY")}
	if code := ipc.PublicErrorCode(exchangeReadFailure("BALANCE", unknown)); code != "EXCHANGE_READ_BALANCE__PROVIDER_INVALID_RESPONSE" || strings.Contains(unknown.Error(), "PRIVATE") {
		t.Fatal("unreviewed diagnostic field escaped the closed category set", code)
	}
}

func TestCoreBalanceValidationRetainsIdentityAndAmountFailureCategories(t *testing.T) {
	for _, test := range []struct {
		field bybit.BalanceResponseField
		edit  func(*bybit.Balance)
	}{
		{bybit.BalanceResponseMemberIDMismatch, func(b *bybit.Balance) { b.MemberID = "999" }},
		{bybit.BalanceResponseAccountType, func(b *bybit.Balance) { b.AccountType = "UNIFIED" }},
		{bybit.BalanceResponseCoin, func(b *bybit.Balance) { b.Balance.Coin = "OTHER" }},
	} {
		balance := ownTransferBalance("FUND", "USDT")
		test.edit(&balance)
		var classified *bybit.BalanceResponseError
		err := exchangeBalanceIdentityError(balance, bybit.APIKeyInformation{UserID: 123}, "https://api.bybit.com", "FUND", "USDT")
		if !errors.As(err, &classified) || classified.Field != test.field || !errors.Is(err, bybit.ErrInvalidResponse) {
			t.Fatal("core identity refusal lost its typed cause", test.field, err)
		}
	}
	for _, field := range []bybit.BalanceResponseField{bybit.BalanceResponseWallet, bybit.BalanceResponseTransfer, bybit.BalanceResponseSafe, bybit.BalanceResponseLTV} {
		balance := ownTransferBalance("FUND", "USDT")
		switch field {
		case bybit.BalanceResponseWallet:
			balance.Balance.WalletBalance = "PRIVATE_INVALID"
		case bybit.BalanceResponseTransfer:
			balance.Balance.TransferBalance = "PRIVATE_INVALID"
		case bybit.BalanceResponseSafe:
			balance.Balance.TransferSafeAmount = "PRIVATE_INVALID"
		case bybit.BalanceResponseLTV:
			balance.Balance.LtvTransferSafeAmount = "PRIVATE_INVALID"
		}
		for _, read := range []func(bybit.Balance) (string, error){exchangeSafeBalance, func(value bybit.Balance) (string, error) {
			return exchangeCustodyAvailable(value, exchangeSpotNoBorrow)
		}} {
			_, err := read(balance)
			var classified *bybit.BalanceResponseError
			if !errors.As(err, &classified) || classified.Field != field || strings.Contains(err.Error(), "PRIVATE") {
				t.Fatal("core amount refusal lost its typed safe category", field, err)
			}
		}
	}
}

package walletcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
)

func ownTransferBalance(kind, coin string) bybit.Balance {
	balance := bybit.Balance{AccountType: kind, AccountID: "1", MemberID: "123"}
	balance.Balance.Coin, balance.Balance.WalletBalance, balance.Balance.TransferBalance, balance.Balance.TransferSafeAmount = coin, "10", "10", "10"
	return balance
}

func TestOwnBybitTransfersUseFreshUIDBoundBalancesOnceAndKeepExactDirection(t *testing.T) {
	for _, method := range []string{"exchangeFundingMove", "exchangeUnifiedMove"} {
		t.Run(method, func(t *testing.T) {
			c, api, adapter, path := fixtureExchangeCoordinator(t)
			reads := 0
			api.balanceHook = func(kind, coin string) (bybit.Balance, error) {
				reads++
				return ownTransferBalance(kind, coin), nil
			}
			result := exchangeResultCall(t, c, method, map[string]any{"amount": "0.123456789012345678"})
			from, to := "FUND", "UNIFIED"
			if method == "exchangeUnifiedMove" {
				from, to = to, from
			}
			if result.State != "CONFIRMED" || result.Kind != "transfer" || api.transfer.Coin != "ETH" || api.transfer.Amount != "0.123456789012345678" || api.transfer.FromAccountType != from || api.transfer.ToAccountType != to || reads != 2 || api.posts != 1 || adapter.prepares != 0 || adapter.submits != 0 || independentExchangeOperationCount(t, path) != 1 {
				t.Fatal("own transfer changed exact direction/amount, repeated balance reads or moved on-chain funds", result, api.transfer, reads)
			}
		})
	}
}

func TestOwnBybitTransfersRejectWrongUIDCoinAccountsAndUnsafeAvailabilityBeforePreparation(t *testing.T) {
	for _, method := range []string{"exchangeFundingMove", "exchangeUnifiedMove"} {
		for _, scenario := range []string{"source-uid", "target-uid", "key-uid", "source-coin", "target-account", "missing-account-id", "safe-source"} {
			t.Run(method+"/"+scenario, func(t *testing.T) {
				c, api, _, path := fixtureExchangeCoordinator(t)
				from := "FUND"
				if method == "exchangeUnifiedMove" {
					from = "UNIFIED"
				}
				if scenario == "key-uid" {
					api.info.UserID = 456
				}
				api.balanceHook = func(kind, coin string) (bybit.Balance, error) {
					balance := ownTransferBalance(kind, coin)
					switch {
					case scenario == "source-uid" && kind == from || scenario == "target-uid" && kind != from:
						balance.MemberID = "456"
					case scenario == "source-coin" && kind == from:
						balance.Balance.Coin = "USDT"
					case scenario == "target-account" && kind != from:
						balance.AccountType = from
					case scenario == "missing-account-id":
						balance.AccountID = ""
					case scenario == "safe-source" && kind == from:
						balance.Balance.TransferSafeAmount = "0.01"
					}
					return balance, nil
				}
				if _, err := c.handle(exchangeMessage(method, map[string]any{"amount": "0.5"})); err == nil || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
					t.Fatal("unsafe own-account transfer reached preparation or POST", scenario, err)
				}
			})
		}
	}
}

func TestOwnTransferObservationRemainsPrivateAndCannotBeCallerSupplied(t *testing.T) {
	for _, field := range []string{"skipConfirm", "transferObservation", "memberID", "accountID"} {
		c, api, _, path := fixtureExchangeCoordinator(t)
		if _, err := c.handle(exchangeMessage("exchangeFundingMove", map[string]any{"amount": "0.1", field: true})); err == nil || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
			t.Fatal("public caller supplied private transfer authority", field, err)
		}
	}
	c, api, _, _ := fixtureExchangeCoordinator(t)
	balances, err := exchangeBalances(context.Background(), api, "ETH")
	if err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(balances)
	if strings.Contains(string(encoded), "memberID") || strings.Contains(string(encoded), "accountID") {
		t.Fatal("private UID/ledger proof leaked into public balances")
	}
	encoded, _ = json.Marshal(exchangeIntent{Kind: "transfer", transferObservation: ownTransferObservation(c.epoch, api, api.info, balances)})
	if strings.Contains(string(encoded), "transferObservation") || strings.Contains(string(encoded), "balances") {
		t.Fatal("private observation became caller-selectable serialized authority")
	}
}

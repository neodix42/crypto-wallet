package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func singleCoinResult(kind string) map[string]any {
	return map[string]any{"accountType": kind, "accountId": "10001", "memberId": "123", "balance": map[string]any{"coin": "USDT", "walletBalance": "1549.606", "transferBalance": "1549.606", "transferSafeAmount": "", "ltvTransferSafeAmount": ""}}
}

func TestSingleCoinBalancePreservesConditionalSafeAmountsWithoutChangingReadAuthority(t *testing.T) {
	for _, kind := range []string{"FUND", "UNIFIED"} {
		for _, cap := range []string{"empty", "omitted", "zero", "limited"} {
			t.Run(kind+"/"+cap, func(t *testing.T) {
				result := singleCoinResult(kind)
				values := result["balance"].(map[string]any)
				switch cap {
				case "omitted":
					delete(values, "transferSafeAmount")
					delete(values, "ltvTransferSafeAmount")
				case "zero":
					values["transferSafeAmount"] = "0"
				case "limited":
					values["ltvTransferSafeAmount"] = "1000.00000001"
				}
				raw, _ := json.Marshal(result)
				client := testClient(t, string(raw))
				client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
					query := request.URL.Query()
					to := "UNIFIED"
					if kind == "UNIFIED" {
						to = "FUND"
					}
					if request.Method != "GET" || request.URL.Path != "/v5/asset/transfer/query-account-coin-balance" || len(query) != 4 || query.Get("accountType") != kind || query.Get("toAccountType") != to || query.Get("coin") != "USDT" || query.Get("withTransferSafeAmount") != "1" {
						t.Error("balance parsing changed the exact own-account read", request.Method, request.URL)
					}
					return resultResponse(string(raw)), nil
				})
				balance, err := client.AccountBalance(context.Background(), kind, "USDT")
				if err != nil || balance.Balance.WalletBalance != "1549.606" || balance.Balance.TransferBalance != "1549.606" || balance.MemberID != "123" || balance.AccountID != "10001" {
					t.Fatal("conditional withdrawal fields hid known transferable funds", balance, err)
				}
				if cap == "zero" && balance.Balance.TransferSafeAmount != "0" || cap == "limited" && balance.Balance.LtvTransferSafeAmount != "1000.00000001" {
					t.Fatal("a real safe cap was discarded", balance)
				}
			})
		}
	}
}

func TestSingleCoinBalanceRejectsMalformedCapsUnknownTransferAndMissingIdentity(t *testing.T) {
	for _, field := range []string{"transferSafeAmount", "ltvTransferSafeAmount", "transferBalance", "walletBalance"} {
		for _, bad := range []any{nil, 1, true, []any{}, "NaN", "-1"} {
			result := singleCoinResult("FUND")
			result["balance"].(map[string]any)[field] = bad
			raw, _ := json.Marshal(result)
			client := testClient(t, string(raw))
			if _, err := client.AccountBalance(context.Background(), "FUND", "USDT"); !errors.Is(err, ErrInvalidResponse) {
				t.Fatal("invalid balance amount became available", field, bad, err)
			}
		}
	}
	for _, field := range []string{"accountId", "memberId", "transferBalance", "TransferSafeAmount"} {
		result := singleCoinResult("FUND")
		if field == "accountId" || field == "memberId" {
			delete(result, field)
		} else if field == "TransferSafeAmount" {
			values := result["balance"].(map[string]any)
			delete(values, "transferSafeAmount")
			values[field] = "0"
		} else {
			delete(result["balance"].(map[string]any), field)
		}
		raw, _ := json.Marshal(result)
		if _, err := testClient(t, string(raw)).AccountBalance(context.Background(), "FUND", "USDT"); !errors.Is(err, ErrInvalidResponse) {
			t.Fatal("missing or ambiguous balance identity/amount accepted", field, err)
		}
	}
}

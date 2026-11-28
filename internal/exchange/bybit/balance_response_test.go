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

func TestSingleCoinBalanceAcceptsOfficialDocumentedResponseIncludingBusinessAndBonusFields(t *testing.T) {
	// Public response example from the endpoint reference, including fields
	// which are unrelated to the verified UID, pool, coin and exact amounts:
	// https://bybit-exchange.github.io/docs/v5/asset/balance/account-coin-balance
	const documented = `{"retCode":0,"retMsg":"success","result":{"accountType":"UNIFIED","bizType":1,"accountId":"1631385","memberId":"1631373","balance":{"coin":"USDT","walletBalance":"11999","transferBalance":"11999","bonus":"0","transferSafeAmount":"","ltvTransferSafeAmount":"7602.4861"}},"retExtInfo":{},"time":1690254521256}`
	client := testClient(t, "{}")
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(documented), nil
	})
	balance, err := client.AccountBalance(context.Background(), "UNIFIED", "USDT")
	if err != nil || balance.AccountType != "UNIFIED" || balance.AccountID != "1631385" || balance.MemberID != "1631373" || balance.Balance.Coin != "USDT" || balance.Balance.WalletBalance != "11999" || balance.Balance.TransferBalance != "11999" || balance.Balance.TransferSafeAmount != "" || balance.Balance.LtvTransferSafeAmount != "7602.4861" {
		t.Fatal("documented single-coin response failed exact parsing", balance, err)
	}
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
					fields := 4
					if kind == "UNIFIED" {
						to = "FUND"
						fields = 5
					}
					if request.Method != "GET" || request.URL.Path != "/v5/asset/transfer/query-account-coin-balance" || len(query) != fields || query.Get("accountType") != kind || query.Get("toAccountType") != to || query.Get("coin") != "USDT" || query.Get("withTransferSafeAmount") != "1" || kind == "UNIFIED" && query.Get("withLtvTransferSafeAmount") != "1" {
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
	for _, field := range []string{"memberId", "transferBalance", "TransferSafeAmount"} {
		result := singleCoinResult("FUND")
		if field == "memberId" {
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

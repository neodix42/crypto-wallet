package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestSingleCoinBalancePurposeBindsTheExactDocumentedOwnWalletQuery(t *testing.T) {
	for _, test := range []struct {
		name, pool string
		purpose    BalancePurpose
		query      url.Values
	}{
		{"funding-transfer", "FUND", BalancePurposeTransfer, url.Values{"accountType": {"FUND"}, "coin": {"USDT"}, "toAccountType": {"UNIFIED"}, "withTransferSafeAmount": {"1"}}},
		{"unified-transfer", "UNIFIED", BalancePurposeTransfer, url.Values{"accountType": {"UNIFIED"}, "coin": {"USDT"}, "toAccountType": {"FUND"}, "withTransferSafeAmount": {"1"}, "withLtvTransferSafeAmount": {"1"}}},
		{"spot", "UNIFIED", BalancePurposeSpot, url.Values{"accountType": {"UNIFIED"}, "coin": {"USDT"}, "withTransferSafeAmount": {"1"}}},
		{"withdrawal", "FUND", BalancePurposeWithdrawal, url.Values{"accountType": {"FUND"}, "coin": {"USDT"}, "withTransferSafeAmount": {"1"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			reads, authorizations := 0, 0
			result := singleCoinResult(test.pool)
			delete(result, "accountId") // Diagnostic presence does not prove the API-key UID.
			result["bizType"] = 1
			result["balance"].(map[string]any)["transferSafeAmount"] = "1549.606"
			result["balance"].(map[string]any)["bonus"] = "0"
			raw, _ := json.Marshal(result)
			client, err := NewWithTransport("https://api.bybit.com", func(_ context.Context, request AuthRequest) (Auth, error) {
				authorizations++
				if request.Method != "GET" || request.Path != "/v5/asset/transfer/query-account-coin-balance" || request.Payload != test.query.Encode() {
					t.Error("signer received different purpose/read scope", request)
				}
				return HMAC(fixtureKey, []byte(fixtureSecret), request)
			}, roundTripFunc(func(request *http.Request) (*http.Response, error) {
				reads++
				if request.Method != "GET" || request.URL.Scheme != "https" || request.URL.Host != "api.bybit.com" || request.URL.Path != "/v5/asset/transfer/query-account-coin-balance" || !reflect.DeepEqual(request.URL.Query(), test.query) {
					t.Error("purpose query changed pool/destination or gained cross-member authority", request.URL)
				}
				return resultResponse(string(raw)), nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			balance, err := client.AccountBalanceForPurpose(context.Background(), test.pool, "USDT", test.purpose)
			if err != nil || balance.AccountID != "" || balance.MemberID != "123" || balance.AccountType != test.pool || balance.Balance.Coin != "USDT" || balance.Balance.TransferBalance != "1549.606" || reads != 1 || authorizations != 1 {
				t.Fatal("exact purpose read failed UID/pool/coin/amount parsing or was repeated", balance, err, reads, authorizations)
			}
		})
	}
}

func TestSingleCoinBalanceOptionalBusinessAccountIDNeverReplacesRequiredUID(t *testing.T) {
	for _, mode := range []string{"omitted", "empty", "null", "number", "bool", "array", "object", "invalid", "oversized", "alias", "present"} {
		result := singleCoinResult("FUND")
		switch mode {
		case "omitted":
			delete(result, "accountId")
		case "empty":
			result["accountId"] = ""
		case "null":
			result["accountId"] = nil
		case "number":
			result["accountId"] = 123
		case "bool":
			result["accountId"] = true
		case "array":
			result["accountId"] = []string{"PUBLIC_CANARY"}
		case "object":
			result["accountId"] = map[string]any{"value": "PUBLIC_CANARY"}
		case "invalid":
			result["accountId"] = "PUBLIC CANARY"
		case "oversized":
			result["accountId"] = strings.Repeat("x", 129)
		case "alias":
			result["AccountId"] = "PUBLIC_CANARY"
		}
		raw, _ := json.Marshal(result)
		balance, err := testClient(t, string(raw)).AccountBalance(context.Background(), "FUND", "USDT")
		if err != nil || balance.MemberID != "123" || mode == "present" && balance.AccountID != "10001" || mode != "present" && balance.AccountID != "" {
			t.Fatal("business-account diagnostic changed required UID identity", mode, balance, err)
		}
	}
}

func TestSingleCoinBalancePurposeRequiresItsAmountsAndKeepsExplicitZero(t *testing.T) {
	for _, purpose := range []BalancePurpose{BalancePurposeTransfer, BalancePurposeSpot, BalancePurposeWithdrawal} {
		for _, safe := range []string{"omitted", "empty", "zero", "positive"} {
			pool := "FUND"
			if purpose == BalancePurposeSpot {
				pool = "UNIFIED"
			}
			result := singleCoinResult(pool)
			amounts := result["balance"].(map[string]any)
			if safe == "omitted" {
				delete(amounts, "transferSafeAmount")
			} else if safe == "zero" {
				amounts["transferSafeAmount"] = "0"
			} else if safe == "positive" {
				amounts["transferSafeAmount"] = "7.123456789123456789"
			}
			raw, _ := json.Marshal(result)
			balance, err := testClient(t, string(raw)).AccountBalanceForPurpose(context.Background(), pool, "USDT", purpose)
			if purpose == BalancePurposeWithdrawal && (safe == "omitted" || safe == "empty") {
				var responseErr *BalanceResponseError
				if !errors.As(err, &responseErr) || responseErr.Field != BalanceResponseSafe || !errors.Is(err, ErrInvalidResponse) {
					t.Fatal("withdrawal inferred safe funds from wallet/transfer totals", purpose, safe, err)
				}
			} else if err != nil || safe == "zero" && balance.Balance.TransferSafeAmount != "0" {
				t.Fatal("conditional or explicit-zero withdrawal cap was changed", purpose, safe, balance, err)
			}
		}
	}
}

func TestSingleCoinBalanceFailuresExposeOnlyClosedFieldCategories(t *testing.T) {
	for _, test := range []struct {
		field   BalanceResponseField
		mutate  func(map[string]any)
		purpose BalancePurpose
	}{
		{BalanceResponseShape, func(r map[string]any) { r["balance"] = nil }, BalancePurposeTransfer},
		{BalanceResponseAccountType, func(r map[string]any) { r["accountType"] = "UNIFIED" }, BalancePurposeTransfer},
		{BalanceResponseMemberIDType, func(r map[string]any) { r["memberId"] = true }, BalancePurposeTransfer},
		{BalanceResponseMemberIDType, func(r map[string]any) { r["memberId"] = "0123" }, BalancePurposeTransfer},
		{BalanceResponseMemberIDType, func(r map[string]any) { r["memberId"] = "PUBLIC_CANARY" }, BalancePurposeTransfer},
		{BalanceResponseCoin, func(r map[string]any) { r["balance"].(map[string]any)["coin"] = "VVV" }, BalancePurposeTransfer},
		{BalanceResponseWallet, func(r map[string]any) { r["balance"].(map[string]any)["walletBalance"] = "PUBLIC_CANARY" }, BalancePurposeTransfer},
		{BalanceResponseTransfer, func(r map[string]any) { r["balance"].(map[string]any)["transferBalance"] = "" }, BalancePurposeTransfer},
		{BalanceResponseSafe, func(r map[string]any) { r["balance"].(map[string]any)["transferSafeAmount"] = nil }, BalancePurposeSpot},
		{BalanceResponseLTV, func(r map[string]any) { r["balance"].(map[string]any)["ltvTransferSafeAmount"] = "NaN" }, BalancePurposeTransfer},
	} {
		t.Run(string(test.field), func(t *testing.T) {
			pool := "FUND"
			if test.purpose == BalancePurposeSpot {
				pool = "UNIFIED"
			}
			result := singleCoinResult(pool)
			test.mutate(result)
			raw, _ := json.Marshal(result)
			_, err := testClient(t, string(raw)).AccountBalanceForPurpose(context.Background(), pool, "USDT", test.purpose)
			var responseErr *BalanceResponseError
			if !errors.As(err, &responseErr) || !errors.Is(err, ErrInvalidResponse) || responseErr.Field != test.field || strings.Contains(err.Error(), "PUBLIC_CANARY") || strings.Contains(err.Error(), "10001") || strings.Contains(err.Error(), "1549.606") || strings.Contains(err.Error(), "{") {
				t.Fatal("invalid response lost bounded field category or exposed provider content", test.field, err)
			}
		})
	}
}

func TestSingleCoinBalancePurposeRefusesUnknownOrCrossMemberReadAuthority(t *testing.T) {
	client := testClient(t, "{}")
	client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("invalid balance purpose reached HTTP")
		return nil, nil
	})
	for _, test := range []struct {
		pool, coin string
		purpose    BalancePurpose
	}{{"FUND", "USDT", BalancePurposeSpot}, {"UNIFIED", "USDT", BalancePurposeWithdrawal}, {"CONTRACT", "USDT", BalancePurposeTransfer}, {"FUND", "usdt", BalancePurposeTransfer}, {"FUND", "USDT", 0}, {"FUND", "USDT", 255}} {
		if _, err := client.AccountBalanceForPurpose(context.Background(), test.pool, test.coin, test.purpose); !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("invalid purpose/pool became an authenticated read", test, err)
		}
	}
	base := url.Values{"accountType": {"UNIFIED"}, "coin": {"USDT"}, "withTransferSafeAmount": {"1"}}
	for key, value := range map[string]string{"memberId": "456", "toMemberId": "456", "withBonus": "1", "address": "PUBLIC_CANARY", "withLtvTransferSafeAmount": "1", "toAccountType": "UNIFIED"} {
		query, _ := url.ParseQuery(base.Encode())
		query.Set(key, value)
		if ValidateAuthRequest(readRequest("/v5/asset/transfer/query-account-coin-balance", query.Encode())) == nil {
			t.Fatal("purpose read allowed extra UID, unsupported destination or unbound loan scope", key)
		}
	}
}

func TestTrustedBalanceTransportRetainsEndpointTimeoutAndRedirectPolicy(t *testing.T) {
	requests := 0
	transport := roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		r := response(`{"retCode":0,"result":{}}`)
		r.StatusCode = http.StatusFound
		r.Header.Set("Location", "https://other.example.invalid/private")
		return r, nil
	})
	for _, endpoint := range []string{"http://api.bybit.com", "https://api.bybit.com/extra", "https://other.example.invalid"} {
		if _, err := NewWithTransport(endpoint, nil, transport); !errors.Is(err, ErrInvalidRequest) {
			t.Fatal("transport seam admitted an arbitrary endpoint", endpoint, err)
		}
	}
	if _, err := NewWithTransport("https://api.bybit.com", nil, nil); !errors.Is(err, ErrInvalidRequest) {
		t.Fatal("nil transport disabled the fixed network policy", err)
	}
	client, err := NewWithTransport("https://api.bybit.com", func(_ context.Context, request AuthRequest) (Auth, error) {
		return HMAC(fixtureKey, []byte(fixtureSecret), request)
	}, transport)
	if err != nil || client.http.Timeout != 15*time.Second || client.http.Jar != nil || client.http.CheckRedirect == nil {
		t.Fatal("trusted transport changed the normal HTTP policy", err)
	}
	_, err = client.AccountBalanceForPurpose(context.Background(), "UNIFIED", "USDT", BalancePurposeSpot)
	var providerErr *APIError
	if !errors.As(err, &providerErr) || providerErr.HTTPStatus != http.StatusFound || requests != 1 {
		t.Fatal("balance transport followed an authenticated redirect or hid status", err, requests)
	}
}

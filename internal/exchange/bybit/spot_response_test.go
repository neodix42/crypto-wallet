package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func TestSpotResponseDiagnosticIsFixedPrivateAndRetainsInvalidResponseClass(t *testing.T) {
	fields := []string{"RESPONSE", "PAGE", "CURSOR", "CATEGORY", "IDENTITY", "SIDE", "ORDER_TYPE", "ORDER_QTY", "MARKET_UNIT", "LEVERAGE", "CUM_EXEC_QTY", "CUM_EXEC_VALUE", "CUM_EXEC_FEE", "AVG_PRICE", "ORDER_STATUS", "REJECT_REASON", "EXEC_PRICE", "EXEC_QTY", "EXEC_VALUE", "EXEC_FEE", "FEE_CURRENCY", "EXTRA_FEES"}
	for _, field := range fields {
		err := NewSpotResponseError(field)
		if err.Field() != field || !errors.Is(err, ErrInvalidResponse) || err.Error() != "Bybit spot response could not be verified" {
			t.Fatal("safe field/category changed", field, err)
		}
		raw, _ := json.Marshal(err)
		if string(raw) != "{}" {
			t.Fatal("private diagnostic field escaped through JSON", string(raw))
		}
	}
	const canary = "private-provider-value-key-order-amount-canary"
	for _, field := range []string{"", canary, "orderQty", "ORDER_QTY\n"} {
		err := NewSpotResponseError(field)
		if err.Field() != "RESPONSE" || err.field != "RESPONSE" || strings.Contains(err.Error(), canary) {
			t.Fatal("arbitrary field text retained", err)
		}
	}
	var nilDiagnostic *SpotResponseError
	if nilDiagnostic.Field() != "RESPONSE" || (&SpotResponseError{field: canary}).Field() != "RESPONSE" {
		t.Fatal("zero/corrupted category exposed arbitrary text")
	}
}

func TestSpotResponseDiagnosticsNeverMisclassifyAuthorizerOrTransportFailure(t *testing.T) {
	for _, cause := range []error{context.Canceled, ErrUnavailable, &APIError{Code: 10002}, &authorizationError{cause: ErrInvalidResponse}} {
		if got := spotResponseReadFailure(cause); got != cause {
			t.Fatal("non-provider or authorization failure reclassified", cause, got)
		}
	}
	if err := spotResponseReadFailure(ErrInvalidResponse); !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("invalid response class lost", err)
	}
	for _, kind := range []string{"order", "executions"} {
		t.Run(kind, func(t *testing.T) {
			client := testClient(t, "{}")
			client.authorize = func(context.Context, AuthRequest) (Auth, error) {
				return Auth{}, &authorizationError{cause: ErrInvalidResponse}
			}
			calls := 0
			client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return nil, errors.New("must not reach HTTP") })
			var err error
			if kind == "order" {
				_, err = client.FindOrder(context.Background(), "APTUSDT", "original-apt-sixty-usdt")
			} else {
				_, err = client.Executions(context.Background(), "APTUSDT", "original-apt-sixty-usdt", "")
			}
			var diagnostic *SpotResponseError
			if !errors.Is(err, ErrAuthorization) || errors.As(err, &diagnostic) || calls != 0 {
				t.Fatal("pre-HTTP denial became a provider parser fault", err, calls)
			}
		})
	}
}

func TestFindOrderDiagnosticNamesOnlyTheFailedFixedField(t *testing.T) {
	for _, test := range []struct{ field, old, value string }{
		{"RESPONSE", `"qty":"100"`, `"qty":100`},
		{"CATEGORY", `"category":"spot"`, `"category":"linear"`},
		{"PAGE", `"list":[{`, `"list":[{}, {`},
		{"CURSOR", `"nextPageCursor":"page_args%3Dfd4300ae-7847-404e-b947-b46980a4d140%26symbol%3D6%26"`, `"nextPageCursor":"bad\ncursor"`},
		{"IDENTITY", `"symbol":"APTUSDT"`, `"symbol":"FOREIGNUSDT"`},
		{"SIDE", `"side":"Buy"`, `"side":"unknown"`},
		{"ORDER_TYPE", `"orderType":"Market"`, `"orderType":"Limit"`},
		{"MARKET_UNIT", `"marketUnit":"quoteCoin"`, `"marketUnit":"baseCoin"`},
		{"LEVERAGE", `"isLeverage":"0"`, `"isLeverage":"1"`},
		{"ORDER_QTY", `"qty":"100"`, `"qty":"0"`},
		{"CUM_EXEC_QTY", `"cumExecQty":"26.58"`, `"cumExecQty":"-1"`},
		{"CUM_EXEC_VALUE", `"cumExecValue":"99.9408"`, `"cumExecValue":"invalid"`},
		{"CUM_EXEC_FEE", `"cumExecValue":"99.9408"`, `"cumExecValue":"99.9408","cumExecFee":"invalid"`},
		{"AVG_PRICE", `"avgPrice":"3.76"`, `"avgPrice":"invalid"`},
		{"ORDER_STATUS", `"orderStatus":"Filled"`, `"orderStatus":"invalid\nstatus"`},
		{"REJECT_REASON", `"rejectReason":"EC_NoError"`, `"rejectReason":"invalid\nreason"`},
	} {
		t.Run(test.field, func(t *testing.T) {
			client := testClient(t, "{}")
			client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return spotOrderEnvelopeResponse(strings.Replace(spotOrderCursorEnvelope, test.old, test.value, 1)), nil
			})
			order, err := client.FindOrder(context.Background(), "APTUSDT", "original-apt-spot-request")
			var diagnostic *SpotResponseError
			if order != nil || !errors.Is(err, ErrInvalidResponse) || !errors.As(err, &diagnostic) || diagnostic.Field() != test.field || strings.Contains(err.Error(), "invalid") || strings.Contains(err.Error(), "FOREIGN") {
				t.Fatal("unsafe/missing original-order field diagnostic", order, err)
			}
		})
	}
}

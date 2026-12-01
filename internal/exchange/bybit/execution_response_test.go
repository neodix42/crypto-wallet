package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// Synthetic APTUSDT market-buy fills using the current V5 REST field names.
// orderQty describes order metadata, not this fill's positive execQty/value or
// the immutable submitted quote-currency budget. No private response is used.
// https://bybit-exchange.github.io/docs/v5/order/execution
const spotExecutionEnvelope = `{
 "retCode":0,"retMsg":"OK","result":{"category":"spot","nextPageCursor":"execution_page%3D2%26symbol%3DAPTUSDT",
 "list":[{"symbol":"APTUSDT","orderId":"execution-original-order","orderLinkId":"original-apt-sixty-usdt",
 "side":"Buy","orderPrice":"0","orderQty":"0","leavesQty":"0","orderType":"Market","stopOrderType":"UNKNOWN",
 "execFee":"0.1","execFeeV2":"","execId":"original-execution-1","execPrice":"0.3868","execQty":"100","execType":"Trade",
 "execValue":"38.68","execTime":"1796149440000","feeCurrency":"APT","isMaker":false,"feeRate":"0.001",
 "tradeIv":"","markIv":"","markPrice":"","indexPrice":"","underlyingPrice":"","blockTradeId":"","closedSize":"",
 "seq":98800112233,"extraFees":""}]},"retExtInfo":{},"time":1796149440100}`

func TestExecutionPagesPreserveZeroOrderMetadataAndExactPositiveFills(t *testing.T) {
	client := testClient(t, "{}")
	calls := 0
	client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		calls++
		q := request.URL.Query()
		if request.Method != "GET" || request.URL.Path != "/v5/execution/list" || q.Get("category") != "spot" || q.Get("symbol") != "APTUSDT" || q.Get("orderLinkId") != "original-apt-sixty-usdt" || q.Get("limit") != "100" {
			t.Fatal("changed original read scope or attempted write", request.Method, request.URL)
		}
		body := spotExecutionEnvelope
		if calls == 1 {
			if q.Get("cursor") != "" {
				t.Fatal("first page has cursor", q)
			}
		} else if calls == 2 {
			if q.Get("cursor") != "execution_page%3D2%26symbol%3DAPTUSDT" {
				t.Fatal("opaque continuation was reinterpreted", q)
			}
			body = strings.ReplaceAll(body, "execution_page%3D2%26symbol%3DAPTUSDT", "")
			body = strings.ReplaceAll(body, "original-execution-1", "original-execution-2")
			body = strings.ReplaceAll(body, `"execQty":"100"`, `"execQty":"55.1"`)
			body = strings.ReplaceAll(body, `"execValue":"38.68"`, `"execValue":"21.31268"`)
			body = strings.ReplaceAll(body, `"execFee":"0.1"`, `"execFee":"0.0551"`)
		} else {
			t.Fatal("unexpected extra read", calls)
		}
		return spotOrderEnvelopeResponse(body), nil
	})
	first, err := client.Executions(context.Background(), "APTUSDT", "original-apt-sixty-usdt", "")
	if err != nil || len(first.List) != 1 || first.List[0].OrderQty != "0" || first.List[0].ExecQty != "100" || first.List[0].ExecValue != "38.68" || first.List[0].ExecFee != "0.1" || first.List[0].FeeCurrency != "APT" || first.List[0].OrderID != "execution-original-order" {
		t.Fatal("zero non-spending metadata hid exact original fill", first, err)
	}
	second, err := client.Executions(context.Background(), "APTUSDT", "original-apt-sixty-usdt", first.NextPageCursor)
	if err != nil || len(second.List) != 1 || second.NextPageCursor != "" || second.List[0].ExecID != "original-execution-2" || second.List[0].ExecQty != "55.1" || second.List[0].ExecValue != "21.31268" || second.List[0].ExecFee != "0.0551" || calls != 2 {
		t.Fatal("fill continuation changed exact amounts/fees/identity", second, err, calls)
	}
}

func TestExecutionResponseStillRejectsMalformedMetadataAndActualFillFields(t *testing.T) {
	for _, test := range []struct{ name, old, value string }{
		{"negative-order-metadata", `"orderQty":"0"`, `"orderQty":"-1"`},
		{"missing-order-metadata", `"orderQty":"0",`, ``},
		{"null-order-metadata", `"orderQty":"0"`, `"orderQty":null`},
		{"numeric-order-metadata", `"orderQty":"0"`, `"orderQty":0`},
		{"foreign-link", `"orderLinkId":"original-apt-sixty-usdt"`, `"orderLinkId":"foreign"`},
		{"foreign-symbol", `"symbol":"APTUSDT"`, `"symbol":"ETHUSDT"`},
		{"foreign-product", `"category":"spot"`, `"category":"linear"`},
		{"limit-order", `"orderType":"Market"`, `"orderType":"Limit"`},
		{"zero-fill", `"execQty":"100"`, `"execQty":"0"`},
		{"zero-price", `"execPrice":"0.3868"`, `"execPrice":"0"`},
		{"zero-value", `"execValue":"38.68"`, `"execValue":"0"`},
		{"negative-fee", `"execFee":"0.1"`, `"execFee":"-0.1"`},
		{"unknown-fee", `"feeCurrency":"APT"`, `"feeCurrency":""`},
		{"spread-only-fee", `"execFee":"0.1"`, `"execFeeV2Only":"0.1"`},
		{"bad-cursor", `"nextPageCursor":"execution_page%3D2%26symbol%3DAPTUSDT"`, `"nextPageCursor":"bad\ncursor"`},
	} {
		t.Run(test.name, func(t *testing.T) {
			client := testClient(t, "{}")
			client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
				return spotOrderEnvelopeResponse(strings.Replace(spotExecutionEnvelope, test.old, test.value, 1)), nil
			})
			page, err := client.Executions(context.Background(), "APTUSDT", "original-apt-sixty-usdt", "")
			want := map[string]string{"negative-order-metadata": "ORDER_QTY", "missing-order-metadata": "ORDER_QTY", "null-order-metadata": "ORDER_QTY", "numeric-order-metadata": "RESPONSE", "foreign-link": "IDENTITY", "foreign-symbol": "IDENTITY", "foreign-product": "CATEGORY", "limit-order": "ORDER_TYPE", "zero-fill": "EXEC_QTY", "zero-price": "EXEC_PRICE", "zero-value": "EXEC_VALUE", "negative-fee": "EXEC_FEE", "unknown-fee": "FEE_CURRENCY", "spread-only-fee": "EXEC_FEE", "bad-cursor": "CURSOR"}[test.name]
			var diagnostic *SpotResponseError
			if !errors.Is(err, ErrInvalidResponse) || !errors.As(err, &diagnostic) || diagnostic.Field() != want || len(page.List) != 0 {
				t.Fatal("invalid execution response lost fixed field category or exposed partial fills", page, err, want)
			}
		})
	}
	var shape map[string]json.RawMessage
	if json.Unmarshal([]byte(spotExecutionEnvelope), &shape) != nil {
		t.Fatal("synthetic raw fixture is malformed")
	}
}

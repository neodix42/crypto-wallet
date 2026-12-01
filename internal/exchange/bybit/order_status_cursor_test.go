package bybit

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// Synthetic APT spot values in the current official V5 response schema. Both
// endpoint examples return one row with a nonempty encoded nextPageCursor:
// https://bybit-exchange.github.io/docs/v5/order/open-order
// https://bybit-exchange.github.io/docs/v5/order/order-list
// A cursor is metadata, never authority to change this original exact-ID read.
const spotOrderCursorEnvelope = `{
  "retCode":0,"retMsg":"OK","result":{
    "category":"spot",
    "list":[{
      "orderId":"fd4300ae-7847-404e-b947-b46980a4d140",
      "orderLinkId":"original-apt-spot-request",
      "blockTradeId":"","symbol":"APTUSDT","price":"0","qty":"100",
      "side":"Buy","isLeverage":"0","positionIdx":0,"orderStatus":"Filled",
      "cancelType":"UNKNOWN","rejectReason":"EC_NoError","avgPrice":"3.76",
      "leavesQty":"0","leavesValue":"0","cumExecQty":"26.58","cumExecValue":"99.9408",
      "timeInForce":"IOC","orderType":"Market","stopOrderType":"UNKNOWN",
      "orderIv":"","marketUnit":"quoteCoin","triggerPrice":"0","takeProfit":"0",
      "stopLoss":"0","tpslMode":"","ocoTriggerBy":"OcoTriggerByUnknown",
      "tpLimitPrice":"","slLimitPrice":"","tpTriggerBy":"UNKNOWN","slTriggerBy":"UNKNOWN",
      "triggerDirection":0,"triggerBy":"UNKNOWN","lastPriceOnCreated":"","basePrice":"3.76",
      "reduceOnly":false,"closeOnTrigger":false,"placeType":"","smpType":"None",
      "smpGroup":"0","smpOrderId":"","createdTime":"1793788800000","updatedTime":"1793788801000",
      "slippageToleranceType":"Percent","slippageTolerance":"0.45","extraFees":"",
      "cumFeeDetail":{"APT":"0.02658"},"rpiTakerAccess":false,"rpiMatchedQty":"0"
    }],
    "nextPageCursor":"page_args%3Dfd4300ae-7847-404e-b947-b46980a4d140%26symbol%3D6%26"
  },"retExtInfo":{},"time":1793788801001
}`

func spotOrderEnvelopeResponse(raw string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))}
}

func TestFindOrderAcceptsDocumentedCursorWithOneExactOriginalSpotOrder(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, endpoint := range []string{"/v5/order/realtime", "/v5/order/history"} {
			t.Run(side+endpoint, func(t *testing.T) {
				raw := spotOrderCursorEnvelope
				qty, unit := "100", "quoteCoin"
				if side == "Sell" {
					qty, unit = "26.58", "baseCoin"
					raw = strings.ReplaceAll(raw, `"side":"Buy"`, `"side":"Sell"`)
					raw = strings.ReplaceAll(raw, `"qty":"100"`, `"qty":"26.58"`)
					raw = strings.ReplaceAll(raw, `"marketUnit":"quoteCoin"`, `"marketUnit":"baseCoin"`)
					raw = strings.ReplaceAll(raw, `"APT":"0.02658"`, `"USDT":"0.0999408"`)
				}
				if endpoint == "/v5/order/history" {
					raw = strings.ReplaceAll(raw, "page_args%3Dfd4300ae-7847-404e-b947-b46980a4d140%26symbol%3D6%26", "page_token%3D39380%26")
				}
				client := testClient(t, "{}")
				var paths []string
				client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
					paths = append(paths, request.URL.Path)
					q := request.URL.Query()
					if request.Method != "GET" || len(q) != 3 || q.Get("category") != "spot" || q.Get("symbol") != "APTUSDT" || q.Get("orderLinkId") != "original-apt-spot-request" || q.Get("cursor") != "" {
						t.Fatal("cursor changed the original filtered read or caused a write", request.Method, request.URL)
					}
					if request.URL.Path == "/v5/order/realtime" && endpoint == "/v5/order/history" {
						return resultResponse(`{"category":"spot","list":[],"nextPageCursor":""}`), nil
					}
					if request.URL.Path != endpoint {
						t.Fatal("unexpected order lookup", request.URL.Path)
					}
					return spotOrderEnvelopeResponse(raw), nil
				})
				order, err := client.VenueFindOrder(context.Background(), "APTUSDT", "original-apt-spot-request")
				if err != nil || order == nil {
					t.Fatal("documented single exact order with cursor was rejected", order, err)
				}
				if order.OrderID != "fd4300ae-7847-404e-b947-b46980a4d140" || order.OrderLinkID != "original-apt-spot-request" || order.Symbol != "APTUSDT" || order.Side != side || order.Qty != qty || order.MarketUnit != unit || order.IsLeverage != "0" || order.OrderType != "Market" || order.CumExecQty != "26.58" || order.CumExecValue != "99.9408" || order.AvgPrice != "3.76" || order.OrderStatus != "Filled" || order.CumExecFee != "" {
					t.Fatal("cursor acceptance changed the exact original order observation", order)
				}
				want := "/v5/order/realtime"
				if endpoint == "/v5/order/history" {
					want += ",/v5/order/history"
				}
				if strings.Join(paths, ",") != want {
					t.Fatal("cursor caused extra requests or skipped exact history fallback", paths)
				}
			})
		}
	}
}

func TestFindOrderCursorCannotOverrideIdentityShapeOrReadScope(t *testing.T) {
	cases := []struct{ name, old, replacement string }{
		{"foreign-symbol", `"symbol":"APTUSDT"`, `"symbol":"ETHUSDT"`},
		{"foreign-link", `"orderLinkId":"original-apt-spot-request"`, `"orderLinkId":"foreign-request"`},
		{"foreign-category", `"category":"spot"`, `"category":"linear"`},
		{"missing-order-id", `"orderId":"fd4300ae-7847-404e-b947-b46980a4d140"`, `"orderId":""`},
		{"wrong-unit", `"marketUnit":"quoteCoin"`, `"marketUnit":"baseCoin"`},
		{"missing-unit", `"marketUnit":"quoteCoin"`, `"unrelatedUnit":"quoteCoin"`},
		{"leveraged", `"isLeverage":"0"`, `"isLeverage":"1"`},
		{"wrong-order-type", `"orderType":"Market"`, `"orderType":"Limit"`},
		{"malformed-qty", `"qty":"100"`, `"qty":100`},
		{"negative-fill", `"cumExecQty":"26.58"`, `"cumExecQty":"-26.58"`},
		{"malformed-fill", `"cumExecValue":"99.9408"`, `"cumExecValue":99.9408`},
		{"malformed-cursor", `"nextPageCursor":"page_args%3Dfd4300ae-7847-404e-b947-b46980a4d140%26symbol%3D6%26"`, `"nextPageCursor":"page_token\nforeign"`},
		{"numeric-cursor", `"nextPageCursor":"page_args%3Dfd4300ae-7847-404e-b947-b46980a4d140%26symbol%3D6%26"`, `"nextPageCursor":12`},
		{"overlong-cursor", `"nextPageCursor":"page_args%3Dfd4300ae-7847-404e-b947-b46980a4d140%26symbol%3D6%26"`, `"nextPageCursor":"` + strings.Repeat("a", 1025) + `"`},
		{"second-result", `"list":[{`, `"list":[{}, {`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := testClient(t, "{}")
			client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
				calls++
				if request.Method != "GET" || request.URL.Path != "/v5/order/realtime" || request.URL.Query().Get("cursor") != "" {
					t.Fatal("invalid metadata caused write, pagination or changed fallback", request.Method, request.URL)
				}
				return spotOrderEnvelopeResponse(strings.Replace(spotOrderCursorEnvelope, tc.old, tc.replacement, 1)), nil
			})
			if order, err := client.VenueFindOrder(context.Background(), "APTUSDT", "original-apt-spot-request"); !errors.Is(err, ErrInvalidResponse) || order != nil || calls != 1 {
				t.Fatal("invalid exact-order response accepted or followed", order, err, calls)
			}
		})
	}
}

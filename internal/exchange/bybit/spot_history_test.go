package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
)

func spotHistoryFixture() map[string]any {
	return map[string]any{"orderId": "public-order", "symbol": "APTUSDT", "side": "Buy", "orderType": "Market", "isLeverage": "0", "orderStatus": "Filled", "cumExecQty": "1.23456789", "cumExecValue": "5", "avgPrice": "4.050000036855", "createdTime": "1793788800000", "updatedTime": "1793788801000"}
}

func TestRecentSpotHistoryPreservesExecutionAmountsAndNarrowReadQuery(t *testing.T) {
	for _, cursor := range []string{"", "page/token=2+1"} {
		client := testClient(t, "{}")
		client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
			q := request.URL.Query()
			if request.Method != "GET" || request.URL.Path != "/v5/order/history" || q.Get("category") != "spot" || q.Get("orderStatus") != "" || q.Get("limit") != "50" || q.Get("cursor") != cursor || q.Get("symbol") != "" || q.Get("orderLinkId") != "" {
				t.Fatal("history altered its read-only provider scope", request.Method, request.URL)
			}
			raw, _ := json.Marshal(map[string]any{"category": "spot", "list": []any{spotHistoryFixture()}, "nextPageCursor": "next"})
			return resultResponse(string(raw)), nil
		})
		page, err := client.RecentSpotOrders(context.Background(), cursor)
		if err != nil || len(page.List) != 1 || page.List[0].CumExecQty != "1.23456789" || page.List[0].CumExecValue != "5" || page.List[0].AvgPrice != "4.050000036855" {
			t.Fatal("history lost exact provider execution values", page, err)
		}
	}
}

func TestRecentSpotHistoryRejectsUnverifiedFieldsAndCursorLoops(t *testing.T) {
	for _, failure := range []string{"missing-price", "null-time", "numeric-amount", "negative-amount", "unfilled", "side", "leverage", "time-order", "shadow-price", "foreign-category", "cursor-loop", "duplicate-id", "missing-list"} {
		t.Run(failure, func(t *testing.T) {
			row := spotHistoryFixture()
			result := map[string]any{"category": "spot", "list": []any{row}, "nextPageCursor": ""}
			switch failure {
			case "missing-price":
				delete(row, "avgPrice")
			case "null-time":
				row["updatedTime"] = nil
			case "numeric-amount":
				row["cumExecQty"] = 1
			case "negative-amount":
				row["cumExecQty"] = "-1"
			case "unfilled":
				row["orderStatus"] = "PRIVATE_STATUS"
			case "side":
				row["side"] = "PRIVATE_PROVIDER_TEXT"
			case "leverage":
				row["isLeverage"] = "unknown"
			case "time-order":
				row["updatedTime"] = "1793788799999"
			case "shadow-price":
				row["AvgPrice"] = "999"
			case "foreign-category":
				result["category"] = "linear"
			case "cursor-loop":
				result["nextPageCursor"] = "loop"
			case "duplicate-id":
				result["list"] = []any{row, row}
			case "missing-list":
				delete(result, "list")
			}
			raw, _ := json.Marshal(result)
			if _, err := testClient(t, string(raw)).RecentSpotOrders(context.Background(), "loop"); !errors.Is(err, ErrInvalidResponse) || strings.Contains(err.Error(), "PRIVATE") {
				t.Fatal("unsafe history became a displayable observation", err)
			}
		})
	}
	for _, query := range []string{"category=linear&limit=50", "category=spot&limit=500", "category=spot&limit=50&orderStatus=New", "category=spot&limit=50&orderId=guess"} {
		if ValidateAuthRequest(readRequest("/v5/order/history", query)) == nil {
			t.Fatal("recent history admitted an unsupported authenticated query", query)
		}
	}
}

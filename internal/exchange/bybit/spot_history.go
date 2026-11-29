package bybit

import (
	"context"
	"encoding/json"
	"net/url"

	"localwallet/internal/amount"
)

// SpotHistoryPage is a read-only provider observation. It is never used to
// discover or replace the identity of an unresolved local operation.
type SpotHistoryPage struct {
	Category       string  `json:"category"`
	List           []Order `json:"list"`
	NextPageCursor string  `json:"nextPageCursor"`
}

func (c *Client) RecentSpotOrders(ctx context.Context, cursor string) (SpotHistoryPage, error) {
	var raw map[string]json.RawMessage
	q := cursorQuery(url.Values{"category": {"spot"}, "limit": {"50"}}, cursor)
	if err := c.get(ctx, "/v5/order/history", q, true, &raw); err != nil {
		return SpotHistoryPage{}, err
	}
	var page SpotHistoryPage
	var rows []map[string]json.RawMessage
	if withdrawalViewField(raw, "category", &page.Category) != nil || withdrawalViewField(raw, "list", &rows) != nil || rows == nil || len(rows) > 50 || withdrawalViewField(raw, "nextPageCursor", &page.NextPageCursor) != nil {
		return SpotHistoryPage{}, ErrInvalidResponse
	}
	page.List = []Order{}
	for _, row := range rows {
		var order Order
		for _, field := range []struct {
			name string
			out  any
		}{{"orderId", &order.OrderID}, {"symbol", &order.Symbol}, {"side", &order.Side}, {"orderType", &order.OrderType}, {"isLeverage", &order.IsLeverage}, {"orderStatus", &order.OrderStatus}, {"cumExecQty", &order.CumExecQty}, {"cumExecValue", &order.CumExecValue}, {"avgPrice", &order.AvgPrice}, {"createdTime", &order.CreatedTime}, {"updatedTime", &order.UpdatedTime}} {
			if withdrawalViewField(row, field.name, field.out) != nil {
				return SpotHistoryPage{}, ErrInvalidResponse
			}
		}
		page.List = append(page.List, order)
	}
	if err := ValidateRecentSpotHistoryPage(page, cursor); err != nil {
		return SpotHistoryPage{}, err
	}
	return page, nil
}

func ValidateRecentSpotHistoryPage(page SpotHistoryPage, cursor string) error {
	if page.Category != "spot" || page.List == nil || len(page.List) > 50 || !validCursor(page.NextPageCursor) || page.NextPageCursor != "" && page.NextPageCursor == cursor {
		return ErrInvalidResponse
	}
	seen := map[string]bool{}
	for _, order := range page.List {
		created, c := withdrawalTime(order.CreatedTime)
		updated, u := withdrawalTime(order.UpdatedTime)
		qty, qtyErr := amount.Parse(order.CumExecQty, 36)
		value, valueErr := amount.Parse(order.CumExecValue, 36)
		knownStatus := false
		switch order.OrderStatus {
		case "New", "Created", "Rejected", "Deactivated", "Cancelled", "Canceled", "PartiallyFilledCanceled", "PartiallyFilled", "Filled":
			knownStatus = true
		}
		if !identifier(order.OrderID, 128) || seen[order.OrderID] || !boundedText(order.OrderLinkID, 128, true) || !VenueSpotSymbol(order.Symbol) || order.Side != "Buy" && order.Side != "Sell" || order.OrderType != "Market" && order.OrderType != "Limit" || order.IsLeverage != "0" && order.IsLeverage != "1" || !knownStatus || qtyErr != nil || valueErr != nil || (qty == "0") != (value == "0") || !c || !u || updated < created {
			return ErrInvalidResponse
		}
		if qty != "0" && !decimal(order.AvgPrice, true) || qty == "0" && (order.OrderStatus == "Filled" || order.OrderStatus == "PartiallyFilled" || order.OrderStatus == "PartiallyFilledCanceled" || order.AvgPrice != "" && !decimal(order.AvgPrice, false)) {
			return ErrInvalidResponse
		}
		seen[order.OrderID] = true
	}
	return nil
}

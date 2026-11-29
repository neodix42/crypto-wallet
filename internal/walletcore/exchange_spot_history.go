package walletcore

import (
	"context"
	"sort"
	"strconv"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/strictjson"
)

type exchangeSwapHistoryRow struct {
	OrderID   string `json:"orderId"`
	Symbol    string `json:"symbol"`
	BaseCoin  string `json:"baseCoin"`
	QuoteCoin string `json:"quoteCoin"`
	Side      string `json:"side"`
	Price     string `json:"price"`
	Amount    string `json:"amount"`
	Value     string `json:"value"`
	Time      string `json:"time"`
	updatedMS int64
}

type exchangeSwapHistory struct {
	Provider   string                   `json:"provider"`
	Rows       []exchangeSwapHistoryRow `json:"rows"`
	ObservedAt string                   `json:"observedAt"`
	Scope      string                   `json:"scope"`
	ReadError  string                   `json:"readError,omitempty"`
	More       bool                     `json:"more"`
}

func (c *core) exchangeRecentSwapsAt(message ipc.Message, epoch uint64) (any, error) {
	if strictjson.Decode(message.Body, &struct{}{}) != nil {
		return nil, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	client, status, err := c.exchangeClientAt(epoch)
	if err != nil {
		return nil, err
	}
	defer client.Close()
	provider, known := exchange.ProviderForEndpoint(client.Endpoint())
	if !known || provider.ID != "bybit" {
		return nil, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if status.Provider == "" {
		status.Provider = "bybit"
	}
	view := exchangeSwapHistory{Provider: "bybit", Rows: []exchangeSwapHistoryRow{}, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Scope: "Up to ten newest executed, unleveraged spot orders in Bybit's default recent seven-day history, including orders placed outside this app and partial fills. At most 200 provider records are read. Price is the provider's average execution price; amount and value are gross executed base and quote amounts before fees. Time is the last order update (UTC). Displaying history does not reconcile or resend a local operation."}
	reader, available := client.(interface {
		RecentSpotOrders(context.Context, string) (bybit.SpotHistoryPage, error)
	})
	if !available {
		view.ReadError = publicRequestErrorCode(exchangeReadFailure("ORDER_STATUS", bybit.ErrUnavailable))
		return view, nil
	}
	ctx, cancel := c.exchangeReadContextAt(45*time.Second, epoch, message.Method)
	defer cancel()
	cursor, seenCursors, seenIDs := "", map[string]bool{}, map[string]bool{}
	for pageNumber := 0; pageNumber < 4; pageNumber++ {
		if pageNumber > 0 {
			if err := c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
				return nil, err
			}
		}
		page, err := reader.RecentSpotOrders(ctx, cursor)
		if err == nil {
			err = bybit.ValidateRecentSpotHistoryPage(page, cursor)
		}
		if err == nil {
			for _, order := range page.List {
				if seenIDs[order.OrderID] {
					err = bybit.ErrInvalidResponse
					break
				}
			}
		}
		if err != nil {
			view.ReadError = publicRequestErrorCode(exchangeReadFailure("ORDER_STATUS", err))
			view.More = true
			break
		}
		for _, order := range page.List {
			seenIDs[order.OrderID] = true
			quantity, _ := amount.Parse(order.CumExecQty, 36)
			if order.IsLeverage != "0" || quantity == "0" {
				continue
			}
			updated, _ := strconv.ParseInt(order.UpdatedTime, 10, 64)
			base, quote, _ := bybit.SpotPair(order.Symbol)
			view.Rows = append(view.Rows, exchangeSwapHistoryRow{OrderID: order.OrderID, Symbol: order.Symbol, BaseCoin: base, QuoteCoin: quote, Side: order.Side, Price: order.AvgPrice, Amount: order.CumExecQty, Value: order.CumExecValue, Time: time.UnixMilli(updated).UTC().Format(time.RFC3339Nano), updatedMS: updated})
		}
		view.More = page.NextPageCursor != ""
		if page.NextPageCursor == "" {
			break
		}
		if seenCursors[page.NextPageCursor] {
			view.ReadError = publicRequestErrorCode(exchangeReadFailure("ORDER_STATUS", bybit.ErrInvalidResponse))
			break
		}
		seenCursors[page.NextPageCursor], cursor = true, page.NextPageCursor
	}
	sort.Slice(view.Rows, func(i, j int) bool {
		if view.Rows[i].updatedMS == view.Rows[j].updatedMS {
			return view.Rows[i].OrderID < view.Rows[j].OrderID
		}
		return view.Rows[i].updatedMS > view.Rows[j].updatedMS
	})
	if len(view.Rows) > 10 {
		view.Rows, view.More = view.Rows[:10], true
	}
	if err := c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
		return nil, err
	}
	return view, nil
}

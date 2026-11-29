package walletcore

import (
	"context"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
)

type recentSwapAPI struct {
	*fixtureExchangeAPI
	recent func(string) (bybit.SpotHistoryPage, error)
	reads  int
}

func (api *recentSwapAPI) RecentSpotOrders(_ context.Context, cursor string) (bybit.SpotHistoryPage, error) {
	api.reads++
	return api.recent(cursor)
}

func recentSwapCoordinator(t *testing.T) (*core, *recentSwapAPI, string) {
	t.Helper()
	c, base, _, path := fixtureExchangeCoordinator(t)
	api := &recentSwapAPI{fixtureExchangeAPI: base}
	factory := c.newExchange
	c.newExchange = func(endpoint string, auth bybit.Authorizer) (exchangeAPI, error) {
		_, err := factory(endpoint, auth)
		return api, err
	}
	return c, api, path
}

func swapHistoryOrder(id string, when int64) bybit.Order {
	return bybit.Order{OrderID: id, Symbol: "APTUSDT", Side: "Buy", OrderType: "Market", IsLeverage: "0", OrderStatus: "Filled", CumExecQty: "1.23456789", CumExecValue: "5", AvgPrice: "4.050000036855", CreatedTime: strconv.FormatInt(when, 10), UpdatedTime: strconv.FormatInt(when+1000, 10)}
}

func TestRecentSwapHistorySortsLimitsAndPreservesReadOnlyOperationState(t *testing.T) {
	c, api, path := recentSwapCoordinator(t)
	before := readPublicState(t, path)
	api.recent = func(cursor string) (bybit.SpotHistoryPage, error) {
		page := bybit.SpotHistoryPage{Category: "spot", List: []bybit.Order{}}
		for index := 0; index < 7; index++ {
			order := swapHistoryOrder(strconv.Itoa(api.reads)+"-"+strconv.Itoa(index), 1793788800000+int64(index)*1000+int64(api.reads)*10000)
			if index == 6 {
				order.IsLeverage = "1"
			}
			if index == 5 {
				order.Side = "Sell"
			}
			page.List = append(page.List, order)
		}
		if cursor == "" {
			page.NextPageCursor = "second-page"
		}
		return page, nil
	}
	out, err := c.handle(message("exchangeRecentSwaps", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	view := out.(exchangeSwapHistory)
	if view.ReadError != "" || len(view.Rows) != 10 || view.Rows[0].OrderID != "2-5" || view.Rows[0].Side != "Sell" || view.Rows[0].Price != "4.050000036855" || view.Rows[0].Amount != "1.23456789" || view.Rows[0].BaseCoin != "APT" || view.Rows[0].QuoteCoin != "USDT" || api.reads != 2 || api.posts != 0 || !view.More {
		t.Fatal("recent filled swaps lost chronology, exact values, bounds or readonly scope", view, api.reads)
	}
	after := readPublicState(t, path)
	delete(before, "calls")
	delete(after, "calls")
	if !reflect.DeepEqual(before, after) {
		t.Fatal("displaying swap history changed original encrypted operations")
	}
}

func TestRecentSwapHistoryMarksFailedAndBoundedReadsExplicitly(t *testing.T) {
	for _, scenario := range []string{"unavailable", "malformed", "duplicate-page", "bounded", "empty"} {
		t.Run(scenario, func(t *testing.T) {
			c, api, _ := recentSwapCoordinator(t)
			api.recent = func(string) (bybit.SpotHistoryPage, error) {
				page := bybit.SpotHistoryPage{Category: "spot", List: []bybit.Order{}}
				if scenario == "empty" {
					return page, nil
				}
				if scenario == "unavailable" {
					return page, bybit.ErrUnavailable
				}
				id := strconv.Itoa(api.reads)
				if scenario == "duplicate-page" {
					id = "same-id"
				}
				order := swapHistoryOrder(id, 1793788800000)
				if scenario == "malformed" {
					order.AvgPrice = "PRIVATE_PRICE"
				}
				page.List = append(page.List, order)
				page.NextPageCursor = "page-" + strconv.Itoa(api.reads)
				return page, nil
			}
			out, err := c.handle(message("exchangeRecentSwaps", struct{}{}))
			if err != nil {
				t.Fatal(err)
			}
			view := out.(exchangeSwapHistory)
			if scenario == "bounded" {
				if view.ReadError != "" || !view.More || api.reads != 4 {
					t.Fatal("swap history escaped its bounded observation", view, api.reads)
				}
			} else if scenario == "empty" {
				if len(view.Rows) != 0 || view.ReadError != "" {
					t.Fatal("verified empty history was misreported", view)
				}
			} else if view.ReadError == "" || strings.Contains(view.ReadError, "PRIVATE") || api.posts != 0 {
				t.Fatal("failed history became successful empty history", view)
			}
		})
	}
	c, _, _ := recentSwapCoordinator(t)
	if _, err := c.handle(message("exchangeRecentSwaps", map[string]string{"orderId": "guessed"})); err == nil {
		t.Fatal("history accepted caller-selected reconciliation identity")
	}
}

func TestRecentSwapHistoryIncludesPartialFillsSkipsUnfilledAndRejectsCredentialSwitch(t *testing.T) {
	for _, switched := range []bool{false, true} {
		c, api, path := recentSwapCoordinator(t)
		api.recent = func(string) (bybit.SpotHistoryPage, error) {
			partial := swapHistoryOrder("partial-cancelled", 1793788800000)
			partial.OrderStatus, partial.CumExecQty, partial.CumExecValue = "PartiallyFilledCanceled", "0.5", "2.0250000184275"
			unfilled := swapHistoryOrder("unfilled", 1793788801000)
			unfilled.OrderStatus, unfilled.CumExecQty, unfilled.CumExecValue, unfilled.AvgPrice = "Cancelled", "0", "0", ""
			if switched {
				state := readPublicState(t, path)
				state["exchangeCredentialId"] = "new-credential"
				writePublicState(t, path, state)
			}
			return bybit.SpotHistoryPage{Category: "spot", List: []bybit.Order{unfilled, partial}}, nil
		}
		out, err := c.handle(message("exchangeRecentSwaps", struct{}{}))
		if switched {
			if err == nil || out != nil {
				t.Fatal("history accepted records after the credential changed", out, err)
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		view := out.(exchangeSwapHistory)
		if len(view.Rows) != 1 || view.Rows[0].OrderID != "partial-cancelled" || view.Rows[0].Amount != "0.5" || view.Rows[0].Value != "2.0250000184275" || api.posts != 0 {
			t.Fatal("partial execution was hidden or unfilled order became a swap", view)
		}
	}
}

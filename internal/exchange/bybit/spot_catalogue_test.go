package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func catalogueInstrument(base, quote string) Instrument {
	i := Instrument{Symbol: base + quote, BaseCoin: base, QuoteCoin: quote, Status: "Trading"}
	i.LotSizeFilter.BasePrecision, i.LotSizeFilter.QuotePrecision = "0.000001", "0.00000001"
	i.LotSizeFilter.MinOrderAmt, i.LotSizeFilter.MaxMarketOrderQty, i.PriceFilter.TickSize = "0.00001", "100000", "0.00000001"
	return i
}

func catalogueJSON(rows any) string {
	b, _ := json.Marshal(map[string]any{"category": "spot", "list": rows})
	return string(b)
}

func TestCompleteSpotCatalogueUsesActualBaseAndAnyQuoteWithoutPrivateAuthority(t *testing.T) {
	rows := []Instrument{catalogueInstrument("DOGE", "BTC"), catalogueInstrument("BTC", "EUR"), catalogueInstrument("ETH", "USDC")}
	c := testClient(t, "{}")
	c.authorize = func(context.Context, AuthRequest) (Auth, error) {
		t.Fatal("catalogue requested private authority")
		return Auth{}, nil
	}
	calls := 0
	c.http.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v5/market/instruments-info" || r.URL.RawQuery != "category=spot" || r.Header.Get("X-BAPI-API-KEY") != "" {
			t.Fatal("catalogue was filtered, paginated, or private", r.URL)
		}
		return resultResponse(catalogueJSON(rows)), nil
	})
	markets, err := c.SpotCatalogue(context.Background())
	if err != nil || len(markets) != 3 || calls != 1 || markets[0].Symbol != "BTCEUR" || markets[1].BaseCoin != "DOGE" || markets[1].QuoteCoin != "BTC" || !markets[1].Tradable {
		t.Fatal(markets, calls, err)
	}
	// A named instrument with unknown limits remains discoverable, but cannot
	// create an order. It must not silently hide other supported markets.
	rows[1].LotSizeFilter.MinOrderAmt = ""
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) { return resultResponse(catalogueJSON(rows)), nil })
	markets, err = c.SpotCatalogue(context.Background())
	if err != nil || len(markets) != 3 || markets[0].Tradable || markets[0].Reason != "METADATA_UNAVAILABLE" || !markets[1].Tradable {
		t.Fatal(markets, err)
	}
}

func TestSpotCatalogueRejectsIncompleteOrAmbiguousIdentityAndBounds(t *testing.T) {
	row := catalogueInstrument("DOGE", "BTC")
	for name, result := range map[string]string{
		"empty":              `{"category":"spot","list":[]}`,
		"null":               `{"category":"spot","list":null}`,
		"cursor":             strings.TrimSuffix(catalogueJSON([]Instrument{row}), "}") + `,"nextPageCursor":"more"}`,
		"duplicate":          catalogueJSON([]Instrument{row, row}),
		"missing":            `{"category":"spot","list":[{"symbol":"DOGEBTC","baseCoin":"DOGE"}]}`,
		"mismatch":           `{"category":"spot","list":[{"symbol":"DOGEBTC","baseCoin":"DOGE","quoteCoin":"USDT"}]}`,
		"wrong category":     `{"category":"linear","list":[]}`,
		"duplicate property": `{"category":"spot","list":[{"symbol":"DOGEBTC","symbol":"ETHBTC","baseCoin":"DOGE","quoteCoin":"BTC"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := testClient(t, result).SpotCatalogue(context.Background())
			if !errors.Is(err, ErrInvalidResponse) {
				t.Fatal("incomplete catalogue accepted", err)
			}
		})
	}
	rows := make([]Instrument, MaxSpotMarkets)
	for n := range rows {
		rows[n] = catalogueInstrument(fmt.Sprintf("COIN%d", n), "BTC")
	}
	c := testClient(t, catalogueJSON(rows))
	markets, err := c.SpotCatalogue(context.Background())
	if err != nil || len(markets) != MaxSpotMarkets {
		t.Fatal("complete bounded catalogue truncated", len(markets), err)
	}
	rows = append(rows, catalogueInstrument("OVER", "BTC"))
	if _, err := testClient(t, catalogueJSON(rows)).SpotCatalogue(context.Background()); !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("unbounded catalogue", err)
	}
	// The larger body allowance belongs only to the complete public catalogue.
	c = testClient(t, `{}`)
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		return response(strings.Repeat(" ", maxResponseBytes+1)), nil
	})
	if _, err := c.APIKeyInfo(context.Background()); !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("private body bound changed", err)
	}
}

func TestVenueSpotWireRequiresExplicitInstrumentAndPreservesLegacyScope(t *testing.T) {
	order := fixtureOrder()
	order.Symbol = "DOGEBTC"
	if ValidateSpotOrder(order) == nil || ValidateVenueSpotOrder(order, "DOGE", "BTC") != nil || ValidateAuthRequest(postRequest("/v5/order/create", order)) != nil {
		t.Fatal("typed venue/legacy policy not distinct")
	}
	for _, identity := range [][2]string{{"DOGE", "USDT"}, {"DOGEB", "TC"}, {"BTC", "DOGE"}} {
		// DOGEB/TC shares a spelling, but only an independently fetched exact
		// instrument can select it. A different spelling cannot be authorized.
		if identity[0]+identity[1] != order.Symbol && ValidateVenueSpotOrder(order, identity[0], identity[1]) == nil {
			t.Fatal("unbound identity", identity)
		}
	}
	calls := 0
	c := testClient(t, `{"orderId":"bybitOrder1","orderLinkId":"fixtureOrder1"}`)
	c.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
		calls++
		return resultResponse(`{"orderId":"bybitOrder1","orderLinkId":"fixtureOrder1"}`), nil
	})
	if _, err := c.CreateOrder(context.Background(), order); err == nil || calls != 0 {
		t.Fatal("legacy caller escaped wallet scope", err)
	}
	if _, err := c.CreateVenueSpotOrder(context.Background(), order, "DOGE", "BTC"); err != nil || calls != 1 {
		t.Fatal("typed order refused", err)
	}
	if _, err := c.CreateVenueSpotOrder(context.Background(), order, "DOGE", "USDT"); err == nil || calls != 1 {
		t.Fatal("different instrument submitted", err)
	}
	for _, query := range []string{"category=spot&limit=1000", "category=spot&cursor=x", "category=linear", "category=spot&symbol=DOGE%2FBTC"} {
		if ValidateAuthRequest(readRequest("/v5/market/instruments-info", query)) == nil {
			t.Fatal("unsupported catalogue query", query)
		}
	}
}

func TestVenueSpotFeeRateAcceptsDocumentedMakerRebateAndRejectsUnknownTakerCost(t *testing.T) {
	for _, maker := range []string{"0.001", "-0.0001"} {
		c := testClient(t, `{"list":[{"symbol":"DOGEBTC","takerFeeRate":"0.001","makerFeeRate":"`+maker+`"}]}`)
		rate, err := c.VenueSpotFeeRate(context.Background(), "DOGEBTC")
		if err != nil || rate.TakerFeeRate != "0.001" || rate.MakerFeeRate != maker {
			t.Fatal("maker rebate blocked taker-only market order", rate, err)
		}
	}
	for _, pair := range [][2]string{{"-0.001", "0"}, {"1e-3", "0"}, {"0.001", "--0.001"}, {"0.001", "NaN"}, {"0.001", "-1e-3"}} {
		c := testClient(t, `{"list":[{"symbol":"DOGEBTC","takerFeeRate":"`+pair[0]+`","makerFeeRate":"`+pair[1]+`"}]}`)
		if _, err := c.VenueSpotFeeRate(context.Background(), "DOGEBTC"); !errors.Is(err, ErrInvalidResponse) {
			t.Fatal("unknown fee accepted", pair, err)
		}
	}
}

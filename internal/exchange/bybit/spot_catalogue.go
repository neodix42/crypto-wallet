package bybit

import (
	"context"
	"encoding/json"
	"net/url"
	"sort"
)

const MaxSpotMarkets = 4096

type SpotMarket struct {
	Symbol, BaseCoin, QuoteCoin, Status string
	Tradable                            bool
	Reason                              string
}

func validVenueSpotInstrument(i Instrument) bool {
	return VenueSpotIdentity(i.Symbol, i.BaseCoin, i.QuoteCoin) && i.Status == "Trading" &&
		decimal(i.LotSizeFilter.BasePrecision, true) && decimal(i.LotSizeFilter.QuotePrecision, true) &&
		decimal(i.LotSizeFilter.MinOrderAmt, true) && decimal(i.LotSizeFilter.MaxMarketOrderQty, true) && decimal(i.PriceFilter.TickSize, true)
}

// SpotCatalogue deliberately sends no limit/cursor: Bybit documents that Spot
// does not paginate. Returning a nonempty cursor cannot establish completeness.
func (c *Client) SpotCatalogue(ctx context.Context) ([]SpotMarket, error) {
	var result struct {
		Category       string            `json:"category"`
		List           []json.RawMessage `json:"list"`
		NextPageCursor string            `json:"nextPageCursor"`
	}
	if err := c.get(ctx, "/v5/market/instruments-info", url.Values{"category": {"spot"}}, false, &result); err != nil {
		return nil, err
	}
	if result.Category != "spot" || result.List == nil || len(result.List) == 0 || len(result.List) > MaxSpotMarkets || result.NextPageCursor != "" {
		return nil, ErrInvalidResponse
	}
	markets := make([]SpotMarket, 0, len(result.List))
	seen := map[string]bool{}
	for _, raw := range result.List {
		var identity struct {
			Symbol    string `json:"symbol"`
			BaseCoin  string `json:"baseCoin"`
			QuoteCoin string `json:"quoteCoin"`
		}
		if json.Unmarshal(raw, &identity) != nil || !VenueSpotIdentity(identity.Symbol, identity.BaseCoin, identity.QuoteCoin) || seen[identity.Symbol] {
			return nil, ErrInvalidResponse
		}
		seen[identity.Symbol] = true
		market := SpotMarket{Symbol: identity.Symbol, BaseCoin: identity.BaseCoin, QuoteCoin: identity.QuoteCoin, Status: "Unavailable", Reason: "METADATA_UNAVAILABLE"}
		var instrument Instrument
		if json.Unmarshal(raw, &instrument) == nil && validVenueSpotInstrument(instrument) {
			market.Status, market.Tradable, market.Reason = "Trading", true, ""
		}
		markets = append(markets, market)
	}
	sort.Slice(markets, func(i, j int) bool { return markets[i].Symbol < markets[j].Symbol })
	return markets, nil
}

package bybit

import "strings"

// Venue identities come from the exact spot instrument; quotes are never
// inferred by splitting a symbol suffix. These validators grant no POST
// authority without the signer's exact durable venue operation.
func ValidCoin(coin string) bool { return coinName(coin) }

// Maker rebates do not change this market order's independently checked taker
// rate or the documented fee currency. Retain their signed documented value.
func venueMakerFeeRate(rate string) bool {
	return decimalRange(strings.TrimPrefix(rate, "-"), 0, 100000000, 8)
}

func VenueSpotSymbol(symbol string) bool {
	if symbol == "" || len(symbol) > 48 {
		return false
	}
	for _, ch := range symbol {
		if !(ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9') {
			return false
		}
	}
	return true
}

func VenueSpotIdentity(symbol, base, quote string) bool {
	return VenueSpotSymbol(symbol) && coinName(base) && coinName(quote) && base != quote && base+quote == symbol
}

func validateVenueOrderWire(order SpotOrder) error {
	unit := "baseCoin"
	if order.Side == "Buy" {
		unit = "quoteCoin"
	} else if order.Side != "Sell" {
		return ErrInvalidRequest
	}
	if order.LimitPrice != "" || order.BaseQty != "" || order.Category != "spot" || !VenueSpotSymbol(order.Symbol) || order.OrderType != "Market" || !decimal(order.Qty, true) || order.MarketUnit != unit || order.IsLeverage != 0 || order.SlippageToleranceType != "Percent" || !decimalRange(order.SlippageTolerance, 1, 1000, 2) || !identifier(order.OrderLinkID, 36) {
		return ErrInvalidRequest
	}
	return nil
}

func ValidateVenueSpotOrder(order SpotOrder, base, quote string) error {
	if !VenueSpotIdentity(order.Symbol, base, quote) {
		return ErrInvalidRequest
	}
	return validateVenueOrderWire(order)
}

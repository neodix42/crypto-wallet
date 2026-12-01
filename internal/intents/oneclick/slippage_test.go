package oneclick

import (
	"errors"
	"testing"
)

func TestSignedQuoteMinimumCannotWidenApprovedIntegerSlippage(t *testing.T) {
	for _, test := range []struct {
		name, output, minimum string
		bps                   int
		valid                 bool
	}{
		{"official-floor", "5931560", "5872244", 100, true},
		{"one-unit-below-official-floor", "5931560", "5872243", 100, false},
		{"advertised-half-percent-loses-most-output", "1000000", "1", 50, false},
		{"zero-slippage-full-output", "10001", "10001", 0, true},
		{"zero-slippage-loses-one-unit", "10001", "10000", 0, false},
		{"fractional-unit-floor", "101", "100", 50, true},
		{"fractional-unit-below-floor", "101", "99", 50, false},
		{"one-unit-output", "1", "1", 50, true},
		{"positive-minimum-at-max-slippage", "1000000", "1", 10000, true},
		{"uint256-output-no-overflow", "115792089237316195423570985008687907853269984665640564039457584007913129639935", "115213128791129614446453130083644468314003634742312361219260296087873563991735", 50, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			for _, dry := range []bool{false, true} {
				r := fixtureRequest(dry)
				r.SlippageTolerance = test.bps
				obj := fixtureObject(r)
				quote := obj["quote"].(map[string]any)
				quote["amountOut"], quote["minAmountOut"] = test.output, test.minimum
				_, err := fixtureVerify(fixtureSigned(t, obj))
				if test.valid && err != nil || !test.valid && !errors.Is(err, ErrInvalidResponse) {
					t.Fatal("valid signed quote violated approved atomic slippage", dry, err)
				}
			}
		})
	}
}

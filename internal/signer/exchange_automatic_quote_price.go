package signer

import (
	"math/big"

	"localwallet/internal/amount"
)

// A legacy workflow has no captured reference. New workflows bind both the
// executable-side observation and each exact order's remaining tolerance to
// the originally approved price, independently of rounded output estimates.
func automaticQuotePriceWithin(current, reference, side, requested, approved string) bool {
	if reference == "" {
		return true
	}
	parse := func(value string, precision uint8) (*big.Int, bool) {
		text, err := amount.Parse(value, precision)
		if err != nil {
			return nil, false
		}
		n, err := amount.Atomic(text)
		return n, err == nil && n.Sign() > 0
	}
	price, valid := parse(current, 36)
	original, referenceValid := parse(reference, 36)
	orderBPS, orderValid := parse(requested, 2)
	maxBPS, maximumValid := parse(approved, 2)
	if !valid || !referenceValid || !orderValid || !maximumValid || orderBPS.Cmp(maxBPS) > 0 || maxBPS.Cmp(big.NewInt(100)) > 0 {
		return false
	}
	if side == "Buy" {
		left := new(big.Int).Mul(price, new(big.Int).Add(big.NewInt(10000), orderBPS))
		right := new(big.Int).Mul(original, new(big.Int).Add(big.NewInt(10000), maxBPS))
		return left.Cmp(right) <= 0
	}
	if side == "Sell" {
		left := new(big.Int).Mul(price, new(big.Int).Sub(big.NewInt(10000), orderBPS))
		right := new(big.Int).Mul(original, new(big.Int).Sub(big.NewInt(10000), maxBPS))
		return left.Cmp(right) >= 0
	}
	return false
}

package walletcore

import (
	"math/big"
	"strconv"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
)

// The credited/previously transferred budget can have finer precision than the
// current market. Keep its remainder in Unified; it is never another debit.
func automaticSwapOrderAmount(quote exchangeQuote, budget string) (string, error) {
	value, err := exchangeAtomic(budget)
	increment := quote.BasePrecision
	if quote.Side == "Buy" {
		increment = quote.QuotePrecision
	}
	step, stepErr := exchangeAtomic(increment)
	if err != nil || stepErr != nil || value.Sign() <= 0 || step.Sign() <= 0 || quote.Side != "Buy" && quote.Side != "Sell" {
		return "", ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORDER_LIMIT")
	}
	value.Quo(value, step).Mul(value, step)
	if value.Sign() <= 0 {
		return "", ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORDER_LIMIT")
	}
	return exchangeDecimal(value)
}

func automaticSwapBuyLots(quote exchangeQuote, gross, worst *big.Int) error {
	step, err := exchangeAtomic(quote.BasePrecision)
	if err != nil || step.Sign() <= 0 {
		return ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORDER_LIMIT")
	}
	for _, value := range []*big.Int{gross, worst} {
		value.Quo(value, step).Mul(value, step)
	}
	if gross.Sign() <= 0 {
		return ipc.NewRequestError("EXCHANGE_AUTOMATIC_ORDER_LIMIT")
	}
	return nil
}

// Bybit applies Percent tolerance to the current best bid/ask, rather than the
// older workflow estimate. Spend only the remaining allowance: every candidate
// retains the immutable approved output floor and never exceeds its maximum
// percentage. New approvals additionally bind the original executable quote
// price, so rounding a received lot cannot conceal excess adverse price drift.
// Missing reference metadata keeps older saved approvals' original semantics.
// Bybit accepts percentages in increments of 0.01.
func automaticSwapExecutionSlippage(quote exchangeQuote, value, approved, minimum string, precision uint8, referencePrice ...string) (string, error) {
	text, err := amount.Parse(approved, 2)
	if err != nil || quote.Side != "Buy" && quote.Side != "Sell" || len(referencePrice) > 1 {
		return "", errExchange
	}
	maximum, err := strconv.ParseInt(text, 10, 64)
	floor, floorErr := exchangeAtomic(minimum)
	if err != nil || maximum < 1 || maximum > 100 || floorErr != nil || floor.Sign() <= 0 {
		return "", errExchange
	}
	var current, priceLimit *big.Int
	if len(referencePrice) == 1 && referencePrice[0] != "" {
		reference, referenceErr := exchangeAtomic(referencePrice[0])
		priceText := quote.BidPrice
		factor := int64(10000) - maximum
		if quote.Side == "Buy" {
			priceText, factor = quote.AskPrice, 10000+maximum
		}
		var priceErr error
		current, priceErr = exchangeAtomic(priceText)
		if referenceErr != nil || priceErr != nil || reference.Sign() <= 0 || current.Sign() <= 0 {
			return "", errExchange
		}
		priceLimit = new(big.Int).Mul(reference, big.NewInt(factor))
	}
	meetsFloor := func(slippage string) (bool, error) {
		if priceLimit != nil {
			candidate, err := amount.Parse(slippage, 2)
			if err != nil {
				return false, errExchange
			}
			basisPoints, err := strconv.ParseInt(candidate, 10, 64)
			if err != nil {
				return false, errExchange
			}
			factor := int64(10000) - basisPoints
			if quote.Side == "Buy" {
				factor = 10000 + basisPoints
			}
			worstPrice := new(big.Int).Mul(current, big.NewInt(factor))
			if quote.Side == "Buy" && worstPrice.Cmp(priceLimit) > 0 || quote.Side == "Sell" && worstPrice.Cmp(priceLimit) < 0 {
				return false, nil
			}
		}
		_, worst, _, err := automaticSwapEstimate(quote, value, slippage, precision)
		return err == nil && exchangeAtLeast(worst, minimum), err
	}
	if fits, err := meetsFloor(approved); err != nil {
		return "", err
	} else if fits {
		return approved, nil
	}
	// The worst output decreases monotonically with this percentage for both
	// sides. Find the largest representable allowance satisfying the old floor.
	best, low, high := int64(0), int64(1), maximum-1
	for low <= high {
		middle := low + (high-low)/2
		candidate, _ := amount.Format(strconv.FormatInt(middle, 10), 2)
		fits, err := meetsFloor(candidate)
		if err != nil {
			return "", err
		}
		if fits {
			best, low = middle, middle+1
		} else {
			high = middle - 1
		}
	}
	if best == 0 {
		return "", ipc.NewRequestError("EXCHANGE_AUTOMATIC_PRICE_LIMIT")
	}
	return amount.Format(strconv.FormatInt(best, 10), 2)
}

package nativewallet

import (
	"math/big"
	"strings"

	"localwallet/internal/amount"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

// formatOverviewBalance rounds only the overview's display value. Integer
// arithmetic preserves amounts beyond floating-point precision and rounds ties up.
func formatOverviewBalance(value string, decimals uint8) (string, error) {
	atomic, err := amount.Parse(value, decimals)
	if err != nil {
		return "", err
	}
	units, _ := new(big.Int).SetString(atomic, 10)
	const places = 4
	if decimals > places {
		divisor := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(decimals-places)), nil)
		remainder := new(big.Int)
		units.QuoRem(units, divisor, remainder)
		if remainder.Lsh(remainder, 1).Cmp(divisor) >= 0 {
			units.Add(units, big.NewInt(1))
		}
	} else if decimals < places {
		units.Mul(units, new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(places-decimals)), nil))
	}
	digits := units.String()
	if len(digits) <= places {
		digits = strings.Repeat("0", places+1-len(digits)) + digits
	}
	point := len(digits) - places
	return digits[:point] + "." + digits[point:], nil
}

func (a *App) overviewBalanceNode(account model.Account, asset model.Asset) webui.Node {
	full, observation := a.balance(account, asset)
	display, err := formatOverviewBalance(full, asset.Decimals)
	if err != nil {
		balance := label(full + " " + asset.Symbol)
		balance.Tooltip = observation
		return balance
	}
	balance := label(display + " " + asset.Symbol)
	balance.Tooltip = "Full balance: " + full + " " + asset.Symbol + "\n" + observation
	return balance
}

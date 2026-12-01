package intents

import (
	"bytes"
	"encoding/hex"
	"strings"
)

// FundingAddressMatches compares the signed provider address to the actual
// adapter plan. EVM preparation writes EIP-55 checksum casing; the same exact
// twenty address bytes remain the payment destination. Other adapters preserve
// the original spelling, including TON's bounce-related address flags.
// This comparison grants no route, method, chain or memo authority.
func FundingAddressMatches(network, expected, actual string) bool {
	switch network {
	case "ethereum-mainnet", "arbitrum-mainnet", "base-mainnet", "hyperevm-mainnet":
		if len(expected) != 42 || len(actual) != 42 || !strings.HasPrefix(expected, "0x") || !strings.HasPrefix(actual, "0x") {
			return false
		}
		a, err := hex.DecodeString(expected[2:])
		b, other := hex.DecodeString(actual[2:])
		return err == nil && other == nil && bytes.Equal(a, b)
	default:
		return expected != "" && len(expected) <= 256 && expected == actual
	}
}

package intents

import (
	"strings"
	"testing"
)

func TestFundingAddressKeepsExactEVMBytesAcrossAdapterChecksum(t *testing.T) {
	lower := "0x5aeda56215b167893e80b4fe645ba6d5bab767de"
	checksum := "0x5AEDA56215b167893e80B4fE645BA6d5Bab767DE"
	for _, network := range []string{"ethereum-mainnet", "arbitrum-mainnet", "base-mainnet", "hyperevm-mainnet"} {
		if !FundingAddressMatches(network, lower, checksum) || !FundingAddressMatches(network, checksum, lower) {
			t.Fatal("adapter checksum casing detached the original provider destination", network)
		}
		for _, foreign := range []string{lower[:41] + "f", "", "0x1", "1x" + lower[2:], "0x" + strings.Repeat("g", 40)} {
			if FundingAddressMatches(network, lower, foreign) || FundingAddressMatches(network, foreign, lower) {
				t.Fatal("changed or malformed provider destination matched the original payment", network)
			}
		}
	}
	for _, network := range []string{"ton-mainnet", "near-mainnet", "bitcoin-mainnet", "aptos-mainnet"} {
		if FundingAddressMatches(network, lower, checksum) || FundingAddressMatches(network, "", "") || !FundingAddressMatches(network, "original-address", "original-address") {
			t.Fatal("EVM spelling normalization escaped its network policy", network)
		}
	}
}

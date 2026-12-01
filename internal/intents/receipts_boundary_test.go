package intents

import (
	"strings"
	"testing"
)

func TestReceiptRejectsMalformedNetworkHashAndAddressEncodings(t *testing.T) {
	for _, tc := range []struct{ network, hash string }{
		{"ethereum-mainnet", strings.Repeat("a", 66)},
		{"ethereum-mainnet", "0x" + strings.Repeat("g", 64)},
		{"bitcoin-mainnet", strings.Repeat("0", 63)},
		{"bitcoin-mainnet", strings.Repeat("g", 64)},
		{"near-mainnet", "not-an-encoded-transaction"},
		{"near-mainnet", "111"},
		{"ton-mainnet", "not-base64"},
		{"ton-mainnet", strings.Repeat("g", 64)},
		{"ton-mainnet", strings.Repeat("a", 129)},
	} {
		r, _, ac, asset := receiptFixture(tc.network)
		r.Identity = tc.hash
		if ReceiptMatches(r, tc.hash, ac, asset, "1", 1000) {
			t.Fatal("malformed network transaction identity established payout", tc.network)
		}
	}
	for _, tc := range []struct{ network, address string }{
		{"ethereum-mainnet", ""},
		{"ethereum-mainnet", strings.Repeat("a", 129)},
		{"ethereum-mainnet", "0x1"},
		{"ethereum-mainnet", "1x" + strings.Repeat("a", 40)},
		{"ethereum-mainnet", "0x" + strings.Repeat("g", 40)},
		{"aptos-mainnet", "a"},
		{"aptos-mainnet", "0x"},
		{"aptos-mainnet", "0x" + strings.Repeat("0", 65)},
		{"aptos-mainnet", "0xgg"},
		{"ton-mainnet", "not-a-ton-address"},
	} {
		r, hash, ac, asset := receiptFixture(tc.network)
		ac.Address, r.Transfers[0].Destination = tc.address, tc.address
		if ReceiptMatches(r, hash, ac, asset, "1", 1000) {
			t.Fatal("malformed owned destination established payout", tc.network)
		}
	}
}

package routes

import (
	"errors"
	"strings"
	"testing"

	"localwallet/internal/intents/oneclick"
	"localwallet/internal/model"
)

func fundingAddress(network string) string {
	switch network {
	case "ton-mainnet":
		return "UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ"
	case "bitcoin-mainnet":
		return "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu"
	case "aptos-mainnet":
		return "0x" + strings.Repeat("3", 64)
	case "near-mainnet":
		return "oneclick-deposit.near"
	default:
		return "0x1111111111111111111111111111111111111111"
	}
}

func TestFundingUsesExistingExactNetworkAddressAndOnlySupportedMemoPaths(t *testing.T) {
	catalogue := catalogueFixture(t)
	for _, wallet := range walletAssets(t) {
		t.Run(wallet.asset.ID, func(t *testing.T) {
			route := Resolve(wallet.network, wallet.asset, catalogue)
			address := fundingAddress(wallet.network)
			if !route.Source {
				if ValidateFunding(route, address, "") == nil {
					t.Fatal("unavailable directional route acquired a funding path")
				}
				return
			}
			if err := ValidateFunding(route, address, ""); err != nil {
				t.Fatal("standard exact-chain funding was refused", err)
			}
			if err := ValidateFunding(route, "invalid-address", ""); err == nil {
				// A NEAR account containing one hyphen is valid syntax; use a
				// universally invalid value for its separate negative below.
				if wallet.network != "near-mainnet" {
					t.Fatal("foreign address syntax became a funding target")
				}
			}
			if err := ValidateFunding(route, "!", ""); err == nil {
				t.Fatal("invalid address became an exact funding target")
			}
			err := ValidateFunding(route, address, "required-provider-memo-123")
			if wallet.network == "ton-mainnet" {
				if err != nil || ValidateFunding(route, address, strings.Repeat("x", 120)) != nil {
					t.Fatal("TON native/jetton forward comment could not be preserved", err)
				}
			} else {
				var unsupported *PairError
				if !errors.As(err, &unsupported) || unsupported.Reason != UnsupportedFundingMemo {
					t.Fatal("memo was silently discarded on an incompatible transfer path", err)
				}
			}
			for _, memo := range []string{string([]byte{0xff}), "memo\x00tail", strings.Repeat("x", 121)} {
				var unsupported *PairError
				if err := ValidateFunding(route, address, memo); !errors.As(err, &unsupported) || unsupported.Reason != UnsupportedFundingMemo {
					t.Fatal("unsupported memo encoding or length acquired authority", err)
				}
			}
		})
	}
}

func TestManagedNativeNEARNeverUsesVerifierOrWrappingContractAsDepositAddress(t *testing.T) {
	catalogue := catalogueFixture(t)
	for _, wallet := range walletAssets(t) {
		if wallet.asset.ID != "near-mainnet:native" {
			continue
		}
		route := Resolve(wallet.network, wallet.asset, catalogue)
		if !route.ManagedNEAR || route.Token.AssetID != "nep141:wrap.near" || route.Asset.Contract != "" || route.Method != NativeTransfer {
			t.Fatal("managed service wrapping changed the on-chain funding action", route)
		}
		// A writable presentation flag cannot remove this reconstructed guard.
		route.ManagedNEAR = false
		for _, recipient := range []string{"intents.near", "intents.far", "wrap.near"} {
			var denied *PairError
			if err := ValidateFunding(route, recipient, ""); !errors.As(err, &denied) || denied.Reason != DirectVerifierDeposit {
				t.Fatal("native NEAR was allowed to leave the managed-deposit path", recipient, err)
			}
		}
	}
}

func TestFundingReconstructsPinnedIdentityInsteadOfTrustingMutableRouteFlags(t *testing.T) {
	catalogue := catalogueFixture(t)
	for _, wallet := range walletAssets(t) {
		route := Resolve(wallet.network, wallet.asset, catalogue)
		route.Source, route.Receive, route.Refund = true, true, true
		if !usableWalletIDs[wallet.asset.ID] {
			if ValidateFunding(route, fundingAddress(wallet.network), "") == nil {
				t.Fatal("modified flags enabled an unreviewed or perps-only funding route", route)
			}
			good := Resolve("bitcoin-mainnet", model.Asset{ID: "bitcoin-mainnet:BTC", Symbol: "BTC", Decimals: 8}, catalogue)
			if ValidatePair(good, route) == nil || ValidatePair(route, good) == nil {
				t.Fatal("modified flags enabled untracked destination or source ledger", route)
			}
			continue
		}
		for _, mutation := range []string{"asset-id", "decimals", "contract", "blockchain"} {
			bad := route
			switch mutation {
			case "asset-id":
				bad.Token.AssetID = "nep141:fake.near"
			case "decimals":
				bad.Token.Decimals++
			case "contract":
				bad.Token.ContractAddress = "fake.near"
			case "blockchain":
				bad.Token.Blockchain = "foreign"
			}
			if ValidateFunding(bad, fundingAddress(wallet.network), "") == nil {
				t.Fatal("mutated catalogue identity became a funding operation", wallet.asset.ID, mutation)
			}
		}
	}
	for _, route := range []Route{{}, {Source: true, Refund: true, Token: oneclick.Token{AssetID: "nep141:fake.near"}}} {
		var denied *PairError
		if err := ValidateFunding(route, "intents.near", ""); !errors.As(err, &denied) || denied.Reason == Available {
			t.Fatal("empty or fabricated route lost its explicit refusal", err)
		}
	}
}

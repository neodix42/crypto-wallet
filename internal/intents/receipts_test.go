package intents

import (
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
	"testing"

	"github.com/decred/base58"
	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/model"
)

func receiptFixture(network string) (model.Receipt, string, model.Account, model.Asset) {
	hash := strings.Repeat("ab", 32)
	owner, peer := "owned.near", "service.near"
	asset := model.Asset{ID: network + ":native", Symbol: "NATIVE", Decimals: 18}
	switch network {
	case "bitcoin-mainnet":
		owner, peer = "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu", "bc1qxy2kgdygjrsqtzq2n0yrf2493p83kkfjhx0wlh"
		asset = model.Asset{ID: network + ":BTC", Symbol: "BTC", Decimals: 8}
	case "near-mainnet":
		raw, _ := hex.DecodeString(hash)
		hash = base58.Encode(raw)
		asset.Decimals = 24
	case "ton-mainnet":
		owner = address.NewAddress(0, 0, []byte(strings.Repeat("a", 32))).String()
		peer = address.NewAddress(0, 0, []byte(strings.Repeat("b", 32))).StringRaw()
		asset = model.Asset{ID: network + ":TON", Symbol: "GRAM", Decimals: 9}
	case "aptos-mainnet":
		owner, peer = "0xa", "0xb"
		hash = "0x" + hash
		asset.Decimals = 8
	default:
		owner, peer = "0x00000000000000000000000000000000000000aB", "0x0000000000000000000000000000000000000011"
		hash = "0x" + hash
	}
	ac := model.Account{ID: "owned-" + network, Network: network, Address: owner}
	r := model.Receipt{Identity: hash, State: "CONFIRMED", Timestamp: 1001, Transfers: []model.HistoryTransfer{{ID: "exact-effect", Source: peer, Destination: owner, Asset: asset, Atomic: "123456789"}}}
	return r, hash, ac, asset
}

func TestReceiptMatchesExactChainIdentityMatrix(t *testing.T) {
	for _, network := range []string{"bitcoin-mainnet", "ethereum-mainnet", "arbitrum-mainnet", "base-mainnet", "hyperevm-mainnet", "near-mainnet", "ton-mainnet", "aptos-mainnet"} {
		t.Run(network, func(t *testing.T) {
			r, hash, ac, asset := receiptFixture(network)
			if !ReceiptMatches(r, hash, ac, asset, "123456789", 1000) || ReceiptMatches(r, hash, ac, asset, "123456790", 1000) {
				t.Fatal("exact confirmed received atomic minimum was not enforced")
			}
			if network != "bitcoin-mainnet" && network != "near-mainnet" && network != "ton-mainnet" {
				r.Transfers[0].Destination = strings.ToLower(r.Transfers[0].Destination)
				if !ReceiptMatches(r, hash, ac, asset, "123456789", 1000) {
					t.Fatal("equivalent fixed-chain account encoding did not match")
				}
			}
			asset.Contract = "exact-reviewed-contract"
			asset.ID += ":token"
			r.Transfers[0].Asset = asset
			if !ReceiptMatches(r, hash, ac, asset, "123456789", 1000) {
				t.Fatal("exact token contract and precision did not match")
			}
			// The same exact matcher is used for a refund to the original source.
			ac.ID = "original-source"
			if !ReceiptMatches(r, hash, ac, asset, "123456789", 1000) {
				t.Fatal("exact source refund receipt was rejected")
			}
		})
	}
}

func TestReceiptMatchesTONEquivalentAddressAndHashEncodings(t *testing.T) {
	r, hash, ac, asset := receiptFixture("ton-mainnet")
	raw, _ := hex.DecodeString(hash)
	owner, _ := address.ParseAddr(ac.Address)
	r.Transfers[0].Destination = owner.StringRaw()
	for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if !ReceiptMatches(r, encoding.EncodeToString(raw), ac, asset, "123456789", 1000) {
			t.Fatal("same TON transaction bytes were rejected", encoding.EncodeToString(raw))
		}
	}
	owner.SetTestnetOnly(true)
	ac.Address = owner.String()
	if ReceiptMatches(r, hash, ac, asset, "123456789", 1000) {
		t.Fatal("mainnet accepted testnet-only address encoding")
	}
}

func TestReceiptMatchesAptosShortAndLongOwnedAddress(t *testing.T) {
	r, hash, ac, asset := receiptFixture("aptos-mainnet")
	r.Transfers[0].Destination = "0x" + strings.Repeat("0", 63) + "a"
	if !ReceiptMatches(r, hash, ac, asset, "123456789", 1000) {
		t.Fatal("canonical long Aptos history address did not match its short account")
	}
}

func TestReceiptMatchesRejectsUnrelatedUnfinalOrAmbiguousEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*model.Receipt, *string, *model.Account, *model.Asset, *string, *int64)
	}{
		{"observed", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.State = "OBSERVED"
		}},
		{"submitted", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.State = "SUBMITTED"
		}},
		{"failed", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.State = "FAILED"
		}},
		{"old-credit", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Timestamp = 999
		}},
		{"missing-timestamp", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Timestamp = 0
		}},
		{"missing-source-creation-time", func(_ *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, since *int64) {
			*since = 0
		}},
		{"other-transaction", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Identity = "0x" + strings.Repeat("12", 32)
		}},
		{"source-alias-only", func(r *model.Receipt, hash *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.SourceTransaction, r.Identity = *hash, "0x"+strings.Repeat("12", 32)
		}},
		{"notification-alias-only", func(r *model.Receipt, hash *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.NotificationTransaction, r.Identity = *hash, "0x"+strings.Repeat("12", 32)
		}},
		{"source-token-alias-only", func(r *model.Receipt, hash *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.SourceTokenTransaction, r.Identity = *hash, "0x"+strings.Repeat("12", 32)
		}},
		{"message-or-bare-hash", func(_ *model.Receipt, hash *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			*hash = strings.TrimPrefix(*hash, "0x")
		}},
		{"foreign-destination", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Destination = r.Transfers[0].Source
		}},
		{"foreign-network", func(_ *model.Receipt, _ *string, ac *model.Account, _ *model.Asset, _ *string, _ *int64) {
			ac.Network = "base-mainnet"
		}},
		{"unsupported-network", func(_ *model.Receipt, _ *string, ac *model.Account, asset *model.Asset, _ *string, _ *int64) {
			ac.Network, asset.ID = "hypercore-mainnet", "hypercore-mainnet:USDC"
		}},
		{"other-contract", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Asset.Contract = "foreign"
		}},
		{"other-decimals", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Asset.Decimals++
		}},
		{"other-symbol", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Asset.Symbol = "USDC"
		}},
		{"missing-effect-id", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].ID = ""
		}},
		{"duplicate-effect", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, minimum *string, _ *int64) {
			r.Transfers = append(r.Transfers, r.Transfers[0])
			*minimum = "246913578"
		}},
		{"zero-amount", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Atomic = "0"
		}},
		{"negative-amount", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Atomic = "-123456789"
		}},
		{"leading-zero-amount", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Atomic = "0123456789"
		}},
		{"signed-amount", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Atomic = "+123456789"
		}},
		{"oversized-amount", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Atomic = new(big.Int).Lsh(big.NewInt(1), 256).String()
		}},
		{"zero-minimum", func(_ *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, minimum *string, _ *int64) {
			*minimum = "0"
		}},
		{"negative-minimum", func(_ *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, minimum *string, _ *int64) {
			*minimum = "-1"
		}},
		{"self-transfer", func(r *model.Receipt, _ *string, ac *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers[0].Source = ac.Address
		}},
		{"unbounded-effects", func(r *model.Receipt, _ *string, _ *model.Account, _ *model.Asset, _ *string, _ *int64) {
			r.Transfers = make([]model.HistoryTransfer, 1001)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, hash, ac, asset := receiptFixture("ethereum-mainnet")
			minimum, since := "123456789", int64(1000)
			tc.edit(&r, &hash, &ac, &asset, &minimum, &since)
			if ReceiptMatches(r, hash, ac, asset, minimum, since) {
				t.Fatal("unrelated, unfinal or ambiguous evidence established delivery")
			}
		})
	}
}

func TestReceiptMatchesSumsOnlyNetExactOwnedAssetEffects(t *testing.T) {
	r, hash, ac, asset := receiptFixture("ethereum-mainnet")
	r.Transfers[0].Atomic = "60"
	second := r.Transfers[0]
	second.ID, second.Atomic = "second-credit", "70"
	debit := second
	debit.ID, debit.Source, debit.Destination, debit.Atomic = "same-tx-outgoing", ac.Address, second.Source, "30"
	other := second
	other.ID, other.Asset.Contract, other.Atomic = "foreign-token", "other-contract", "999999999"
	r.Transfers = append(r.Transfers, second, debit, other)
	if !ReceiptMatches(r, hash, ac, asset, "100", 1000) || ReceiptMatches(r, hash, ac, asset, "101", 1000) {
		t.Fatal("gross incoming effects or foreign holdings inflated net exact credit")
	}
}

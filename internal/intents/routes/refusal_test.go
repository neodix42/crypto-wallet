package routes

import (
	"errors"
	"strings"
	"testing"

	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/model"
)

func TestEveryRouteRefusalPresentsItsSpecificCauseWithoutRawProviderText(t *testing.T) {
	for _, tc := range []struct {
		reason Reason
		cause  string
	}{
		{CatalogueUnavailable, "unavailable"}, {CatalogueInvalid, "ambiguous"},
		{WalletIdentityUnreviewed, "exact wallet"}, {NotListed, "does not currently list"},
		{ProviderIdentityMismatch, "contract or precision"}, {ProviderAssetIDUnreviewed, "asset ID"},
		{HyperCorePerpsDelivery, "perps"}, {HyperCoreRefundUnverified, "refund"},
		{OriginUnsupported, "origin"}, {DeliveryUnverified, "exact ledger"},
		{SameAsset, "different exact"}, {InvalidFundingAddress, "deposit address"},
		{UnsupportedFundingMemo, "memo"}, {DirectVerifierDeposit, "managed"},
	} {
		t.Run(string(tc.reason), func(t *testing.T) {
			message := tc.reason.Message()
			if !strings.Contains(message, tc.cause) {
				t.Fatal("refusal lost the actionable exact cause", tc.reason, message)
			}
			for _, role := range []string{"source", "destination", "refund", "deposit"} {
				var refusal *PairError
				err := pairError(role, tc.reason)
				if !errors.As(err, &refusal) || refusal.Role != role || refusal.Reason != tc.reason || err.Error() != role+": "+message {
					t.Fatal("refusal presentation lost its failed leg or cause", err)
				}
			}
		})
	}
	if Available.Message() != "" {
		t.Fatal("available route displayed a failure")
	}
	unknown := Reason("<script>provider raw failure and private response</script>")
	if unknown.Message() != "This route is unavailable." || strings.Contains((&PairError{Role: "deposit", Reason: unknown}).Error(), "<script>") {
		t.Fatal("unknown provider text leaked through safe route errors")
	}
	var missing *PairError
	if err := pairError("refund", Available); !errors.As(err, &missing) || missing.Reason != ProviderIdentityMismatch || missing.Error() == "refund: " {
		t.Fatal("missing refusal metadata became an empty or successful error", err)
	}
}

func TestFundingCannotSkipRefundAndChecksTONMemoByteBound(t *testing.T) {
	catalogue := catalogueFixture(t)
	btc := Resolve("bitcoin-mainnet", model.Asset{ID: "bitcoin-mainnet:BTC", Symbol: "BTC", Decimals: 8}, catalogue)
	btc.Refund, btc.RefundReason = false, HyperCoreRefundUnverified
	var refusal *PairError
	if err := ValidateFunding(btc, fundingAddress("bitcoin-mainnet"), ""); !errors.As(err, &refusal) || refusal.Role != "refund" || refusal.Reason != HyperCoreRefundUnverified {
		t.Fatal("funding skipped a missing refund path", err)
	}
	for _, asset := range []model.Asset{{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}, {ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}} {
		route := Resolve("ton-mainnet", asset, catalogue)
		if err := ValidateFunding(route, fundingAddress("ton-mainnet"), strings.Repeat("é", 60)); err != nil {
			t.Fatal("valid exact120-byte UTF-8 TON memo refused", err)
		}
		for _, memo := range []string{strings.Repeat("é", 61), "memo\x00tail", string([]byte{0xed, 0xa0, 0x80})} {
			if err := ValidateFunding(route, fundingAddress("ton-mainnet"), memo); !errors.As(err, &refusal) || refusal.Role != "deposit" || refusal.Reason != UnsupportedFundingMemo {
				t.Fatal("memo byte bound/encoding was discarded or misclassified", err)
			}
		}
	}
}

func TestFundingRefusesValidForeignNetworkAndMalformedRecipients(t *testing.T) {
	catalogue := catalogueFixture(t)
	testnetBTC, err := btcutil.NewAddressWitnessPubKeyHash(make([]byte, 20), &chaincfg.TestNet3Params)
	if err != nil {
		t.Fatal(err)
	}
	tonOwner, err := address.ParseAddr(fundingAddress("ton-mainnet"))
	if err != nil {
		t.Fatal(err)
	}
	tonOwner.SetTestnetOnly(true)
	for _, tc := range []struct {
		network   string
		asset     model.Asset
		recipient string
	}{
		{"bitcoin-mainnet", model.Asset{ID: "bitcoin-mainnet:BTC", Symbol: "BTC", Decimals: 8}, testnetBTC.EncodeAddress()},
		{"ton-mainnet", model.Asset{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}, tonOwner.String()},
		{"ton-mainnet", model.Asset{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}, "1:" + strings.Repeat("1", 64)},
		{"ethereum-mainnet", model.Asset{ID: "ethereum-mainnet:native", Symbol: "ETH", Decimals: 18}, "0x" + strings.Repeat("g", 40)},
		{"ethereum-mainnet", model.Asset{ID: "ethereum-mainnet:native", Symbol: "ETH", Decimals: 18}, fundingAddress("bitcoin-mainnet")},
		{"near-mainnet", model.Asset{ID: "near-mainnet:native", Symbol: "NEAR", Decimals: 24}, "INVALID.near"},
		{"aptos-mainnet", model.Asset{ID: "aptos-mainnet:native", Symbol: "APT", Decimals: 8}, "0x" + strings.Repeat("1", 65)},
	} {
		t.Run(tc.network+"/"+tc.recipient, func(t *testing.T) {
			var refusal *PairError
			route := Resolve(tc.network, tc.asset, catalogue)
			if err := ValidateFunding(route, tc.recipient, ""); !errors.As(err, &refusal) || refusal.Role != "deposit" || refusal.Reason != InvalidFundingAddress {
				t.Fatal("foreign or malformed funding recipient was accepted/misclassified", err)
			}
		})
	}
}

func TestCatalogueContractEncodingCannotHideMalformedTONOrEVMIdentity(t *testing.T) {
	for _, tc := range []struct {
		network, id, contract string
		asset                 model.Asset
	}{
		{"ton-mainnet", "nep245:v2_1.omni.hot.tg:1117_3tsdfyziyc7EJbP2aULWSKU4toBaAcN4FdTgfm5W1mC4ouR", "0:not-hex", model.Asset{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}},
		{"ton-mainnet", "nep245:v2_1.omni.hot.tg:1117_3tsdfyziyc7EJbP2aULWSKU4toBaAcN4FdTgfm5W1mC4ouR", "invalid-friendly-address", model.Asset{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}},
		{"ethereum-mainnet", "nep141:eth-0xdac17f958d2ee523a2206206994597c13d831ec7.omft.near", "0x" + strings.Repeat("g", 40), model.Asset{ID: evm.USDTAsset, Symbol: "USDT", Decimals: 6, Contract: evm.USDTContract}},
	} {
		t.Run(tc.network+"/"+tc.contract, func(t *testing.T) {
			catalogue := append([]oneclick.Token(nil), catalogueFixture(t)...)
			for i := range catalogue {
				if catalogue[i].AssetID == tc.id {
					catalogue[i].ContractAddress = tc.contract
				}
			}
			route := Resolve(tc.network, tc.asset, catalogue)
			if route.Source || route.Receive || route.Refund || route.SourceReason != ProviderIdentityMismatch {
				t.Fatal("malformed upstream contract became a reviewed identity", route)
			}
		})
	}
}

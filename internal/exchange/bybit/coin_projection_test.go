package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func coinRows(t *testing.T, coin string, rows ...map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"rows": []any{map[string]any{"name": coin, "coin": coin, "chains": rows}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestDepositMetadataProjectsOnlyVerifiedDepositAuthority(t *testing.T) {
	for _, asset := range []struct{ coin, chain, label, contract, precision string }{
		{"ZEN", "BASE", "Base Mainnet", "0xf43eB8De897Fbc7F2502483B2Bef7Bb9EA179229", "18"},
		{"USDT", "ETH", "Ethereum", "0xdAC17F958D2ee523a2206206994597C13D831ec7", "6"},
		{"BTC", "BTC", "Bitcoin", "", "8"},
	} {
		for _, field := range []string{"withdrawFee", "withdrawMin", "withdrawMax", "withdrawPercentageFee", "chainWithdraw"} {
			t.Run(asset.coin+"/"+field, func(t *testing.T) {
				row := usdtNetworkFixture(t, asset.chain)
				row["chainType"], row["contractAddress"], row["minAccuracy"] = asset.label, asset.contract, asset.precision
				row[field] = map[string]any{"unexpected": 42}
				response := coinRows(t, asset.coin, row)
				coin, err := testClient(t, response).CoinInfoForDeposit(context.Background(), asset.coin)
				if err != nil || len(coin.Chains) != 1 || len(coin.InvalidChains) != 0 || len(coin.UnidentifiedChains) != 0 {
					t.Fatal("withdrawal-only type blocked independently verified deposit", err)
				}
				got := coin.Chains[0]
				if got.Chain != asset.chain || got.ChainType != asset.label || got.ContractAddress != asset.contract || got.MinAccuracy != asset.precision || got.ChainDeposit != "1" || got.DepositMin != row["depositMin"] || got.Confirmation != row["confirmation"] || got.SafeConfirmNumber != row["safeConfirmNumber"] {
					t.Fatal("deposit identity or limits changed", got)
				}
				if got.ChainWithdraw != "" || got.WithdrawFee != "" || got.WithdrawMin != "" || got.WithdrawMax != "" || got.WithdrawPercentageFee != "" {
					t.Fatal("deposit-only response exposed unvalidated withdrawal authority", got)
				}
				var typed *CoinMetadataError
				if _, err = testClient(t, response).CoinInfo(context.Background(), asset.coin); !errors.As(err, &typed) || typed.Field != "IDENTITY" {
					t.Fatal("malformed selected withdrawal metadata became withdrawal authority", err)
				}
			})
		}
	}
}

func TestDepositProjectionStillRequiresEveryDepositAuthorityField(t *testing.T) {
	for _, field := range []string{"chainType", "contractAddress", "chainDeposit", "depositMin", "minAccuracy", "confirmation", "safeConfirmNumber"} {
		for _, bad := range []string{"missing", "null", "wrong-type"} {
			t.Run(field+"/"+bad, func(t *testing.T) {
				row := usdtNetworkFixture(t, "ETH")
				switch bad {
				case "missing":
					delete(row, field)
				case "null":
					row[field] = nil
				case "wrong-type":
					row[field] = 42
				}
				if _, err := testClient(t, coinRows(t, "USDT", row)).CoinInfoForDeposit(context.Background(), "USDT"); err == nil {
					t.Fatal("missing or malformed deposit authority became a default", field)
				}
			})
		}
	}
}

func TestCoinMetadataRetainsUnidentifiedRowsWithoutDiscardingIdentityEvidence(t *testing.T) {
	for _, badID := range []any{nil, 42, false, []string{"TON"}, map[string]any{"name": "TON"}, "", "TON\n", "TON ROUTE", strings.Repeat("T", 41)} {
		bad := usdtNetworkFixture(t, "TON")
		bad["chain"] = badID
		for _, depositOnly := range []bool{false, true} {
			client := testClient(t, coinRows(t, "USDT", usdtNetworkFixture(t, "ETH"), bad))
			var coin Coin
			var err error
			if depositOnly {
				coin, err = client.CoinInfoForDeposit(context.Background(), "USDT")
			} else {
				coin, err = client.CoinInfo(context.Background(), "USDT")
			}
			want := UnidentifiedChain{ChainType: "TON", ContractAddress: bad["contractAddress"].(string), ChainTypeKnown: true, ContractKnown: true}
			if err != nil || len(coin.Chains) != 1 || !reflect.DeepEqual(coin.UnidentifiedChains, []UnidentifiedChain{want}) {
				t.Fatal("unusable identifier globally poisoned valid network or lost competing identity", badID, err, coin)
			}
		}
	}
	for _, field := range []string{"chainType", "contractAddress"} {
		for _, value := range []any{nil, 42, "invalid\nidentity"} {
			bad := usdtNetworkFixture(t, "TON")
			delete(bad, "chain")
			bad[field] = value
			coin, err := testClient(t, coinRows(t, "USDT", usdtNetworkFixture(t, "ETH"), bad)).CoinInfoForDeposit(context.Background(), "USDT")
			if err != nil || len(coin.UnidentifiedChains) != 1 {
				t.Fatal("unidentified row lost", err)
			}
			identity := coin.UnidentifiedChains[0]
			if field == "chainType" && (identity.ChainTypeKnown || identity.ChainType != "") || field == "contractAddress" && (identity.ContractKnown || identity.ContractAddress != "") {
				t.Fatal("unknown identity was silently defaulted to a known value", field, identity)
			}
		}
	}
}

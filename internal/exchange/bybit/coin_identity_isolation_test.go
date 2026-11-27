package bybit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
)

func usdtNetworkFixture(t *testing.T, chain string) map[string]any {
	t.Helper()
	var fixture struct {
		Rows []struct {
			Chains []map[string]any `json:"chains"`
		} `json:"rows"`
	}
	if err := json.Unmarshal([]byte(methodFixtures()[1].result), &fixture); err != nil {
		t.Fatal(err)
	}
	row := fixture.Rows[0].Chains[0]
	row["chain"] = chain
	row["minAccuracy"] = "6"
	if chain == "TON" {
		row["chainType"] = "TON"
		row["contractAddress"] = "0:b113a994b5024a16719f69139328eb759596c38a25f59028b146fecdc3621dfe"
	} else {
		row["contractAddress"] = "0xdAC17F958D2ee523a2206206994597C13D831ec7"
	}
	return row
}

func coinIdentityResponse(t *testing.T, rows ...map[string]any) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"rows": []any{map[string]any{"name": "Tether USDT", "coin": "USDT", "chains": rows}}})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestUSDTMetadataKeepsEthereumAndTONWhenUnrelatedNetworkIdentityIsIncomplete(t *testing.T) {
	for _, mutation := range []string{"missing-contract", "null-contract", "wrong-contract-type", "missing-type", "wrong-type-type", "control-contract", "wrong-withdrawal-type"} {
		t.Run(mutation, func(t *testing.T) {
			bad := usdtNetworkFixture(t, "UNRELATED")
			switch mutation {
			case "missing-contract":
				delete(bad, "contractAddress")
			case "null-contract":
				bad["contractAddress"] = nil
			case "wrong-contract-type":
				bad["contractAddress"] = 42
			case "missing-type":
				delete(bad, "chainType")
			case "wrong-type-type":
				bad["chainType"] = []string{"Ethereum"}
			case "control-contract":
				bad["contractAddress"] = "invalid\ncontract"
			case "wrong-withdrawal-type":
				bad["withdrawFee"] = map[string]string{"unexpected": "value"}
			}
			for _, depositOnly := range []bool{false, true} {
				for _, first := range []bool{false, true} {
					eth, ton := usdtNetworkFixture(t, "ETH"), usdtNetworkFixture(t, "TON")
					rows := []map[string]any{eth, bad, ton}
					if first {
						rows = []map[string]any{bad, ton, eth}
					}
					client := testClient(t, "")
					reads := 0
					client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
						reads++
						if request.Method != http.MethodGet || request.URL.Path != "/v5/asset/coin/query-info" || request.URL.RawQuery != "coin=USDT" {
							t.Fatal("metadata read performed an unexpected request")
						}
						return resultResponse(coinIdentityResponse(t, rows...)), nil
					})
					var result Coin
					var err error
					if depositOnly {
						result, err = client.CoinInfoForDeposit(context.Background(), "USDT")
					} else {
						result, err = client.CoinInfo(context.Background(), "USDT")
					}
					if err != nil || reads != 1 || len(result.Chains) != 3 || result.InvalidChains["UNRELATED"] != "IDENTITY" || result.InvalidChains["ETH"] != "" || result.InvalidChains["TON"] != "" {
						t.Fatal("unrelated malformed row blocked verified USDT networks or became authority", err, result.InvalidChains)
					}
					for _, row := range result.Chains {
						if row.Chain == "ETH" && row.ContractAddress != eth["contractAddress"] || row.Chain == "TON" && row.ContractAddress != ton["contractAddress"] {
							t.Fatal("verified full token contract changed")
						}
						if row.Chain == "UNRELATED" && mutation == "wrong-withdrawal-type" && (row.ChainType != bad["chainType"] || row.ContractAddress != bad["contractAddress"] || row.ChainDeposit != "" || row.ChainWithdraw != "") {
							t.Fatal("invalid row lost competing route identity or retained authorization flags")
						}
					}
				}
			}
		})
	}
}

func TestUSDTMetadataNeverAcceptsSoleInvalidOrAmbiguousNetworkIdentity(t *testing.T) {
	for _, mutation := range []string{"missing-contract", "null-contract", "wrong-contract-type", "missing-type", "missing-chain", "null-chain", "invalid-chain", "duplicate-invalid-first", "duplicate-invalid-last"} {
		t.Run(mutation, func(t *testing.T) {
			bad := usdtNetworkFixture(t, "ETH")
			rows := []map[string]any{bad}
			switch mutation {
			case "missing-contract":
				delete(bad, "contractAddress")
			case "null-contract":
				bad["contractAddress"] = nil
			case "wrong-contract-type":
				bad["contractAddress"] = false
			case "missing-type":
				delete(bad, "chainType")
			case "missing-chain":
				delete(bad, "chain")
				rows = append(rows, usdtNetworkFixture(t, "TON"))
			case "null-chain":
				bad["chain"] = nil
				rows = append(rows, usdtNetworkFixture(t, "TON"))
			case "invalid-chain":
				bad["chain"] = "ETH\n"
				rows = append(rows, usdtNetworkFixture(t, "TON"))
			case "duplicate-invalid-first":
				delete(bad, "contractAddress")
				rows = append(rows, usdtNetworkFixture(t, "ETH"))
			case "duplicate-invalid-last":
				bad["contractAddress"] = 42
				rows = []map[string]any{usdtNetworkFixture(t, "ETH"), bad}
			}
			client := testClient(t, coinIdentityResponse(t, rows...))
			_, err := client.CoinInfoForDeposit(context.Background(), "USDT")
			var typed *CoinMetadataError
			if !errors.As(err, &typed) || !errors.Is(err, ErrInvalidResponse) {
				t.Fatal("invalid or ambiguous identity became usable", err)
			}
		})
	}
}

func TestMalformedTONNetworkRetainsIdentityForCompetingRouteChecks(t *testing.T) {
	good := usdtNetworkFixture(t, "TON")
	bad := usdtNetworkFixture(t, "TON")
	bad["chain"], bad["withdrawFee"] = "ALTERNATE_TON", 42
	result, err := testClient(t, coinIdentityResponse(t, good, bad)).CoinInfoForDeposit(context.Background(), "USDT")
	if err != nil || len(result.Chains) != 2 || result.InvalidChains["ALTERNATE_TON"] != "IDENTITY" {
		t.Fatal("malformed alternate network was not quarantined", err)
	}
	row := result.Chains[1]
	if row.ChainType != "TON" || row.ContractAddress != good["contractAddress"] || row.ChainDeposit != "" || row.ChainWithdraw != "" || row.DepositMin != "" || row.WithdrawMax != "" {
		t.Fatal("malformed alternate lost competing identity or retained spend authority")
	}
}

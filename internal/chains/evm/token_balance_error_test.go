package evm

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"localwallet/internal/model"
)

func TestTokenPreparationDistinguishesConfirmedPendingAndNativeGasShortages(t *testing.T) {
	for _, networkID := range []string{"ethereum-mainnet", "base-mainnet"} {
		for _, shortage := range []string{"confirmed-token", "pending-token", "confirmed-gas", "pending-gas"} {
			t.Run(networkID+"/"+shortage, func(t *testing.T) {
				fixture := fakeNode(t, networkID)
				if networkID == "ethereum-mainnet" {
					fixture = usdtNode(t)
				}
				network, _ := network(networkID)
				token := network.Assets[1]
				prior := fixture.intercept
				fixture.intercept = func(method string, parameters []json.RawMessage) (any, bool) {
					if method == "eth_call" || method == "eth_getBalance" {
						var at string
						_ = json.Unmarshal(parameters[1], &at)
						if at == "pending" && strings.HasPrefix(shortage, "pending-") || at == "0x10" && strings.HasPrefix(shortage, "confirmed-") {
							if method == "eth_getBalance" && strings.HasSuffix(shortage, "gas") {
								return "0x0", true
							}
							if method == "eth_call" && strings.HasSuffix(shortage, "token") {
								var call map[string]string
								_ = json.Unmarshal(parameters[0], &call)
								if strings.EqualFold(call["to"], token.Contract) && strings.HasPrefix(call["data"], callData("balanceOf(address)")[:10]) {
									return "0x" + strings.Repeat("0", 64), true
								}
							}
						}
					}
					if prior != nil {
						return prior(method, parameters)
					}
					return nil, false
				}
				plan, err := fixture.prepare(t, networkID, true)
				var native *InsufficientFeeBalanceError
				switch shortage {
				case "confirmed-token":
					if !errors.Is(err, ErrInsufficientTokenBalance) || errors.Is(err, ErrInsufficientPendingTokenBalance) || errors.As(err, &native) {
						t.Fatal("verified confirmed token shortage was confused with gas, pending funds or RPC failure", err)
					}
				case "pending-token":
					if !errors.Is(err, ErrInsufficientPendingTokenBalance) || errors.Is(err, ErrInsufficientTokenBalance) || errors.As(err, &native) {
						t.Fatal("verified pending token shortage was confused with confirmed funds or gas", err)
					}
				case "confirmed-gas":
					if !errors.As(err, &native) || native.FeeAsset != network.Assets[0].ID || native.FeeAsset == token.ID || native.MaxFee == "" {
						t.Fatal("confirmed gas shortage lost its separate native fee domain", err)
					}
				case "pending-gas":
					if !errors.Is(err, ErrInsufficientPendingFunds) || errors.Is(err, ErrInsufficientPendingTokenBalance) || errors.Is(err, ErrInsufficientTokenBalance) {
						t.Fatal("pending gas shortage was presented as missing token units", err)
					}
				}
				if !reflect.DeepEqual(plan, model.Plan{}) || fixture.sent != "" {
					t.Fatal("insufficient funds returned a partial plan or submitted a transaction", plan, err)
				}
				if signed, signErr := fixture.a.Sign(syntheticSeed(), plan); signErr == nil || signed.Identity != "" || len(signed.Bytes) != 0 {
					t.Fatal("failed token preparation produced usable signing material", signed, signErr)
				}
			})
		}
	}
}

func TestTokenPreparationDoesNotPresentMalformedOrUnavailableTokenReadsAsShortage(t *testing.T) {
	for _, scenario := range []string{"confirmed-malformed", "pending-malformed", "rpc-unavailable"} {
		t.Run(scenario, func(t *testing.T) {
			fixture := usdtNode(t)
			prior := fixture.intercept
			fixture.intercept = func(method string, parameters []json.RawMessage) (any, bool) {
				if method == "eth_call" {
					var call map[string]string
					var at string
					_ = json.Unmarshal(parameters[0], &call)
					_ = json.Unmarshal(parameters[1], &at)
					if strings.EqualFold(call["to"], USDTContract) && strings.HasPrefix(call["data"], callData("balanceOf(address)")[:10]) {
						if scenario == "rpc-unavailable" {
							return nil, true
						}
						if scenario == "confirmed-malformed" && at == "0x10" || scenario == "pending-malformed" && at == "pending" {
							return "0xinvalid", true
						}
					}
				}
				return prior(method, parameters)
			}
			plan, err := fixture.prepare(t, "ethereum-mainnet", true)
			var native *InsufficientFeeBalanceError
			if err == nil || errors.Is(err, ErrInsufficientTokenBalance) || errors.Is(err, ErrInsufficientPendingTokenBalance) || errors.As(err, &native) || !reflect.DeepEqual(plan, model.Plan{}) || fixture.sent != "" {
				t.Fatal("unverified token read was treated as proven insufficient funds", plan, err)
			}
		})
	}
}

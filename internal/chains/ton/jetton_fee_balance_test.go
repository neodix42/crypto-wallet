package ton

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"localwallet/internal/model"
)

func TestUSDTPrepareSeparatesVerifiedTokenShortageFromGRAMExecutionBudget(t *testing.T) {
	for _, scenario := range []string{"token-shortage", "zero-GRAM", "GRAM-one-nano-below-budget", "GRAM-exact-budget"} {
		t.Run(scenario, func(t *testing.T) {
			adapter, seed, transfer, account, rpc := jettonFixture(t, ProfileSubwallet42)
			owner, _ := parseAddress(account.Network, account.Address)
			state := rpc.states[owner.StringRaw()]
			switch scenario {
			case "token-shortage":
				transfer.Amount = "100000001" // Verified source wallet holds exactly100USDT.
			case "zero-GRAM":
				state.Balance = "0"
			case "GRAM-one-nano-below-budget":
				state.Balance = "112999999"
			case "GRAM-exact-budget":
				state.Balance = "113000000" //0.1attached +0.003fees +0.01storage.
			}
			rpc.states[owner.StringRaw()] = state
			plan, err := adapter.Prepare(context.Background(), account, transfer)
			var native *InsufficientNativeFeeBalanceError
			switch scenario {
			case "token-shortage":
				if !errors.Is(err, ErrInsufficientTokenBalance) || errors.As(err, &native) {
					t.Fatal("verified token shortage was confused with missing GRAM or RPC failure", err)
				}
			case "zero-GRAM", "GRAM-one-nano-below-budget":
				if !errors.As(err, &native) || errors.Is(err, ErrInsufficientTokenBalance) || native.MaxFee != "103000000" || native.StorageReserve != "10000000" {
					t.Fatal("known jetton GRAM shortage lost its exact native budget", err)
				}
			case "GRAM-exact-budget":
				if err != nil || plan.Asset != "ton-mainnet:USDT" || plan.FeeAsset != "ton-mainnet:TON" || plan.Amount != "1234567" || plan.MaxFee != "103000000" || adapter.ValidatePlan(plan) != nil || rpc.send != 0 {
					t.Fatal("native fees were subtracted from USDT units or exact affordable budget was refused", plan, err)
				}
				return
			}
			if !reflect.DeepEqual(plan, model.Plan{}) || rpc.send != 0 {
				t.Fatal("failed token/native-budget preparation returned a partial plan or submitted", plan, err)
			}
			if signed, signErr := adapter.Sign(seed, plan); signErr == nil || signed.Identity != "" || len(signed.Bytes) != 0 {
				t.Fatal("failed preparation supplied usable signing material", signed, signErr)
			}
		})
	}
}

func TestUSDTPreparationDoesNotClassifyUnverifiedOrMalformedStateAsInsufficientFunds(t *testing.T) {
	for _, scenario := range []string{"unavailable-wallet-state", "changed-master-code", "malformed-amount"} {
		t.Run(scenario, func(t *testing.T) {
			adapter, _, transfer, account, rpc := jettonFixture(t, ProfileSubwallet42)
			switch scenario {
			case "unavailable-wallet-state":
				rpc.fail = "getAddressInformation"
			case "changed-master-code":
				master := rpc.states[USDTMaster]
				master.Code = usdtWalletLibraryBOC
				rpc.states[USDTMaster] = master
			case "malformed-amount":
				transfer.Amount = "invalid-atomic-amount"
			}
			plan, err := adapter.Prepare(context.Background(), account, transfer)
			var native *InsufficientNativeFeeBalanceError
			if err == nil || errors.Is(err, ErrInsufficientTokenBalance) || errors.As(err, &native) || plan.ID != "" || rpc.send != 0 {
				t.Fatal("unverified issuer/RPC/input state was presented as proven insufficiency", plan, err)
			}
			if !reflect.DeepEqual(plan, model.Plan{}) {
				t.Fatal("failed state verification leaked a partial plan", plan)
			}
		})
	}
}

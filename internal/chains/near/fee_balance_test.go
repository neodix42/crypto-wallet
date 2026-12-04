package near

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"testing"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/model"
)

// The supplied public mainnet case had a valid RPC fee quote and less than
// one NEAR available for a one-NEAR transfer. Reproduce that state using only
// deterministic disposable descriptors and an owned read-only RPC fixture.
func nativeFeeFixture(t *testing.T, available, mode string) (*Adapter, model.Account, *int) {
	t.Helper()
	account, err := New().Derive(seed(), 0, "near-testnet")
	if err != nil {
		t.Fatal(err)
	}
	queries := new(int)
	hash := base58.Encode(make([]byte, 32))
	a, server := nearServer(t, func(method string, params map[string]json.RawMessage) (any, *rpcError) {
		*queries++
		switch method {
		case "status":
			return map[string]any{"chain_id": "testnet", "sync_info": map[string]any{"syncing": false, "latest_block_time": time.Now().UTC().Format(time.RFC3339Nano)}}, nil
		case "query":
			var kind string
			_ = json.Unmarshal(params["request_type"], &kind)
			if kind == "view_access_key" {
				return map[string]any{"nonce": 41, "permission": "FullAccess", "block_hash": hash, "block_height": 123}, nil
			}
			if mode == "account-unavailable" {
				return nil, &rpcError{Code: -32000}
			}
			return map[string]any{"amount": available, "locked": "0", "storage_usage": 182, "block_hash": hash, "block_height": 123}, nil
		case "EXPERIMENTAL_protocol_config":
			if mode == "protocol-unavailable" {
				return nil, &rpcError{Code: -32000}
			}
			config := protocolFixture()
			if mode == "protocol-malformed" {
				config["runtime_config"].(map[string]any)["storage_amount_per_byte"] = "malformed"
			}
			if mode == "protocol-version-malformed" {
				config["protocol_version"] = 1.5
			}
			return config, nil
		case "gas_price":
			price := "100000000" // Provider price is below the protocol purchase floor.
			if mode == "gas-malformed" {
				price = "malformed"
			}
			if mode == "gas-zero" {
				price = "0"
			}
			return map[string]any{"gas_price": price}, nil
		default:
			t.Error("preparation attempted an unapproved or broadcasting method", method)
			return nil, &rpcError{Code: -32000}
		}
	})
	t.Cleanup(server.Close)
	return a, account, queries
}

func TestNativeNEARInsufficientFundsIsCheckedLocalBudgetNotProviderFailure(t *testing.T) {
	const balance = "989199539174975719432810"
	a, account, queries := nativeFeeFixture(t, balance, "")
	transfer := model.Transfer{AccountID: account.ID, Asset: account.Network + ":native", Recipient: "receiver.testnet", Amount: "1000000000000000000000000"}
	plan, err := a.Prepare(context.Background(), account, transfer)
	var insufficient *InsufficientFeeBalanceError
	if !errors.As(err, &insufficient) || insufficient.FeeAsset != transfer.Asset || insufficient.MaxFee != "892730250000000000000" || insufficient.StorageReserve != "1820000000000000000000" || insufficient.Available != balance || plan.ID != "" || plan.Amount != "" || *queries != 6 {
		t.Fatal("checked native balance shortage became an unavailable fee or partial plan", plan, err, insufficient, *queries)
	}
	if errors.As(errors.New(err.Error()), &insufficient) {
		t.Fatal("provider text forged a checked native budget")
	}
	for _, amount := range []string{"1", "100000000000000000000000"} {
		transfer.Amount = amount
		plan, err = a.Prepare(context.Background(), account, transfer)
		if err != nil || plan.Amount != amount || plan.MaxFee != "892730250000000000000" {
			t.Fatal("native transfer imposed a one-NEAR minimum", amount, plan, err)
		}
	}
}

func TestNativeNEARBudgetRequiresAmountPlusExactFeeAndAccountStorage(t *testing.T) {
	value, _ := new(big.Int).SetString("100000000000000000000000", 10)
	fee, _ := new(big.Int).SetString("892730250000000000000", 10)
	storage, _ := new(big.Int).SetString("1820000000000000000000", 10)
	required := new(big.Int).Add(new(big.Int).Add(value, fee), storage)
	for _, enough := range []bool{false, true} {
		available := new(big.Int).Set(required)
		if !enough {
			available.Sub(available, big.NewInt(1))
		}
		a, account, _ := nativeFeeFixture(t, available.String(), "")
		plan, err := a.Prepare(context.Background(), account, model.Transfer{AccountID: account.ID, Asset: account.Network + ":native", Recipient: "receiver.testnet", Amount: value.String()})
		var shortage *InsufficientFeeBalanceError
		if enough && (err != nil || plan.Amount != value.String()) || !enough && !errors.As(err, &shortage) {
			t.Fatal("native budget boundary lost an atomic unit", enough, plan, err)
		}
	}
}

func TestNativeNEARProviderFailuresNeverBecomeInsufficientBudgetQuotes(t *testing.T) {
	for _, mode := range []string{"account-unavailable", "protocol-unavailable", "protocol-malformed", "protocol-version-malformed", "gas-malformed", "gas-zero"} {
		t.Run(mode, func(t *testing.T) {
			a, account, _ := nativeFeeFixture(t, "1", mode)
			plan, err := a.Prepare(context.Background(), account, model.Transfer{AccountID: account.ID, Asset: account.Network + ":native", Recipient: "receiver.testnet", Amount: "1000000000000000000000000"})
			var shortage *InsufficientFeeBalanceError
			if err == nil || errors.As(err, &shortage) || plan.Amount != "" {
				t.Fatal("unchecked provider response supplied a native budget", plan, err)
			}
		})
	}
}

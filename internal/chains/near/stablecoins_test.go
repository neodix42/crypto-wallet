package near

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/model"
)

func TestUSDTDefaultTokenIdentityAndHistoricalImportPrecedence(t *testing.T) {
	a := New()
	want := model.Asset{ID: "near-mainnet:nep141:usdt.tether-token.near", Contract: "usdt.tether-token.near", Symbol: "USDT", Decimals: 6}
	for _, network := range a.Networks() {
		if network.ID != "near-mainnet" {
			if len(network.Assets) != 1 || len(DefaultTokenPolicies(network.ID)) != 0 {
				t.Fatal("invented non-mainnet USDT deployment", network)
			}
			continue
		}
		if len(network.Assets) != 2 || network.Assets[1] != want {
			t.Fatal("missing exact six-decimal mainnet default", network)
		}
	}
	defaults := DefaultTokenPolicies("near-mainnet")
	historical := defaults[0]
	historical.Asset.Symbol, historical.Asset.Decimals, historical.CodeHash = "OLD", 18, historyHash(99)
	if !IsPromotedDefault(historical) || !IsPinnedAsset("near-mainnet", USDTAsset) || IsPinnedAsset("near-testnet", USDTAsset) || ValidateTokenPolicy(historical) != nil {
		t.Fatal("historical storage or default identity rejected")
	}
	tracked, err := a.WithTokens([]model.NEP141Token{historical, tokenPolicy("token.testnet", 6)})
	if err != nil || tracked.Networks()[0].Assets[1] != want || len(tracked.Networks()[0].Assets) != 2 {
		t.Fatal("historical policy overrode or duplicated default", tracked, err)
	}
	defaults[0].Asset.Symbol = "MUTATED"
	if DefaultTokenPolicies("near-mainnet")[0].Asset != want || a.Networks()[0].Assets[1] != want {
		t.Fatal("default registry aliases mutable caller data")
	}
	if _, err := tracked.InspectToken(context.Background(), mustUSDTAccount(t), USDTContract); err == nil || !strings.Contains(err.Error(), "already tracked") {
		t.Fatal("default accepted as a new import", err)
	}
}

func mustUSDTAccount(t *testing.T) model.Account {
	t.Helper()
	account, err := New().Derive(seed(), 0, "near-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	return account
}

// Reuse the standard FT RPC fixture while serving the issuer's exact mainnet
// runtime and raw metadata. All writes, if requested by a test, stay on httptest.
func newUSDTRPC(t *testing.T) *tokenRPCFixture {
	t.Helper()
	f := newTokenRPC(t)
	f.account = mustUSDTAccount(t)
	f.policies = DefaultTokenPolicies("near-mainnet")
	f.adapter, _ = f.adapter.WithTokens(nil)
	f.adapter.endpoints["near-mainnet"] = f.adapter.endpoints["near-testnet"]
	f.hook = func(method string, params map[string]json.RawMessage, result any, failure *rpcError) (any, *rpcError) {
		if method == "status" || method == "EXPERIMENTAL_protocol_config" {
			result.(map[string]any)["chain_id"] = "mainnet"
		}
		var view, contract string
		_ = json.Unmarshal(params["method_name"], &view)
		_ = json.Unmarshal(params["account_id"], &contract)
		if method == "query" && view == "ft_metadata" && contract == USDTContract && failure == nil {
			response := result.(map[string]any)
			values := response["result"].([]int)
			raw := make([]byte, len(values))
			for i, value := range values {
				raw[i] = byte(value)
			}
			text := strings.Replace(string(raw), `"symbol":"TEST"`, `"symbol":"USDt"`, 1)
			if f.mode == "changed-symbol-case" {
				text = strings.Replace(text, `"symbol":"USDt"`, `"symbol":"USDT"`, 1)
			}
			values = make([]int, len(text))
			for i, value := range []byte(text) {
				values[i] = int(value)
			}
			response["result"] = values
		}
		return result, failure
	}
	return f
}

func TestUSDTDefaultBalanceTransferAndRegistration(t *testing.T) {
	f := newUSDTRPC(t)
	ctx := context.Background()
	balances, err := f.adapter.Balance(ctx, f.account)
	if err != nil || len(balances) != 2 || balances[1].Asset != USDTAsset || balances[1].Atomic != "900000000000000000000000" || balances[1].State != "FINAL" {
		t.Fatal("default balance requires import or lost token precision", balances, err)
	}
	transfer := model.Transfer{AccountID: f.account.ID, Asset: USDTAsset, Amount: "1234567", Recipient: "receiver.near"}
	plan, err := f.adapter.Prepare(ctx, f.account, transfer)
	if err != nil {
		t.Fatal(err)
	}
	var payload Payload
	_ = json.Unmarshal(plan.Payload, &payload)
	if payload.Token.Policy != DefaultTokenPolicies("near-mainnet")[0] || payload.Token.Args != `{"receiver_id":"receiver.near","amount":"1234567"}` || payload.Token.Deposit != "1" || payload.Token.Gas != TokenGas || plan.FeeAsset != "near-mainnet:native" {
		t.Fatal("default transfer changed exact token amount or separate NEAR fees", plan)
	}
	signed, err := f.adapter.Sign(seed(), plan)
	if err != nil {
		t.Fatal(err)
	}
	f.plan, f.identity = plan, signed.Identity
	receipt, err := f.adapter.Submit(ctx, plan, signed)
	if err != nil || receipt.State != "CONFIRMED" || f.sends != 1 {
		t.Fatal("exact default transfer receipt missing", receipt, err)
	}
	f.senderRegistered = false
	registration, err := f.adapter.PrepareTokenRegistration(ctx, f.account, USDTAsset)
	if err != nil || !IsTokenRegistrationPlan(registration) || registration.Amount != "1250000000000000000000" || registration.Asset != "near-mainnet:native" {
		t.Fatal("default owned storage registration unavailable", registration, err)
	}
}

func TestUSDTChangedRuntimePrecisionAndRawSymbolFailClosed(t *testing.T) {
	for _, mode := range []string{"changed-code", "changed-decimals", "wrong-raw-symbol", "changed-symbol-case"} {
		t.Run(mode, func(t *testing.T) {
			f := newUSDTRPC(t)
			f.mode = mode
			if mode == "wrong-raw-symbol" {
				// Without issuer-symbol normalization, the fixture returns TEST.
				f.hook = func(method string, _ map[string]json.RawMessage, result any, failure *rpcError) (any, *rpcError) {
					if method == "status" {
						result.(map[string]any)["chain_id"] = "mainnet"
					}
					return result, failure
				}
			}
			balances, err := f.adapter.Balance(context.Background(), f.account)
			if err != nil || balances[0].State != "FINAL" || balances[1].Atomic != "" || !strings.HasPrefix(balances[1].State, "UNKNOWN") {
				t.Fatal("unverified default became a balance or hid native balance", balances, err)
			}
			if _, err := f.adapter.Prepare(context.Background(), f.account, model.Transfer{AccountID: f.account.ID, Asset: USDTAsset, Recipient: "receiver.near", Amount: "1"}); err == nil || f.sends != 0 {
				t.Fatal("changed default authorized transfer", err)
			}
		})
	}
}

func TestUSDTHistoricalPromotedPolicyStillRendersWithoutNewSigningAuthority(t *testing.T) {
	f := newUSDTRPC(t)
	plan, err := f.adapter.Prepare(context.Background(), f.account, model.Transfer{AccountID: f.account.ID, Asset: USDTAsset, Recipient: "receiver.near", Amount: "1"})
	if err != nil {
		t.Fatal(err)
	}
	var payload Payload
	_ = json.Unmarshal(plan.Payload, &payload)
	payload.Token.Policy.Asset.Symbol = "OLD"
	payload.Token.Policy.Asset.Decimals = 18
	payload.Token.Policy.CodeHash = historyHash(99)
	plan.Payload, _ = json.Marshal(payload)
	if asset, ok := TokenAsset(plan); !ok || asset != payload.Token.Policy.Asset {
		t.Fatal("historical original identity became unreadable", asset, ok)
	}
	if text, ok := TokenEffects(plan); !ok || !strings.Contains(text, "decimals: 18") {
		t.Fatal("historical exact approval lost original effects", text, ok)
	}
	if f.adapter.ValidatePlan(plan) == nil {
		t.Fatal("historical stale policy authorized a fresh plan")
	}
	if _, err := f.adapter.Sign(seed(), plan); err == nil {
		t.Fatal("historical stale policy authorized a new signature")
	}
}

func TestUSDTHistorySupportsDefaultAndAll32ImportsWithoutReaddingUnverifiedDefault(t *testing.T) {
	f := newUSDTRPC(t)
	imports := make([]model.NEP141Token, MaxImportedTokens)
	for i := range imports {
		contract := fmt.Sprintf("token%d.near", i)
		imports[i] = model.NEP141Token{Network: "near-mainnet", Asset: model.Asset{ID: "near-mainnet:nep141:" + contract, Contract: contract, Symbol: "TEST", Decimals: 6}, CodeHash: USDTCodeHash}
	}
	var err error
	f.adapter, err = f.adapter.WithTokens(imports)
	if err != nil {
		t.Fatal(err)
	}
	position := historicalPosition{Head: base58.Encode(bytes.Repeat([]byte{3}, 32)), Height: "123"}
	reader, err := f.adapter.prepareHistoricalReader(context.Background(), f.account, &position)
	if err != nil || reader == nil || len(reader.reader.tokens) != 33 || position.Tokens != (uint64(1)<<33)-1 {
		t.Fatal("default reduced import capacity or overflowed history mask", position, err)
	}
	position.Pinned, position.Tokens = false, 0
	baseHook := f.hook
	f.hook = func(method string, params map[string]json.RawMessage, result any, failure *rpcError) (any, *rpcError) {
		var contract, kind string
		_ = json.Unmarshal(params["account_id"], &contract)
		_ = json.Unmarshal(params["request_type"], &kind)
		if method == "query" && kind == "view_account" && contract == USDTContract {
			return nil, &rpcError{Code: -1}
		}
		return baseHook(method, params, result, failure)
	}
	reader, err = f.adapter.prepareHistoricalReader(context.Background(), f.account, &position)
	if err != nil || reader == nil || len(reader.reader.tokens) != 32 || position.Tokens != (uint64(1)<<33)-2 || !position.Partial {
		t.Fatal("unverified default regained history authority", position, err)
	}
	if _, ok := reader.reader.token("near-mainnet", USDTAsset); ok {
		t.Fatal("unverified default was silently reintroduced")
	}
}

func TestNEARUSDTDefaultReadOnlyAcceptance(t *testing.T) {
	if os.Getenv("CRYPTOWALLET_PUBLIC_PROVIDERS") != "1" {
		t.Skip("NOT_RUN: explicit read-only public USDT deployment check")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a := New()
	if err := a.identity(ctx, "near-mainnet"); err != nil {
		t.Fatal(err)
	}
	block, err := a.tokenBlock(ctx, "near-mainnet", "")
	if err != nil {
		t.Fatal(err)
	}
	policy := DefaultTokenPolicies("near-mainnet")[0]
	if err := a.verifyTokenAt(ctx, policy, block); err != nil {
		t.Fatal("issuer runtime/metadata differs from reviewed default", err)
	}
	t.Logf("PASS read-only USDT runtime, raw USDt symbol and six decimals at mainnet block %s (%s); no transaction submitted", block.Height, block.Hash)
}

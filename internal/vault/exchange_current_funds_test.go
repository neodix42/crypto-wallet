package vault

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

func TestCurrentFundsPolicyIsOptionalDigestBoundAndBybitOnly(t *testing.T) {
	credential := &ExchangeCredentials{Endpoint: "https://api.bybit.com", APIKey: []byte("PUBLIC_TEST_KEY_928312"), Secret: []byte("PUBLIC_TEST_ONLY_SECRET_12345")}
	operation := ExchangeOperation{ID: strings.Repeat("a", 32), Kind: "transfer", Endpoint: credential.Endpoint, CredentialID: ExchangeCredentialID(credential), AccountID: "owned", AssetID: "ethereum-mainnet:native", Payload: `{"coin":"ETH"}`, State: "UNKNOWN", CreatedAt: 1, ExpiresAt: 301}
	operation.Digest = ExchangeDigest(operation)
	data := &ExchangeData{Credentials: credential, SelectedProvider: "bybit", Operations: []ExchangeOperation{operation}}
	accounts := map[string]model.Account{"owned": {ID: "owned"}}
	if err := validateExchange(data, accounts); err != nil {
		t.Fatal(err)
	}
	// The previous serializer's exact field order/omitempty policy is retained
	// when the new optional mode is absent, preserving existing authenticated IDs.
	raw, _ := json.Marshal(operation)
	if strings.Contains(string(raw), "currentFunds") {
		t.Fatal("legacy operation serialization changed")
	}
	oldJSON := `{"id":"` + operation.ID + `","kind":"transfer","endpoint":"https://api.bybit.com","credentialId":"` + operation.CredentialID + `","accountId":"owned","assetId":"ethereum-mainnet:native","payload":"{\"coin\":\"ETH\"}","digest":"","state":"","createdAt":1,"expiresAt":301}`
	digest := sha256.Sum256([]byte(oldJSON))
	if operation.Digest != hex.EncodeToString(digest[:]) {
		t.Fatal("legacy immutable digest changed")
	}
	data.Operations[0].CurrentFunds = true
	if err := validateExchange(data, accounts); err == nil {
		t.Fatal("policy changed without authenticating new digest")
	}
	data.Operations[0].Digest = ExchangeDigest(data.Operations[0])
	if data.Operations[0].Digest == operation.Digest {
		t.Fatal("current-funds flag omitted from immutable digest")
	}
	if err := validateExchange(data, accounts); err != nil {
		t.Fatal("new optional policy failed encrypted-state validation", err)
	}
	data.Operations[0].Endpoint = "https://api.binance.com"
	data.Operations[0].Digest = ExchangeDigest(data.Operations[0])
	if err := validateExchange(data, accounts); err == nil {
		t.Fatal("Bybit-only authority accepted another provider")
	}
}

func TestUnregisteredERC20ReceivingAssetIsDigestBoundAndWithdrawalOnly(t *testing.T) {
	account := model.Account{ID: "owned", Family: "evm", Network: "ethereum-mainnet", Address: "0x1111111111111111111111111111111111111111"}
	contract := "0x2222222222222222222222222222222222222222"
	asset := model.Asset{ID: account.Network + ":erc20:" + contract, Contract: contract, Symbol: "SLP", Decimals: 6}
	credential := &ExchangeCredentials{Endpoint: "https://api.bybit.com", APIKey: []byte("PUBLIC_TEST_KEY_928312"), Secret: []byte("PUBLIC_TEST_ONLY_SECRET_12345")}
	operation := ExchangeOperation{ID: strings.Repeat("a", 32), Kind: "withdraw", Endpoint: credential.Endpoint, CredentialID: ExchangeCredentialID(credential),
		AccountID: account.ID, AssetID: asset.ID, State: "PENDING", CreatedAt: 1, ExpiresAt: 301, ChainType: "Ethereum (ERC20)", ContractAddress: contract, FeeCoin: asset.Symbol, CurrentFunds: true, ReceivingAsset: &asset}
	request := bybit.WithdrawalRequest{RequestID: operation.ID, Coin: asset.Symbol, Address: account.Address, Amount: "2.123456", Chain: "ETH", ForceChain: 1, AccountType: "FUND", FeeType: 1, Timestamp: 1}
	encoded, _ := json.Marshal(request)
	operation.Payload = string(encoded)
	operation.Digest = ExchangeDigest(operation)
	vault := &ExchangeData{Credentials: credential, Operations: []ExchangeOperation{operation}}
	accounts := map[string]model.Account{account.ID: account}
	if err := validateExchange(vault, accounts); err != nil {
		t.Fatal("valid original unregistered withdrawal rejected", err)
	}
	bad := operation
	changed := asset
	changed.Decimals = 5
	bad.ReceivingAsset = &changed
	if ExchangeDigest(bad) == operation.Digest {
		t.Fatal("receiving metadata escaped the immutable digest")
	}
	for _, mutate := range []func(*ExchangeOperation){
		func(o *ExchangeOperation) { o.CurrentFunds = false },
		func(o *ExchangeOperation) { o.Kind = "transfer" },
		func(o *ExchangeOperation) { o.Endpoint = "https://api.binance.com" },
		func(o *ExchangeOperation) { o.ChainType = "Base" },
		func(o *ExchangeOperation) { o.ReceivingAsset = &changed },
	} {
		bad := operation
		mutate(&bad)
		bad.Digest = ExchangeDigest(bad)
		vault.Operations[0] = bad
		if err := validateExchange(vault, accounts); err == nil {
			t.Fatal("recomputed digest bypassed exact receiving scope", bad)
		}
	}
}

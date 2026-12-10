package walletcore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

type withdrawalRecheckAPI struct {
	*fixtureExchangeAPI
	keys, coins, funding int
	onKey                func(int, *bybit.APIKeyInformation)
	onCoin               func(int, *bybit.Coin)
	onFunding            func(int, *bybit.Balance)
}

func (a *withdrawalRecheckAPI) APIKeyInfo(ctx context.Context) (bybit.APIKeyInformation, error) {
	v, e := a.fixtureExchangeAPI.APIKeyInfo(ctx)
	a.keys++
	if a.onKey != nil {
		a.onKey(a.keys, &v)
	}
	return v, e
}
func (a *withdrawalRecheckAPI) CoinInfo(ctx context.Context, name string) (bybit.Coin, error) {
	v, e := a.fixtureExchangeAPI.CoinInfo(ctx, name)
	v.Chains = append([]bybit.Chain(nil), v.Chains...)
	a.coins++
	if a.onCoin != nil {
		a.onCoin(a.coins, &v)
	}
	return v, e
}
func (a *withdrawalRecheckAPI) AccountBalance(ctx context.Context, pool, coin string) (bybit.Balance, error) {
	v, e := a.fixtureExchangeAPI.AccountBalance(ctx, pool, coin)
	if pool == "FUND" {
		a.funding++
		if a.onFunding != nil {
			a.onFunding(a.funding, &v)
		}
	}
	return v, e
}

func receiptToken() model.ERC20Token {
	contract := common.HexToAddress("0x1234567890123456789012345678901234567890").Hex()
	return model.ERC20Token{Network: "ethereum-mainnet", Asset: model.Asset{ID: "ethereum-mainnet:erc20:" + contract, Symbol: "SLP", Decimals: 6, Contract: contract}, CodeHash: "0x" + strings.Repeat("a", 64)}
}

func coinWithdrawalOptions(t *testing.T, c *core, coin string) exchangeCoinWithdrawOptions {
	t.Helper()
	out, err := c.handle(message("exchangeWithdrawOptions", map[string]any{"coin": coin, "sourceAccountId": "exchange-account", "existingFunds": true, "coinBased": true}))
	if err != nil {
		t.Fatal(err)
	}
	return out.(exchangeCoinWithdrawOptions)
}

func TestCoinWithdrawalReadSelectsUntrackedSLPWithoutInventingEthereumForRonin(t *testing.T) {
	c, api, _, path := fixtureExchangeCoordinator(t)
	api.balances["FUND:SLP"] = "17.123456"
	api.coinOverride = &bybit.Coin{Coin: "SLP", Chains: []bybit.Chain{{Chain: "RON", ChainType: "Ronin", ContractAddress: "0x1234567890123456789012345678901234567890", ChainWithdraw: "1", WithdrawFee: "0.1"}}}
	options := coinWithdrawalOptions(t, c, "SLP")
	if options.Coin != "SLP" || options.FundingAvailable != "17.123456" || options.State != "unsupported" || len(options.Destinations) != 0 || len(options.Networks) != 1 || options.Networks[0].State != "unsupported" || options.Networks[0].AccountID != "" {
		t.Fatal("unsupported Ronin became an Ethereum withdrawal", options)
	}
	operations, _ := readPublicState(t, path)["exchangeOps"].([]any)
	if api.posts != 0 || len(operations) != 0 {
		t.Fatal("read moved funds")
	}
}

func TestCoinWithdrawalGRAMUsesExactEmptyNativeContract(t *testing.T) {
	c, api, _ := currentFundsCoordinator(t)
	api.balances["FUND:GRAM"] = "0.99998566"
	options := coinWithdrawalOptions(t, c, "GRAM")
	if options.State != "ready" || options.FundingAvailable != "0.99998566" || len(options.Destinations) != 1 || len(options.Networks) != 1 || options.Networks[0].State != "ready" || options.Networks[0].ContractAddress != "" || options.Destinations[0].AssetID != "ton-mainnet:TON" {
		t.Fatal("native GRAM route was mistaken for an invalid token master", options)
	}
	account := model.Account{Network: "ton-mainnet"}
	native := model.Asset{ID: "ton-mainnet:TON", Symbol: "GRAM", Decimals: 9}
	if !withdrawalContractMatches(account, native, "", "") || withdrawalContractMatches(account, native, "", "unexpected-token") || withdrawalContractMatches(account, native, "unexpected-token", "unexpected-token") {
		t.Fatal("native withdrawal contract comparison did not require exact absence")
	}
}

func TestCoinWithdrawalEthereumRequiresExplicitRegisteredPolicyThenExactOwnedRoute(t *testing.T) {
	c, api, _, path := fixtureExchangeCoordinator(t)
	token := receiptToken()
	api.chain.ContractAddress, api.chain.MinAccuracy = token.Asset.Contract, "6"
	api.coinOverride = &bybit.Coin{Coin: "SLP", Chains: []bybit.Chain{api.chain}}
	options := coinWithdrawalOptions(t, c, "SLP")
	if options.State != "unavailable" || len(options.Networks) != 1 || options.Networks[0].TrackingRequired || options.Networks[0].AccountID != "exchange-account" || options.Networks[0].ContractAddress != token.Asset.Contract || len(options.Destinations) != 0 {
		t.Fatal("unverified token became a withdrawal destination", options)
	}
	if _, _, _, err := c.exchangeWithdrawalAsset("exchange-account", token.Asset.ID); err == nil {
		t.Fatal("read registered a token")
	}
	adapter, err := evm.New().WithTokens([]model.ERC20Token{token})
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.adapters = []model.Adapter{adapter}
	c.mu.Unlock()
	options = coinWithdrawalOptions(t, c, "SLP")
	if options.State != "ready" || len(options.Destinations) != 1 || options.Destinations[0].AssetID != token.Asset.ID || options.Destinations[0].Address != "0x1111111111111111111111111111111111111111" || options.Networks[0].TrackingRequired {
		t.Fatal("registered exact destination missing", options)
	}
	if _, _, _, err := c.exchangeAsset("exchange-account", token.Asset.ID); err == nil {
		t.Fatal("receipt policy widened legacy swap/deposit")
	}
	result, err := c.handle(message("exchangeWithdraw", map[string]any{"accountId": "exchange-account", "assetId": token.Asset.ID, "amount": "1", "existingFunds": true, "fundingOnly": true}))
	if err != nil || result.(exchangeResult).Kind != "withdraw" || api.posts != 1 || api.withdrawal.Coin != "SLP" || api.withdrawal.Address != options.Destinations[0].Address || api.withdrawal.Chain != "ETH" {
		t.Fatal("registered withdrawal failed", result, err, api.withdrawal)
	}
	if len(readPublicState(t, path)["exchangeOps"].([]any)) != 1 {
		t.Fatal("withdrawal lost original record")
	}
}

type unregisteredWithdrawalAPI struct {
	*fixtureExchangeAPI
	address        bybit.WithdrawalAddress
	addressReads   int
	refreshAddress func(bybit.WithdrawalAddress) bybit.WithdrawalAddress
}

func (a *unregisteredWithdrawalAPI) WithdrawalAddresses(_ context.Context, _, _ string) (bybit.WithdrawalAddressPage, error) {
	a.addressReads++
	address := a.address
	if a.addressReads == 2 && a.refreshAddress != nil {
		address = a.refreshAddress(address)
	}
	return bybit.WithdrawalAddressPage{Rows: []bybit.WithdrawalAddress{address}}, nil
}

func unregisteredWithdrawalFixture(t *testing.T, fail bool) (*core, *unregisteredWithdrawalAPI, model.Account, model.Asset, string) {
	t.Helper()
	const network = "ethereum-mainnet"
	server := tokenMetadataServer(t, &fail, "0x1")
	adapter, err := evm.NewWithEndpoints(map[string]string{network: server.URL})
	if err != nil {
		t.Fatal(err)
	}
	seed := make([]byte, 64)
	account, err := adapter.Derive(seed, 0, network)
	if err != nil {
		t.Fatal(err)
	}
	c, base, _, path := fixtureExchangeCoordinator(t)
	c.adapters = []model.Adapter{adapter}
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{account}
	writePublicState(t, path, state)
	asset := receiptToken().Asset
	asset.Symbol = "TEST"
	chain := base.chain
	chain.ChainType, chain.ContractAddress, chain.MinAccuracy = "Ethereum (ERC20)", strings.ToLower(asset.Contract), "8"
	base.coinOverride = &bybit.Coin{Coin: asset.Symbol, Chains: []bybit.Chain{chain}}
	base.balances["FUND:"+asset.Symbol] = "1"
	api := &unregisteredWithdrawalAPI{fixtureExchangeAPI: base, address: bybit.WithdrawalAddress{Coin: asset.Symbol, Chain: "ETH", Address: account.Address, Verified: 1}}
	factory := c.newExchange
	c.newExchange = func(endpoint string, auth bybit.Authorizer) (exchangeAPI, error) {
		_, err := factory(endpoint, auth)
		return api, err
	}
	return c, api, account, asset, path
}

func unregisteredCoinWithdrawalOptions(t *testing.T, c *core, account model.Account, coin string) exchangeCoinWithdrawOptions {
	t.Helper()
	out, err := c.handle(message("exchangeWithdrawOptions", map[string]any{"coin": coin, "sourceAccountId": account.ID, "existingFunds": true, "coinBased": true}))
	if err != nil {
		t.Fatal(err)
	}
	return out.(exchangeCoinWithdrawOptions)
}

func unregisteredWithdrawalRequest(account model.Account, asset model.Asset, amount string) map[string]any {
	return map[string]any{"accountId": account.ID, "assetId": asset.ID, "coin": asset.Symbol, "amount": amount, "existingFunds": true, "fundingOnly": true}
}

func TestCoinWithdrawalUnregisteredERC20VerifiesIdentityWithoutImport(t *testing.T) {
	c, api, account, asset, path := unregisteredWithdrawalFixture(t, false)
	options := unregisteredCoinWithdrawalOptions(t, c, account, asset.Symbol)
	if options.State != "ready" || options.FundingAvailable != "1" || len(options.Destinations) != 1 || len(options.Networks) != 1 || options.Networks[0].TrackingRequired || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("verified receiving-only destination unavailable", options)
	}
	destination := options.Destinations[0]
	if !destination.Unregistered || destination.AccountID != account.ID || destination.AssetID != asset.ID || destination.Network != account.Network || destination.Address != account.Address || destination.Chain != "ETH" || destination.Precision != "6" {
		t.Fatal("unregistered destination lost exact wallet, network, or on-chain precision", destination)
	}
	if _, _, _, err := c.exchangeWithdrawalAsset(account.ID, asset.ID); err == nil {
		t.Fatal("read registered a wallet token")
	}
	if _, err := c.handle(message("exchangeWithdraw", unregisteredWithdrawalRequest(account, asset, "0.1234567"))); err == nil || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("amount exceeding the on-chain precision was accepted", err)
	}
	result, err := c.handle(message("exchangeWithdraw", unregisteredWithdrawalRequest(account, asset, "0.1")))
	if err != nil || result.(exchangeResult).Kind != "withdraw" || api.posts != 1 || api.addressReads != 2 || api.withdrawal.Coin != asset.Symbol || api.withdrawal.Address != account.Address || api.withdrawal.Chain != "ETH" || api.withdrawal.AccountType != "FUND" || api.withdrawal.Tag != "" {
		t.Fatal("withdrawal did not use the verified Funding route", result, err, api.withdrawal, api.addressReads)
	}
	state := readPublicState(t, path)
	ops := state["exchangeOps"].([]any)
	raw, _ := json.Marshal(ops[0])
	var original vault.ExchangeOperation
	if len(ops) != 1 || json.Unmarshal(raw, &original) != nil || original.ReceivingAsset == nil || *original.ReceivingAsset != asset || original.Digest != vault.ExchangeDigest(original) || !original.ValidReceivingAsset(account) || original.ID != api.withdrawal.RequestID || state["tokenPolicies"] != nil {
		t.Fatal("withdrawal lost its durable receiving-only identity or imported a token", original)
	}
}

func TestCoinWithdrawalUnregisteredERC20RejectsUnverifiedIdentityOrAddress(t *testing.T) {
	for _, mode := range []string{"RPC failure", "symbol mismatch", "address not verified", "address tag", "address revoked after consent"} {
		t.Run(mode, func(t *testing.T) {
			c, api, account, asset, path := unregisteredWithdrawalFixture(t, mode == "RPC failure")
			switch mode {
			case "symbol mismatch":
				asset.Symbol = "OTHER"
				api.coinOverride.Coin = asset.Symbol
			case "address not verified":
				api.address.Verified = 0
			case "address tag":
				api.address.Tag = "wrong-memo"
			case "address revoked after consent":
				api.refreshAddress = func(address bybit.WithdrawalAddress) bybit.WithdrawalAddress {
					address.Status = 1
					return address
				}
			}
			if mode == "RPC failure" || mode == "symbol mismatch" {
				if options := unregisteredCoinWithdrawalOptions(t, c, account, asset.Symbol); options.State != "unavailable" || len(options.Destinations) != 0 {
					t.Fatal("unsupported token metadata became a destination", options)
				}
			}
			if _, err := c.handle(message("exchangeWithdraw", unregisteredWithdrawalRequest(account, asset, "0.1"))); err == nil || api.posts != 0 {
				t.Fatal("unverified receiving route reached withdrawal", err, api.posts)
			}
			ops, _ := readPublicState(t, path)["exchangeOps"].([]any)
			if mode == "address revoked after consent" {
				if len(ops) != 1 || ops[0].(map[string]any)["state"] != "CANCELLED" || api.addressReads != 2 {
					t.Fatal("revoked address did not cancel the exact reviewed original", ops, api.addressReads)
				}
			} else if len(ops) != 0 {
				t.Fatal("unverified receiving route prepared a withdrawal", ops)
			}
		})
	}
}

func TestCoinWithdrawalQNTDefaultRequiresExactEnabledBybitRoute(t *testing.T) {
	c, api, _, path := fixtureExchangeCoordinator(t)
	c.mu.Lock()
	c.adapters = []model.Adapter{evm.New()}
	c.mu.Unlock()
	valid := api.chain
	valid.ContractAddress, valid.MinAccuracy = strings.ToLower(evm.QNTContract), "8"
	api.balances["FUND:QNT"] = "1.25"
	for _, mismatch := range []struct {
		name string
		edit func(*bybit.Chain)
	}{
		{"wrong contract", func(chain *bybit.Chain) { chain.ContractAddress = receiptToken().Asset.Contract }},
		{"wrong network", func(chain *bybit.Chain) { chain.Chain, chain.ChainType = "BASE", "Base" }},
		{"disabled", func(chain *bybit.Chain) { chain.ChainWithdraw = "0" }},
	} {
		t.Run(mismatch.name, func(t *testing.T) {
			candidate := valid
			mismatch.edit(&candidate)
			api.coinOverride = &bybit.Coin{Coin: "QNT", Chains: []bybit.Chain{candidate}}
			options := coinWithdrawalOptions(t, c, "QNT")
			if options.State == "ready" || len(options.Destinations) != 0 || api.posts != 0 {
				t.Fatal("ineligible QNT route became a withdrawal destination", options)
			}
		})
	}
	api.coinOverride = &bybit.Coin{Coin: "QNT", Chains: []bybit.Chain{valid}}
	options := coinWithdrawalOptions(t, c, "QNT")
	if options.State != "ready" || options.FundingAvailable != "1.25" || len(options.Destinations) != 1 || len(options.Networks) != 1 || options.Networks[0].TrackingRequired {
		t.Fatal("pinned QNT did not expose its ready withdrawal route", options)
	}
	destination := options.Destinations[0]
	if destination.AssetID != evm.QNTAsset || destination.Network != "ethereum-mainnet" || destination.Chain != "ETH" || destination.Address != "0x1111111111111111111111111111111111111111" || destination.Precision != "8" || options.Networks[0].ContractAddress != valid.ContractAddress || api.posts != 0 {
		t.Fatal("QNT options changed the owned destination, contract, or venue precision", options)
	}
	result, err := c.handle(message("exchangeWithdraw", map[string]any{"accountId": destination.AccountID, "assetId": destination.AssetID, "amount": "0.1", "existingFunds": true, "fundingOnly": true}))
	if err != nil || result.(exchangeResult).Kind != "withdraw" || api.posts != 1 || api.withdrawal.AccountType != "FUND" || api.withdrawal.Chain != "ETH" || api.withdrawal.Tag != "" || api.withdrawal.Coin != "QNT" || api.withdrawal.Address != destination.Address || independentExchangeOperationCount(t, path) != 1 {
		t.Fatal("QNT withdrawal did not use the exact Funding route", result, err, api.withdrawal)
	}
}

func TestCoinWithdrawalReadsRejectWrongUIDContractCoinAndMalformedModes(t *testing.T) {
	for _, mode := range []string{"uid", "contract", "coin", "readonly", "unknown-network"} {
		t.Run(mode, func(t *testing.T) {
			c, api, _, _ := fixtureExchangeCoordinator(t)
			token := receiptToken()
			api.chain.ContractAddress = token.Asset.Contract
			metadata := bybit.Coin{Coin: "SLP", Chains: []bybit.Chain{api.chain}}
			switch mode {
			case "uid":
				api.balanceHook = func(kind, coin string) (bybit.Balance, error) {
					v := bybit.Balance{AccountType: kind, AccountID: "1", MemberID: "999"}
					v.Balance.Coin = coin
					v.Balance.WalletBalance = "5"
					v.Balance.TransferBalance = "5"
					v.Balance.TransferSafeAmount = "5"
					return v, nil
				}
			case "contract":
				metadata.Chains[0].ContractAddress = "123456"
			case "coin":
				metadata.Coin = "OTHER"
			case "readonly":
				api.info.ReadOnly = 1
			case "unknown-network":
				metadata.Chains[0].ChainType = "Ronin"
				metadata.Chains[0].Chain = "RON"
			}
			api.coinOverride = &metadata
			out, err := c.handle(message("exchangeWithdrawOptions", map[string]any{"coin": "SLP", "sourceAccountId": "exchange-account", "existingFunds": true, "coinBased": true}))
			if mode == "coin" {
				if err == nil {
					t.Fatal("wrong coin metadata accepted")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			options := out.(exchangeCoinWithdrawOptions)
			if len(options.Destinations) != 0 || api.posts != 0 {
				t.Fatal("untrusted metadata authorized a destination", options)
			}
			if mode == "uid" && (options.FundingState != "unavailable" || options.FundingAvailable != "") {
				t.Fatal("foreign funding became available", options)
			}
		})
	}
	c, _, _, _ := fixtureExchangeCoordinator(t)
	for _, value := range []any{nil, "true", 1} {
		if _, err := c.handle(message("exchangeWithdrawOptions", map[string]any{"coin": "SLP", "sourceAccountId": "exchange-account", "existingFunds": true, "coinBased": value})); err == nil {
			t.Fatal("malformed coinBased accepted", value)
		}
	}
}

func TestCoinWithdrawalRechecksUIDRouteFeeAndFundingAfterConfirmationBeforePOST(t *testing.T) {
	for _, change := range []string{"uid", "permission", "contract", "fee", "funding"} {
		t.Run(change, func(t *testing.T) {
			c, venue, adapter, path := venueCoordinator(t)
			state := readPublicState(t, path)
			state["accounts"] = []model.Account{{ID: "exchange-account", Family: "evm", Network: "ethereum-mainnet", Profile: "synthetic-fixture", Address: "0x1111111111111111111111111111111111111111"}}
			writePublicState(t, path, state)
			c.mu.Lock()
			c.adapters = []model.Adapter{adapter}
			c.mu.Unlock()
			api := &withdrawalRecheckAPI{fixtureExchangeAPI: venue.fixtureExchangeAPI}
			api.chain = bybit.Chain{Chain: "ETH", ChainType: "Ethereum", ChainWithdraw: "1", WithdrawMin: "0.001", WithdrawFee: "0.0002", WithdrawPercentageFee: "0", MinAccuracy: "18", WithdrawMax: "10"}
			afterConsent := func() {
				ops := readPublicState(t, path)["exchangeOps"].([]any)
				if len(ops) != 1 || ops[0].(map[string]any)["state"] != "AUTHORIZED" {
					t.Error("fresh check was not after exact consent", ops)
				}
			}
			switch change {
			case "uid":
				api.onKey = func(n int, v *bybit.APIKeyInformation) {
					if n == 2 {
						afterConsent()
						v.UserID = 999
					}
				}
			case "permission":
				api.onKey = func(n int, v *bybit.APIKeyInformation) {
					if n == 2 {
						afterConsent()
						v.ReadOnly = 1
					}
				}
			case "contract":
				api.onCoin = func(n int, v *bybit.Coin) {
					if n == 2 {
						afterConsent()
						v.Chains[0].ContractAddress = "0x2222222222222222222222222222222222222222"
					}
				}
			case "fee":
				api.onCoin = func(n int, v *bybit.Coin) {
					if n == 2 {
						afterConsent()
						v.Chains[0].WithdrawFee = "0.01"
					}
				}
			case "funding":
				api.onFunding = func(n int, v *bybit.Balance) {
					if n == 2 {
						afterConsent()
						v.Balance.WalletBalance = "0.5"
						v.Balance.TransferBalance = "0.5"
						v.Balance.TransferSafeAmount = "0.5"
					}
				}
			}
			c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
				api.endpoint, api.authorize = endpoint, authorize
				return api, nil
			}
			_, err := c.handle(message("exchangeWithdraw", map[string]any{"accountId": "exchange-account", "assetId": "ethereum-mainnet:native", "amount": "1", "existingFunds": true, "fundingOnly": true}))
			if err == nil || api.posts != 0 {
				t.Fatal("changed post-consent withdrawal submitted", change, err, api.posts)
			}
			ops := readPublicState(t, path)["exchangeOps"].([]any)
			if len(ops) != 1 || ops[0].(map[string]any)["state"] != "CANCELLED" {
				t.Fatal("unsigned original not cancelled after changed proof", ops)
			}
		})
	}
}

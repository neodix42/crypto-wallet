package walletcore

import (
	"context"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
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
	if options.State != "tracking-required" || len(options.Networks) != 1 || !options.Networks[0].TrackingRequired || options.Networks[0].AccountID != "exchange-account" || options.Networks[0].ContractAddress != token.Asset.Contract || len(options.Destinations) != 0 {
		t.Fatal("untracked token became spend authority", options)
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

func TestCoinWithdrawalQNTDefaultUsesOnlyExactHistoricalReceiptPolicy(t *testing.T) {
	c, api, _, _ := fixtureExchangeCoordinator(t)
	api.chain.ContractAddress, api.chain.MinAccuracy = evm.QNTContract, "18"
	api.coinOverride = &bybit.Coin{Coin: "QNT", Chains: []bybit.Chain{api.chain}}
	c.mu.Lock()
	c.adapters = []model.Adapter{evm.New()}
	c.mu.Unlock()
	if options := coinWithdrawalOptions(t, c, "QNT"); len(options.Destinations) != 0 {
		t.Fatal("the QNT wallet default became a new exchange withdrawal destination", options)
	}
	token := model.ERC20Token{Network: "ethereum-mainnet", Asset: model.Asset{ID: evm.QNTAsset, Contract: evm.QNTContract, Symbol: "QNT", Decimals: 18}, CodeHash: "0x37a685d7f4eca5e68dbfeae3fecdd7ec467dcac37d5c0c90591de54d5ea525c1"}
	adapter, err := evm.New().WithTokens([]model.ERC20Token{token})
	if err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	c.adapters = []model.Adapter{adapter}
	c.mu.Unlock()
	options := coinWithdrawalOptions(t, c, "QNT")
	if options.State != "ready" || len(options.Destinations) != 1 || options.Destinations[0].AssetID != evm.QNTAsset {
		t.Fatal("the existing exact QNT withdrawal destination was lost", options)
	}
	if _, _, _, err := c.exchangeAsset("exchange-account", evm.QNTAsset); err == nil {
		t.Fatal("an existing receipt policy granted general QNT exchange eligibility")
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

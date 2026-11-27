package walletcore

// These coordinator fixtures use only public synthetic identities and an
// inherited-pipe signer fixture. No public chain or exchange request is sent.
import (
	"testing"

	"localwallet/internal/chains"
	"localwallet/internal/chains/bitcoin"
	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/model"
)

func routeMetadataNetwork(t *testing.T, id, symbol string) (model.Network, model.Asset) {
	t.Helper()
	for _, adapter := range chains.All() {
		for _, network := range adapter.Networks() {
			if network.ID == id {
				for _, asset := range network.Assets {
					if asset.Symbol == symbol {
						return network, asset
					}
				}
			}
		}
	}
	t.Fatal("missing registered metadata fixture", id, symbol)
	return model.Network{}, model.Asset{}
}

func setRouteMetadataAccount(t *testing.T, adapter *publicAdapter, path string, network model.Network, owned string) {
	t.Helper()
	adapter.networks = []model.Network{network}
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{{ID: "exchange-account", Family: network.Family, Network: network.ID, Profile: "synthetic-fixture", Address: owned}}
	writePublicState(t, path, state)
}

func TestBaseZENDepositCoordinatorUsesExactMainnetRouteAndFullPrecision(t *testing.T) {
	c, api, adapter, path := fixtureExchangeCoordinator(t)
	network, asset := routeMetadataNetwork(t, "base-mainnet", "ZEN")
	setRouteMetadataAccount(t, adapter, path, network, "0x1111111111111111111111111111111111111111")
	api.chain.Chain, api.chain.ChainType, api.chain.ContractAddress = "BASE", "Base Mainnet", asset.Contract
	api.coinOverride = &bybit.Coin{Coin: "ZEN", Chains: []bybit.Chain{api.chain}, UnidentifiedChains: []bybit.UnidentifiedChain{{ChainType: "Bitcoin", ChainTypeKnown: true}}}
	api.deposit = bybit.Deposit{Chain: "BASE", ChainType: "Base Mainnet", Address: "0x2222222222222222222222222222222222222222", ContractAddress: asset.Contract[len(asset.Contract)-6:], BatchReleaseLimit: "-1", MemoPresent: true}
	out, err := c.handle(exchangeMessage("exchangeDepositPreview", map[string]any{"assetId": asset.ID}))
	if err != nil {
		t.Fatal("reviewed Base ZEN deposit preview failed", err)
	}
	preview := out.(exchangeDepositPreview)
	if preview.Network != "base-mainnet" || preview.Coin != "ZEN" || preview.Chain != "BASE" || preview.Address != api.deposit.Address || adapter.prepares != 0 || adapter.submits != 0 || api.posts != 0 {
		t.Fatal("deposit preview changed route or moved funds", preview)
	}
	result := exchangeResultCall(t, c, "exchangeDeposit", map[string]any{"assetId": asset.ID, "amount": "0.123456789123456789"})
	if result.State != "CONFIRMED" || adapter.lastTransfer.Asset != asset.ID || adapter.lastTransfer.Amount != "123456789123456789" || adapter.lastTransfer.Recipient != api.deposit.Address || adapter.lastTransfer.Memo != "" || adapter.prepares != 1 || adapter.submits != 1 || api.posts != 0 {
		t.Fatal("Base ZEN payment lost exact identity, amount or recipient", result, adapter.lastTransfer)
	}
	api.deposit.ContractAddress = "999999"
	if _, err = c.handle(exchangeMessage("exchangeDepositPreview", map[string]any{"assetId": asset.ID})); publicRequestErrorCode(err) != "EXCHANGE_DEPOSIT_CONTRACT_MISMATCH" {
		t.Fatal("wrong authenticated address suffix authorized Base ZEN", err)
	}
	api.deposit.ContractAddress = asset.Contract[len(asset.Contract)-6:]
	api.coinOverride.Chains[0].ContractAddress = evm.BaseUSDTContract
	if _, err = c.handle(exchangeMessage("exchangeDeposit", map[string]any{"assetId": asset.ID, "amount": "0.1"})); publicRequestErrorCode(err) != "EXCHANGE_DEPOSIT_ROUTE_UNAVAILABLE" || adapter.prepares != 1 || adapter.submits != 1 || api.posts != 0 {
		t.Fatal("wrong full coin-info contract reused previous ZEN approval/address", err)
	}
}

func TestBitcoinCoordinatorPreviewsAndWithdrawsOnlyExactOwnedNativeRoute(t *testing.T) {
	c, api, adapter, path := fixtureExchangeCoordinator(t)
	network, asset := routeMetadataNetwork(t, "bitcoin-mainnet", "BTC")
	publicSeed := make([]byte, 64)
	defer clear(publicSeed)
	btc := bitcoin.New()
	owned, err := btc.Derive(publicSeed, 0, network.ID)
	if err != nil {
		t.Fatal(err)
	}
	deposit, err := btc.Derive(publicSeed, 1, network.ID)
	if err != nil {
		t.Fatal(err)
	}
	setRouteMetadataAccount(t, adapter, path, network, owned.Address)
	api.chain.Chain, api.chain.ChainType, api.chain.MinAccuracy = "BTC", "Bitcoin", "8"
	api.deposit = bybit.Deposit{Chain: "BTC", ChainType: "Bitcoin", Address: deposit.Address, BatchReleaseLimit: "-1", MemoPresent: true}
	out, err := c.handle(exchangeMessage("exchangeDepositPreview", map[string]any{"assetId": asset.ID}))
	if err != nil {
		t.Fatal("native Bitcoin deposit preview failed", err)
	}
	preview := out.(exchangeDepositPreview)
	if preview.Network != network.ID || preview.AssetID != "bitcoin-mainnet:BTC" || preview.Coin != "BTC" || preview.Chain != "BTC" || preview.Address != deposit.Address || adapter.prepares != 0 || adapter.submits != 0 || api.posts != 0 {
		t.Fatal("Bitcoin preview lost exact route or moved funds", preview)
	}
	result := exchangeResultCall(t, c, "exchangeWithdraw", map[string]any{"assetId": asset.ID, "amount": "0.1", "provider": "bybit", "existingFunds": true, "fundingOnly": true})
	w := api.withdrawal
	if result.State != "EXCHANGE_COMPLETED" || w.Coin != "BTC" || w.Chain != "BTC" || w.Address != owned.Address || w.Tag != "" || w.Amount != "0.1" || w.ForceChain != 1 || w.FeeType != 1 || w.AccountType != "FUND" || w.RequestID != result.ID || api.posts != 1 || adapter.prepares != 0 || adapter.submits != 0 {
		t.Fatal("Bitcoin withdrawal lost current owned destination, exact amount or on-chain authority", result, w)
	}
	api.chain.Chain = "LIGHTNING"
	if _, err = c.handle(exchangeMessage("exchangeDepositPreview", map[string]any{"assetId": asset.ID})); publicRequestErrorCode(err) != "EXCHANGE_DEPOSIT_ROUTE_UNAVAILABLE" {
		t.Fatal("Lightning reused a previously verified Bitcoin deposit address", err)
	}
	if _, err = c.handle(exchangeMessage("exchangeWithdraw", map[string]any{"assetId": asset.ID, "amount": "0.1", "provider": "bybit", "existingFunds": true, "fundingOnly": true})); err == nil || api.posts != 1 || independentExchangeOperationCount(t, path) != 1 {
		t.Fatal("Lightning prepared or posted a native Bitcoin withdrawal", err)
	}
}

func TestBaseUSDTCoordinatorRejectsMissingServiceRouteWithoutFundSideEffects(t *testing.T) {
	c, api, adapter, path := fixtureExchangeCoordinator(t)
	network, asset := routeMetadataNetwork(t, "base-mainnet", "USDT")
	setRouteMetadataAccount(t, adapter, path, network, "0x1111111111111111111111111111111111111111")
	api.coinOverride = &bybit.Coin{Coin: "USDT", Chains: []bybit.Chain{{Chain: "ETH", ChainType: "Ethereum", ContractAddress: evm.USDTContract, ChainDeposit: "1", ChainWithdraw: "1"}}}
	for _, method := range []string{"exchangeDepositPreview", "exchangeDeposit"} {
		body := map[string]any{"assetId": asset.ID}
		if method == "exchangeDeposit" {
			body["amount"] = "1.123456"
		}
		if _, err := c.handle(exchangeMessage(method, body)); publicRequestErrorCode(err) != "EXCHANGE_DEPOSIT_ROUTE_UNAVAILABLE" || adapter.prepares != 0 || adapter.submits != 0 || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
			t.Fatal("another USDT ledger or shared EVM address authorized unsupported Base deposit", method, err)
		}
	}
}

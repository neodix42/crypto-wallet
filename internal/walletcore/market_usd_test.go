package walletcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"localwallet/internal/chains/evm"
	"localwallet/internal/marketdata"
	"localwallet/internal/model"
)

type usdMetadataReader struct {
	identities []marketdata.TokenIdentity
	called     bool
}

func (r *usdMetadataReader) Prices(context.Context) (marketdata.Snapshot, error) {
	return marketdata.Snapshot{}, errors.New("USD reader was bypassed")
}
func (r *usdMetadataReader) PricesUSD(_ context.Context, identities []marketdata.TokenIdentity) (marketdata.Snapshot, error) {
	r.called = true
	r.identities = append([]marketdata.TokenIdentity(nil), identities...)
	return marketdata.Snapshot{}, nil
}

type publicPriceAdapter struct {
	model.Adapter
	networks []model.Network
}

func (a publicPriceAdapter) Networks() []model.Network { return a.networks }

func TestUSDPricesReceiveOnlyCurrentPublicTrackedTokenIdentities(t *testing.T) {
	zen := model.Asset{ID: "base-mainnet:erc20:0xf43eB8De897Fbc7F2502483B2Bef7Bb9EA179229", Contract: "0xf43eB8De897Fbc7F2502483B2Bef7Bb9EA179229", Symbol: "ZEN", Decimals: 18}
	reader := &usdMetadataReader{}
	network := model.Network{ID: "base-mainnet", Family: "evm", ChainID: "8453", RPC: "https://PRIVATE_RPC_USER:PRIVATE_RPC_PASSWORD@private.invalid/PRIVATE_RPC_KEY", Assets: []model.Asset{{ID: "base-mainnet:native", Symbol: "ETH", Decimals: 18}, zen}}
	testnet := network
	testnet.Testnet = true
	testnet.ID = "base-sepolia"
	c := &core{active: true, sessionCtx: context.Background(), marketData: reader, adapters: []model.Adapter{publicPriceAdapter{Adapter: evm.New(), networks: []model.Network{network, testnet}}}}
	if _, err := c.marketPricesAt(0); err != nil || !reader.called || len(reader.identities) != 1 {
		t.Fatal("current tracked token metadata was not passed to USD reader", err, reader.identities)
	}
	identity := reader.identities[0]
	if identity.NetworkID != network.ID || identity.ChainID != "8453" || identity.Family != "evm" || identity.Asset != zen {
		t.Fatal("exact network/contract/precision changed", identity)
	}
	raw, _ := json.Marshal(reader.identities)
	if strings.Contains(string(raw), "PRIVATE_RPC") || strings.Contains(string(raw), "private.invalid") {
		t.Fatal("RPC credentials reached public pricing metadata")
	}
}

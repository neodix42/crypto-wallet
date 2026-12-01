package walletcore

import (
	"math/big"
	"testing"

	"localwallet/internal/amount"
	"localwallet/internal/intents/routes"
	"localwallet/internal/model"
)

func TestIntentsCanonicalNEARUSDtAndLegacyUSDTKeepOriginalFundingReceiptAndRefund(t *testing.T) {
	stableID := "near-mainnet:nep141:" + routes.NEARUSDTContract
	for _, symbol := range []string{"USDt", "USDT"} {
		for _, direction := range []string{"funding", "receiving", "refund"} {
			t.Run(symbol+"/"+direction, func(t *testing.T) {
				f := newIntentsCoordinatorFixture(t)
				stable := model.Asset{ID: stableID, Symbol: symbol, Decimals: 6, Contract: routes.NEARUSDTContract}
				f.adapter.mu.Lock()
				for i := range f.adapter.networks {
					for j := range f.adapter.networks[i].Assets {
						if f.adapter.networks[i].Assets[j].ID == stableID {
							f.adapter.networks[i].Assets[j] = stable
						}
					}
				}
				f.adapter.mu.Unlock()
				for i := range f.wallets {
					if f.wallets[i].asset.ID == stableID {
						f.wallets[i].asset = stable
					}
				}
				f.api.assets["nep141:"+routes.NEARUSDTContract] = stable
				source, target := stableID, "ethereum-mainnet:native"
				if direction == "receiving" {
					source, target = target, source
				}
				quote := f.quote(t, source, target)
				if direction == "receiving" && quote.TargetCoin != symbol || direction != "receiving" && quote.SourceCoin != symbol {
					t.Fatal("actual tracked metadata was rewritten for quoting", quote)
				}
				started := f.call(t, "intentsReview", quote.ID)
				if f.adapter.submits != 1 || started.DepositOperationID == quote.ID {
					t.Fatal("metadata alias changed original source operation", started)
				}
				var targetAsset model.Asset
				var network string
				for _, wallet := range f.wallets {
					if wallet.asset.ID == target {
						targetAsset, network = wallet.asset, wallet.network
					}
				}
				output, _ := amount.Parse("2", targetAsset.Decimals)
				if direction == "refund" {
					f.api.status = "REFUNDED"
					targetAsset, network = stable, "near-mainnet"
					input, _ := amount.Parse("1.2345", 6)
					n, _ := new(big.Int).SetString(input, 10)
					output = n.Sub(n, big.NewInt(1)).String()
				}
				f.adapter.incoming = f.proof(f.accounts[network], targetAsset, output, "CONFIRMED")
				final := f.call(t, "intentsStatus", quote.ID)
				wantState := "CONFIRMED"
				if direction == "refund" {
					wantState = "REFUNDED"
				}
				if final.State != wantState || f.adapter.submits != 1 || final.DepositOperationID != started.DepositOperationID {
					t.Fatal("canonical metadata lost exact delivery/refund or replayed source funding", final)
				}
				f.c.mu.Lock()
				epoch := f.c.epoch
				f.c.mu.Unlock()
				rows, err := f.c.savedIntents(epoch)
				if err != nil || len(rows) != 1 {
					t.Fatal("original policy not retained", err)
				}
				bound := rows[0].Binding.SourceAsset
				if direction == "receiving" {
					bound = rows[0].Binding.TargetAsset
				}
				if bound != stable {
					t.Fatal("saved policy changed exact original tracked token descriptor", bound)
				}
			})
		}
	}
}

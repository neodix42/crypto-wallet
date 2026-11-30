package nativewallet

import (
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func TestBybitAutomaticSavedStageThreeTONBuyLoadsOriginalOperationsReadOnly(t *testing.T) {
	a, ui, backend, _, _, result := automaticCrossNetworkFixture(t)
	result.ID, result.State, result.Stage, result.Progress = strings.Repeat("a", 32), "STOPPED", 3, 2
	result.Amount, result.ExpiresAt, result.Code = "1000.000000", "", "EXCHANGE_STATE_INVALID"
	result.OriginalDepositID = strings.Repeat("b", 64)
	result.Steps[0].State, result.Steps[0].OperationID = "completed", result.OriginalDepositID
	result.Steps[1].State, result.Steps[1].OperationID = "completed", strings.Repeat("c", 32)
	result.Steps[2].State = "stopped"
	result.BalanceChecks = []vault.AutomaticBalanceCheck{
		{Stage: 1, OperationID: result.Steps[0].OperationID, Coin: "USDT", BeforeFunding: "1535.606", BeforeUnified: "0", AfterFunding: "2535.606", AfterUnified: "0", State: "MATCHED", ObservedAt: time.Now().Unix()},
		{Stage: 2, OperationID: result.Steps[1].OperationID, Coin: "USDT", BeforeFunding: "2535.606", BeforeUnified: "0", AfterFunding: "1535.606", AfterUnified: "1000", State: "MATCHED", ObservedAt: time.Now().Unix()},
	}
	methods := []string{}
	backend.handler = func(_ uint64, method string, _, out any) error {
		methods = append(methods, method)
		if method != "exchangeAutomaticSwapList" && method != "exchangeAutomaticSwapStatus" {
			t.Error("loading a stopped stage-three swap requested spending authority", method)
		}
		if method == "exchangeAutomaticSwapList" {
			return answer(out, map[string]any{"swaps": []bybitAutomaticSwapResult{result}, "deposits": []automaticSwapOriginalDeposit{}})
		}
		return answer(out, result)
	}
	if !a.startAutomaticSwapSavedRead(false) {
		t.Fatal("saved list did not start")
	}
	ui.apply(t)
	r := a.bybitAutomaticData()
	if r.saved.reason != "" || len(r.saved.swaps) != 1 || r.result != nil || r.driving {
		t.Fatal("valid stopped TON-to-APT workflow could not be loaded read-only", r.saved.reason)
	}
	a.openSavedAutomaticSwap(result.ID)
	ui.apply(t)
	if len(methods) != 2 || r.result == nil || r.result.Stage != 3 || r.result.Progress != 2 || r.result.Steps[0].OperationID != result.OriginalDepositID || r.result.Steps[1].OperationID != result.Steps[1].OperationID || len(r.result.BalanceChecks) != 2 || r.driving {
		t.Fatal("opening stopped stage three lost original IDs, snapshots or acquired authority", methods, r.result)
	}
	if resume, found := findNode(a.exchangePage(), "autoSwapResume"); !found || resume.Disabled {
		t.Fatal("stopped stage three lost explicit Resume")
	}
}

func TestBybitAutomaticSavedLedgerAliasesRequireExactReviewedAsset(t *testing.T) {
	for _, side := range []string{"source", "target"} {
		t.Run(side, func(t *testing.T) {
			a, _, _, _, saved := automaticSwapNativeFixture(t)
			var arbitrum model.Account
			for _, account := range a.state.Accounts {
				if account.Network == "arbitrum-mainnet" {
					arbitrum = account
					break
				}
			}
			if arbitrum.ID == "" {
				t.Fatal("missing owned Arbitrum fixture")
			}
			saved.State, saved.Stage, saved.Progress = "STOPPED", 3, 2
			if side == "source" {
				saved.TargetAssetID, saved.TargetCoin, saved.Side = "ethereum-mainnet:native", "ETH", "Buy"
				saved.SourceAccountID, saved.SourceAssetID, saved.SourceCoin = arbitrum.ID, evm.ArbitrumUSDTAsset, "USDT"
			} else {
				saved.TargetAccountID, saved.TargetAssetID, saved.TargetCoin = arbitrum.ID, evm.ArbitrumUSDTAsset, "USDT"
				saved.ReturnAddress, saved.WithdrawalNetwork, saved.WithdrawalChain = arbitrum.Address, arbitrum.Network, "ARBI"
			}
			if !a.validSavedAutomaticSwap(saved) {
				t.Fatal("reviewed Arbitrum USDT0 was rejected as exchange ledger USDT", side)
			}
			deposit := automaticSwapOriginalDeposit{ID: strings.Repeat("d", 64), SourceAccountID: arbitrum.ID, SourceAssetID: evm.ArbitrumUSDTAsset, SourceCoin: "USDT", Amount: "1"}
			if !a.validAutomaticOriginalDeposit(deposit) {
				t.Fatal("reviewed original USDT0 payment was rejected as ledger USDT")
			}
			deposit.Amount = "0.000000"
			if a.validAutomaticOriginalDeposit(deposit) {
				t.Fatal("zero-value original operation became a deposit")
			}
			deposit.Amount = "1"
			// The ledger alias applies only to the exact reviewed wallet ID
			// and contract. A symbol alone must not grant equivalence.
			for i := range a.networks {
				for j := range a.networks[i].Assets {
					if a.networks[i].Assets[j].ID == evm.ArbitrumUSDTAsset {
						a.networks[i].Assets[j].Contract = "0x" + strings.Repeat("1", 40)
					}
				}
			}
			if a.validSavedAutomaticSwap(saved) || a.validAutomaticOriginalDeposit(deposit) {
				t.Fatal("foreign-contract symbol acquired reviewed ledger equivalence")
			}
		})
	}
}

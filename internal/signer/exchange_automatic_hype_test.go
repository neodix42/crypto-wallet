package signer

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/core/types"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func TestAutomaticHYPERealSignerBindsChain999AndResumesOriginalStages(t *testing.T) {
	e, base, _ := newEngine(t, []model.Adapter{evm.New(), ton.New()})
	createImported(t, e, base, "mainnet")
	source, target := findAccount(t, e, "hyperevm-mainnet"), findAccount(t, e, "ton-mainnet")
	base.inputs = append(base.inputs, input(exchangeTestKey, exchangeTestSecret))
	if err := e.ConnectExchange("https://api.bybit.com"); err != nil {
		t.Fatal(err)
	}
	ui := &bybitSessionUI{testUI: base}
	e.UI = ui
	plan := evmPlan(source)
	var payload map[string]any
	if err := json.Unmarshal(plan.Payload, &payload); err != nil {
		t.Fatal(err)
	}
	payload["chainId"], payload["value"] = "999", "4000000000000000000"
	plan.Amount = "4000000000000000000"
	plan.Payload, _ = json.Marshal(payload)
	plan.ID = ""
	plan.ID = "evm:" + journal.Digest(plan)
	if err := e.PrepareBybitDeposit(plan); err != nil {
		t.Fatal(err)
	}
	policy := AutomaticSwapPolicy{DepositID: plan.ID, TargetAccountID: target.ID, TargetAssetID: "ton-mainnet:USDT", WithdrawalChain: "TON", WithdrawalChainType: "TON", WithdrawalContract: ton.USDTMaster, Symbol: "HYPEUSDT", Side: "Sell", Slippage: "0.5", MinimumReceive: "190", MaxWithdrawalFee: "0.1"}
	grant, err := e.BeginAutomaticSwap(policy)
	if err != nil {
		t.Fatal(err)
	}
	if summary := ui.summaries[len(ui.summaries)-1]; !strings.Contains(summary, "hyperevm-mainnet") || !strings.Contains(summary, "HYPEUSDT") || !strings.Contains(summary, target.Address) {
		t.Fatal("exact HYPE approval lost source or destination scope")
	}
	signed, err := e.SignAutomaticDeposit(grant.ID, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	var transaction types.Transaction
	if err = transaction.UnmarshalBinary(signed.Bytes); err != nil {
		t.Fatal("HYPE deposit did not produce actual EVM bytes", err)
	}
	sender, err := types.Sender(types.LatestSignerForChainID(big.NewInt(999)), &transaction)
	if err != nil || transaction.ChainId().Cmp(big.NewInt(999)) != 0 || transaction.Value().String() != plan.Amount || transaction.Nonce() != 7 || transaction.To() == nil || !strings.EqualFold(transaction.To().Hex(), plan.Recipient) || !strings.EqualFold(sender.Hex(), source.Address) {
		t.Fatal("real HYPE signature changed chain, signer, recipient, amount or nonce", err)
	}
	if _, err = e.SignAutomaticDeposit(grant.ID, plan.ID); err == nil {
		t.Fatal("native HYPE deposit signed twice")
	}
	if err = e.Update(plan.ID, "SUBMITTING", nil); err != nil {
		t.Fatal(err)
	}
	if err = e.Update(plan.ID, "CONFIRMED", &model.Receipt{Identity: signed.Identity, State: "CONFIRMED"}); err != nil {
		t.Fatal(err)
	}
	if err = e.AdvanceAutomaticSwap(grant.ID, 1, plan.ID, "4"); err != nil {
		t.Fatal(err)
	}
	for stage := 2; stage <= 5; stage++ {
		intent := ExchangeIntent{Kind: "transfer", AccountID: source.ID, AssetID: "hyperevm-mainnet:native", Fee: "0", FeeCoin: "HYPE"}
		switch stage {
		case 2:
			intent.Transfer = &bybit.TransferRequest{Coin: "HYPE", Amount: "4", FromAccountType: "FUND", ToAccountType: "UNIFIED"}
		case 3:
			intent.Kind, intent.LastPrice, intent.Fee, intent.FeeCoin = "swap", "50", "0.2", "USDT"
			intent.Order = &bybit.SpotOrder{Category: "spot", Symbol: "HYPEUSDT", Side: "Sell", OrderType: "Market", Qty: "4", MarketUnit: "baseCoin", IsLeverage: 0, SlippageToleranceType: "Percent", SlippageTolerance: "0.5"}
		case 4:
			intent.AccountID, intent.AssetID, intent.FeeCoin = target.ID, "ton-mainnet:USDT", "USDT"
			intent.Transfer = &bybit.TransferRequest{Coin: "USDT", Amount: "199.8", FromAccountType: "UNIFIED", ToAccountType: "FUND"}
		case 5:
			intent.Kind, intent.AccountID, intent.AssetID, intent.FeeCoin, intent.Fee = "withdraw", target.ID, "ton-mainnet:USDT", "USDT", "0.1"
			intent.ChainType, intent.ContractAddress = "TON", ton.USDTMaster
			intent.Withdrawal = &bybit.WithdrawalRequest{Coin: "USDT", Chain: "TON", Address: target.Address, Amount: "199.8", ForceChain: 1, AccountType: "FUND", FeeType: 1}
		}
		op, err := e.PrepareAutomaticExchange(grant.ID, stage, intent)
		if err != nil {
			t.Fatal(stage, err)
		}
		op, err = e.AuthorizeAutomaticExchange(grant.ID, stage, op.ID)
		if err != nil {
			t.Fatal(stage, err)
		}
		request := exchangeRequest(op)
		auth, err := e.ExchangeAuth(request)
		if err != nil {
			t.Fatal(stage, err)
		}
		assertExchangeHMAC(t, request, auth)
		if _, err = e.ExchangeAuth(request); err == nil {
			t.Fatal("HYPE stage POST authorization replayed", stage)
		}
		if stage == 3 {
			if err = e.UpdateExchange(op.ID, "UNKNOWN", ""); err != nil {
				t.Fatal(err)
			}
			e = automaticRestart(t, e, ui)
			if _, err = e.ResumeAutomaticSwap(grant.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = e.ExchangeAuth(exchangeRequest(op)); err == nil {
				t.Fatal("resume reissued original HYPE order signature")
			}
		}
		if err = e.UpdateExchange(op.ID, "CONFIRMED", "original-hype-remote-"+op.ID); err != nil {
			t.Fatal(stage, err)
		}
		value := "199.8"
		if stage == 2 {
			value = "4"
		}
		if err = e.AdvanceAutomaticSwap(grant.ID, stage, op.ID, value); err != nil {
			t.Fatal(stage, err)
		}
	}
	if e.automaticSwap != nil || ui.confirmCalls != 2 || ui.inputCalls != 1 || len(e.data.Exchange.Operations) != 4 || len(e.data.Operations) != 1 || !bytes.Equal(e.data.Operations[0].Signed.Bytes, signed.Bytes) || e.data.Exchange.AutomaticSwaps[0].NextStage != 6 {
		t.Fatal("HYPE execution lost original records, reused authority, or requested unexpected credentials")
	}
}

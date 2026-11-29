package signer

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func automaticSwapEngine(t *testing.T, endpoint string) (*Engine, *bybitSessionUI, model.Account, model.Plan, AutomaticSwapGrant) {
	t.Helper()
	e, original, account := exchangeEngine(t)
	if endpoint != "https://api.bybit.com" {
		original.inputs = append(original.inputs, input(exchangeTestKey, exchangeTestSecret))
		if err := e.ConnectExchange(endpoint); err != nil {
			t.Fatal(err)
		}
	}
	u := &bybitSessionUI{testUI: original}
	e.UI = u
	plan := bybitDepositMainnetPlan(account)
	plan.Payload = []byte(strings.Replace(string(plan.Payload), `"value":"123456789"`, `"value":"1000000000000000"`, 1))
	plan.Amount = "1000000000000000"
	plan.ID = ""
	plan.ID = "evm:" + journal.Digest(plan)
	if err := e.PrepareBybitDeposit(plan); err != nil {
		t.Fatal(err)
	}
	if endpoint == "https://api.bybit.ae" {
		original.inputs = append(original.inputs, input(publicUAEFields1...), input(publicUAEFields2...))
	}
	policy := AutomaticSwapPolicy{DepositID: plan.ID, TargetAccountID: account.ID, TargetAssetID: evm.USDTAsset, Symbol: "ETHUSDT", Side: "Sell", Slippage: "1", MaxWithdrawalFee: "1", MinimumReceive: "2"}
	grant, err := e.BeginAutomaticSwap(policy)
	if err != nil || grant.ID == "" || u.confirmCalls != 1 {
		t.Fatal("exact automatic workflow was not approved once", grant, err, u.confirmCalls)
	}
	return e, u, account, plan, grant
}

func automaticDepositConfirmed(t *testing.T, e *Engine, plan model.Plan, grant AutomaticSwapGrant) {
	t.Helper()
	signed, err := e.SignAutomaticDeposit(grant.ID, plan.ID)
	if err != nil || signed.Identity == "" {
		t.Fatal("approved automatic deposit did not sign", err)
	}
	if e.AdvanceAutomaticSwap(grant.ID, 1, plan.ID, "0.001") == nil {
		t.Fatal("unsigned network observation supplied confirmation")
	}
	if err := e.Update(plan.ID, "SUBMITTING", nil); err != nil {
		t.Fatal(err)
	}
	if err := e.Update(plan.ID, "CONFIRMED", &model.Receipt{Identity: signed.Identity, State: "CONFIRMED"}); err != nil {
		t.Fatal(err)
	}
	if err := e.AdvanceAutomaticSwap(grant.ID, 1, plan.ID, "0.001"); err != nil {
		t.Fatal("confirmed credited deposit could not advance", err)
	}
}

func automaticIntent(account model.Account, stage int) ExchangeIntent {
	intent := ExchangeIntent{Kind: "transfer", AccountID: account.ID, AssetID: "ethereum-mainnet:native", Fee: "0", FeeCoin: "ETH"}
	switch stage {
	case 2:
		intent.Transfer = &bybit.TransferRequest{Coin: "ETH", Amount: "0.001", FromAccountType: "FUND", ToAccountType: "UNIFIED"}
	case 3:
		intent = exchangeSwap(account)
		intent.Order.Qty = "0.001"
	case 4:
		intent.AssetID, intent.FeeCoin = evm.USDTAsset, "USDT"
		intent.Transfer = &bybit.TransferRequest{Coin: "USDT", Amount: "2.4", FromAccountType: "UNIFIED", ToAccountType: "FUND"}
	case 5:
		intent.Kind, intent.AssetID, intent.FeeCoin, intent.Fee = "withdraw", evm.USDTAsset, "USDT", "1"
		intent.ChainType, intent.ContractAddress = "Ethereum (ERC20)", evm.USDTContract
		intent.Withdrawal = &bybit.WithdrawalRequest{Coin: "USDT", Chain: "ETH", Address: account.Address, Amount: "2.4", ForceChain: 1, AccountType: "FUND", FeeType: 1}
	}
	return intent
}

func automaticRemoteConfirmed(t *testing.T, e *Engine, grant AutomaticSwapGrant, account model.Account, stage int) vault.ExchangeOperation {
	t.Helper()
	op, err := e.PrepareAutomaticExchange(grant.ID, stage, automaticIntent(account, stage))
	if err != nil {
		t.Fatal("exact automatic operation preparation", stage, err)
	}
	op, err = e.AuthorizeAutomaticExchange(grant.ID, stage, op.ID)
	if err != nil {
		t.Fatal("exact automatic operation authorization", stage, err)
	}
	if _, err = e.AuthorizeAutomaticExchange(grant.ID, stage, op.ID); err == nil {
		t.Fatal("automatic authorization replayed", stage)
	}
	request := exchangeRequest(op)
	if _, err = e.ExchangeAuth(request); err != nil {
		t.Fatal("automatic exact durable POST was not signed", stage, err)
	}
	if _, err = e.ExchangeAuth(request); err == nil {
		t.Fatal("automatic economic request replayed", stage)
	}
	if err = e.UpdateExchange(op.ID, "CONFIRMED", "public-remote-"+op.ID); err != nil {
		t.Fatal(err)
	}
	value := map[int]string{2: "0.001", 3: "2.4", 4: "2.4", 5: "2.4"}[stage]
	if err = e.AdvanceAutomaticSwap(grant.ID, stage, op.ID, value); err != nil {
		t.Fatal("confirmed automatic step did not advance", stage, err)
	}
	return op
}

func TestAutomaticSwapFiveStagesUseOneConsentAndKeepExactDurableIdentities(t *testing.T) {
	for _, endpoint := range []string{"https://api.bybit.com", "https://api.bybit.ae"} {
		t.Run(endpoint, func(t *testing.T) {
			e, ui, account, plan, grant := automaticSwapEngine(t, endpoint)
			inputs := ui.inputCalls
			for _, exact := range []string{plan.Recipient, plan.Amount, plan.MaxFee, plan.Nonce, account.Address, "ETHUSDT", evm.USDTAsset, "Minimum net trade output", "Maximum withdrawal fee", "five steps"} {
				if !strings.Contains(ui.summaries[len(ui.summaries)-1], exact) {
					t.Fatal("workflow consent omitted exact authority", exact)
				}
			}
			automaticDepositConfirmed(t, e, plan, grant)
			if _, err := e.SignAutomaticDeposit(grant.ID, plan.ID); err == nil {
				t.Fatal("automatic deposit signed twice")
			}
			for stage := 2; stage <= 5; stage++ {
				op := automaticRemoteConfirmed(t, e, grant, account, stage)
				stored, err := e.ExchangeOperation(op.ID)
				if err != nil || stored.State != "CONFIRMED" || stored.Payload != op.Payload || stored.ID != op.ID {
					t.Fatal("automatic workflow changed a submitted original", stage, err)
				}
				if stage == 5 && endpoint == "https://api.bybit.ae" {
					var withdrawal bybit.WithdrawalRequest
					_ = json.Unmarshal([]byte(op.Payload), &withdrawal)
					if withdrawal.Beneficiary == nil || withdrawal.Beneficiary.City != publicUAEFields1[2] {
						t.Fatal("automatic UAE withdrawal lost its preapproved private beneficiary")
					}
				}
			}
			if ui.confirmCalls != 1 || ui.inputCalls != inputs || e.automaticSwap != nil || e.automaticDepositSigning != nil || len(e.data.Exchange.Operations) != 4 {
				t.Fatal("automatic workflow prompted again or retained reusable authority", ui.confirmCalls, ui.inputCalls)
			}
		})
	}
}

func TestAutomaticSwapRejectsChangedScopeOrderBudgetAndUnprovedProgress(t *testing.T) {
	for _, mutation := range []string{"amount", "asset", "account", "side", "slippage", "direction", "stage", "credential", "endpoint", "address", "expires", "lock", "cancel"} {
		t.Run(mutation, func(t *testing.T) {
			e, _, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
			automaticDepositConfirmed(t, e, plan, grant)
			intent := automaticIntent(account, 2)
			op, err := e.PrepareAutomaticExchange(grant.ID, 2, intent)
			if err != nil {
				t.Fatal(err)
			}
			operation, _ := e.exchangeOperation(op.ID)
			stage := 2
			switch mutation {
			case "amount":
				operation.Payload = strings.Replace(operation.Payload, `"amount":"0.001"`, `"amount":"0.002"`, 1)
			case "asset":
				operation.AssetID = "ethereum-mainnet:USDT"
			case "account":
				operation.AccountID = "another-owned-same-coin"
			case "side":
				operation.Kind = "swap"
			case "slippage":
				e.automaticSwap.policy.Slippage = "0.5"
				stage = 3
			case "direction":
				operation.Payload = strings.Replace(strings.Replace(operation.Payload, `"fromAccountType":"FUND"`, `"fromAccountType":"UNIFIED"`, 1), `"toAccountType":"UNIFIED"`, `"toAccountType":"FUND"`, 1)
			case "stage":
				stage = 4
			case "credential":
				e.data.Exchange.Credentials.APIKey = []byte("CHANGED_PUBLIC_KEY")
			case "endpoint":
				e.data.Exchange.Credentials.Endpoint = "https://api.bybit.ae"
			case "address":
				for index := range e.data.Accounts {
					if e.data.Accounts[index].ID == account.ID {
						e.data.Accounts[index].Address = "0x1111111111111111111111111111111111111111"
					}
				}
			case "expires":
				e.automaticSwap.expires = time.Now().Unix() - 1
			case "lock":
				e.Lock()
			case "cancel":
				_ = e.CancelAutomaticSwap(grant.ID)
			}
			if e.data != nil {
				operation.Digest = vault.ExchangeDigest(*operation)
			}
			if _, err := e.AuthorizeAutomaticExchange(grant.ID, stage, op.ID); err == nil {
				t.Fatal("changed workflow scope acquired automatic authority", mutation)
			}
			if _, err := e.ExchangeAuth(exchangeRequest(op)); err == nil {
				t.Fatal("denied automatic workflow released a POST signature")
			}
		})
	}
}

func TestAutomaticSwapUnknownAndRevokedRequestsCannotAdvanceOrReleaseAnotherSignature(t *testing.T) {
	for _, failure := range []string{"unknown", "expiry-after-approval", "cancel-after-approval"} {
		t.Run(failure, func(t *testing.T) {
			e, _, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
			automaticDepositConfirmed(t, e, plan, grant)
			op, err := e.PrepareAutomaticExchange(grant.ID, 2, automaticIntent(account, 2))
			if err != nil {
				t.Fatal(err)
			}
			op, err = e.AuthorizeAutomaticExchange(grant.ID, 2, op.ID)
			if err != nil {
				t.Fatal(err)
			}
			if failure == "unknown" {
				if _, err := e.ExchangeAuth(exchangeRequest(op)); err != nil {
					t.Fatal(err)
				}
				if err := e.UpdateExchange(op.ID, "UNKNOWN", ""); err != nil {
					t.Fatal(err)
				}
				if e.AdvanceAutomaticSwap(grant.ID, 2, op.ID, "0.001") == nil {
					t.Fatal("unknown transfer supplied completed workflow progress")
				}
			} else if failure == "expiry-after-approval" {
				e.automaticSwap.expires = time.Now().Unix() - 1
			} else if err := e.CancelAutomaticSwap(grant.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := e.ExchangeAuth(exchangeRequest(op)); err == nil {
				t.Fatal("revoked or unknown automatic request released another signature")
			}
			if _, err := e.PrepareAutomaticExchange(grant.ID, 3, automaticIntent(account, 3)); err == nil {
				t.Fatal("unresolved workflow prepared a later economic step")
			}
		})
	}
}

func TestAutomaticSwapMinimumNetOutputAndWithdrawalFeeRemainBounds(t *testing.T) {
	e, _, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	automaticDepositConfirmed(t, e, plan, grant)
	automaticRemoteConfirmed(t, e, grant, account, 2)
	op, err := e.PrepareAutomaticExchange(grant.ID, 3, automaticIntent(account, 3))
	if err != nil {
		t.Fatal(err)
	}
	op, err = e.AuthorizeAutomaticExchange(grant.ID, 3, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.ExchangeAuth(exchangeRequest(op)); err != nil {
		t.Fatal(err)
	}
	if err := e.UpdateExchange(op.ID, "CONFIRMED", "verified-spot-order"); err != nil {
		t.Fatal(err)
	}
	if e.AdvanceAutomaticSwap(grant.ID, 3, op.ID, "1.9") == nil {
		t.Fatal("insufficient verified net output advanced the automatic workflow")
	}
	if err := e.AdvanceAutomaticSwap(grant.ID, 3, op.ID, "2.4"); err != nil {
		t.Fatal(err)
	}
	automaticRemoteConfirmed(t, e, grant, account, 4)
	intent := automaticIntent(account, 5)
	intent.Fee = "1.1"
	if _, err := e.PrepareAutomaticExchange(grant.ID, 5, intent); err == nil {
		t.Fatal("automatic withdrawal exceeded the consented fee ceiling")
	}
}

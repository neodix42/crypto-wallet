package signer

import (
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/chains/aptos"
	"localwallet/internal/chains/evm"
	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

// All credentials, keys and transactions here are public synthetic fixtures.
// Exercise the real deposit signer and durable exchange authorization path.
func automaticDestinationFixture(t *testing.T, side string) (*Engine, *bybitSessionUI, model.Account, model.Account, model.Plan, AutomaticSwapPolicy) {
	t.Helper()
	e, original, _ := newEngine(t, []model.Adapter{evm.New(), aptos.New(), ton.New()})
	createImported(t, e, original, "mainnet")
	source := findAccount(t, e, "ethereum-mainnet")
	target := findAccount(t, e, "aptos-mainnet")
	original.inputs = append(original.inputs, input(exchangeTestKey, exchangeTestSecret))
	if err := e.ConnectExchange("https://api.bybit.com"); err != nil {
		t.Fatal(err)
	}
	u := &bybitSessionUI{testUI: original}
	e.UI = u
	plan := bybitDepositMainnetPlan(source)
	policy := AutomaticSwapPolicy{TargetAccountID: target.ID, TargetAssetID: target.Network + ":native", WithdrawalChain: "APTOS", WithdrawalChainType: "Aptos", Symbol: "APTUSDT", Side: side, Slippage: "1", MaxWithdrawalFee: "0.1", MinimumReceive: "40"}
	if side == "Buy" {
		plan = customTokenPlan(source, model.ERC20Token{Network: source.Network, Asset: model.Asset{ID: evm.USDTAsset, Symbol: "USDT", Decimals: 6, Contract: evm.USDTContract}})
		var payload map[string]any
		_ = json.Unmarshal(plan.Payload, &payload)
		payload["chainId"] = "1"
		plan.Payload, _ = json.Marshal(payload)
	} else {
		target = findAccount(t, e, "ton-mainnet")
		plan.Payload = []byte(strings.Replace(string(plan.Payload), `"value":"123456789"`, `"value":"1000000000000000"`, 1))
		plan.Amount = "1000000000000000"
		policy.TargetAccountID, policy.TargetAssetID = target.ID, "ton-mainnet:USDT"
		policy.WithdrawalChain, policy.WithdrawalChainType, policy.WithdrawalContract = "TON", "TON", ton.USDTMaster
		policy.Symbol, policy.MinimumReceive = "ETHUSDT", "2"
	}
	plan.ID = ""
	plan.ID = "evm:" + journal.Digest(plan)
	policy.DepositID = plan.ID
	if err := e.PrepareBybitDeposit(plan); err != nil {
		t.Fatal(err)
	}
	return e, u, source, target, plan, policy
}

func automaticDestinationIntent(source, target model.Account, policy AutomaticSwapPolicy, stage int) ExchangeIntent {
	sourceAsset, sourceCoin, sourceAmount, outputAmount := evm.USDTAsset, "USDT", "123.456789", "49"
	base, quote, _ := bybit.SpotPair(policy.Symbol)
	if policy.Side == "Sell" {
		sourceAsset, sourceCoin, sourceAmount, outputAmount = source.Network+":native", "ETH", "0.001", "2.4"
	}
	intent := ExchangeIntent{Kind: "transfer", AccountID: source.ID, AssetID: sourceAsset, Fee: "0", FeeCoin: sourceCoin}
	switch stage {
	case 2:
		intent.Transfer = &bybit.TransferRequest{Coin: sourceCoin, Amount: sourceAmount, FromAccountType: "FUND", ToAccountType: "UNIFIED"}
	case 3:
		intent.Kind = "swap"
		intent.Order = &bybit.SpotOrder{Category: "spot", Symbol: policy.Symbol, Side: policy.Side, OrderType: "Market", Qty: sourceAmount, MarketUnit: "baseCoin", SlippageToleranceType: "Percent", SlippageTolerance: policy.Slippage}
		if policy.Side == "Buy" {
			intent.AccountID, intent.AssetID, intent.FeeCoin = target.ID, policy.TargetAssetID, base
			intent.Order.MarketUnit, intent.LastPrice, intent.Fee = "quoteCoin", "2.5", "0.01"
		} else {
			intent.LastPrice, intent.Fee, intent.FeeCoin = "2500", "0.001", "USDT"
		}
	case 4, 5:
		coin := base
		if policy.Side == "Sell" {
			coin = quote
		}
		intent.AccountID, intent.AssetID, intent.FeeCoin = target.ID, policy.TargetAssetID, coin
		if stage == 4 {
			intent.Transfer = &bybit.TransferRequest{Coin: coin, Amount: outputAmount, FromAccountType: "UNIFIED", ToAccountType: "FUND"}
		} else {
			intent.Kind, intent.Fee = "withdraw", "0.1"
			intent.ChainType, intent.ContractAddress = policy.WithdrawalChainType, policy.WithdrawalContract
			intent.Withdrawal = &bybit.WithdrawalRequest{Coin: coin, Chain: policy.WithdrawalChain, Address: target.Address, Amount: outputAmount, ForceChain: 1, AccountType: "FUND", FeeType: 1}
		}
	}
	return intent
}

func automaticDestinationDeposit(t *testing.T, e *Engine, plan model.Plan, policy AutomaticSwapPolicy, grant AutomaticSwapGrant) {
	t.Helper()
	signed, err := e.SignAutomaticDeposit(grant.ID, plan.ID)
	if err != nil || signed.Identity == "" {
		t.Fatal("cross-network deposit did not use its exact approved source", err)
	}
	if err = e.Update(plan.ID, "SUBMITTING", nil); err != nil {
		t.Fatal(err)
	}
	if err = e.Update(plan.ID, "CONFIRMED", &model.Receipt{Identity: signed.Identity, State: "CONFIRMED"}); err != nil {
		t.Fatal(err)
	}
	credited := "123.456789"
	if policy.Side == "Sell" {
		credited = "0.001"
	}
	if err = e.AdvanceAutomaticSwap(grant.ID, 1, plan.ID, credited); err != nil {
		t.Fatal(err)
	}
}

func automaticDestinationRemote(t *testing.T, e *Engine, source, target model.Account, policy AutomaticSwapPolicy, grant AutomaticSwapGrant, stage int) vault.ExchangeOperation {
	t.Helper()
	intent := automaticDestinationIntent(source, target, policy, stage)
	op, err := e.PrepareAutomaticExchange(grant.ID, stage, intent)
	if err != nil {
		t.Fatal("selected destination step preparation", stage, err)
	}
	op, err = e.AuthorizeAutomaticExchange(grant.ID, stage, op.ID)
	if err != nil {
		t.Fatal("selected destination step authorization", stage, err)
	}
	request := exchangeRequest(op)
	auth, err := e.ExchangeAuth(request)
	if err != nil {
		t.Fatal(err)
	}
	assertExchangeHMAC(t, request, auth)
	if _, err = e.ExchangeAuth(request); err == nil {
		t.Fatal("selected destination request replayed")
	}
	if err = e.UpdateExchange(op.ID, "CONFIRMED", "public-selected-destination-"+op.ID); err != nil {
		t.Fatal(err)
	}
	value := "49"
	if policy.Side == "Sell" {
		value = "2.4"
	}
	if stage == 2 {
		value = intent.Transfer.Amount
	}
	if err = e.AdvanceAutomaticSwap(grant.ID, stage, op.ID, value); err != nil {
		t.Fatal(err)
	}
	return op
}

func TestAutomaticSwapSelectedCrossNetworkDestinationUsesOneConsent(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			e, ui, source, target, plan, policy := automaticDestinationFixture(t, side)
			grant, err := e.BeginAutomaticSwap(policy)
			if err != nil {
				t.Fatal("owned cross-network destination was refused", err)
			}
			for _, exact := range []string{source.ID, source.Address, source.Network, target.ID, target.Address, target.Network, policy.TargetAssetID, policy.WithdrawalChain, policy.WithdrawalChainType, "Selected withdrawal wallet", "Withdrawal address"} {
				if !strings.Contains(ui.summaries[len(ui.summaries)-1], exact) {
					t.Fatal("consent omitted selected source or destination", exact)
				}
			}
			automaticDestinationDeposit(t, e, plan, policy, grant)
			for stage := 2; stage <= 5; stage++ {
				op := automaticDestinationRemote(t, e, source, target, policy, grant, stage)
				want := target.ID
				if stage == 2 || stage == 3 && side == "Sell" {
					want = source.ID
				}
				if op.AccountID != want {
					t.Fatal("step used another wallet's asset policy", stage, op.AccountID, want)
				}
				stored, err := e.ExchangeOperation(op.ID)
				if err != nil || stored.Payload != op.Payload || stored.Digest != op.Digest || stored.State != "CONFIRMED" {
					t.Fatal("selected destination changed the durable original", stage, err)
				}
			}
			if ui.confirmCalls != 1 || ui.inputCalls != 0 || e.automaticSwap != nil {
				t.Fatal("cross-network workflow retained authority or prompted again")
			}
		})
	}
}

func TestAutomaticBuyQNTBindsEthereumWithdrawalThroughAllSignerStages(t *testing.T) {
	e, ui, source, _, plan, policy := automaticDestinationFixture(t, "Buy")
	policy.Symbol, policy.TargetAccountID, policy.TargetAssetID = "QNTUSDT", source.ID, evm.QNTAsset
	if _, err := e.BeginAutomaticSwap(policy); err == nil {
		t.Fatal("wrong QNT withdrawal network approved")
	}
	policy.WithdrawalChain, policy.WithdrawalChainType, policy.WithdrawalContract = "", "", ""
	if _, err := e.BeginAutomaticSwap(policy); err == nil || ui.confirmCalls != 0 {
		t.Fatal("missing QNT route reached consent")
	}
	policy.WithdrawalChain, policy.WithdrawalChainType, policy.WithdrawalContract = "ETH", "Ethereum (ERC20)", evm.QNTContract
	grant, err := e.BeginAutomaticSwap(policy)
	if err != nil {
		t.Fatal("pinned QNT automatic buy refused", err)
	}
	automaticDestinationDeposit(t, e, plan, policy, grant)
	for stage := 2; stage <= 5; stage++ {
		op := automaticDestinationRemote(t, e, source, source, policy, grant, stage)
		if stage > 2 && op.AssetID != evm.QNTAsset {
			t.Fatal("automatic stage did not bind the canonical QNT asset", stage, op)
		}
		if stage == 5 {
			var withdrawal bybit.WithdrawalRequest
			if json.Unmarshal([]byte(op.Payload), &withdrawal) != nil || op.ContractAddress != evm.QNTContract || withdrawal.Chain != "ETH" || withdrawal.Address != source.Address || withdrawal.Tag != "" || withdrawal.AccountType != "FUND" {
				t.Fatal("automatic withdrawal did not bind exact Ethereum QNT and Funding", op)
			}
		}
	}
	if ui.confirmCalls != 1 || ui.inputCalls != 0 || e.automaticSwap != nil {
		t.Fatal("automatic QNT swap did not use a single bounded approval")
	}
}

func TestAutomaticSwapSelectedDestinationRejectsInvalidRouteOrOwnershipBeforeConsent(t *testing.T) {
	for _, mutation := range []string{"foreign-group", "hidden", "unknown-wallet", "foreign-asset", "missing-route", "wrong-network", "wrong-contract"} {
		t.Run(mutation, func(t *testing.T) {
			e, ui, _, target, _, policy := automaticDestinationFixture(t, "Buy")
			switch mutation {
			case "foreign-group", "hidden":
				for index := range e.data.Accounts {
					if e.data.Accounts[index].ID == target.ID {
						if mutation == "foreign-group" {
							e.data.Accounts[index].ImportedGroup++
						} else {
							e.data.Accounts[index].Hidden = true
						}
					}
				}
			case "unknown-wallet":
				policy.TargetAccountID = "unowned-public-wallet"
			case "foreign-asset":
				policy.TargetAssetID = "ton-mainnet:USDT"
			case "missing-route":
				policy.WithdrawalChain, policy.WithdrawalChainType = "", ""
			case "wrong-network":
				policy.WithdrawalChainType = "Ethereum (ERC20)"
			case "wrong-contract":
				policy.WithdrawalContract = evm.USDTContract
			}
			if _, err := e.BeginAutomaticSwap(policy); err == nil || ui.confirmCalls != 0 || e.automaticSwap != nil {
				t.Fatal("unowned or unsupported withdrawal route reached consent", mutation, err)
			}
		})
	}
}

func TestAutomaticSwapSelectedDestinationDescriptorCannotChangeAfterConsent(t *testing.T) {
	for _, mutation := range []string{"address", "network", "group", "hidden", "public-key", "profile", "parameters"} {
		t.Run(mutation, func(t *testing.T) {
			e, _, _, target, plan, policy := automaticDestinationFixture(t, "Buy")
			grant, err := e.BeginAutomaticSwap(policy)
			if err != nil {
				t.Fatal(err)
			}
			for index := range e.data.Accounts {
				if e.data.Accounts[index].ID == target.ID {
					switch mutation {
					case "address":
						e.data.Accounts[index].Address = "0x" + strings.Repeat("1", 64)
					case "network":
						e.data.Accounts[index].Network = "ton-mainnet"
					case "group":
						e.data.Accounts[index].Index++
					case "hidden":
						e.data.Accounts[index].Hidden = true
					case "public-key":
						e.data.Accounts[index].PublicKey = "another-public-key"
					case "profile":
						e.data.Accounts[index].Profile = "another-profile"
					case "parameters":
						e.data.Accounts[index].Parameters = []byte(`{"changed":true}`)
					}
				}
			}
			if _, err := e.SignAutomaticDeposit(grant.ID, plan.ID); err == nil {
				t.Fatal("changed withdrawal wallet released the deposit signature", mutation)
			}
		})
	}
}

func TestAutomaticSwapSelectedDestinationKeepsStageAndPreparedOriginalBinding(t *testing.T) {
	for _, mutation := range []string{"borrow-prepared", "wrong-transfer-wallet", "wrong-buy-wallet", "wrong-return-wallet", "recipient", "chain", "chain-type", "contract", "cancel-after-approval"} {
		t.Run(mutation, func(t *testing.T) {
			e, _, source, target, plan, policy := automaticDestinationFixture(t, "Buy")
			grant, err := e.BeginAutomaticSwap(policy)
			if err != nil {
				t.Fatal(err)
			}
			automaticDestinationDeposit(t, e, plan, policy, grant)
			stage := 2
			if mutation == "borrow-prepared" {
				op, err := e.PrepareExchangeCurrentFunds(automaticDestinationIntent(source, target, policy, stage))
				if err != nil {
					t.Fatal(err)
				}
				if _, err = e.AuthorizeAutomaticExchange(grant.ID, stage, op.ID); err == nil {
					t.Fatal("automatic grant borrowed another prepared original")
				}
				if _, err = e.ExchangeAuth(exchangeRequest(op)); err == nil {
					t.Fatal("borrowed original released an exchange signature")
				}
				return
			}
			if mutation == "wrong-buy-wallet" {
				stage = 3
			} else if mutation == "wrong-return-wallet" {
				stage = 4
			} else if mutation != "wrong-transfer-wallet" {
				stage = 5
			}
			for before := 2; before < stage; before++ {
				automaticDestinationRemote(t, e, source, target, policy, grant, before)
			}
			intent := automaticDestinationIntent(source, target, policy, stage)
			switch mutation {
			case "wrong-transfer-wallet":
				intent.AccountID, intent.AssetID = target.ID, policy.TargetAssetID
			case "wrong-buy-wallet", "wrong-return-wallet":
				intent.AccountID, intent.AssetID = source.ID, evm.USDTAsset
			case "recipient":
				intent.Withdrawal.Address = "0x" + strings.Repeat("1", 64)
			case "chain":
				intent.Withdrawal.Chain = "unselected-chain"
			case "chain-type":
				intent.ChainType = "APTOS" // Also a valid Aptos label, but not the approved exact metadata.
			case "contract":
				intent.ContractAddress = evm.USDTContract
			}
			op, err := e.PrepareAutomaticExchange(grant.ID, stage, intent)
			if mutation != "cancel-after-approval" {
				if err == nil {
					t.Fatal("changed stage or selected withdrawal route prepared", mutation)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			op, err = e.AuthorizeAutomaticExchange(grant.ID, stage, op.ID)
			if err != nil {
				t.Fatal(err)
			}
			if err = e.CancelAutomaticSwap(grant.ID); err != nil {
				t.Fatal(err)
			}
			if _, err = e.ExchangeAuth(exchangeRequest(op)); err == nil {
				t.Fatal("revoked selected withdrawal released a signature")
			}
		})
	}
}

package signer

import (
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/vault"
)

// All plans, credentials, signatures and encrypted vaults are isolated public
// fixtures. Exercise the actual signer, not a synthetic authorization backend.
func TestAutomaticSwapTighterSlippageKeepsOriginalApprovalPayloadAndResume(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		t.Run(side, func(t *testing.T) {
			e, ui, source, target, plan, policy := automaticDestinationFixture(t, side)
			policy.Slippage = "0.50"
			grant, err := e.BeginAutomaticSwap(policy)
			if err != nil {
				t.Fatal(err)
			}
			automaticDestinationDeposit(t, e, plan, policy, grant)
			automaticDestinationRemote(t, e, source, target, policy, grant, 2)
			intent := automaticDestinationIntent(source, target, policy, 3)
			intent.Order.SlippageTolerance = "0.47"
			if side == "Buy" {
				// The reported APT estimate's full 36-place fee is valid metadata.
				intent.Fee = "0.026616981634282672344956081980303434"
			}
			prepared, err := e.PrepareAutomaticExchange(grant.ID, 3, intent)
			if err != nil {
				t.Fatal("tighter order within the approved maximum was refused", err)
			}
			if e.automaticSwap.policy != policy || e.data.Exchange.AutomaticSwaps[0].Policy != policy {
				t.Fatal("preparing a tighter order changed the approved workflow policy")
			}
			// Caller-owned copies cannot edit the original prepared payload, even
			// to another otherwise permitted tighter value before authorization.
			changed := prepared
			var order bybit.SpotOrder
			if json.Unmarshal([]byte(changed.Payload), &order) != nil || order.SlippageTolerance != "0.47" {
				t.Fatal("prepared payload lost its actual execution tolerance")
			}
			order.SlippageTolerance = "0.46"
			payload, _ := json.Marshal(order)
			changed.Payload = string(payload)
			changed.Digest = vault.ExchangeDigest(changed)
			authorized, err := e.AuthorizeAutomaticExchange(grant.ID, 3, changed.ID)
			if err != nil || authorized.Payload != prepared.Payload || authorized.Digest != prepared.Digest {
				t.Fatal("authorization replaced the original prepared order", err)
			}
			if _, err = e.ExchangeAuth(exchangeRequest(changed)); err == nil {
				t.Fatal("a changed tighter payload acquired the original's POST authority")
			}
			request := exchangeRequest(authorized)
			auth, err := e.ExchangeAuth(request)
			if err != nil {
				t.Fatal("exact tighter original could not be signed", err)
			}
			assertExchangeHMAC(t, request, auth)
			if _, err = e.ExchangeAuth(request); err == nil {
				t.Fatal("tighter exact POST replayed")
			}
			if err = e.UpdateExchange(prepared.ID, "UNKNOWN", ""); err != nil {
				t.Fatal(err)
			}
			fresh := automaticRestart(t, e, ui)
			saved, err := fresh.SavedAutomaticSwaps()
			stored, lookupErr := fresh.ExchangeOperation(prepared.ID)
			if err != nil || lookupErr != nil || len(saved) != 1 || saved[0].Policy != policy || saved[0].StageIDs[2] != prepared.ID || stored.Payload != prepared.Payload || stored.Digest != prepared.Digest {
				t.Fatal("restart altered the approved maximum or submitted tighter original", err, lookupErr)
			}
			resumed, err := fresh.ResumeAutomaticSwap(grant.ID)
			if err != nil || resumed.ID != grant.ID || fresh.automaticSwap.policy != policy {
				t.Fatal("fresh consent could not resume the exact tighter original", err)
			}
			if !strings.Contains(ui.summaries[len(ui.summaries)-1], "Maximum slippage: 0.50%") {
				t.Fatal("resume consent silently replaced the approved maximum")
			}
			for _, candidate := range []vault.ExchangeOperation{prepared, changed} {
				if _, err = fresh.ExchangeAuth(exchangeRequest(candidate)); err == nil {
					t.Fatal("resume replayed or replaced a submitted tighter POST")
				}
			}
			if _, err = fresh.PrepareAutomaticExchange(grant.ID, 3, intent); err == nil {
				t.Fatal("resume prepared a duplicate instead of reconciling the original")
			}
			if err = fresh.UpdateExchange(prepared.ID, "CONFIRMED", "public-tighter-original"); err != nil {
				t.Fatal(err)
			}
			output := "49"
			if side == "Sell" {
				output = "2.4"
			}
			if err = fresh.AdvanceAutomaticSwap(grant.ID, 3, prepared.ID, output); err != nil {
				t.Fatal("confirmed tighter original could not advance", err)
			}
			for stage := 4; stage <= 5; stage++ {
				automaticDestinationRemote(t, fresh, source, target, policy, resumed, stage)
			}
			stored, err = fresh.ExchangeOperation(prepared.ID)
			if err != nil || stored.Payload != prepared.Payload || stored.Digest != prepared.Digest || len(fresh.data.Exchange.Operations) != 4 || len(fresh.data.Operations) != 1 || fresh.data.Exchange.AutomaticSwaps[0].Policy != policy || fresh.automaticSwap != nil || ui.confirmCalls != 2 {
				t.Fatal("completed resumed workflow changed originals, duplicated spending or retained authority", err)
			}
		})
	}
}

func TestAutomaticSwapTighterSlippageCannotWidenOrChangeApprovedScope(t *testing.T) {
	for _, side := range []string{"Buy", "Sell"} {
		for _, mutation := range []string{"wider", "zero", "invalid", "extra-precision", "side", "amount", "pair", "account"} {
			t.Run(side+"/"+mutation, func(t *testing.T) {
				e, ui, source, target, plan, policy := automaticDestinationFixture(t, side)
				policy.Slippage = "0.50"
				grant, err := e.BeginAutomaticSwap(policy)
				if err != nil {
					t.Fatal(err)
				}
				automaticDestinationDeposit(t, e, plan, policy, grant)
				automaticDestinationRemote(t, e, source, target, policy, grant, 2)
				intent := automaticDestinationIntent(source, target, policy, 3)
				intent.Order.SlippageTolerance = "0.47"
				switch mutation {
				case "wider":
					intent.Order.SlippageTolerance = "0.51"
				case "zero":
					intent.Order.SlippageTolerance = "0"
				case "invalid":
					intent.Order.SlippageTolerance = "NaN"
				case "extra-precision":
					intent.Order.SlippageTolerance = "0.471"
				case "side":
					intent.Order.Side, intent.Order.MarketUnit = "Sell", "baseCoin"
					intent.FeeCoin = "USDT"
					if side == "Sell" {
						intent.Order.Side, intent.Order.MarketUnit, intent.FeeCoin = "Buy", "quoteCoin", "ETH"
					}
				case "amount":
					intent.Order.Qty = "123.456790"
					if side == "Sell" {
						intent.Order.Qty = "0.001001"
					}
				case "pair":
					intent.Order.Symbol = strings.TrimSuffix(intent.Order.Symbol, "USDT") + "USDC"
					if side == "Sell" {
						intent.FeeCoin = "USDC"
					}
				case "account":
					intent.AccountID = source.ID
					if side == "Sell" {
						intent.AccountID = target.ID
					}
				}
				if _, err = e.PrepareAutomaticExchange(grant.ID, 3, intent); err == nil {
					t.Fatal("changed scope acquired tighter-order authority", mutation)
				}
				for _, operation := range e.data.Exchange.Operations {
					if operation.Kind == "swap" {
						if _, err = e.ExchangeAuth(exchangeRequest(operation)); err == nil {
							t.Fatal("refused tighter-order mutation released a POST signature")
						}
					}
				}
				if ui.confirmCalls != 1 || ui.inputCalls != 0 || e.data.Exchange.AutomaticSwaps[0].Policy != policy {
					t.Fatal("refused tighter order changed consent or the approved policy")
				}
			})
		}
	}
}

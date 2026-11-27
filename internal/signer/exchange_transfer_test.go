package signer

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/vault"
)

func TestBybitOwnTransfersUseSessionWithoutDialogsKeepOneUseAndRestart(t *testing.T) {
	for _, kind := range []string{"transfer", "return"} {
		for _, currentFunds := range []bool{false, true} {
			name := kind + "/legacy"
			if currentFunds {
				name = kind + "/current"
			}
			t.Run(name, func(t *testing.T) {
				e, original, account := currentFundsGRAMEngine(t)
				u := &bybitSessionUI{testUI: original}
				e.UI = u
				original.approve = false
				intent := currentFundsGRAMIntent(account, kind)
				var operation vault.ExchangeOperation
				var err error
				if currentFunds {
					operation, err = e.PrepareExchangeCurrentFunds(intent)
				} else {
					operation, err = e.PrepareExchange(intent)
				}
				if err != nil {
					t.Fatal(err)
				}
				originalOperation := operation
				if _, err = e.ExchangeAuth(exchangeRequest(operation)); err == nil {
					t.Fatal("unsigned preparation authorized a transfer")
				}
				operation, err = e.AuthorizeExchange(operation.ID)
				if err != nil || operation.State != "AUTHORIZED" || operation.ID != originalOperation.ID || operation.Digest != originalOperation.Digest || operation.Payload != originalOperation.Payload || u.confirmCalls != 0 || u.inputCalls != 0 {
					t.Fatal("own-account transfer prompted or changed immutable authority", err)
				}
				var request bybit.TransferRequest
				if json.Unmarshal([]byte(operation.Payload), &request) != nil || request.TransferID != exchangeUUID(operation.ID) || request.Coin != intent.Transfer.Coin || request.Amount != intent.Transfer.Amount || request.FromAccountType != intent.Transfer.FromAccountType || request.ToAccountType != intent.Transfer.ToAccountType {
					t.Fatal("session authorization changed exact transfer direction, coin, amount or identity")
				}
				wrong := exchangeRequest(operation)
				wrong.Payload = strings.Replace(wrong.Payload, `"coin":"GRAM"`, `"coin":"USDT"`, 1)
				if auth, err := e.ExchangeAuth(wrong); err == nil || auth.Signature != "" {
					t.Fatal("a different coin reused transfer authority")
				}
				authRequest := exchangeRequest(operation)
				auth, err := e.ExchangeAuth(authRequest)
				if err != nil {
					t.Fatal(err)
				}
				assertExchangeHMAC(t, authRequest, auth)
				stored, err := e.ExchangeOperation(operation.ID)
				if err != nil || stored.State != "SUBMITTING" || stored.Payload != operation.Payload || stored.Digest != operation.Digest {
					t.Fatal("transfer signature escaped before exact durable submission", err)
				}
				if _, err = e.ExchangeAuth(authRequest); err == nil {
					t.Fatal("session transfer signature replayed")
				}
				if err = e.UpdateExchange(operation.ID, "UNKNOWN", ""); err != nil {
					t.Fatal(err)
				}
				stored, _ = e.ExchangeOperation(operation.ID)
				e.Lock()
				original.inputs = append(original.inputs, input(syntheticPassword))
				if err = e.Unlock(); err != nil {
					t.Fatal(err)
				}
				restored, err := e.ExchangeOperation(operation.ID)
				if err != nil || !reflect.DeepEqual(restored, stored) {
					t.Fatal("restart changed the original uncertain transfer", err)
				}
				if _, err = e.AuthorizeExchange(operation.ID); err == nil {
					t.Fatal("uncertain original transfer acquired another session grant")
				}
				if _, err = e.ExchangeAuth(authRequest); err == nil {
					t.Fatal("restart replayed the original transfer")
				}
			})
		}
	}
}

func TestBybitOwnTransferAuthorizationRejectsClosedOrChangedStateWithoutDialogs(t *testing.T) {
	for _, scenario := range []string{"locked", "recovery", "expired", "digest", "credential", "provider", "persist"} {
		t.Run(scenario, func(t *testing.T) {
			e, original, account := currentFundsGRAMEngine(t)
			operation, err := e.PrepareExchangeCurrentFunds(currentFundsGRAMIntent(account, "transfer"))
			if err != nil {
				t.Fatal(err)
			}
			u := &bybitSessionUI{testUI: original}
			e.UI = u
			switch scenario {
			case "locked":
				e.Lock()
			case "recovery":
				e.data.RecoveryConfirmed = false
			case "expired":
				e.data.Exchange.Operations[0].ExpiresAt = time.Now().Unix()
				e.data.Exchange.Operations[0].Digest = vault.ExchangeDigest(e.data.Exchange.Operations[0])
			case "digest":
				e.data.Exchange.Operations[0].Payload = strings.Replace(operation.Payload, "0.5", "0.6", 1)
			case "credential":
				e.data.Exchange.Credentials.APIKey = []byte("CHANGED_PUBLIC_TRANSFER_KEY")
			case "provider":
				e.data.Exchange.SelectedProvider = "binance"
			case "persist":
				e.parameters = vault.Parameters{}
			}
			if authorized, err := e.AuthorizeExchange(operation.ID); err == nil || authorized.ID != "" || u.confirmCalls != 0 || u.inputCalls != 0 {
				t.Fatal("closed or changed transfer state authorized or prompted", scenario, err)
			}
			if auth, err := e.ExchangeAuth(exchangeRequest(operation)); err == nil || auth.Signature != "" {
				t.Fatal("failed session transfer released authentication", scenario)
			}
		})
	}
}

func TestOwnTransferPolicyDoesNotRemoveOtherProviderOrActionConfirmation(t *testing.T) {
	for _, kind := range []string{"swap", "withdraw"} {
		t.Run("bybit/"+kind, func(t *testing.T) {
			e, original, account := currentFundsGRAMEngine(t)
			u := &bybitSessionUI{testUI: original}
			e.UI = u
			operation, err := e.PrepareExchangeCurrentFunds(currentFundsGRAMIntent(account, kind))
			if err != nil {
				t.Fatal(err)
			}
			original.approve = false
			if _, err = e.AuthorizeExchange(operation.ID); err == nil || u.confirmCalls != 1 || u.inputCalls != 0 {
				t.Fatal("transfer policy removed another action's exact confirmation", kind, err)
			}
		})
	}
	t.Run("binance/transfer", func(t *testing.T) {
		e, original, account := nativeExchangeEngine(t, "binance")
		u := &bybitSessionUI{testUI: original}
		e.UI = u
		operation, err := e.PrepareExchange(ExchangeIntent{Kind: "transfer", AccountID: account, AssetID: "ethereum-mainnet:native", Transfer: &bybit.TransferRequest{Coin: "ETH", Amount: "0.1", FromAccountType: "FUND", ToAccountType: "UNIFIED"}})
		if err != nil {
			t.Fatal(err)
		}
		original.approve = false
		if _, err = e.AuthorizeExchange(operation.ID); err == nil || u.confirmCalls != 1 {
			t.Fatal("Bybit own-transfer policy removed Binance confirmation", err)
		}
	})
}

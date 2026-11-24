package signer

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func TestExchangeSelectionRefusalsExposeExactSafeStateWithoutMutatingStorage(t *testing.T) {
	for _, scenario := range []struct{ state, code string }{
		{"locked", "WALLET_LOCKED"}, {"recovery", "EXCHANGE_RECOVERY_REQUIRED"},
		{"testnet", "EXCHANGE_MAINNET_REQUIRED"}, {"invalid", "INVALID_ARGUMENT"},
		{"storage", "STORAGE_UNAVAILABLE"},
	} {
		t.Run(scenario.state, func(t *testing.T) {
			e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
			environment := "mainnet"
			if scenario.state == "testnet" {
				environment = "testnet"
			}
			createImported(t, e, ui, environment)
			before, err := e.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			provider := "binance"
			switch scenario.state {
			case "locked":
				e.Lock()
			case "recovery":
				e.data.RecoveryConfirmed = false
			case "invalid":
				provider = "unreviewed"
			case "storage":
				e.persistFailed = true
			}
			prompts := len(ui.summaries)
			err = e.SelectExchange(provider)
			if ipc.PublicErrorCode(err) != scenario.code || len(ui.summaries) != prompts {
				t.Fatal("selection lost its exact refusal reason or requested authorization", err)
			}
			after, err := e.Files.Read("vault.lwv")
			if err != nil || !bytes.Equal(before, after) || e.data != nil && e.data.Exchange != nil {
				t.Fatal("refused selection mutated encrypted state")
			}
		})
	}
}

func TestExpiredUnsignedExchangeAuthorizationDoesNotBlockProviderSelection(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	operation, err := e.PrepareExchange(exchangeSwap(account))
	if err != nil {
		t.Fatal(err)
	}
	operation = authorizeExchange(t, e, ui, operation)
	operation = ageSelectionAuthorization(t, e, operation.ID)
	if auth, err := e.ExchangeAuth(exchangeRequest(operation)); err == nil || auth.Signature != "" {
		t.Fatal("expired authorization retained a POST signature capability")
	}
	if err := e.SelectExchange("binance"); err != nil {
		t.Fatal("expired unsigned request blocked an otherwise valid provider selection", err)
	}
	want := operation
	want.State = "CANCELLED"
	if got := e.data.Exchange.Operations[0]; got != want || e.data.Exchange.Selected() != "binance" || len(e.exchangeAuthorizations) != 0 {
		t.Fatal("selection lost the original unsigned request or retained authorization")
	}
	e.Lock()
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := e.Unlock(); err != nil || e.data.Exchange.Selected() != "binance" || e.data.Exchange.Operations[0] != want {
		t.Fatal("expired authorization cleanup or selection was not durable", err)
	}
	if err := e.SelectExchange("bybit"); err != nil {
		t.Fatal(err)
	}
	if auth, err := e.ExchangeAuth(exchangeRequest(operation)); err == nil || auth.Signature != "" {
		t.Fatal("returning to the old provider revived expired consent")
	}
}

func TestExpiredNativeExchangeAuthorizationsCanSelectAnotherProvider(t *testing.T) {
	for _, provider := range []string{"binance", "kucoin"} {
		t.Run(provider, func(t *testing.T) {
			e, ui, account := nativeExchangeEngine(t, provider)
			intent := nativeExchangeSwap(account)
			destination := "kucoin"
			if provider == "kucoin" {
				owned := findAccount(t, e, "ethereum-mainnet")
				intent = ExchangeIntent{Kind: "withdraw", AccountID: account, AssetID: "ethereum-mainnet:native", Fee: "0.01", FeeCoin: "ETH", ChainType: "Ethereum", Withdrawal: &bybit.WithdrawalRequest{Coin: "ETH", Chain: "eth", Address: owned.Address, Amount: "1", ForceChain: 1, AccountType: "FUND", FeeType: 0, FeeMode: "kucoin-external"}}
				destination = "bybit"
			}
			operation, err := e.PrepareExchange(intent)
			if err != nil {
				t.Fatal(err)
			}
			operation = authorizeExchange(t, e, ui, operation)
			old := ageSelectionAuthorization(t, e, operation.ID)
			request, err := exchangeOperationRequest(old, time.Now().UnixMilli())
			if err != nil {
				t.Fatal(err)
			}
			if auth, err := e.ExchangeAuth(request); err == nil || auth.Signature != "" {
				t.Fatal("expired native authorization could release a write signature")
			}
			credentials, _ := json.Marshal(e.data.Exchange.ProviderCredentials)
			if err := e.SelectExchange(destination); err != nil {
				t.Fatal("expired native authorization blocked provider selection", err)
			}
			old.State = "CANCELLED"
			stored := e.data.Exchange.Operations[0]
			after, _ := json.Marshal(e.data.Exchange.ProviderCredentials)
			if stored != old || !bytes.Equal(credentials, after) || len(e.exchangeAuthorizations) != 0 {
				t.Fatal("selection rewrote immutable native history, credentials or retained a grant")
			}
		})
	}
}

func ageSelectionAuthorization(t *testing.T, e *Engine, id string) vault.ExchangeOperation {
	t.Helper()
	old, err := e.exchangeOperation(id)
	if err != nil {
		t.Fatal(err)
	}
	// Age the fixture without waiting for the production five-minute expiry.
	// Keep the immutable digest and in-memory grant internally consistent.
	now := time.Now().Unix()
	old.CreatedAt, old.ExpiresAt = now-301, now-1
	old.Digest = vault.ExchangeDigest(*old)
	e.exchangeAuthorizations[old.ID] = old.Digest
	if err := e.persist(); err != nil {
		t.Fatal(err)
	}
	return *old
}

func TestExchangeSelectionPreflightsAllRecordsBeforeExpiringAnyAuthorization(t *testing.T) {
	for _, state := range []string{"AUTHORIZED", "SUBMITTING", "PENDING", "UNKNOWN", "remote-id", "invalid-digest"} {
		for _, first := range []bool{true, false} {
			t.Run(state+"/expired-first="+strconv.FormatBool(first), func(t *testing.T) {
				e, ui, account := exchangeEngine(t)
				operation, err := e.PrepareExchange(exchangeSwap(account))
				if err != nil {
					t.Fatal(err)
				}
				operation = authorizeExchange(t, e, ui, operation)
				expired := ageSelectionAuthorization(t, e, operation.ID)
				blocking := expired
				blocking.ID = strings.Repeat("c", 32)
				blocking.Payload = strings.Replace(blocking.Payload, expired.ID, blocking.ID, 1)
				blocking.State = state
				if state == "AUTHORIZED" {
					blocking.CreatedAt, blocking.ExpiresAt = time.Now().Unix(), time.Now().Add(time.Minute).Unix()
				} else if state == "remote-id" {
					blocking.State, blocking.ExternalID = "AUTHORIZED", "original-remote-identity"
				} else if state == "invalid-digest" {
					blocking.State = "AUTHORIZED"
				}
				blocking.Digest = vault.ExchangeDigest(blocking)
				if state == "invalid-digest" {
					blocking.Digest = strings.Repeat("0", 64)
				}
				e.data.Exchange.Operations = []vault.ExchangeOperation{expired, blocking}
				if !first {
					e.data.Exchange.Operations[0], e.data.Exchange.Operations[1] = blocking, expired
				}
				if state != "invalid-digest" {
					if err := e.persist(); err != nil {
						t.Fatal(err)
					}
				}
				before, _ := json.Marshal(e.data.Exchange)
				ciphertext, _ := e.Files.Read("vault.lwv")
				grant, _ := json.Marshal(e.exchangeAuthorizations)
				if ipc.PublicErrorCode(e.SelectExchange("binance")) != "EXCHANGE_SELECTION_PENDING" {
					t.Fatal("live, uncertain or inconsistent original operation allowed switching")
				}
				after, _ := json.Marshal(e.data.Exchange)
				afterCiphertext, _ := e.Files.Read("vault.lwv")
				afterGrant, _ := json.Marshal(e.exchangeAuthorizations)
				if !bytes.Equal(before, after) || !bytes.Equal(ciphertext, afterCiphertext) || !bytes.Equal(grant, afterGrant) {
					t.Fatal("refused selection modified expired records, credentials, ciphertext or live grants")
				}
			})
		}
	}
}

func TestExpiredExchangeAuthorizationUsesExactExpiryBoundary(t *testing.T) {
	const now int64 = 1700000000
	for _, expiry := range []int64{now - 1, now, now + 1} {
		operation := vault.ExchangeOperation{State: "AUTHORIZED", CreatedAt: now - 300, ExpiresAt: expiry}
		operation.Digest = vault.ExchangeDigest(operation)
		if expired := expiredUnsignedExchangeAuthorization(operation, now); expired != (expiry <= now) {
			t.Fatal("selection expiry disagrees with write authorization expiry")
		}
	}
}

func TestExpiredExchangeSelectionStorageFailureLocksWithoutReplacingCiphertext(t *testing.T) {
	e, ui, dir := newEngine(t, []model.Adapter{evm.New()})
	createImported(t, e, ui, "mainnet")
	ui.inputs = append(ui.inputs, input(exchangeTestKey, exchangeTestSecret))
	if err := e.ConnectExchange("https://api.bybit.com"); err != nil {
		t.Fatal(err)
	}
	operation, err := e.PrepareExchange(exchangeSwap(findAccount(t, e, "ethereum-mainnet")))
	if err != nil {
		t.Fatal(err)
	}
	operation = authorizeExchange(t, e, ui, operation)
	ageSelectionAuthorization(t, e, operation.ID)
	before, _ := e.Files.Read("vault.lwv")
	e.Files.Close()
	if err := e.SelectExchange("binance"); err == nil || e.data != nil || !e.persistFailed || len(e.exchangeAuthorizations) != 0 {
		t.Fatal("failed selection commit kept an unlocked session or capability")
	}
	files, err := vault.NewFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	after, err := files.Read("vault.lwv")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed selection replaced the durable original encrypted records")
	}
}

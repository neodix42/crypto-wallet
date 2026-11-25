package signer

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/vault"
)

func configurationProviderFixture(provider string) (string, []string, string) {
	if provider == "kucoin" {
		return "https://api.kucoin.com", []string{"PUBLIC_CONFIG_KUCOIN_KEY_48265", "PUBLIC_CONFIG_KUCOIN_SECRET_48265", "PUBLIC_CONFIG_KUCOIN_PASSPHRASE_48265", "3"}, "/api/v1/user/api-key"
	}
	return "https://api.binance.com", []string{"PUBLIC_CONFIG_BINANCE_KEY_48265", "PUBLIC_CONFIG_BINANCE_SECRET_48265"}, "/sapi/v1/account/apiRestrictions"
}

func TestDisconnectedUncertainExchangeAllowsOtherProviderConfiguration(t *testing.T) {
	for _, state := range []string{"SUBMITTING", "UNKNOWN", "PENDING"} {
		t.Run(state, func(t *testing.T) {
			e, ui, account := exchangeEngine(t)
			original, err := e.PrepareExchange(exchangeSwap(account))
			if err != nil {
				t.Fatal(err)
			}
			original = authorizeExchange(t, e, ui, original)
			request := exchangeRequest(original)
			auth, err := e.ExchangeAuth(request)
			if err != nil {
				t.Fatal("original approved POST was not authenticated", err)
			}
			assertExchangeHMAC(t, request, auth)
			if state != "SUBMITTING" {
				remoteID := ""
				if state == "PENDING" {
					remoteID = "public-original-order-48265"
				}
				if err := e.UpdateExchange(original.ID, state, remoteID); err != nil {
					t.Fatal(err)
				}
			}
			original, err = e.ExchangeOperation(original.ID)
			if err != nil || original.State != state {
				t.Fatal("original uncertainty state was not durably recorded", err)
			}
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			if err := e.DisconnectExchange(); err != nil {
				t.Fatal(err)
			}
			status, err := e.ExchangeStatus()
			if err != nil || status.Connected || status.Provider != "bybit" || len(status.Operations) != 1 || status.Operations[0] != original {
				t.Fatal("disconnect lost the original uncertain request or retained its credentials", err)
			}
			for _, provider := range []string{"binance", "kucoin"} {
				if err := e.SelectExchange(provider); err != nil {
					t.Fatal("disconnected original operation blocked provider navigation", provider, err)
				}
				endpoint, values, path := configurationProviderFixture(provider)
				ui.inputs = append(ui.inputs, input(values...))
				if err := e.ConnectExchangeProvider(provider, endpoint); err != nil {
					t.Fatal("another provider's uncertainty blocked API configuration", provider, err)
				}
				read := bybit.AuthRequest{Endpoint: endpoint, Method: "GET", Path: path, TimestampMS: time.Now().UnixMilli(), ReceiveWindowMS: 5000}
				if auth, err := e.ExchangeAuth(read); err != nil || auth.APIKey != values[0] || auth.Signature == "" {
					t.Fatal("configured provider did not bind its own read credentials", provider, err)
				}
				if auth, err := e.ExchangeAuth(exchangeRequest(original)); err == nil || auth.Signature != "" {
					t.Fatal("provider configuration replayed an original POST")
				}
				status, err = e.ExchangeStatus()
				if err != nil || status.Provider != provider || status.Endpoint != endpoint || !status.Connected || len(status.Operations) != 1 || status.Operations[0] != original {
					t.Fatal("API configuration changed the original request or selected another service", err)
				}
				if provider == "binance" {
					if _, err := e.PrepareExchange(nativeExchangeSwap(account.ID)); err == nil {
						t.Fatal("configuration granted a replacement funds operation")
					}
				}
			}
			beforeRestart, err := json.Marshal(e.data.Exchange)
			if err != nil {
				t.Fatal(err)
			}
			e.Lock()
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			if err := e.Unlock(); err != nil {
				t.Fatal(err)
			}
			afterRestart, err := json.Marshal(e.data.Exchange)
			if err != nil || !bytes.Equal(beforeRestart, afterRestart) {
				t.Fatal("restart changed configured providers or original uncertain identity", err)
			}
			if err := e.SelectExchange("bybit"); err != nil {
				t.Fatal("could not return to the original provider for reconciliation", err)
			}
			for _, changed := range []struct{ endpoint, key string }{
				{original.Endpoint, "DIFFERENT_PUBLIC_CONFIG_KEY_48265"},
				{"https://api.bybit.eu", exchangeTestKey},
			} {
				before, err := e.Files.Read("vault.lwv")
				if err != nil {
					t.Fatal(err)
				}
				ui.inputs = append(ui.inputs, input(changed.key, exchangeTestSecret))
				if err := e.ConnectExchangeProvider("bybit", changed.endpoint); err == nil {
					t.Fatal("changed key or endpoint replaced an unresolved original credential")
				}
				after, err := e.Files.Read("vault.lwv")
				if err != nil || !bytes.Equal(before, after) || e.data.Exchange.Credential("bybit") != nil {
					t.Fatal("refused original-credential replacement mutated encrypted storage", err)
				}
			}
			ui.inputs = append(ui.inputs, input(exchangeTestKey, exchangeTestSecret))
			if err := e.ConnectExchangeProvider("bybit", original.Endpoint); err != nil {
				t.Fatal("exact original credentials could not reconnect for reconciliation", err)
			}
			if vault.ExchangeCredentialID(e.data.Exchange.Credential("bybit")) != original.CredentialID {
				t.Fatal("reconnection changed the original credential namespace")
			}
			read := bybit.AuthRequest{Endpoint: original.Endpoint, Method: "GET", Path: "/v5/user/query-api", TimestampMS: time.Now().UnixMilli(), ReceiveWindowMS: 5000}
			auth, err = e.ExchangeAuth(read)
			if err != nil {
				t.Fatal(err)
			}
			assertExchangeHMAC(t, read, auth)
			if auth, err := e.ExchangeAuth(exchangeRequest(original)); err == nil || auth.Signature != "" {
				t.Fatal("reconnecting exact credentials revived the submitted POST")
			}
			if _, err := e.PrepareExchange(exchangeSwap(account)); err == nil {
				t.Fatal("reconnection replaced the uncertain original with a new operation")
			}
			remoteID := original.ExternalID
			if remoteID == "" {
				remoteID = "public-original-order-48265"
			}
			if err := e.UpdateExchange(original.ID, "CONFIRMED", remoteID); err != nil {
				t.Fatal("could not record reconciliation of the existing original ID", err)
			}
			want := original
			want.State, want.ExternalID = "CONFIRMED", remoteID
			if len(e.data.Exchange.Operations) != 1 || e.data.Exchange.Operations[0] != want || len(e.data.Exchange.ProviderCredentials) != 2 {
				t.Fatal("reconciliation changed immutable intent, created a replacement, or lost another provider")
			}
		})
	}
}

func TestLiveExchangeAuthorizationAllowsConfigurationWithoutRevivingPOST(t *testing.T) {
	e, ui, account := exchangeEngine(t)
	original, err := e.PrepareExchange(exchangeSwap(account))
	if err != nil {
		t.Fatal(err)
	}
	original = authorizeExchange(t, e, ui, original)
	credentials, err := json.Marshal(e.data.Exchange.Credentials)
	if err != nil {
		t.Fatal(err)
	}
	if e.exchangeAuthorizations[original.ID] != original.Digest {
		t.Fatal("fixture did not create a live unsigned POST grant")
	}
	for _, provider := range []string{"binance", "kucoin"} {
		if err := e.SelectExchange(provider); err != nil {
			t.Fatal("live unsigned request blocked metadata navigation", err)
		}
		endpoint, values, _ := configurationProviderFixture(provider)
		ui.inputs = append(ui.inputs, input(values...))
		if err := e.ConnectExchangeProvider(provider, endpoint); err != nil {
			t.Fatal("another provider's unsigned request blocked API configuration", err)
		}
	}
	if err := e.SelectExchange("bybit"); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(e.data.Exchange.Credentials)
	if err != nil || !bytes.Equal(credentials, after) || len(e.data.Exchange.Operations) != 1 || e.data.Exchange.Operations[0] != original || len(e.exchangeAuthorizations) != 0 {
		t.Fatal("navigation altered the original approval/credentials or retained a POST grant", err)
	}
	if auth, err := e.ExchangeAuth(exchangeRequest(original)); err == nil || auth.Signature != "" {
		t.Fatal("returning to the original provider revived its revoked POST grant")
	}
	before, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	ui.inputs = append(ui.inputs, input(exchangeTestKey, exchangeTestSecret))
	if err := e.ConnectExchangeProvider("bybit", original.Endpoint); err == nil {
		t.Fatal("same-provider configuration bypassed the existing unsigned authorization")
	}
	ui.inputs = nil // The same-provider authorization guard rejects before prompting.
	after, err = e.Files.Read("vault.lwv")
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("refused same-provider reconnect changed durable state", err)
	}
	if _, err := e.PrepareExchange(exchangeSwap(account)); err == nil {
		t.Fatal("metadata navigation bypassed the original funds-authorization guard")
	}
	if err := e.CancelExchangeConfirmed(original.ID); err != nil {
		t.Fatal("returning to the original provider lost explicit unsigned cancellation", err)
	}
	want := original
	want.State = "CANCELLED"
	if len(e.data.Exchange.Operations) != 1 || e.data.Exchange.Operations[0] != want {
		t.Fatal("explicit cancellation changed the original immutable request")
	}
}

func TestDirectExchangeConfigurationRevokesAnotherProvidersLivePOSTGrant(t *testing.T) {
	for _, provider := range []string{"binance", "kucoin"} {
		t.Run(provider, func(t *testing.T) {
			e, ui, account := exchangeEngine(t)
			original, err := e.PrepareExchange(exchangeSwap(account))
			if err != nil {
				t.Fatal(err)
			}
			original = authorizeExchange(t, e, ui, original)
			if e.exchangeAuthorizations[original.ID] != original.Digest {
				t.Fatal("fixture did not create a live POST capability")
			}
			credentials, err := json.Marshal(e.data.Exchange.Credentials)
			if err != nil {
				t.Fatal(err)
			}
			endpoint, values, _ := configurationProviderFixture(provider)
			ui.inputs = append(ui.inputs, input(values...))
			// Connect can select a provider directly; no SelectExchange call may
			// clear the grant before this alternate configuration entry point.
			if err := e.ConnectExchangeProvider(provider, endpoint); err != nil {
				t.Fatal("another provider's approval blocked direct configuration", err)
			}
			after, err := json.Marshal(e.data.Exchange.Credentials)
			if err != nil || !bytes.Equal(credentials, after) || e.data.Exchange.Selected() != provider || len(e.data.Exchange.Operations) != 1 || e.data.Exchange.Operations[0] != original || len(e.exchangeAuthorizations) != 0 {
				t.Fatal("direct configuration changed the original record/credentials or carried its POST grant", err)
			}
			if err := e.SelectExchange("bybit"); err != nil {
				t.Fatal(err)
			}
			if auth, err := e.ExchangeAuth(exchangeRequest(original)); err == nil || auth.Signature != "" {
				t.Fatal("returning after direct configuration revived the original POST capability")
			}
		})
	}
}

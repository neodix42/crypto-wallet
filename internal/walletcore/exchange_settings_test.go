package walletcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/supervisor"
)

type exchangeSettingsKeyFailure struct {
	*fixtureExchangeAPI
	reads int
}

func (api *exchangeSettingsKeyFailure) APIKeyInfo(ctx context.Context) (bybit.APIKeyInformation, error) {
	api.reads++
	return api.fixtureExchangeAPI.APIKeyInfo(ctx)
}

func TestBadCurrentBybitKeyCannotBlockLocalSettingsOrProviderSelection(t *testing.T) {
	c, original, _, _ := fixtureExchangeCoordinator(t)
	script, err := os.ReadFile(c.child.Path)
	if err != nil {
		t.Fatal(err)
	}
	source := strings.Replace(string(script), "output={'connected':state.get('exchangeConnected',True)", "output={'provider':state.get('exchangeProvider','bybit'),'connected':state.get('exchangeConnected',True)", 1)
	source = strings.Replace(source, " elif method=='exchangeConnect':", " elif method=='exchangeSelect':\n  state['exchangeProvider']=body['provider'];state['exchangeConnected']=body['provider']=='bybit';state['exchangeEndpoint']='https://api.'+body['provider']+'.com';output={}\n elif method=='exchangeConnect':", 1)
	if source == string(script) {
		t.Fatal("provider fixture injection failed")
	}
	if err := os.WriteFile(c.child.Path, []byte(source), 0700); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(source))
	manifest, _ := json.Marshal(map[string]string{"wallet-signer": hex.EncodeToString(hash[:])})
	if err := os.WriteFile(filepath.Join(filepath.Dir(c.child.Path), "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	api := &exchangeSettingsKeyFailure{fixtureExchangeAPI: original}
	api.fail["key"] = &bybit.APIError{Code: 10010}
	clients := 0
	c.newExchange = func(endpoint string, authorizer bybit.Authorizer) (exchangeAPI, error) {
		clients++
		api.endpoint, api.authorize = endpoint, authorizer
		return api, nil
	}
	// Reproduce the actual failed read which previously gated opening settings.
	_, err = c.handle(message("exchangeStatus", struct{}{}))
	if publicRequestErrorCode(err) != "EXCHANGE_READ_KEY__BYBIT_10010" || api.reads != 1 {
		t.Fatal("fixture did not reproduce the current Bybit key refusal", err)
	}
	for index, provider := range []string{"bybit", "kucoin", "binance", "bybit"} {
		if index > 0 {
			out, err := c.handle(message("exchangeSelect", map[string]string{"provider": provider}))
			if err != nil || out.(exchangePublicStatus).Provider != provider || out.(exchangePublicStatus).Connected {
				t.Fatal("old Bybit key failure blocked local provider acknowledgement", err)
			}
		}
		out, err := c.handle(message("exchangeSettings", struct{}{}))
		if err != nil {
			t.Fatal("current Bybit key failure blocked local settings", err)
		}
		status := out.(exchangePublicStatus)
		if status.Provider != provider || status.Connected || status.Configured != (provider == "bybit") || provider == "bybit" && status.Endpoint != "https://api.bybit.com" || provider != "bybit" && status.Endpoint != "" {
			t.Fatal("local settings invented verified authority or kept the wrong service", status)
		}
		if clients != 1 || api.reads != 1 || api.posts != 0 {
			t.Fatal("configuration or selection contacted the remote exchange")
		}
	}
	// The explicit verification path still returns the exact auth/IP failure.
	_, err = c.handle(message("exchangeStatus", struct{}{}))
	if publicRequestErrorCode(err) != "EXCHANGE_READ_KEY__BYBIT_10010" || api.reads != 2 {
		t.Fatal("local settings weakened explicit credential verification", err)
	}
}

func TestExchangeSettingsRemainBoundedAndRecoveryScoped(t *testing.T) {
	for _, body := range []json.RawMessage{json.RawMessage(`{"provider":"bybit"}`), json.RawMessage(`{"secret":"PUBLIC-SECRET-FORBIDDEN"}`), json.RawMessage(`{"endpoint":"https://unreviewed.invalid"}`)} {
		c := &core{child: &supervisor.Child{Environment: "mainnet"}}
		request := message("exchangeSettings", struct{}{})
		request.Body = body
		if _, err := c.handle(request); ipc.PublicErrorCode(err) != "INVALID_ARGUMENT" {
			t.Fatal("configuration accepted caller-selected private state", err)
		}
	}
	c, api, _, path := fixtureExchangeCoordinator(t)
	state := readPublicState(t, path)
	state["recoveryConfirmed"] = false
	writePublicState(t, path, state)
	c.newExchange = func(string, bybit.Authorizer) (exchangeAPI, error) {
		t.Fatal("unconfirmed settings attempted a network client")
		return api, nil
	}
	if _, err := c.handle(message("exchangeSettings", struct{}{})); ipc.PublicErrorCode(err) != "EXCHANGE_RECOVERY_REQUIRED" {
		t.Fatal("configuration bypassed wallet recovery requirements", err)
	}
}

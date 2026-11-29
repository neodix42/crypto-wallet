package nativewallet

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestExchangeSettingsShowDisconnectedStateOnceWithCredentialGuidance(t *testing.T) {
	for _, provider := range []struct{ id, name string }{{"bybit", "Bybit"}, {"binance", "Binance"}, {"kucoin", "KuCoin"}} {
		t.Run(provider.id, func(t *testing.T) {
			a, _, _ := fixture(t)
			a.fields["settings"], a.fields["exchangeProvider"] = "Exchange", provider.id
			guidance := "Credentials are entered only in the dedicated wallet dialog."
			sentence := provider.name + " is disconnected."
			message := sentence + " " + guidance
			a.exchange, _ = json.Marshal(map[string]any{"provider": provider.id, "connected": false, "message": message})
			page := a.settingsPage()
			found := false
			for _, node := range page {
				found = found || node.Kind == "label" && node.Text == message
			}
			text := viewText(page)
			if !found || strings.Count(text, sentence) != 1 || !strings.Contains(text, guidance) {
				t.Fatal("disconnected settings duplicated its state or lost credential guidance", text)
			}
		})
	}
}

func TestExchangeConnectionSummaryPreservesConfiguredUnverifiedAndConnectedStates(t *testing.T) {
	for _, test := range []struct {
		name, raw, want string
	}{
		{"configured but unverified", `{"provider":"kucoin","configured":true,"connected":false,"endpoint":"https://api.kucoin.com","message":"KuCoin could not verify the configured API credentials. Check the key, secret, permissions, IP restrictions and service availability."}`, "KuCoin credentials are saved in the encrypted wallet. Connection is unverified. KuCoin could not verify the configured API credentials. Check the key, secret, permissions, IP restrictions and service availability."},
		{"failed verification", `{"provider":"binance","configured":true,"connected":false,"message":"Connection verification failed. The service is unavailable."}`, "Binance credentials are saved in the encrypted wallet. Connection is unverified. Connection verification failed. The service is unavailable."},
		{"message is only state", `{"provider":"bybit","connected":false,"message":"Bybit is disconnected."}`, "Bybit is disconnected."},
		{"missing message", `{"provider":"binance","connected":false}`, "Binance is disconnected."},
		{"leading whitespace", `{"provider":"bybit","connected":false,"message":" Bybit is disconnected. Credentials remain private. "}`, "Bybit is disconnected. Credentials remain private."},
		{"connected", `{"provider":"binance","configured":true,"connected":true,"endpoint":"https://api.binance.com","message":"Binance connection verified."}`, "Connected to https://api.binance.com. Binance connection verified."},
		{"unknown provider", `{"provider":"unknown","connected":false,"message":"Do not trust this status."}`, "Exchange connection is unavailable."},
		{"malformed status", `{`, "Connection status has not been checked."},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := exchangeConnectionSummary(json.RawMessage(test.raw)); got != test.want {
				t.Fatalf("connection summary = %q; want %q", got, test.want)
			}
		})
	}
}

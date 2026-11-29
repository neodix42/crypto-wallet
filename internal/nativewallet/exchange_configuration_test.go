package nativewallet

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"localwallet/internal/exchange"
	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func TestFailedConnectShowsNewlySavedCredentialsWithoutGrantingAuthority(t *testing.T) {
	for _, previous := range []string{"", `{"provider":"bybit","configured":false,"connected":false}`, `{"provider":"bybit","configured":true,"connected":true,"endpoint":"https://api.bybit.com","keySuffix":"OLD1"}`} {
		a, ui, core := fixture(t)
		a.exchange = json.RawMessage(previous)
		a.quote = json.RawMessage(`{"symbol":"stale-quote"}`)
		var calls []string
		core.handler = func(_ uint64, method string, _ any, out any) error {
			calls = append(calls, method)
			switch method {
			case "exchangeConnect":
				// The signer saved the new key; the following remote read failed.
				return ipc.NewRequestError("EXCHANGE_READ_KEY__BYBIT_10002")
			case "exchangeSettings":
				return answer(out, json.RawMessage(`{"provider":"bybit","configured":true,"connected":false,"endpoint":"https://api.bybit.ae","keySuffix":"NEW2"}`))
			default:
				t.Fatalf("unexpected request after failed verification: %s", method)
				return nil
			}
		}
		a.exchangeAction("exchangeConnect", map[string]string{"provider": "bybit", "endpoint": "https://api.bybit.ae"})
		ui.apply(t)
		var status struct {
			Configured, Connected bool
			Endpoint, KeySuffix   string
		}
		if json.Unmarshal(a.exchange, &status) != nil || !status.Configured || status.Connected || status.Endpoint != "https://api.bybit.ae" || status.KeySuffix != "NEW2" || a.quote != nil {
			t.Fatal("failed remote verification hid saved metadata or retained old authority")
		}
		if !reflect.DeepEqual(calls, []string{"exchangeConnect", "exchangeSettings"}) || a.view().ErrorNotice == nil || a.view().ErrorNotice.Code != "EXCHANGE_READ_KEY__BYBIT_10002" {
			t.Fatal("failed connect retried a remote request or swallowed its exact failure")
		}
		if summary := exchangeConnectionSummary(a.exchange); !strings.Contains(summary, "credentials are saved in the encrypted wallet") || strings.Contains(summary, "is disconnected") {
			t.Fatal("saved credentials were presented as missing", summary)
		}
	}
}

func TestInvalidBybitKeyCannotBlockExchangeConfiguration(t *testing.T) {
	for _, page := range []string{"exchange", "settings"} {
		t.Run(page, func(t *testing.T) {
			a, ui, core := fixture(t)
			selected := "bybit"
			remoteReads := 0
			core.handler = func(_ uint64, method string, body, out any) error {
				switch method {
				case "exchangeStatus":
					remoteReads++
					return ipc.NewRequestError("EXCHANGE_READ_KEY__BYBIT_10010")
				case "exchangeSelect":
					selected = body.(map[string]string)["provider"]
				case "exchangeSettings":
				default:
					return fmt.Errorf("unexpected configuration method %s", method)
				}
				provider, ok := exchange.ProviderByID(selected)
				if !ok {
					t.Fatal("invalid selected provider")
				}
				return answer(out, map[string]any{"provider": selected, "configured": true, "connected": false, "endpoint": provider.Endpoints[0]})
			}
			if page == "exchange" {
				a.event(webui.Event{ID: "tab", Value: "exchange"})
			} else {
				a.active = "settings"
				a.event(webui.Event{ID: "settingsExchange"})
			}
			ui.apply(t)
			if remoteReads != 0 || a.view().ErrorNotice != nil || len(a.exchange) == 0 {
				t.Fatal("opening configuration verified the invalid key or blocked the page")
			}
			// An explicit verification failure remains visible, while a later
			// configuration action never repeats that provider's remote read.
			a.event(webui.Event{ID: "exchangeStatus"})
			ui.apply(t)
			failure := a.view().ErrorNotice
			if remoteReads != 1 || failure == nil || failure.Code != "EXCHANGE_READ_KEY__BYBIT_10010" {
				t.Fatal("explicit connection verification lost its exact failure")
			}
			var configuration struct{ Configured, Connected bool }
			if json.Unmarshal(a.exchange, &configuration) != nil || !configuration.Configured || configuration.Connected {
				t.Fatal("failed verification discarded editable settings or kept spending authority")
			}
			a.event(webui.Event{ID: "ackError", Value: failure.ID})
			for _, id := range []string{"kucoin", "binance"} {
				a.event(webui.Event{ID: "field/exchangeProvider", Value: id})
				ui.apply(t)
				if a.selectedExchangeProvider().ID != id || a.view().ErrorNotice != nil || remoteReads != 1 {
					t.Fatal("another provider's read error blocked configuration", id)
				}
				a.fields["settings"] = "Exchange"
				nodes := a.settingsPage()
				provider, _ := exchange.ProviderByID(id)
				region, ok := findNode(nodes, "field/region")
				connect, hasConnect := findNode(nodes, "exchangeConnect")
				if !ok || region.Disabled || region.Value != provider.Endpoints[0] || !hasConnect || connect.Disabled {
					t.Fatal("official API endpoint or credential entry is unavailable", id)
				}
			}
		})
	}
}

func TestExchangeConfigurationAdoptsPersistedProviderWithoutVerifyingKeys(t *testing.T) {
	a, ui, core := fixture(t)
	core.handler = func(_ uint64, method string, _ any, out any) error {
		if method != "exchangeSettings" {
			t.Fatalf("navigation tried to verify an exchange key: %s", method)
		}
		return answer(out, json.RawMessage(`{"provider":"kucoin","configured":true,"connected":false,"endpoint":"https://api.kucoin.com"}`))
	}
	a.event(webui.Event{ID: "tab", Value: "exchange"})
	ui.apply(t)
	if a.selectedExchangeProvider().ID != "kucoin" || a.view().ErrorNotice != nil {
		t.Fatal("saved provider was rejected because the UI initially defaulted to Bybit")
	}
}

func TestFailedExchangeVerificationRevokesAuthorityAndRetainsEditableConfiguration(t *testing.T) {
	for _, previous := range []struct {
		name, status string
		retain       bool
	}{
		{"verified", `{"provider":"bybit","connected":true,"configured":true,"endpoint":"https://api.bybit.com"}`, true},
		{"legacy", `{"connected":true,"endpoint":"https://api.bybit.com"}`, true},
		{"other-provider", `{"provider":"kucoin","connected":true,"configured":true}`, false},
		{"malformed", `{"provider":"bybit","connected":"invalid"}`, false},
	} {
		t.Run(previous.name, func(t *testing.T) {
			a, ui, core := fixture(t)
			a.exchange = json.RawMessage(previous.status)
			a.quote = json.RawMessage(`{"symbol":"old-quote"}`)
			core.handler = func(_ uint64, method string, _ any, _ any) error {
				if method != "exchangeStatus" {
					t.Errorf("unexpected verification method %s", method)
				}
				return ipc.NewRequestError("EXCHANGE_READ_KEY__BYBIT_10010")
			}
			a.exchangeAction("exchangeStatus", struct{}{})
			ui.apply(t)
			if a.quote != nil || a.view().ErrorNotice == nil {
				t.Fatal("failed verification kept a quote or hid the error")
			}
			if !previous.retain {
				if a.exchange != nil {
					t.Fatal("malformed or different-provider metadata survived verification failure")
				}
				return
			}
			var status struct{ Connected, Configured bool }
			if json.Unmarshal(a.exchange, &status) != nil || status.Connected || !status.Configured {
				t.Fatal("failed verification preserved spending authority or lost saved configuration")
			}
			a.event(webui.Event{ID: "ackError", Value: a.view().ErrorNotice.ID})
			nodes := a.exchangePage()
			selector, ok := findNode(nodes, "field/exchangeProvider")
			refresh, hasRefresh := findNode(nodes, "exchangeStatus")
			if !ok || selector.Disabled || !hasRefresh || refresh.Disabled {
				t.Fatal("configuration or explicit verification became inaccessible")
			}
			for _, id := range []string{"wizardDeposit", "wizardMove", "wizardSwap", "wizardWithdraw"} {
				if button, found := findNode(nodes, id); found && !button.Disabled {
					t.Fatal("failed verification left an economic action enabled", id)
				}
			}
		})
	}
}

package nativewallet

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"localwallet/internal/webui"
)

func TestSavedUnverifiedBybitCredentialsKeepProviderAndExplicitStatusControls(t *testing.T) {
	for _, step := range []int{0, 1, 2, 3, 4, 5} {
		t.Run(strconv.Itoa(step), func(t *testing.T) {
			a, _, backend := fixture(t)
			backend.handler = func(uint64, string, any, any) error {
				t.Error("Rendering unverified local metadata performed a backend request")
				return nil
			}
			a.exchange = json.RawMessage(`{"provider":"bybit","configured":true,"connected":false,"endpoint":"https://api.bybit.com"}`)
			a.exchangeWizardData().viewStep = step
			page := a.exchangePage()
			text := viewText(page)
			if !strings.Contains(text, "API credentials are saved locally") || !strings.Contains(text, "verify the connection") || strings.Contains(text, "Connect your Bybit account in Settings") {
				t.Fatal("saved credentials were described as missing or verified", text)
			}
			selector, found := findNode(page, "field/exchangeProvider")
			if !found || selector.Disabled || len(selector.Options) != 3 {
				t.Fatal("unverified credentials removed provider selection", selector)
			}
			refresh, found := findNode(page, "exchangeStatus")
			if !found || refresh.Disabled || refresh.Text != "Refresh Bybit status" {
				t.Fatal("saved credentials cannot be explicitly verified", refresh)
			}
			count := 0
			var inspect func([]webui.Node)
			inspect = func(nodes []webui.Node) {
				for _, node := range nodes {
					if node.ID == "exchangeStatus" {
						count++
					}
					switch node.ID {
					case "wizardDeposit", "wizardMove", "wizardSwap", "wizardWithdraw", "freeDeposit", "freeMove", "freeReturn", "freeSwap", "freeWithdraw":
						if !node.Disabled {
							t.Fatal("unverified metadata enabled an economic action", node.ID)
						}
					}
					inspect(node.Children)
				}
			}
			inspect(page)
			if count != 1 {
				t.Fatal("status control was missing or duplicated", count)
			}
		})
	}
}

func TestUnverifiedBybitStatusVerificationRemainsAnExplicitLiveRead(t *testing.T) {
	a, ui, backend := fixture(t)
	a.exchange = json.RawMessage(`{"provider":"bybit","configured":true,"connected":false}`)
	a.exchangeWizardData().viewStep = 1
	reads := 0
	backend.handler = func(_ uint64, method string, _ any, out any) error {
		if method != "exchangeStatus" {
			t.Error("explicit verification requested a different operation", method)
			return nil
		}
		reads++
		return answer(out, json.RawMessage(`{"provider":"bybit","configured":true,"connected":false}`))
	}
	a.event(webui.Event{ID: "exchangeStatus"})
	ui.apply(t)
	if reads != 1 {
		t.Fatal("explicit status control did not perform exactly one live read", reads)
	}
}

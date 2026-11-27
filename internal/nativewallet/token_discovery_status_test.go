package nativewallet

import (
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/chains/evm"
	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

func TestBaseDiscoveryIdleLoadingDeniedAndRetryAreDistinct(t *testing.T) {
	a, ui, core := fixture(t)
	account := baseAccount(t, a)
	a.active = "wallet/" + account.ID
	before := viewText(a.balances)
	if text := viewText(a.discoveredTokenRows(account)); !strings.Contains(text, "has not been requested") || strings.Contains(text, "has not completed") {
		t.Fatal("idle discovery looked like a never-finishing request")
	}
	requests := 0
	core.handler = func(_ uint64, method string, body, out any) error {
		if method != "discoverTokens" || viewText(body) != viewText(map[string]string{"accountId": account.ID}) {
			t.Error("visible discovery crossed its exact read-only account scope", method)
		}
		requests++
		if requests == 1 {
			return ipc.NewRequestError("PROVIDER_ACCESS_DENIED")
		}
		result := publicDiscovery(account)
		result.Source = "basescan-holdings"
		result.Limited = true
		result.IndexerError = "PROVIDER_ACCESS_DENIED"
		return answer(out, result)
	}
	a.discoverVisibleBaseTokens()
	if !a.tokenDiscovery[account.ID].Loading || !strings.Contains(viewText(a.discoveredTokenRows(account)), "Checking additional Base token candidates") {
		t.Fatal("pending discovery did not have a loading state")
	}
	a.discoverVisibleBaseTokens() // The in-flight state suppresses duplicate reads.
	ui.apply(t)
	state := a.tokenDiscovery[account.ID]
	text := viewText(a.discoveredTokenRows(account))
	if requests != 1 || !state.Failed || state.Loading || state.FailureCode != "PROVIDER_ACCESS_DENIED" || !strings.Contains(text, "Inventory is unknown") || !strings.Contains(text, "denied access") || !strings.Contains(text, "ZEN and tracked balances remain independent") || !strings.Contains(a.status, "unavailable") || strings.Contains(a.status, "completed") || a.view().ErrorNotice != nil || viewText(a.balances) != before {
		t.Fatal("denied optional discovery hid its failure, claimed success or changed tracked balances", a.status, text)
	}
	a.discoverVisibleBaseTokens()
	if a.busy {
		t.Fatal("a cached denial caused repeated automatic provider requests")
	}
	a.discoverBaseTokens(account.ID) // Explicit refresh retries independently.
	ui.apply(t)
	text = viewText(a.discoveredTokenRows(account))
	if requests != 2 || a.tokenDiscovery[account.ID].Failed || !strings.Contains(text, "Partial token discovery from public Basescan holdings") || !strings.Contains(text, "PROVIDER_ACCESS_DENIED") || !strings.Contains(text, "1.250001 USDC") || a.view().ErrorNotice != nil || viewText(a.balances) != before {
		t.Fatal("explicit refresh lost partial coverage, actual candidate or tracked balances", text)
	}
}

func TestBaseDiscoveryFallbackCoverageCannotClaimCompleteOrRenderProviderText(t *testing.T) {
	a, _, _ := fixture(t)
	account := baseAccount(t, a)
	result := publicDiscovery(account)
	result.Source = "rpc-recent-transfers"
	result.IndexerError = "PROVIDER_RATE_LIMITED"
	result.RecentBlocks = evm.MaxTokenDiscoveryRecentBlocks
	result.Limited = true
	result.Provider = "PRIVATE-provider-canary"
	if !validDiscoveredTokens(result, account) {
		t.Fatal("bounded recent RPC observation rejected")
	}
	a.tokenDiscovery = map[string]tokenDiscoveryState{account.ID: {Result: result}}
	text := viewText(a.discoveredTokenRows(account))
	for _, required := range []string{"latest 2048 blocks", "Older holdings are unknown", "not a complete token inventory", "PROVIDER_RATE_LIMITED"} {
		if !strings.Contains(text, required) {
			t.Fatal("recent-only scope was hidden", required)
		}
	}
	if strings.Contains(text, "PRIVATE-provider-canary") {
		t.Fatal("untrusted provider text rendered")
	}
	for _, mode := range []string{"unknown source", "complete", "unbounded blocks", "zero blocks", "raw cause"} {
		bad := result
		switch mode {
		case "unknown source":
			bad.Source = "PRIVATE-provider-canary"
		case "complete":
			bad.Limited = false
		case "unbounded blocks":
			bad.RecentBlocks++
		case "zero blocks":
			bad.RecentBlocks = 0
		case "raw cause":
			bad.IndexerError = "PROVIDER_ACCESS_DENIED PRIVATE-canary"
		}
		if validDiscoveredTokens(bad, account) {
			t.Fatal("invalid fallback scope accepted", mode)
		}
	}
}

func TestBaseDiscoveryRestartsAfterVisibleTabOrTokenImportSnapshot(t *testing.T) {
	for _, mode := range []string{"tab", "import"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core := fixture(t)
			account := baseAccount(t, a)
			state, networks := a.state, a.networks
			a.tabs = []string{account.ID}
			requests := 0
			core.handler = func(_ uint64, method string, _ any, out any) error {
				switch method {
				case "importToken":
					return answer(out, json.RawMessage(`{}`))
				case "accounts":
					return answer(out, state)
				case "networks":
					return answer(out, networks)
				case "marketPrices":
					// Tracking a token independently refreshes public prices.
					return ipc.NewRequestError("PROVIDER_UNAVAILABLE")
				case "discoverTokens":
					requests++
					return ipc.NewRequestError("PROVIDER_ACCESS_DENIED")
				default:
					t.Error("optional discovery requested authority or unrelated data", method)
					return nil
				}
			}
			if mode == "tab" {
				a.event(webui.Event{ID: "tab", Value: "wallet/" + account.ID})
			} else {
				a.active = "wallet/" + account.ID
				a.tokenDiscovery = map[string]tokenDiscoveryState{account.ID: {Result: publicDiscovery(account)}}
				a.mutation("importToken", map[string]string{"accountId": account.ID, "contract": publicUSDCContract})
				ui.apply(t)
			}
			if !a.tokenDiscovery[account.ID].Loading {
				t.Fatal("visible wallet was left in an unrequested state after navigation/snapshot")
			}
			for pending := 0; pending < 4 && a.tokenDiscovery[account.ID].Loading; pending++ {
				ui.apply(t)
			}
			if requests != 1 || !a.tokenDiscovery[account.ID].Failed || a.tokenDiscovery[account.ID].Loading || !strings.Contains(viewText(a.discoveredTokenRows(account)), "PROVIDER_ACCESS_DENIED") || a.view().ErrorNotice != nil {
				t.Fatal("automatic discovery did not settle on its truthful optional failure")
			}
		})
	}
}

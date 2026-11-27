package nativewallet

import (
	"strconv"
	"strings"

	"localwallet/internal/amount"
	"localwallet/internal/chains/evm"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

type tokenDiscoveryState struct {
	Result      evm.TokenDiscovery
	Failed      bool
	Loading     bool
	FailureCode string
}

func baseTokenNetwork(account model.Account) bool {
	return account.Family == "evm" && (account.Network == "base-mainnet" || account.Network == "base-sepolia")
}

func validDiscoveredTokens(result evm.TokenDiscovery, account model.Account) bool {
	if result.Items == nil || len(result.Items) > evm.MaxImportedTokens || result.Unavailable < 0 || result.Unavailable > 256 {
		return false
	}
	switch result.Source {
	case "", "blockscout":
		if result.IndexerError != "" || result.RecentBlocks != 0 {
			return false
		}
	case "basescan-holdings":
		if !result.Limited || !discoveryFailureCode(result.IndexerError) || result.RecentBlocks != 0 {
			return false
		}
	case "rpc-recent-transfers":
		if !result.Limited || !discoveryFailureCode(result.IndexerError) || result.RecentBlocks == 0 || result.RecentBlocks > evm.MaxTokenDiscoveryRecentBlocks {
			return false
		}
	default:
		return false
	}
	seen := map[string]bool{}
	for _, item := range result.Items {
		if evm.ValidateTokenPolicy(item.Token) != nil || item.Token.Network != account.Network || item.Balance.Asset != item.Token.Asset.ID || item.Balance.State != "provider-observed" || !completeObservation(item.Balance) || seen[item.Token.Asset.ID] {
			return false
		}
		if _, err := amount.Atomic(item.Balance.Atomic); err != nil {
			return false
		}
		seen[item.Token.Asset.ID] = true
	}
	return true
}

func discoveryFailureCode(code string) bool {
	switch code {
	case "NETWORK_TIMEOUT", "NETWORK_TLS_FAILED", "NETWORK_UNAVAILABLE", "REQUEST_CANCELLED", "PROVIDER_AUTHENTICATION_FAILED", "PROVIDER_ACCESS_DENIED", "PROVIDER_RATE_LIMITED", "PROVIDER_UNAVAILABLE", "PROVIDER_INVALID_RESPONSE", "PROVIDER_REQUEST_REJECTED", "PROVIDER_REDIRECT_DENIED":
		return true
	}
	return false
}

// Snapshot replacement revokes candidate observations. A visible Base wallet
// can request a fresh bounded read after its tab opens or a token is tracked.
func (a *App) discoverVisibleBaseTokens() {
	if !strings.HasPrefix(a.active, "wallet/") {
		return
	}
	id := strings.TrimPrefix(a.active, "wallet/")
	if _, exists := a.tokenDiscovery[id]; !exists {
		a.discoverBaseTokens(id)
	}
}

func (a *App) discoverBaseTokens(id string) {
	account, ok := a.account(id)
	if !ok || !baseTokenNetwork(account) || a.state.Locked || a.busy || a.closed {
		return
	}
	if a.tokenDiscovery == nil {
		a.tokenDiscovery = map[string]tokenDiscoveryState{}
	}
	a.tokenDiscovery[id] = tokenDiscoveryState{Loading: true}
	a.workWithFeedback("Checking Base token candidates…", func(g uint64) (func(), error) {
		var result evm.TokenDiscovery
		err := a.callAt(g, "discoverTokens", map[string]string{"accountId": id}, &result)
		failed := err != nil || !validDiscoveredTokens(result, account)
		code := ""
		if failed {
			code = ipc.PublicErrorCode(err)
			if err == nil {
				code = "PROVIDER_INVALID_RESPONSE"
			}
			if !discoveryFailureCode(code) {
				code = "PROVIDER_UNAVAILABLE"
			}
			result = evm.TokenDiscovery{}
		}
		return func() {
			if a.tokenDiscovery == nil {
				a.tokenDiscovery = map[string]tokenDiscoveryState{}
			}
			a.tokenDiscovery[id] = tokenDiscoveryState{Result: result, Failed: failed, FailureCode: code}
		}, nil
	}, func(error) {
		state, exists := a.tokenDiscovery[id]
		if !exists {
			return
		}
		if state.Failed {
			a.notice("Base token discovery unavailable (" + state.FailureCode + "). Tracked balances remain independent.")
		} else if state.Result.Limited || state.Result.Unavailable > 0 {
			a.notice("Base token discovery checked with partial coverage. Tracked balances remain independent.")
		} else {
			a.notice("Base token candidates checked. The index may omit tokens.")
		}
	})
}

func (a *App) discoveredTokenRows(account model.Account) []webui.Node {
	if !baseTokenNetwork(account) {
		return nil
	}
	nodes := []webui.Node{heading("Discover Base tokens"), label("Blockscout and, when needed, Basescan learn this public Base address and supply candidate contracts. The configured Base RPC can also find recent Transfer candidates. Go verifies metadata and balances through Base RPC. Discovery may omit tokens; it never authorizes spending. Ignore unsolicited spam tokens."), a.button("discoverTokens/"+account.ID, "Refresh token discovery", false)}
	state, ok := a.tokenDiscovery[account.ID]
	if !ok {
		return append(nodes, label("Additional token discovery has not been requested. Refresh token discovery to check candidates, or add a token by its exact Base contract. ZEN and tracked balances above are read independently."))
	}
	if state.Loading {
		return append(nodes, label("Checking additional Base token candidates. ZEN and tracked balances above remain independent."))
	}
	if state.Failed {
		code := state.FailureCode
		if !discoveryFailureCode(code) {
			code = "PROVIDER_UNAVAILABLE"
		}
		reason := "The discovery providers could not complete the read."
		switch code {
		case "PROVIDER_ACCESS_DENIED", "PROVIDER_AUTHENTICATION_FAILED":
			reason = "The candidate index denied access or requires API authorization, and no fallback inventory could be verified."
		case "PROVIDER_RATE_LIMITED":
			reason = "The candidate index is rate limited, and no fallback inventory could be verified."
		case "NETWORK_TIMEOUT":
			reason = "The discovery read timed out."
		case "PROVIDER_INVALID_RESPONSE":
			reason = "The provider response could not be verified."
		}
		return append(nodes, label("Token discovery unavailable ("+code+"). "+reason+" Inventory is unknown; add tokens by exact Base contract address. ZEN and tracked balances remain independent."))
	}
	if state.Result.Source == "basescan-holdings" {
		nodes = append(nodes, label("Partial token discovery from public Basescan holdings. Blockscout discovery is unavailable ("+state.Result.IndexerError+"). This bounded candidate list is not a complete token inventory."))
	} else if state.Result.Source == "rpc-recent-transfers" {
		nodes = append(nodes, label("Partial token discovery from Transfer events in the latest "+strconv.FormatUint(state.Result.RecentBlocks, 10)+" blocks. Public token indexes are unavailable ("+state.Result.IndexerError+"). Older holdings are unknown; this is not a complete token inventory."))
	}
	if state.Result.Limited || state.Result.Unavailable > 0 {
		nodes = append(nodes, label("Partial token discovery: some candidates could not be verified or exceeded the bounded query. Missing tokens and failed queries are not zero balances."))
	}
	if len(state.Result.Items) == 0 {
		nodes = append(nodes, label("No additional positive token balances were verified in this indexer response. This is not a complete token inventory."))
	}
	for _, item := range state.Result.Items {
		asset := item.Token.Asset
		value, err := amount.Format(item.Balance.Atomic, asset.Decimals)
		if err != nil {
			continue
		}
		nodes = append(nodes, row(label(trimDecimal(value)+" "+asset.Symbol+" · unapproved token"), node("address", "", "Base ERC-20 contract", asset.Contract), a.button("importDiscoveredToken/"+account.ID+"/"+asset.Contract, "Verify and add token", !a.state.RecoveryConfirmed)))
	}
	return nodes
}

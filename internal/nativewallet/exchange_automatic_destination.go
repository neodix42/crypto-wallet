package nativewallet

import (
	"context"
	"reflect"
	"strings"
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

type automaticWithdrawalUI struct {
	source                  model.Account
	coin, endpoint          string
	connection              freeTrackingConnection
	generation              uint64
	page                    *freeCoinWithdrawResponse
	reason                  string
	loading, addressLoading bool
	serial, addressSerial   uint64
	ctx, addressCtx         context.Context
	at, addressAt           time.Time
	address                 *freeWithdrawalAddress
	addressScope            string
}

func (a *App) automaticSwapWithdrawalState() (*automaticWithdrawalUI, bool) {
	source, _, receive, reason := a.automaticSwapMarketIdentity()
	connection, _, valid := a.freeTrackingStatus()
	if reason != "" || !valid || !connection.Connected || connection.Provider != "bybit" {
		return nil, false
	}
	u := a.bybitAutomaticData()
	r := u.withdrawal
	if r == nil || !reflect.DeepEqual(r.source, source) || r.coin != receive || r.connection != connection || r.endpoint != a.exchangeEndpoint() || r.generation != a.core.Generation() {
		if r != nil {
			if cancel := a.freeData().readCancels["automaticWithdrawal"]; cancel != nil {
				cancel()
			}
			if cancel := a.freeData().readCancels["automaticWithdrawalAddress"]; cancel != nil {
				cancel()
			}
		}
		r = &automaticWithdrawalUI{source: source, coin: receive, connection: connection, endpoint: a.exchangeEndpoint(), generation: a.core.Generation()}
		u.withdrawal = r
	}
	return r, true
}

func automaticWithdrawalNetworkKey(network freeCoinWithdrawNetwork) string {
	return strings.Join([]string{network.Chain, network.Network, network.ContractAddress}, "|")
}

func automaticWithdrawalWalletKey(destination wizardDestination) string {
	return destination.AccountID + "|" + destination.AssetID
}

func (a *App) automaticWithdrawalMatches(r *automaticWithdrawalUI, network freeCoinWithdrawNetwork, destination wizardDestination) bool {
	account, owned := a.account(destination.AccountID)
	if destination.Unregistered || !owned || account.Hidden || account.GroupIndex() != r.source.GroupIndex() || network.State != "ready" || network.AccountID != account.ID || destination.Coin != r.coin || network.Address != account.Address || destination.Address != account.Address || destination.Network != account.Network || network.Network != account.Network || destination.Chain != network.Chain {
		return false
	}
	for _, asset := range a.network(account.Network).Assets {
		if asset.ID != destination.AssetID || exchange.LedgerAsset(asset).Symbol != r.coin {
			continue
		}
		if asset.Contract == "" || network.ContractAddress == "" {
			return asset.Contract == "" && network.ContractAddress == ""
		}
		return exchange.ContractMatches(account.Network, asset.Contract, network.ContractAddress)
	}
	return false
}

func (a *App) automaticSwapDestination() (wizardDestination, bool) {
	r, current := a.automaticSwapWithdrawalState()
	if !current || r.page == nil || r.reason != "" || time.Since(r.at) < 0 || time.Since(r.at) >= time.Minute {
		return wizardDestination{}, false
	}
	for _, destination := range r.page.Destinations {
		if automaticWithdrawalWalletKey(destination) != a.fields["autoSwapDestination"] {
			continue
		}
		for _, network := range r.page.Networks {
			if automaticWithdrawalNetworkKey(network) == a.fields["autoSwapWithdrawalNetwork"] && a.automaticWithdrawalMatches(r, network, destination) {
				return destination, true
			}
		}
	}
	return wizardDestination{}, false
}

func (a *App) automaticWithdrawalEligible(destination wizardDestination) bool {
	r, valid := a.automaticSwapWithdrawalState()
	if !valid || r.address == nil || r.addressScope != freeWithdrawalScope(destination) || time.Since(r.addressAt) < 0 || time.Since(r.addressAt) >= time.Minute {
		return false
	}
	v := r.address
	return v.State == "listed" && v.Verified != nil && *v.Verified && v.ReadError == "" && v.Coin == destination.Coin && v.Chain == destination.Chain && v.Address == destination.Address
}

func (a *App) automaticWithdrawalDestinationOptions(r *automaticWithdrawalUI) []webui.Option {
	options := []webui.Option{}
	if r.page == nil {
		return options
	}
	for _, destination := range r.page.Destinations {
		for _, network := range r.page.Networks {
			if automaticWithdrawalNetworkKey(network) != a.fields["autoSwapWithdrawalNetwork"] || !a.automaticWithdrawalMatches(r, network, destination) {
				continue
			}
			account, _ := a.account(destination.AccountID)
			options = append(options, webui.Option{ID: automaticWithdrawalWalletKey(destination), Text: a.accountScopeTitle(account) + " · " + destination.NetworkName + " · " + destination.Address})
			break
		}
	}
	return options
}

func (a *App) automaticWithdrawalField(key string) {
	r, current := a.automaticSwapWithdrawalState()
	if key == "autoSwapWithdrawalNetwork" {
		delete(a.fields, "autoSwapDestination")
		if current {
			if choices := a.automaticWithdrawalDestinationOptions(r); len(choices) == 1 {
				a.fields["autoSwapDestination"] = choices[0].ID
			}
		}
	}
	if current {
		r.address, r.addressScope, r.addressAt = nil, "", time.Time{}
		r.addressSerial++
		r.addressLoading = false
		if r.addressCtx != nil {
			if cancel := a.freeData().readCancels["automaticWithdrawalAddress"]; cancel != nil {
				cancel()
			}
		}
	}
}

func (a *App) automaticWithdrawalNodes(locked bool) []webui.Node {
	if u := a.bybitAutomaticData(); automaticSwapActive(u) && u.result != nil {
		// The approved destination remains visible while the immutable flow runs,
		// even after the separate preflight observations have expired.
		result := u.result
		walletTitle := "Selected owned wallet"
		if account, owned := a.account(result.TargetAccountID); owned {
			walletTitle = a.accountScopeTitle(account)
		}
		network := a.combo("autoSwapWithdrawalNetwork", "Withdrawal network", []webui.Option{{ID: result.WithdrawalChain, Text: a.network(result.WithdrawalNetwork).Name + " · " + result.WithdrawalChain}})
		wallet := a.combo("autoSwapDestination", "Withdrawal wallet", []webui.Option{{ID: result.TargetAccountID, Text: walletTitle + " · " + result.ReturnAddress}})
		network.Value, wallet.Value = result.WithdrawalChain, result.TargetAccountID
		network.Disabled, wallet.Disabled = true, true
		return []webui.Node{row(network, wallet), node("address", "autoSwapReturnAddress", "Withdrawal address", result.ReturnAddress), label("This withdrawal destination is fixed for the active swap. Bybit eligibility is rechecked before withdrawal.")}
	}
	r, current := a.automaticSwapWithdrawalState()
	networkOptions, walletOptions := []webui.Option{}, []webui.Option{}
	status := "Select a Spot market and direction to read Bybit withdrawal networks."
	if current {
		status = "Withdrawal networks have not been loaded yet."
		if r.loading {
			status = "Reading Bybit withdrawal networks…"
		} else if r.reason != "" {
			status = r.reason
		} else if r.page != nil {
			status = "Select a withdrawal network and owned wallet. Bybit eligibility is checked before Estimate."
			if len(r.page.Networks) == 0 {
				status = "Bybit has no supported withdrawal network with an owned wallet for " + r.coin + "."
			}
			registered, withdrawOnly := map[string]bool{}, map[string]bool{}
			for _, network := range r.page.Networks {
				if network.State != "ready" {
					continue
				}
				key := automaticWithdrawalNetworkKey(network)
				for _, destination := range r.page.Destinations {
					if destination.AccountID != network.AccountID || destination.Chain != network.Chain || destination.Network != network.Network || destination.Address != network.Address {
						continue
					}
					if destination.Unregistered {
						withdrawOnly[key] = true
					} else if a.automaticWithdrawalMatches(r, network, destination) {
						registered[key] = true
					}
				}
			}
			seen := map[string]bool{}
			for _, network := range r.page.Networks {
				key := automaticWithdrawalNetworkKey(network)
				if seen[key] {
					continue
				}
				seen[key] = true
				name := network.NetworkName
				if name == "" {
					name = network.ChainType
				}
				if name == "" {
					name = network.Chain
				}
				if name == "" {
					name = "Unidentified network"
				}
				if !registered[key] {
					state, reason := network.State, network.Reason
					switch {
					case withdrawOnly[key]:
						state, reason = "Withdraw only", "This token is available in Withdraw from Funding. Automatic Swap requires an eligible wallet asset."
					case state == "ready":
						state, reason = "unavailable", "No registered owned wallet supports this Bybit withdrawal network for "+r.coin+"."
					case reason == "":
						reason = "This withdrawal network is unavailable."
					}
					name += " · " + state
					if key == a.fields["autoSwapWithdrawalNetwork"] {
						status = reason
					}
				}
				networkOptions = append(networkOptions, webui.Option{ID: key, Text: name + " · " + network.Chain})
			}
			walletOptions = a.automaticWithdrawalDestinationOptions(r)
		}
	}
	network, wallet := a.combo("autoSwapWithdrawalNetwork", "Withdrawal network", networkOptions), a.combo("autoSwapDestination", "Withdrawal wallet", walletOptions)
	network.Disabled, wallet.Disabled = locked || !current || len(networkOptions) == 0, locked || !current || len(walletOptions) == 0
	nodes := []webui.Node{row(network, wallet), a.button("autoSwapRefreshWithdrawal", "Refresh withdrawal routes", locked || !current), label(status)}
	if destination, selected := a.automaticSwapDestination(); selected {
		nodes = append(nodes, node("address", "autoSwapReturnAddress", "Withdrawal address", destination.Address))
		message := "Checking this exact withdrawal address and network with Bybit…"
		if r.address != nil && r.addressScope == freeWithdrawalScope(destination) && time.Since(r.addressAt) >= 0 && time.Since(r.addressAt) < time.Minute {
			message = "Bybit withdrawal eligibility: " + r.address.State
			if r.address.Verified != nil {
				if *r.address.Verified {
					message += " · verified"
				} else {
					message += " · unverified"
				}
			}
			if r.address.Reason != "" {
				message += ". " + r.address.Reason
			}
			if r.address.ReadError != "" {
				message += ". " + safeError(ipc.NewRequestError(r.address.ReadError))
			}
		}
		nodes = append(nodes, label(message))
	}
	return nodes
}

func (a *App) nextBybitAutomaticWithdrawal() bool {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || !a.bybitAutomaticScreen() || automaticSwapActive(a.bybitAutomaticData()) {
		return false
	}
	r, current := a.automaticSwapWithdrawalState()
	if !current {
		return false
	}
	if !r.loading && (r.at.IsZero() || time.Since(r.at) >= 30*time.Second) {
		return a.startAutomaticWithdrawalRoutes(false)
	}
	destination, selected := a.automaticSwapDestination()
	if selected && !r.addressLoading && (r.addressScope != freeWithdrawalScope(destination) || r.addressAt.IsZero() || time.Since(r.addressAt) >= 30*time.Second) {
		return a.startAutomaticWithdrawalAddress(destination)
	}
	return false
}

func (a *App) startAutomaticWithdrawalRoutes(user bool) bool {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || !a.bybitAutomaticScreen() || automaticSwapActive(a.bybitAutomaticData()) {
		return false
	}
	u, rValid := a.automaticSwapWithdrawalState()
	if !rValid || u.loading {
		return false
	}
	r, epoch, generation := a.bybitAutomaticData(), a.epoch, a.core.Generation()
	u.loading, u.serial = true, u.serial+1
	serial := u.serial
	ctx, cancel := a.freeReadContext("automaticWithdrawal")
	u.ctx = ctx
	a.render()
	go func() {
		var page freeCoinWithdrawResponse
		err := a.callExchangeRead(ctx, generation, "exchangeWithdrawOptions", map[string]any{"coin": u.coin, "sourceAccountId": u.source.ID, "existingFunds": true, "coinBased": true}, &page)
		a.ui.Dispatch(func() {
			defer cancel()
			if u.serial != serial {
				return
			}
			u.loading = false
			if a.closed || a.epoch != epoch || a.autoSwap != r || r.withdrawal != u {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			current, valid := a.automaticSwapWithdrawalState()
			if ctx.Err() != nil || !valid || current != u || a.active != "exchange" || !a.bybitAutomaticScreen() || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || automaticSwapActive(r) {
				return
			}
			if err == nil && !validFreeCoinWithdrawal(page, u.coin) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err == nil {
				for _, destination := range page.Destinations {
					account, owned := a.account(destination.AccountID)
					if !owned || account.Hidden || account.GroupIndex() != u.source.GroupIndex() || account.Network != destination.Network || account.Address != destination.Address || destination.Coin != u.coin {
						err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
						break
					}
				}
			}
			u.at, u.reason = time.Now(), ""
			if err != nil {
				u.page = nil
				u.reason = safeError(err)
				if user {
					a.reportError("Reading automatic withdrawal routes", err)
				}
			} else {
				u.page = &page
			}
			if r.result != nil && r.result.State == "QUOTED" && !a.automaticSwapQuoteBound(r) {
				r.revision++
				r.result = nil
			}
			a.render()
		})
	}()
	return true
}

func (a *App) startAutomaticWithdrawalAddress(destination wizardDestination) bool {
	r, current := a.automaticSwapWithdrawalState()
	if !current || r.addressLoading {
		return false
	}
	u, epoch, generation := a.bybitAutomaticData(), a.epoch, a.core.Generation()
	r.addressLoading, r.addressSerial = true, r.addressSerial+1
	serial, scope := r.addressSerial, freeWithdrawalScope(destination)
	ctx, cancel := a.freeReadContext("automaticWithdrawalAddress")
	r.addressCtx = ctx
	a.render()
	go func() {
		var address freeWithdrawalAddress
		err := a.callAt(generation, "exchangeWithdrawalAddressStatus", map[string]string{"accountId": destination.AccountID, "assetId": destination.AssetID}, &address)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.addressSerial != serial {
				return
			}
			r.addressLoading = false
			if a.closed || a.epoch != epoch || a.autoSwap != u || u.withdrawal != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			current, valid := a.automaticSwapWithdrawalState()
			selected, selectedOK := a.automaticSwapDestination()
			if ctx.Err() != nil || !valid || current != r || !selectedOK || freeWithdrawalScope(selected) != scope || a.active != "exchange" || !a.bybitAutomaticScreen() || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || automaticSwapActive(u) {
				return
			}
			at, timeErr := time.Parse(time.RFC3339Nano, address.ObservedAt)
			if err == nil && (address.Coin != destination.Coin || address.Chain != destination.Chain || address.Address != destination.Address || timeErr != nil || time.Since(at) < -5*time.Second || time.Since(at) >= 2*time.Minute) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err != nil {
				address = freeWithdrawalAddress{State: "unknown", ReadError: ipc.ClassifyErrorCode(err), Reason: safeError(err)}
			}
			r.address, r.addressScope, r.addressAt = &address, scope, time.Now()
			if u.result != nil && u.result.State == "QUOTED" && !a.automaticSwapQuoteBound(u) {
				u.revision++
				u.result = nil
			}
			a.render()
		})
	}()
	return true
}

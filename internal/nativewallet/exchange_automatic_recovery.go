package nativewallet

import (
	"strconv"
	"strings"
	"time"

	"localwallet/internal/exchange"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/webui"
)

type automaticSwapOriginalDeposit struct {
	ID, SourceAccountID, SourceAssetID, Amount, SourceCoin string
}

type automaticSwapSavedUI struct {
	swaps            []bybitAutomaticSwapResult
	unavailableSwaps []bybitAutomaticSwapResult
	deposits         []automaticSwapOriginalDeposit
	checked          time.Time
	loading          bool
	serial           uint64
	reason           string
	unavailable      int
}

func automaticSwapResumable(r *bybitAutomaticSwapUI) bool {
	if r == nil || r.result == nil || automaticSwapActive(r) || r.checking || r.driving || r.result.State != "STOPPED" && r.result.State != "CANCELLED" {
		return false
	}
	// Durable workflows retain their original deposit ID even when unsigned.
	// A preflight stopped without any original ID has no saved policy to resume.
	// Starting that attempt again requires a fresh estimate after its blocker resolves.
	result := r.result
	if result.Stage == 1 && result.Progress == 0 && result.OriginalDepositID == "" && len(result.Steps) == 5 {
		for _, step := range result.Steps {
			if step.OperationID != "" {
				return true
			}
		}
		return false
	}
	return true
}

func (a *App) automaticSwapSavedNodes(locked bool) []webui.Node {
	r := &a.bybitAutomaticData().saved
	nodes := []webui.Node{a.button("autoSwapRefreshSaved", "Refresh saved automatic swaps", locked || r.loading)}
	if r.loading {
		nodes = append(nodes, label("Reading saved automatic swaps…"))
	} else if r.reason != "" {
		nodes = append(nodes, label(r.reason))
	}
	for _, saved := range r.swaps {
		controls := []webui.Node{label(saved.Symbol + " · " + saved.Amount + " " + saved.SourceCoin + " · " + saved.State), a.button("autoSwapOpen/"+saved.ID, "Open saved swap", locked)}
		if automaticSwapDeletable(saved) && (a.autoSwap == nil || a.autoSwap.result == nil || a.autoSwap.result.ID != saved.ID) {
			controls = append(controls, a.button("autoSwapDelete/"+saved.ID, "Delete pending swap", locked || automaticSwapActive(a.autoSwap)))
		}
		nodes = append(nodes, row(controls...))
	}
	for _, saved := range r.unavailableSwaps {
		if !a.unavailableSavedAutomaticSwap(saved) {
			continue
		}
		controls := []webui.Node{label(saved.Symbol + " · " + saved.Amount + " " + saved.SourceCoin + " · unavailable with current wallets or assets")}
		if a.deletableAutomaticSwap(saved) {
			controls = append(controls, a.button("autoSwapDelete/"+saved.ID, "Delete pending swap", locked || automaticSwapActive(a.autoSwap)))
		}
		nodes = append(nodes, row(controls...))
	}
	if len(r.deposits) > 0 {
		options := []webui.Option{{ID: "new", Text: "Send a new deposit"}}
		for _, deposit := range r.deposits {
			account, _ := a.account(deposit.SourceAccountID)
			options = append(options, webui.Option{ID: deposit.ID, Text: deposit.Amount + " " + deposit.SourceCoin + " · " + a.network(account.Network).Name + " · " + deposit.ID})
		}
		choice := a.combo("autoSwapOriginalDeposit", "Deposit to use", options)
		if choice.Value == "" {
			choice.Value = "new"
		}
		choice.Disabled = locked
		nodes = append(nodes, choice)
	}
	if a.fields["autoSwapOriginalDeposit"] != "" {
		nodes = append(nodes, label("Using the selected original deposit. Its source and amount stay fixed. Estimate and Execute review the remaining swap and withdrawal without sending another deposit."))
	}
	return nodes
}

func (r *automaticSwapSavedUI) updateUnavailableReason() {
	r.unavailable = len(r.unavailableSwaps)
	r.reason = ""
	if r.unavailable == 0 {
		return
	}
	wording := " saved automatic swaps are unavailable"
	if r.unavailable == 1 {
		wording = " saved automatic swap is unavailable"
	}
	r.reason = strconv.Itoa(r.unavailable) + wording + " with the current wallets or assets. Original records are retained; unavailable swaps cannot be opened or resumed here."
}

func (a *App) validSavedAutomaticSwap(saved bybitAutomaticSwapResult) bool {
	source, sourceOK := a.account(saved.SourceAccountID)
	target, targetOK := a.account(saved.TargetAccountID)
	if !sourceOK || !targetOK || source.GroupIndex() != target.GroupIndex() || target.Address != saved.ReturnAddress || target.Network != saved.WithdrawalNetwork {
		return false
	}
	destination := wizardDestination{AccountID: target.ID, AssetID: saved.TargetAssetID, Address: target.Address, Network: target.Network, Chain: saved.WithdrawalChain}
	if !validAutomaticSwapResult(saved, source.ID, saved.SourceAssetID, saved.TargetAssetID, destination) || len(saved.ID) > 128 || strings.ContainsAny(saved.ID, "/\x00\r\n") {
		return false
	}
	sourceAsset, targetAsset := false, false
	for _, asset := range a.network(source.Network).Assets {
		if asset.ID == saved.SourceAssetID && exchange.LedgerAsset(asset).Symbol == saved.SourceCoin && wizardPositive(saved.Amount, asset.Decimals) {
			sourceAsset = true
		}
	}
	for _, asset := range a.network(target.Network).Assets {
		if asset.ID == saved.TargetAssetID && exchange.LedgerAsset(asset).Symbol == saved.TargetCoin {
			targetAsset = true
		}
	}
	return sourceAsset && targetAsset
}

func (a *App) validAutomaticOriginalDeposit(deposit automaticSwapOriginalDeposit) bool {
	account, owned := a.account(deposit.SourceAccountID)
	if !owned || deposit.ID == "" || len(deposit.ID) > 128 || strings.ContainsAny(deposit.ID, "/\x00\r\n") {
		return false
	}
	for _, asset := range a.network(account.Network).Assets {
		if asset.ID == deposit.SourceAssetID && exchange.LedgerAsset(asset).Symbol == deposit.SourceCoin && wizardPositive(deposit.Amount, asset.Decimals) {
			return true
		}
	}
	return false
}

// A frozen historical wallet/asset definition can be unavailable in today's
// registry without making its encrypted record corrupt. Such rows remain
// in storage and never become selectable or executable in this session.
func (a *App) unavailableSavedAutomaticSwap(saved bybitAutomaticSwapResult) bool {
	if saved.ID == "" || len(saved.ID) > 128 || strings.ContainsAny(saved.ID, "/\x00\r\n") || saved.SourceAccountID == "" || saved.TargetAccountID == "" || saved.SourceAssetID == "" || saved.TargetAssetID == "" || saved.SourceCoin == "" || saved.TargetCoin == "" || saved.ReturnAddress == "" || saved.WithdrawalNetwork == "" || !strings.HasPrefix(saved.TargetAssetID, saved.WithdrawalNetwork+":") || !wizardPositive(saved.Amount, 36) {
		return false
	}
	destination := wizardDestination{AccountID: saved.TargetAccountID, AssetID: saved.TargetAssetID, Address: saved.ReturnAddress, Network: saved.WithdrawalNetwork, Chain: saved.WithdrawalChain}
	if !validAutomaticSwapResult(saved, saved.SourceAccountID, saved.SourceAssetID, saved.TargetAssetID, destination) {
		return false
	}
	base, quote, pair := bybit.SpotPair(saved.Symbol)
	if !pair || saved.Side != "Buy" && saved.Side != "Sell" || saved.Side == "Buy" && (saved.SourceCoin != quote || saved.TargetCoin != base) || saved.Side == "Sell" && (saved.SourceCoin != base || saved.TargetCoin != quote) {
		return false
	}
	source, sourceOK := a.account(saved.SourceAccountID)
	target, targetOK := a.account(saved.TargetAccountID)
	if sourceOK && !strings.HasPrefix(saved.SourceAssetID, source.Network+":") || targetOK && (target.Address != saved.ReturnAddress || target.Network != saved.WithdrawalNetwork) || sourceOK && targetOK && source.GroupIndex() != target.GroupIndex() {
		return false
	}
	return !a.validSavedAutomaticSwap(saved)
}

// Loading and opening durable records are read-only. Only an explicit Resume
// action may ask the backend to approve remaining stages and enable driving.
func (a *App) startAutomaticSwapSavedRead(user bool) bool {
	if a.closed || a.busy || a.background || a.state.Locked || !a.state.RecoveryConfirmed || a.active != "exchange" || !a.bybitAutomaticScreen() {
		return false
	}
	u := a.bybitAutomaticData()
	r := &u.saved
	if automaticSwapActive(u) || r.loading || !user && !r.checked.IsZero() && time.Since(r.checked) < time.Minute {
		return false
	}
	r.loading, r.serial = true, r.serial+1
	serial, epoch, generation, endpoint := r.serial, a.epoch, a.core.Generation(), a.exchangeEndpoint()
	ctx, cancel := a.freeReadContext("automaticSwapSaved")
	a.render()
	go func() {
		var out struct {
			Swaps    []bybitAutomaticSwapResult
			Deposits []automaticSwapOriginalDeposit
		}
		err := a.callExchangeRead(ctx, generation, "exchangeAutomaticSwapList", struct{}{}, &out)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.serial != serial {
				return
			}
			r.loading = false
			if a.closed || a.epoch != epoch || a.autoSwap != u || ctx.Err() != nil {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			if a.state.Locked || a.busy || a.background || a.active != "exchange" || !a.bybitAutomaticScreen() || endpoint != a.exchangeEndpoint() || automaticSwapActive(u) {
				return
			}
			seen := map[string]bool{}
			compatible := []bybitAutomaticSwapResult{}
			unavailable := []bybitAutomaticSwapResult{}
			if err == nil && (len(out.Swaps) > 100 || len(out.Deposits) > 64) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			if err == nil {
				for _, saved := range out.Swaps {
					if seen[saved.ID] || !a.validSavedAutomaticSwap(saved) {
						if !seen[saved.ID] && a.unavailableSavedAutomaticSwap(saved) {
							seen[saved.ID] = true
							unavailable = append(unavailable, saved)
							continue
						}
						err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
						break
					}
					seen[saved.ID] = true
					compatible = append(compatible, saved)
				}
				for _, deposit := range out.Deposits {
					if seen[deposit.ID] || !a.validAutomaticOriginalDeposit(deposit) {
						err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
						break
					}
					seen[deposit.ID] = true
				}
			}
			r.checked, r.reason = time.Now(), ""
			if err != nil {
				r.reason = "Saved automatic swaps could not be loaded. " + safeError(err)
				if user {
					a.reportError("Read saved automatic swaps", err)
				}
			} else {
				r.swaps, r.deposits, r.unavailableSwaps = compatible, out.Deposits, unavailable
				r.updateUnavailableReason()
			}
			a.render()
		})
	}()
	return true
}

func (a *App) selectAutomaticOriginalDeposit(id string) {
	r := a.bybitAutomaticData()
	if automaticSwapActive(r) {
		return
	}
	if id == "new" {
		delete(a.fields, "autoSwapOriginalDeposit")
		delete(a.fields, "autoSwapAmount")
	} else {
		found := false
		for _, deposit := range r.saved.deposits {
			if deposit.ID == id && a.validAutomaticOriginalDeposit(deposit) {
				a.fields["autoSwapOriginalDeposit"], a.fields["autoSwapAccount"], a.fields["autoSwapSourceAsset"], a.fields["autoSwapAmount"] = deposit.ID, deposit.SourceAccountID, deposit.SourceAssetID, deposit.Amount
				a.fields["autoSwapSide"] = "Sell"
				if deposit.SourceCoin == "USDT" || deposit.SourceCoin == "USDC" {
					a.fields["autoSwapSide"] = "Buy"
				}
				found = true
				break
			}
		}
		if !found {
			return
		}
	}
	r.result, r.reason, r.revision = nil, "", r.revision+1
	delete(a.fields, "autoSwapWithdrawalNetwork")
	delete(a.fields, "autoSwapDestination")
	a.render()
}

func (a *App) openSavedAutomaticSwap(id string) {
	r := a.bybitAutomaticData()
	if automaticSwapActive(r) || r.checking {
		return
	}
	for _, saved := range r.saved.swaps {
		if saved.ID != id || !a.validSavedAutomaticSwap(saved) {
			continue
		}
		copy := saved
		copy.Steps = append([]bybitAutomaticSwapStep(nil), saved.Steps...)
		r.result, r.generation, r.driving, r.uncertain, r.reason = &copy, a.core.Generation(), false, false, ""
		r.pending = nil
		r.idleStopped = false
		a.trackAutomaticIdle(r)
		r.connection, _, _ = a.freeTrackingStatus()
		r.endpoint = a.exchangeEndpoint()
		a.fields["autoSwapAccount"], a.fields["autoSwapSourceAsset"], a.fields["autoSwapAmount"] = saved.SourceAccountID, saved.SourceAssetID, saved.Amount
		a.fields["autoSwapMarket"], a.fields["autoSwapSide"] = saved.Symbol, saved.Side
		a.fields["autoSwapOriginalDeposit"] = saved.OriginalDepositID
		a.automaticSwapCall("exchangeAutomaticSwapStatus", "Open saved automatic swap", false)
		return
	}
}

package nativewallet

import (
	"strconv"
	"strings"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

// These public DTOs carry an estimate and original operation IDs, never signing
// authority. Only the coordinator calculates or advances the approved amounts.
type bybitAutomaticSwapStep struct {
	Number                            int
	Label, State, OperationID, Detail string
}

type bybitAutomaticSwapResult struct {
	ID, State                                            string
	Stage, Progress                                      int
	SourceAccountID, SourceAssetID, TargetAssetID        string
	SourceCoin, TargetCoin, Amount, ReturnAddress        string
	EstimatedOutput, MinimumOutput, DepositFee, TradeFee string
	MaximumWithdrawalFee, ExpiresAt, Code, Message       string
	Steps                                                []bybitAutomaticSwapStep
}

type bybitAutomaticSwapUI struct {
	result                      *bybitAutomaticSwapResult
	generation, revision        uint64
	starting, checking, driving bool
	uncertain                   bool
	lastTick                    time.Time
	reason                      string
	connection                  freeTrackingConnection
	endpoint                    string
}

func (a *App) bybitAutomaticData() *bybitAutomaticSwapUI {
	if a.autoSwap == nil {
		a.autoSwap = &bybitAutomaticSwapUI{generation: a.core.Generation()}
	}
	return a.autoSwap
}

func (a *App) bybitAutomaticScreen() bool {
	return a.selectedExchangeProvider().ID == "bybit" && a.fields["bybitScreen"] == "Automatic Swap"
}

func (a *App) bybitScreenNodes() []webui.Node {
	selected := "Step-by-Step"
	if a.bybitAutomaticScreen() {
		selected = "Automatic Swap"
	}
	return []webui.Node{{Kind: "row", ID: "bybitScreens", Text: "Bybit exchange screens", Value: selected, Children: []webui.Node{
		a.button("bybitScreen/step-by-step", "Step-by-Step", false),
		a.button("bybitScreen/automatic", "Automatic Swap", false),
	}}}
}

func (a *App) bybitScreenAction(id string) bool {
	if !strings.HasPrefix(id, "bybitScreen/") {
		return false
	}
	if a.selectedExchangeProvider().ID != "bybit" || id != "bybitScreen/step-by-step" && id != "bybitScreen/automatic" {
		return true
	}
	a.stopFreeObservationReads()
	a.exchangeRevision++
	a.fields["bybitScreen"] = "Step-by-Step"
	if id == "bybitScreen/automatic" {
		a.fields["bybitScreen"] = "Automatic Swap"
	}
	a.render()
	return true
}

func automaticSwapActive(r *bybitAutomaticSwapUI) bool {
	return r != nil && (r.starting || r.uncertain || r.result != nil && (r.result.State == "RUNNING" || r.result.State == "WAITING"))
}

func (a *App) automaticSwapDefaults() {
	if a.fields["autoSwapAccount"] == "" {
		for _, account := range a.state.Accounts {
			if account.Hidden {
				continue
			}
			for _, asset := range a.network(account.Network).Assets {
				if exchangeAssetAllowed(account, asset) {
					a.fields["autoSwapAccount"] = account.ID
					break
				}
			}
			if a.fields["autoSwapAccount"] != "" {
				break
			}
		}
	}
	account, ok := a.account(a.fields["autoSwapAccount"])
	if !ok {
		return
	}
	for _, asset := range a.network(account.Network).Assets {
		if !exchangeAssetAllowed(account, asset) {
			continue
		}
		if a.fields["autoSwapSourceAsset"] == "" {
			a.fields["autoSwapSourceAsset"] = asset.ID
		}
		if a.fields["autoSwapTargetAsset"] == "" && asset.ID != a.fields["autoSwapSourceAsset"] {
			a.fields["autoSwapTargetAsset"] = asset.ID
		}
	}
	if a.fields["autoSwapSlippage"] == "" {
		a.fields["autoSwapSlippage"] = "0.50"
	}
}

func (a *App) automaticSwapSource() (model.Account, model.Asset, model.Asset, bool) {
	account, ok := a.account(a.fields["autoSwapAccount"])
	if !ok || account.Hidden || account.Address == "" {
		return account, model.Asset{}, model.Asset{}, false
	}
	var source, target model.Asset
	for _, asset := range a.network(account.Network).Assets {
		if !exchangeAssetAllowed(account, asset) {
			continue
		}
		if asset.ID == a.fields["autoSwapSourceAsset"] {
			source = asset
		}
		if asset.ID == a.fields["autoSwapTargetAsset"] {
			target = asset
		}
	}
	return account, source, target, source.ID != "" && target.ID != "" && source.ID != target.ID
}

func (a *App) bybitAutomaticSwapField(key, value string) bool {
	if !strings.HasPrefix(key, "autoSwap") {
		return false
	}
	if a.selectedExchangeProvider().ID != "bybit" || len(value) > 4096 {
		return true
	}
	switch key {
	case "autoSwapAccount", "autoSwapSourceAsset", "autoSwapTargetAsset", "autoSwapAmount", "autoSwapSlippage":
	default:
		return true
	}
	r := a.bybitAutomaticData()
	if automaticSwapActive(r) {
		return true // Active original requests cannot be edited or replaced.
	}
	if a.fields[key] == value {
		return true
	}
	a.fields[key] = value
	r.revision++
	r.result, r.reason = nil, ""
	if key == "autoSwapAccount" {
		delete(a.fields, "autoSwapSourceAsset")
		delete(a.fields, "autoSwapTargetAsset")
		delete(a.fields, "autoSwapAmount")
	}
	a.automaticSwapDefaults()
	a.render()
	return true
}

func automaticSwapQuoteCurrent(r *bybitAutomaticSwapUI, generation uint64) bool {
	if r == nil || r.result == nil || r.generation != generation || r.result.State != "QUOTED" || r.uncertain {
		return false
	}
	expires, err := time.Parse(time.RFC3339, r.result.ExpiresAt)
	return err == nil && time.Now().Before(expires)
}

func (a *App) automaticSwapQuoteBound(r *bybitAutomaticSwapUI) bool {
	if r == nil {
		return false
	}
	connection, _, valid := a.freeTrackingStatus()
	return valid && connection.Connected && connection == r.connection && r.endpoint == a.exchangeEndpoint() && automaticSwapQuoteCurrent(r, a.core.Generation())
}

func automaticSwapSlippage(value string) bool {
	atomic, err := amount.Parse(value, 2)
	if err != nil {
		return false
	}
	limit, err := strconv.ParseUint(atomic, 10, 64)
	return err == nil && limit >= 1 && limit <= 100
}

func (a *App) bybitAutomaticSwapPage() []webui.Node {
	a.automaticSwapDefaults()
	r := a.bybitAutomaticData()
	account, source, _, valid := a.automaticSwapSource()
	connection, _, connected := a.freeTrackingStatus()
	connected = connected && connection.Provider == "bybit" && connection.Connected && !a.state.Locked && a.state.RecoveryConfirmed
	locked := automaticSwapActive(r) || a.busy
	accounts, assets := []webui.Option{}, []webui.Option{}
	for _, owned := range a.state.Accounts {
		if !owned.Hidden {
			accounts = append(accounts, webui.Option{ID: owned.ID, Text: a.network(owned.Network).Name + " · " + a.accountScopeTitle(owned)})
		}
	}
	for _, asset := range a.network(account.Network).Assets {
		if exchangeAssetAllowed(account, asset) {
			assets = append(assets, webui.Option{ID: asset.ID, Text: asset.Symbol})
		}
	}
	wallet := a.combo("autoSwapAccount", "Source wallet / network", accounts)
	from, to := a.combo("autoSwapSourceAsset", "Asset to send", assets), a.combo("autoSwapTargetAsset", "Asset to receive", assets)
	wallet.Disabled, from.Disabled, to.Disabled = locked, locked, locked
	value := a.entry("autoSwapAmount", "Amount to send ("+source.Symbol+")")
	value.InputMode, value.Disabled = "decimal", locked
	positive := valid && wizardPositive(value.Value, source.Decimals)
	if value.Value != "" && !positive {
		value.Error = "Enter a positive amount within the selected asset's decimal precision."
	}
	slippage := a.entry("autoSwapSlippage", "Maximum slippage (%)")
	slippage.InputMode, slippage.Disabled = "decimal", locked
	validSlippage := automaticSwapSlippage(slippage.Value)
	if !validSlippage {
		slippage.Error = "Enter a slippage limit from 0.01% to 1%."
	}
	nodes := []webui.Node{a.exchangeProviderSelector(), heading("Automatic Swap"), label("Send from this wallet, swap through Bybit, and return the received asset to this same wallet address. Review the full flow before Execute."), row(wallet, from, to), node("address", "autoSwapReturnAddress", "Return to original wallet address", account.Address), row(value, slippage)}
	nodes = append(nodes, label("Keep the wallet unlocked while the swap runs. The existing five-minute inactivity lock and closing the app stop future stages; submitted original operations remain recorded."))
	if !connected {
		nodes = append(nodes, label("Connect your Bybit account in Settings → Exchange to estimate and execute an automatic swap."))
	}
	if !valid {
		nodes = append(nodes, label("Select different supported assets on the same owned wallet network. The received asset returns to its original address."))
	}
	nodes = append(nodes, a.button("autoSwapQuote", "Estimate swap", !connected || locked || !positive || !validSlippage))
	if r.result == nil {
		return nodes
	}
	result := r.result
	if r.starting {
		nodes = append(nodes, label("Awaiting approval / starting deposit…"))
	}
	nodes = append(nodes, label("Estimated received: "+result.EstimatedOutput+" "+result.TargetCoin), label("Minimum received: "+result.MinimumOutput+" "+result.TargetCoin), label("Deposit network fee: "+result.DepositFee), label("Estimated trading fee: "+result.TradeFee), label("Maximum withdrawal fee: "+result.MaximumWithdrawalFee+" "+result.TargetCoin))
	if result.State == "QUOTED" {
		nodes = append(nodes, label("Estimate expires: "+result.ExpiresAt), a.button("autoSwapExecute", "Execute", !connected || locked || !a.automaticSwapQuoteBound(r)))
		if !a.automaticSwapQuoteBound(r) && !r.starting {
			nodes = append(nodes, label("This estimate is no longer current. Request a new estimate before Execute."))
		}
	}
	nodes = append(nodes, label("Automatic swap: "+result.State))
	if result.Message != "" {
		nodes = append(nodes, label(result.Message))
	}
	if result.Code != "" {
		nodes = append(nodes, label(safeError(ipc.NewRequestError(result.Code))))
	}
	if r.reason != "" {
		nodes = append(nodes, label(r.reason))
	}
	progress := node("column", "bybitAutomaticProgress", "Automatic swap progress", "0")
	if result.Progress >= 0 && result.Progress <= 5 {
		progress.Value = strconv.Itoa(result.Progress)
	}
	for _, step := range result.Steps {
		status := step.State
		if step.Detail != "" {
			status += " · " + step.Detail
		}
		item := row(label(step.Label), label(status))
		if step.OperationID != "" {
			item.Tooltip = "Original operation: " + step.OperationID
		}
		progress.Children = append(progress.Children, item)
	}
	nodes = append(nodes, progress)
	if result.State != "QUOTED" || r.uncertain {
		nodes = append(nodes, a.button("autoSwapStatus", "Check status", a.busy))
	}
	if automaticSwapActive(r) {
		nodes = append(nodes, a.button("autoSwapCancel", "Stop automatic swap", a.busy), label("Stopping prevents future stages. Submitted original operations remain recorded and may still complete."))
	}
	return nodes
}

func validAutomaticSwapResult(result bybitAutomaticSwapResult, account, source, target, address string) bool {
	if result.ID == "" || result.SourceAccountID != account || result.SourceAssetID != source || result.TargetAssetID != target || result.ReturnAddress != address || result.Stage < 1 || result.Stage > 5 || result.Progress < 0 || result.Progress > 5 || len(result.Steps) != 5 {
		return false
	}
	switch result.State {
	case "QUOTED", "RUNNING", "WAITING", "COMPLETED", "STOPPED", "CANCELLED":
	default:
		return false
	}
	for index, step := range result.Steps {
		if step.Number != index+1 || step.Label == "" {
			return false
		}
	}
	return true
}

func (a *App) bybitAutomaticSwapAction(id string) bool {
	if !strings.HasPrefix(id, "autoSwap") {
		return false
	}
	if a.selectedExchangeProvider().ID != "bybit" || a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy {
		return true
	}
	r := a.bybitAutomaticData()
	if id == "autoSwapQuote" {
		connection, _, connected := a.freeTrackingStatus()
		account, source, target, valid := a.automaticSwapSource()
		if !connected || !connection.Connected || connection.Provider != "bybit" || !valid || automaticSwapActive(r) || !wizardPositive(a.fields["autoSwapAmount"], source.Decimals) || !automaticSwapSlippage(a.fields["autoSwapSlippage"]) {
			return true
		}
		body := map[string]string{"sourceAccountId": account.ID, "sourceAssetId": source.ID, "targetAssetId": target.ID, "amount": a.fields["autoSwapAmount"], "slippage": a.fields["autoSwapSlippage"]}
		revision := r.revision
		endpoint := a.exchangeEndpoint()
		r.result, r.reason = nil, ""
		a.work("Estimate automatic Bybit swap", func(g uint64) (func(), error) {
			var result bybitAutomaticSwapResult
			err := a.callAt(g, "exchangeAutomaticSwapQuote", body, &result)
			requested, _ := amount.Parse(body["amount"], source.Decimals)
			returned, amountErr := amount.Parse(result.Amount, source.Decimals)
			if err == nil && (result.State != "QUOTED" || result.Progress != 0 || amountErr != nil || returned != requested || !validAutomaticSwapResult(result, account.ID, source.ID, target.ID, account.Address)) {
				err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
			}
			return func() {
				current, _, currentValid := a.freeTrackingStatus()
				if a.autoSwap == r && r.revision == revision && currentValid && current == connection && a.exchangeEndpoint() == endpoint {
					r.result, r.generation, r.connection, r.endpoint = &result, g, connection, endpoint
				}
			}, err
		})
		return true
	}
	if r.result == nil || r.generation != a.core.Generation() {
		return true
	}
	switch id {
	case "autoSwapExecute":
		if a.automaticSwapQuoteBound(r) {
			r.starting = true
			a.automaticSwapCall("exchangeAutomaticSwapExecute", "Execute automatic Bybit swap", true)
		}
	case "autoSwapStatus":
		a.automaticSwapCall("exchangeAutomaticSwapStatus", "Read automatic swap status", false)
	case "autoSwapCancel":
		r.driving = false
		a.automaticSwapCall("exchangeAutomaticSwapCancel", "Stop automatic Bybit swap", false)
	}
	return true
}

func (a *App) automaticSwapCall(method, title string, advance bool) {
	r := a.autoSwap
	if r == nil || r.result == nil || a.busy || r.checking {
		return
	}
	prior := *r.result
	r.checking = true
	r.lastTick = time.Now()
	var result bybitAutomaticSwapResult
	a.workWithFeedback(title, func(g uint64) (func(), error) {
		err := a.callAt(g, method, map[string]string{"id": prior.ID}, &result)
		if err == nil && (result.ID != prior.ID || !validAutomaticSwapResult(result, prior.SourceAccountID, prior.SourceAssetID, prior.TargetAssetID, prior.ReturnAddress)) {
			err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		return func() {
			if a.autoSwap != r {
				return
			}
			r.result, r.generation, r.reason, r.uncertain = &result, g, "", false
			if advance {
				r.driving = result.State == "RUNNING" || result.State == "WAITING"
			} else if result.State != "RUNNING" && result.State != "WAITING" {
				r.driving = false
			} else if !r.driving {
				r.reason = "Automatic progression remains stopped. Checking status does not restart it. Stop automatic swap to end future stage authority; original operations remain recorded."
			}
		}, err
	}, func(err error) {
		if a.autoSwap != r {
			return
		}
		r.starting, r.checking = false, false
		r.lastTick = time.Now()
		if err != nil {
			r.driving = false
			r.uncertain = true
			r.reason = "Automatic progression stopped. " + safeError(err) + " Check the original status or stop future stages; no request is resent."
		} else if result.State == "STOPPED" || result.State == "CANCELLED" {
			a.notice("Automatic swap stopped. Original submitted operations remain recorded.")
			if result.State == "STOPPED" && result.Code != "" {
				a.reportError(title, ipc.NewRequestError(result.Code))
			}
		} else if result.State == "COMPLETED" {
			a.notice("Automatic swap completed to the original wallet address.")
		} else {
			a.notice("Automatic swap: " + result.State + ".")
		}
	})
}

func (a *App) nextBybitAutomaticSwap() bool {
	r := a.autoSwap
	if r == nil || !r.driving || r.checking || r.generation != a.core.Generation() || a.busy || a.background || a.closed || a.state.Locked || !a.state.RecoveryConfirmed || r.result == nil || time.Since(r.lastTick) < 5*time.Second {
		return false
	}
	if r.result.State != "RUNNING" && r.result.State != "WAITING" {
		r.driving = false
		return false
	}
	a.automaticSwapCall("exchangeAutomaticSwapTick", "Continue automatic Bybit swap", true)
	return true
}

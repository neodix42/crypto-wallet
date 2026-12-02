package nativewallet

import (
	"strconv"
	"strings"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/vault"
	"localwallet/internal/webui"
)

// These public DTOs carry an estimate and original operation IDs, never signing
// authority. Only the coordinator calculates or advances the approved amounts.
type bybitAutomaticSwapStep struct {
	Number                            int
	Label, State, OperationID, Detail string
}

type bybitAutomaticSwapResult struct {
	ID, State, Symbol, Side                              string
	OriginalDepositID                                    string
	WithdrawalState                                      string `json:"withdrawalState,omitempty"`
	Stage, Progress                                      int
	SourceAccountID, SourceAssetID, TargetAssetID        string
	TargetAccountID, WithdrawalNetwork, WithdrawalChain  string
	SourceCoin, TargetCoin, Amount, ReturnAddress        string
	QuotePrice                                           string
	EstimatedOutput, MinimumOutput, DepositFee, TradeFee string
	MaximumWithdrawalFee, ExpiresAt, Code, Message       string
	Steps                                                []bybitAutomaticSwapStep
	BalanceChecks                                        []vault.AutomaticBalanceCheck
}

type bybitAutomaticSwapUI struct {
	idleStopped                 bool
	withdrawalBootstrap         bool
	pending                     *swapPendingUI
	result                      *bybitAutomaticSwapResult
	generation, revision        uint64
	starting, checking, driving bool
	uncertain                   bool
	lastTick                    time.Time
	reason                      string
	connection                  freeTrackingConnection
	endpoint                    string
	markets                     *freeSpotUI
	withdrawal                  *automaticWithdrawalUI
	saved                       automaticSwapSavedUI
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
	return r != nil && (r.starting || r.uncertain || r.result != nil && (r.result.State == "RUNNING" || r.result.State == "WAITING" || !r.idleStopped && r.result.State != "CANCELLED" && r.result.WithdrawalState == "PENDING"))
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
		if asset.ID == a.fields["autoSwapSourceAsset"] && a.fields["autoSwapSide"] == "" {
			a.fields["autoSwapSide"] = "Sell"
			if asset.Symbol == "USDT" || asset.Symbol == "USDC" {
				a.fields["autoSwapSide"] = "Buy"
			}
		}
	}
	if a.fields["autoSwapSlippage"] == "" {
		a.fields["autoSwapSlippage"] = "0.50"
	}
}

func (a *App) automaticSwapSource() (model.Account, model.Asset, model.Asset, bool) {
	account, source, target, reason := a.automaticSwapRoute()
	return account, source, target, reason == ""
}

func (a *App) bybitAutomaticSwapField(key, value string) bool {
	if !strings.HasPrefix(key, "autoSwap") {
		return false
	}
	if a.selectedExchangeProvider().ID != "bybit" || len(value) > 4096 {
		return true
	}
	switch key {
	case "autoSwapAccount", "autoSwapSourceAsset", "autoSwapMarket", "autoSwapSide", "autoSwapAmount", "autoSwapSlippage", "autoSwapWithdrawalNetwork", "autoSwapDestination", "autoSwapOriginalDeposit":
	default:
		return true
	}
	r := a.bybitAutomaticData()
	if automaticSwapActive(r) {
		return true // Active original requests cannot be edited or replaced.
	}
	if key == "autoSwapOriginalDeposit" {
		a.selectAutomaticOriginalDeposit(value)
		return true
	}
	if a.fields["autoSwapOriginalDeposit"] != "" && (key == "autoSwapAccount" || key == "autoSwapSourceAsset" || key == "autoSwapAmount") {
		return true
	}
	if key == "autoSwapSide" && value != "Buy" && value != "Sell" {
		return true
	}
	if a.fields[key] == value {
		return true
	}
	a.fields[key] = value
	r.revision++
	r.result, r.reason = nil, ""
	r.pending = nil
	if key == "autoSwapAccount" {
		delete(a.fields, "autoSwapSourceAsset")
		delete(a.fields, "autoSwapTargetAsset")
		delete(a.fields, "autoSwapAmount")
	}
	if key == "autoSwapAccount" || key == "autoSwapSourceAsset" || key == "autoSwapMarket" || key == "autoSwapSide" {
		delete(a.fields, "autoSwapWithdrawalNetwork")
		delete(a.fields, "autoSwapDestination")
	}
	a.automaticSwapDefaults()
	if key == "autoSwapWithdrawalNetwork" || key == "autoSwapDestination" {
		a.automaticWithdrawalField(key)
	}
	_, _, target, _ := a.automaticSwapRoute()
	a.fields["autoSwapTargetAsset"] = target.ID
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
	account, source, target, reason := a.automaticSwapRoute()
	destination, selected := a.automaticSwapDestination()
	return valid && connection.Connected && connection == r.connection && r.endpoint == a.exchangeEndpoint() && automaticSwapQuoteCurrent(r, a.core.Generation()) && reason == "" && selected && r.result.Symbol == a.fields["autoSwapMarket"] && r.result.Side == a.fields["autoSwapSide"] && r.result.SourceAccountID == account.ID && r.result.ReturnAddress == destination.Address && r.result.TargetAccountID == destination.AccountID && r.result.WithdrawalNetwork == destination.Network && r.result.WithdrawalChain == destination.Chain && r.result.SourceAssetID == source.ID && r.result.TargetAssetID == target.ID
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
	account, source, target, routeReason := a.automaticSwapRoute()
	valid := routeReason == ""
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
	from := a.combo("autoSwapSourceAsset", "Asset to send", assets)
	market := a.combo("autoSwapMarket", "Spot market", a.automaticSwapMarketOptions())
	side := a.combo("autoSwapSide", "Buy / Sell", []webui.Option{{ID: "Buy", Text: "Buy"}, {ID: "Sell", Text: "Sell"}})
	wallet.Disabled, from.Disabled, market.Disabled, side.Disabled = locked, locked, locked, locked
	wallet.Disabled, from.Disabled = locked || a.fields["autoSwapOriginalDeposit"] != "", locked || a.fields["autoSwapOriginalDeposit"] != ""
	value := a.entry("autoSwapAmount", "Amount to send ("+source.Symbol+")")
	value.InputMode, value.Disabled = "decimal", locked || a.fields["autoSwapOriginalDeposit"] != ""
	positive := source.ID != "" && wizardPositive(value.Value, source.Decimals)
	if value.Value != "" && !positive {
		value.Error = "Enter a positive amount within the selected asset's decimal precision."
	}
	slippage := a.entry("autoSwapSlippage", "Maximum slippage (%)")
	slippage.InputMode, slippage.Disabled = "decimal", locked
	validSlippage := automaticSwapSlippage(slippage.Value)
	if !validSlippage {
		slippage.Error = "Enter a slippage limit from 0.01% to 1%."
	}
	nodes := []webui.Node{a.exchangeProviderSelector(), heading("Automatic Swap"), label("Send from the source wallet, swap through Bybit, and withdraw the received asset to the selected owned wallet and network. Review the full flow before Execute.")}
	nodes = append(nodes, a.automaticSwapSavedNodes(locked)...)
	nodes = append(nodes, row(wallet, from), row(market, side), a.button("autoSwapRefreshMarkets", "Refresh spot markets", locked || a.state.Locked || !a.state.RecoveryConfirmed))
	nodes = append(nodes, a.automaticWithdrawalNodes(locked)...)
	nodes = append(nodes, row(value, slippage))
	nodes = append(nodes, label("Inactivity locking is paused while this swap is active. Manual Lock or closing the app still stops future stages; original operations remain recorded. Ordinary inactivity locking resumes after the swap finishes or is stopped."))
	nodes = append(nodes, a.freeAutomaticReadNodes()...)
	if !connected {
		if connection.Configured {
			nodes = append(nodes, label(exchangeConnectionSummary(a.exchange)))
		} else if r.result != nil && automaticSwapHasOriginal(*r.result) {
			nodes = append(nodes, label("Current Bybit connection verification is unavailable. The original swap and operation IDs remain recorded; check their status without creating another request."))
		} else {
			nodes = append(nodes, label("Connect your Bybit account in Settings → Exchange to estimate and execute an automatic swap."))
		}
	}
	if !valid {
		nodes = append(nodes, label(routeReason))
	} else {
		nodes = append(nodes, label("Asset to receive: "+target.Symbol+" · "+side.Value+" direction. The received asset goes to the selected withdrawal wallet."))
	}
	if markets := a.automaticSwapMarkets(); markets.catalogueLoading {
		nodes = append(nodes, label("Reading Spot markets…"))
	} else if markets.catalogueReason != "" {
		nodes = append(nodes, label(markets.catalogueReason))
	}
	nodes = append(nodes, a.button("autoSwapQuote", "Estimate swap", !connected || locked || !valid || !positive || !validSlippage))
	nodes = append(nodes, a.swapPendingNodes("bybit", r.pending)...)
	if r.result == nil {
		return nodes
	}
	result := r.result
	if r.starting {
		nodes = append(nodes, label("Awaiting approval / starting deposit…"))
	}
	if result.QuotePrice != "" {
		base, quote, valid := bybit.SpotPair(result.Symbol)
		if valid {
			side := "bid"
			if result.Side == "Buy" {
				side = "ask"
			}
			price := node("label", "autoSwapQuotePrice", "Quote price ("+side+"): "+result.QuotePrice+" "+quote+" per "+base, "")
			price.Tooltip = "Original quote reference. Execution uses fresh market observations within the approved bounds."
			nodes = append(nodes, price)
		}
	}
	if result.EstimatedOutput != "" {
		nodes = append(nodes, label("Estimated received: "+result.EstimatedOutput+" "+result.TargetCoin))
	}
	if result.MinimumOutput != "" {
		nodes = append(nodes, label("Minimum received: "+result.MinimumOutput+" "+result.TargetCoin))
	}
	if result.DepositFee != "" {
		nodes = append(nodes, label("Deposit network fee: "+result.DepositFee))
	}
	if result.TradeFee != "" {
		nodes = append(nodes, label("Estimated trading fee: "+result.TradeFee))
	}
	if result.MaximumWithdrawalFee != "" {
		nodes = append(nodes, label("Maximum withdrawal fee: "+result.MaximumWithdrawalFee+" "+result.TargetCoin))
	}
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
	nodes = append(nodes, automaticSwapBalanceCheckNodes(result)...)
	if result.State != "QUOTED" || r.uncertain {
		nodes = append(nodes, a.button("autoSwapStatus", "Check status", a.busy))
	}
	if automaticSwapResumable(r) {
		nodes = append(nodes, a.button("autoSwapResume", "Resume automatic swap", a.busy || !connected), label("Resume reviews the original operations and asks for fresh approval for the remaining stages. It does not send another deposit."))
	}
	if automaticSwapActive(r) {
		nodes = append(nodes, a.button("autoSwapCancel", "Stop automatic swap", a.busy), label("Stopping prevents future stages. Submitted original operations remain recorded and may still complete."))
	}
	if automaticSwapDeletable(*result) {
		nodes = append(nodes, a.button("autoSwapDelete/"+result.ID, "Delete pending swap", a.busy || r.checking || r.starting))
	}
	return nodes
}

func validAutomaticSwapResult(result bybitAutomaticSwapResult, account, source, target string, destination wizardDestination) bool {
	if result.ID == "" || !vault.ValidAutomaticQuotePrice(result.QuotePrice) || result.SourceAccountID != account || result.SourceAssetID != source || result.TargetAssetID != target || result.TargetAccountID != destination.AccountID || result.ReturnAddress != destination.Address || result.WithdrawalNetwork != destination.Network || result.WithdrawalChain != destination.Chain || result.Stage < 1 || result.Stage > 5 || result.Progress < 0 || result.Progress > 5 || len(result.Steps) != 5 {
		return false
	}
	switch result.State {
	case "QUOTED", "RUNNING", "WAITING", "COMPLETED", "STOPPED", "CANCELLED":
	default:
		return false
	}
	if result.WithdrawalState != "" {
		if result.Stage != 5 || result.Progress < 4 || result.State == "QUOTED" || result.Steps[4].OperationID == "" {
			return false
		}
		switch result.WithdrawalState {
		case "PENDING", "FAILED", "UNACKNOWLEDGED", "UNSIGNED":
			if result.Progress != 4 || result.State == "COMPLETED" {
				return false
			}
		case "CONFIRMED":
			if result.State != "COMPLETED" || result.Progress != 5 {
				return false
			}
		default:
			return false
		}
	}
	for index, step := range result.Steps {
		if step.Number != index+1 || step.Label == "" {
			return false
		}
	}
	if len(result.BalanceChecks) > 4 {
		return false
	}
	seen := map[int]bool{}
	for _, check := range result.BalanceChecks {
		if seen[check.Stage] || !vault.ValidAutomaticBalanceCheck(check) {
			return false
		}
		seen[check.Stage] = true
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
	if strings.HasPrefix(id, "autoSwapDelete/") {
		a.deletePendingAutomaticSwap(strings.TrimPrefix(id, "autoSwapDelete/"))
		return true
	}
	if id == "autoSwapRefreshSaved" {
		a.startAutomaticSwapSavedRead(true)
		return true
	}
	if strings.HasPrefix(id, "autoSwapOpen/") {
		a.openSavedAutomaticSwap(strings.TrimPrefix(id, "autoSwapOpen/"))
		return true
	}
	if id == "autoSwapRefreshWithdrawal" {
		a.startAutomaticWithdrawalRoutes(true)
		return true
	}
	if id == "autoSwapRefreshMarkets" {
		a.startBybitAutomaticMarkets(true)
		return true
	}
	if id == "autoSwapQuote" {
		connection, _, connected := a.freeTrackingStatus()
		account, source, target, valid := a.automaticSwapSource()
		destination, selected := a.automaticSwapDestination()
		if !connected || !connection.Connected || connection.Provider != "bybit" || !valid || !selected || automaticSwapActive(r) || !wizardPositive(a.fields["autoSwapAmount"], source.Decimals) || !automaticSwapSlippage(a.fields["autoSwapSlippage"]) {
			return true
		}
		body := map[string]string{"sourceAccountId": account.ID, "sourceAssetId": source.ID, "targetAccountId": destination.AccountID, "targetAssetId": target.ID, "withdrawalChain": destination.Chain, "amount": a.fields["autoSwapAmount"], "slippage": a.fields["autoSwapSlippage"], "symbol": a.fields["autoSwapMarket"], "side": a.fields["autoSwapSide"]}
		if original := a.fields["autoSwapOriginalDeposit"]; original != "" {
			body["originalDepositId"] = original
		}
		revision := r.revision
		endpoint := a.exchangeEndpoint()
		r.result, r.reason = nil, ""
		r.pending = nil
		a.work("Estimate automatic Bybit swap", func(g uint64) (func(), error) {
			var result bybitAutomaticSwapResult
			err := a.callAt(g, "exchangeAutomaticSwapQuote", body, &result)
			requested, _ := amount.Parse(body["amount"], source.Decimals)
			returned, amountErr := amount.Parse(result.Amount, source.Decimals)
			if err == nil && (result.State != "QUOTED" || result.Progress != 0 || result.OriginalDepositID != body["originalDepositId"] || result.Symbol != body["symbol"] || result.Side != body["side"] || amountErr != nil || returned != requested || !validAutomaticSwapResult(result, account.ID, source.ID, target.ID, destination)) {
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
		r.idleStopped = false
		if a.automaticSwapQuoteBound(r) {
			r.starting = true
			a.automaticSwapCall("exchangeAutomaticSwapExecute", "Execute automatic Bybit swap", true)
		}
	case "autoSwapStatus":
		r.idleStopped = false
		a.automaticSwapCall("exchangeAutomaticSwapStatus", "Read automatic swap status", false)
	case "autoSwapResume":
		r.idleStopped = false
		connection, _, valid := a.freeTrackingStatus()
		if automaticSwapResumable(r) && valid && connection.Provider == "bybit" && connection.Connected {
			r.starting = true
			a.automaticSwapCall("exchangeAutomaticSwapResume", "Resume automatic Bybit swap", true)
		}
	case "autoSwapCancel":
		r.withdrawalBootstrap = false
		r.driving = false
		a.automaticSwapCall("exchangeAutomaticSwapCancel", "Stop automatic Bybit swap", false)
	}
	return true
}

func (a *App) automaticSwapCall(method, title string, advance bool, backgroundRead ...bool) {
	r := a.autoSwap
	if r == nil || r.result == nil || a.busy || r.checking {
		return
	}
	prior := *r.result
	r.checking = true
	r.lastTick = time.Now()
	var result bybitAutomaticSwapResult
	handledPending := false
	quiet := len(backgroundRead) > 0 && backgroundRead[0] && method == "exchangeAutomaticSwapStatus" && !advance
	var quietError error
	a.workWithFeedback(title, func(g uint64) (func(), error) {
		err := a.callAt(g, method, map[string]string{"id": prior.ID}, &result)
		destination := wizardDestination{AccountID: prior.TargetAccountID, AssetID: prior.TargetAssetID, Address: prior.ReturnAddress, Network: prior.WithdrawalNetwork, Chain: prior.WithdrawalChain}
		if err == nil && (result.ID != prior.ID || result.OriginalDepositID != prior.OriginalDepositID || result.Symbol != prior.Symbol || result.Side != prior.Side || !validAutomaticSwapResult(result, prior.SourceAccountID, prior.SourceAssetID, prior.TargetAssetID, destination)) {
			err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		pendingGuard := ipc.PublicErrorCode(err) == "PAYMENT_PENDING" && method == "exchangeAutomaticSwapExecute"
		if err == nil && result.Code == "PAYMENT_PENDING" && automaticSwapHasNoOriginal(result) {
			pendingGuard = true
		}
		if pendingGuard {
			handledPending = true
			response, readErr := a.readSwapPending(g, prior.SourceAccountID)
			return func() {
				if a.autoSwap != r {
					return
				}
				if err == nil {
					r.result = &result
				} else {
					r.result = nil // A known pre-deposit refusal consumes the UI estimate.
					r.revision++
				}
				r.driving, r.uncertain = false, false
				r.pending = a.applySwapPending(prior.SourceAccountID, response, readErr)
				r.reason = "An earlier payment reserves this source wallet. Open its original record before starting another deposit."
			}, nil
		}
		if quiet && err != nil {
			quietError = err
			return nil, nil
		}
		return func() {
			if a.autoSwap != r {
				return
			}
			r.result, r.generation, r.reason, r.uncertain = &result, g, "", false
			r.pending = nil
			if advance {
				r.driving = result.Code == "" && (result.State == "RUNNING" || result.State == "WAITING")
			} else if result.Code != "" || result.State != "RUNNING" && result.State != "WAITING" {
				r.driving = false
			} else if !r.driving {
				if automaticWithdrawalOriginal(result) && result.WithdrawalState == "PENDING" {
					r.reason = "Checking the original acknowledged withdrawal read-only. No replacement request or new approval is needed; Stop ends this tracking."
				} else {
					r.reason = "Automatic progression remains stopped. Checking status does not restart it. Stop the automatic swap, then use Resume automatic swap to review and approve the remaining stages."
				}
			}
		}, err
	}, func(err error) {
		if a.autoSwap != r {
			return
		}
		defer a.trackAutomaticIdle(r)
		if quiet {
			err = quietError
		}
		r.starting, r.checking = false, false
		r.lastTick = time.Now()
		if method == "exchangeAutomaticSwapCancel" && err == nil {
			r.idleStopped = true
		}
		if handledPending {
			r.driving, r.uncertain = false, false
			return
		}
		if err != nil {
			if method == "exchangeAutomaticSwapTick" && automaticWithdrawalOriginal(prior) && prior.WithdrawalState == "" {
				r.withdrawalBootstrap = true
			}
			r.driving = false
			r.uncertain = true
			r.reason = "Automatic progression stopped. " + safeError(err) + " Check the original status or stop future stages; no request is resent."
		} else if result.State == "STOPPED" || result.State == "CANCELLED" {
			r.withdrawalBootstrap = false
			a.notice("Automatic swap stopped. Original submitted operations remain recorded.")
			// Read-only status/open returns the recorded failure for inline
			// display; it is not another failed economic action.
			if advance && result.State == "STOPPED" && result.Code != "" {
				a.reportError(title, ipc.NewRequestError(result.Code))
			}
		} else if result.State == "COMPLETED" {
			r.withdrawalBootstrap = false
			a.notice("Automatic swap completed to the selected withdrawal wallet.")
		} else {
			a.notice("Automatic swap: " + result.State + ".")
		}
	})
}

func (a *App) nextBybitAutomaticSwap() bool {
	r := a.autoSwap
	if a.active == "exchange" && a.bybitAutomaticScreen() && !automaticSwapActive(r) && (r == nil || r.result == nil) {
		if a.startAutomaticSwapSavedRead(false) {
			return true
		}
	}
	if r == nil || r.checking || r.generation != a.core.Generation() || a.busy || a.background || len(a.errorQueue) > 0 || a.closed || a.state.Locked || !a.state.RecoveryConfirmed || r.result == nil || time.Since(r.lastTick) < 5*time.Second {
		return false
	}
	if !r.idleStopped && automaticWithdrawalOriginal(*r.result) && r.result.WithdrawalState == "PENDING" {
		r.withdrawalBootstrap = false
		a.automaticSwapCall("exchangeAutomaticSwapStatus", "Check original Bybit withdrawal status", false, true)
		return true
	}
	if !r.driving {
		if !r.idleStopped && automaticWithdrawalOriginal(*r.result) && r.withdrawalBootstrap {
			r.withdrawalBootstrap = false // A missing acknowledgment hint gets one exact read.
			a.automaticSwapCall("exchangeAutomaticSwapStatus", "Check original Bybit withdrawal status", false, true)
			return true
		}
		return false
	}
	if r.result.Code != "" || r.result.State != "RUNNING" && r.result.State != "WAITING" {
		r.driving = false
		return false
	}
	a.automaticSwapCall("exchangeAutomaticSwapTick", "Continue automatic Bybit swap", true)
	return true
}

func automaticWithdrawalOriginal(result bybitAutomaticSwapResult) bool {
	return result.Stage == 5 && result.Progress == 4 && len(result.Steps) == 5 && result.Steps[4].OperationID != "" && result.State != "COMPLETED" && result.State != "CANCELLED"
}

func automaticSwapHasOriginal(result bybitAutomaticSwapResult) bool {
	if result.OriginalDepositID != "" {
		return true
	}
	for _, step := range result.Steps {
		if step.OperationID != "" {
			return true
		}
	}
	return false
}

// Only the pre-deposit reservation guard can prove that this attempt made no
// original payment. A later-stage failure retains its ordinary uncertainty.
func automaticSwapHasNoOriginal(result bybitAutomaticSwapResult) bool {
	if result.Stage != 1 || result.Progress != 0 || result.OriginalDepositID != "" || len(result.Steps) != 5 {
		return false
	}
	for _, step := range result.Steps {
		if step.OperationID != "" {
			return false
		}
	}
	return result.State == "STOPPED" || result.State == "CANCELLED"
}

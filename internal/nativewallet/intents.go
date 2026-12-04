package nativewallet

import (
	"context"
	"strconv"
	"strings"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/webui"
)

type intentsUI struct {
	idleUncertain                              bool
	reviewing                                  bool
	trackingStopped                            string
	pending                                    *swapPendingUI
	revision, serial                           uint64
	cancel                                     context.CancelFunc
	loading                                    bool
	assets                                     []intentsAsset
	assetsChecked, savedChecked, statusChecked time.Time
	assetsObservedAt                           int64
	saved                                      []intentsFlow
	unavailable                                int
	nextCursor                                 string
	savedIDs                                   map[string]bool
	result                                     *intentsFlow
	uncertain                                  bool
	reason                                     string
	readReasons                                map[string]string
	openingWorkflow                            string
	openingOperation                           *journal.Operation
	checkedFlows                               map[string]intentsFlow
	historyReceipts                            map[string]bool
}

func (a *App) intentsData() *intentsUI {
	if a.intents == nil {
		a.intents = &intentsUI{}
	}
	return a.intents
}

func (a *App) stopIntentsReads() {
	if a.intents == nil {
		return
	}
	a.intents.serial++
	if a.intents.cancel != nil {
		a.intents.cancel()
		a.intents.cancel = nil
	}
	a.intents.loading = false
}

func (a *App) openNearIntents() {
	if a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed {
		return
	}
	if a.active == "intents" {
		a.render()
		return
	}
	a.stopFreeObservationReads()
	a.invalidatePaymentQuote()
	a.intentsData()
	if a.fields["intentsSourceAccount"] == "" {
		if strings.HasPrefix(a.active, "wallet/") {
			if account, ok := a.account(strings.TrimPrefix(a.active, "wallet/")); ok && !account.Hidden {
				a.fields["intentsSourceAccount"] = account.ID
			}
		}
		if a.fields["intentsSourceAccount"] == "" {
			group := a.fields["group"]
			for _, account := range a.state.Accounts {
				if !account.Hidden && rootKey(account.GroupIndex()) == group {
					a.fields["intentsSourceAccount"] = account.ID
					break
				}
			}
		}
	}
	if a.fields["intentsTargetAccount"] == "" {
		a.fields["intentsTargetAccount"] = a.fields["intentsSourceAccount"]
	}
	if a.fields["intentsSlippage"] == "" {
		a.fields["intentsSlippage"] = "0.5"
	}
	a.active = "intents"
	a.render()
}

func (a *App) intentsAction(id, value string) bool {
	if id == "nearIntents" {
		if value == "" {
			a.openNearIntents()
		}
		return true
	}
	if !strings.HasPrefix(id, "intents") {
		return false
	}
	if strings.HasPrefix(id, "intentsOpen/") && value == "" && strings.HasPrefix(a.active, "wallet/") && !a.closed && !a.busy && !a.state.Locked && a.state.RecoveryConfirmed {
		workflow := strings.TrimPrefix(id, "intentsOpen/")
		if account, owned := a.account(strings.TrimPrefix(a.active, "wallet/")); owned {
			for _, operation := range a.walletHistory[account.ID].Local.Operations {
				if a.walletHistory[account.ID].Local.ManagedIntents[operation.Plan.ID] == workflow && a.walletHistoryOperation(account, operation) {
					a.openManagedIntents(workflow, operation)
					break
				}
			}
		}
		return true
	}
	if value != "" || a.active != "intents" || a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed {
		return true
	}
	if strings.HasPrefix(id, "intentsRegister/") {
		a.registerIntentsStorage(strings.TrimPrefix(id, "intentsRegister/"))
		return true
	}
	switch id {
	case "intentsRefreshAssets":
		a.startIntentsRead("assets", true)
	case "intentsRefreshSaved":
		a.startIntentsRead("list", true)
	case "intentsOlder":
		a.startIntentsRead("listMore", true)
	case "intentsQuote":
		a.startIntentsRead("quote", true)
	case "intentsStatus":
		if a.intentsData().openingWorkflow != "" {
			a.startIntentsRead("open", true)
		} else {
			a.startIntentsRead("status", true)
		}
	case "intentsReview":
		a.reviewIntents()
	case "intentsStopTracking":
		a.stopIntentsTracking()
	case "intentsCancelRead":
		a.stopIntentsReads()
		a.intentsData().reason = "The observation was cancelled. Original payments are unchanged."
		a.render()
	case "intentsNew":
		if a.intentsData().uncertain {
			return true
		}
		r := a.intentsData()
		if r.result != nil && nativeIntentsIdleActive(*r.result) && r.trackingStopped != r.result.ID {
			a.stopIntentsTracking(func() { a.clearIntentsDraft(r) })
		} else {
			a.clearIntentsDraft(r)
		}
	default:
		if strings.HasPrefix(id, "intentsOpen/") {
			a.openSavedIntents(strings.TrimPrefix(id, "intentsOpen/"))
		}
	}
	return true
}

func (a *App) intentsField(key, value string) bool {
	if !strings.HasPrefix(key, "intents") {
		return false
	}
	if a.active != "intents" || a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed || len(value) > 4096 || a.intents != nil && (a.intents.uncertain || a.intents.result != nil && a.intents.result.State != "PREVIEW") {
		return true
	}
	switch key {
	case "intentsSourceAccount", "intentsSourceAsset", "intentsTargetAccount", "intentsTargetAsset", "intentsAmount", "intentsSlippage":
	default:
		return true
	}
	if key == "intentsSourceAccount" || key == "intentsTargetAccount" {
		if account, owned := a.account(value); !owned || account.Hidden {
			return true
		}
	}
	if a.fields[key] == value {
		return true
	}
	a.stopIntentsReads()
	a.fields[key] = value
	if key == "intentsSourceAccount" {
		delete(a.fields, "intentsSourceAsset")
	}
	if key == "intentsTargetAccount" {
		delete(a.fields, "intentsTargetAsset")
	}
	r := a.intentsData()
	r.revision++
	r.result = nil
	r.pending = nil
	r.openingWorkflow, r.openingOperation = "", nil
	r.reason = ""
	delete(r.readReasons, "quote")
	delete(r.readReasons, "status")
	r.uncertain = false
	a.render()
	return true
}

func intentsAddressLabel(value string) string {
	if len(value) <= 16 {
		return value
	}
	return value[:6] + "…" + value[len(value)-6:]
}

func (a *App) intentsWalletOptions() []webui.Option {
	options := []webui.Option{}
	for _, account := range a.state.Accounts {
		if !account.Hidden {
			options = append(options, webui.Option{ID: account.ID, Text: a.accountScopeTitle(account) + " · " + a.network(account.Network).Name + " · " + intentsAddressLabel(account.Address)})
		}
	}
	return options
}

func (a *App) intentsLocalAssets(accountID string, receive bool) []webui.Option {
	account, owned := a.account(accountID)
	if !owned {
		return nil
	}
	options := []webui.Option{}
	for _, asset := range a.intentsData().assets {
		if asset.Network == account.Network && asset.Enabled && (receive && asset.Receive || !receive && asset.Send && asset.Refund) {
			options = append(options, webui.Option{ID: asset.AssetID, Text: asset.Symbol})
		}
	}
	return options
}
func (a *App) intentsRequest() (intentsQuoteRequest, bool) {
	q := intentsQuoteRequest{SourceAccountID: a.fields["intentsSourceAccount"], SourceAssetID: a.fields["intentsSourceAsset"], TargetAccountID: a.fields["intentsTargetAccount"], TargetAssetID: a.fields["intentsTargetAsset"], Amount: a.fields["intentsAmount"], Slippage: a.fields["intentsSlippage"]}
	input, inputOK := a.intentsAsset(q.SourceAccountID, q.SourceAssetID)
	_, outputOK := a.intentsAsset(q.TargetAccountID, q.TargetAssetID)
	supportedInput, supportedOutput := false, false
	for _, entry := range a.intentsData().assets {
		if entry.Enabled {
			if entry.AssetID == q.SourceAssetID && entry.Send && entry.Refund {
				supportedInput = true
			}
			if entry.AssetID == q.TargetAssetID && entry.Receive {
				supportedOutput = true
			}
		}
	}
	return q, inputOK && outputOK && supportedInput && supportedOutput && q.SourceAssetID != q.TargetAssetID && intentsDecimal(q.Amount, input.Decimals, true) && intentsSlippage(q.Slippage)
}
func (a *App) reviewIntents() {
	r := a.intentsData()
	if r.loading || r.result == nil || r.result.State != "PREVIEW" || r.uncertain || !a.validIntentsFlow(*r.result) || r.result.ExpiresAt <= time.Now().Unix() {
		return
	}
	original := *r.result
	r.pending = nil
	r.uncertain = true
	r.reviewing = true
	r.idleUncertain = false
	a.workWithFeedback("Review Near intents swap", func(generation uint64) (func(), error) {
		var out intentsFlow
		if err := a.callAt(generation, "intentsReview", map[string]string{"id": original.ID}, &out); err != nil {
			if ipc.PublicErrorCode(err) == "PAYMENT_PENDING" {
				response, readErr := a.readSwapPending(generation, original.SourceAccountID)
				return func() {
					if a.intents != r {
						return
					}
					r.result = nil // A new review requires a fresh quote after resolving this original.
					r.uncertain = false
					r.reason = "An earlier payment reserves this source wallet. Resolve its original record, then request a fresh quote."
					r.pending = a.applySwapPending(original.SourceAccountID, response, readErr)
					r.revision++
				}, nil
			}
			return nil, err
		}
		return func() {
			if a.intents == r {
				if !a.validIntentsFlow(out) || !intentsSameBinding(original, out) || out.State == "PREVIEW" {
					r.idleUncertain = true
					r.reason = "The review returned an inconsistent result. Check the original swap before another payment."
					a.reportError("Review Near intents swap", ipc.NewRequestError("PROVIDER_INVALID_RESPONSE"))
					return
				}
				if !a.rememberIntentsFlow(r, out) {
					r.idleUncertain = true
					a.reportError("Review Near intents swap", ipc.NewRequestError("PROVIDER_INVALID_RESPONSE"))
					return
				}
				r.result = &out
				r.uncertain = false
				r.reason = ""
				r.statusChecked = time.Now()
				r.savedChecked = time.Time{}
				r.nextCursor = ""
			}
		}, nil
	}, func(err error) {
		r.reviewing = false
		if a.intents == r && err != nil {
			if _, beforePayment := ipc.IntentsSourcePrepareErrorCause(ipc.PublicErrorCode(err)); beforePayment {
				// The coordinator consumed this quote identity, but failed before
				// recording any payment. A fresh quote can be reviewed safely;
				// the consumed preview itself must never fund another request.
				r.result = nil
				r.pending = nil
				r.uncertain = false
				r.idleUncertain = false
				r.statusChecked = time.Time{}
				r.reason = safeError(err) + " Resolve the issue and get a fresh quote to review new terms."
				r.revision++
				return
			}
			r.idleUncertain = ipc.PublicErrorCode(err) == "REQUEST_FAILED_STATE_UNKNOWN"
			r.reason = "The review did not return a verified result. Check this original swap before trying another payment. " + safeError(err)
			r.statusChecked = time.Time{}
		}
	})
}
func (a *App) openSavedIntents(id string) {
	if !intentsSafeID(id) {
		return
	}
	r := a.intentsData()
	for _, saved := range r.saved {
		if saved.ID == id && a.validIntentsFlow(saved) {
			if checked, ok := r.checkedFlows[id]; ok {
				if !intentsObservationBinding(saved, checked) {
					return
				}
				if !newerIntentsListObservation(saved, checked) {
					saved = checked
				}
			}
			if !a.rememberIntentsFlow(r, saved) {
				return
			}
			a.stopIntentsReads()
			copy := saved
			r.trackingStopped = ""
			r.result = &copy
			r.pending = nil
			a.selectIntentsIdle(r, copy)
			r.openingWorkflow, r.openingOperation = "", nil
			r.uncertain = false
			r.reason = ""
			delete(r.readReasons, "quote")
			delete(r.readReasons, "status")
			r.revision++
			r.statusChecked = time.Time{}
			a.fields["intentsSourceAccount"], a.fields["intentsSourceAsset"], a.fields["intentsTargetAccount"], a.fields["intentsTargetAsset"], a.fields["intentsAmount"], a.fields["intentsSlippage"] = saved.SourceAccountID, saved.SourceAssetID, saved.TargetAccountID, saved.TargetAssetID, saved.Amount, saved.Slippage
			a.render()
			return
		}
	}
}

func (a *App) intentsPage() []webui.Node {
	r := a.intentsData()
	immutable := r.result != nil && r.result.State != "PREVIEW"
	locked := a.state.Locked || !a.state.RecoveryConfirmed || a.busy
	source := a.combo("intentsSourceAccount", "Paying wallet / network", a.intentsWalletOptions())
	target := a.combo("intentsTargetAccount", "Receiving wallet / network", a.intentsWalletOptions())
	input := a.combo("intentsSourceAsset", "Asset to pay", a.intentsLocalAssets(a.fields["intentsSourceAccount"], false))
	output := a.combo("intentsTargetAsset", "Asset to receive", a.intentsLocalAssets(a.fields["intentsTargetAccount"], true))
	// Saved payment identities remain visible when live route observations
	// are unavailable. These controls are immutable and grant no new route.
	if immutable && a.validIntentsFlow(*r.result) {
		input.Options = []webui.Option{{ID: r.result.SourceAssetID, Text: r.result.SourceCoin}}
		input.Value = r.result.SourceAssetID
		output.Options = []webui.Option{{ID: r.result.TargetAssetID, Text: r.result.TargetCoin}}
		output.Value = r.result.TargetAssetID
	}
	amount := a.entry("intentsAmount", "Amount to pay")
	slippage := a.entry("intentsSlippage", "Maximum slippage (%)")
	amount.InputMode, slippage.InputMode = "decimal", "decimal"
	source.Disabled, target.Disabled, input.Disabled, output.Disabled, amount.Disabled, slippage.Disabled = locked || immutable, locked || immutable, locked || immutable, locked || immutable, locked || immutable, locked || immutable
	nodes := []webui.Node{heading("Near intents"), label("Swap between assets and networks using NEAR Intents 1Click. Receiving and refund addresses belong to your selected wallets. Review swap opens the exact wallet confirmation; confirming sends the payment."), row(source, input), row(target, output), row(amount, slippage)}
	nodes = append(nodes, a.intentsStorageNodes(locked)...)
	nodes = append(nodes, label("Public quotes send the paying/refund and receiving addresses, request metadata and IP information to 1Click. Wallet keys and phrases stay local. No NEAR account, exchange account or partner key is required for a swap between other networks."), label("Provider terms: https://docs.near-intents.org/security-compliance/terms-of-service"))
	if account, owned := a.account(a.fields["intentsTargetAccount"]); owned {
		nodes = append(nodes, node("address", "intentsRecipient", "Receiving address", account.Address))
	}
	if account, owned := a.account(a.fields["intentsSourceAccount"]); owned {
		nodes = append(nodes, node("address", "intentsRefund", "Refund address", account.Address))
	}
	if !r.assetsChecked.IsZero() {
		if len(input.Options) == 0 {
			nodes = append(nodes, label("No reviewed sending and refund route is available for the selected paying wallet."))
		}
		if len(output.Options) == 0 {
			nodes = append(nodes, label("No reviewed receiving route is available for the selected receiving wallet."))
		}
	}
	for _, direction := range []struct {
		account string
		receive bool
		label   string
	}{{a.fields["intentsSourceAccount"], false, "Paying route"}, {a.fields["intentsTargetAccount"], true, "Receiving route"}} {
		account, owned := a.account(direction.account)
		if !owned {
			continue
		}
		for _, entry := range r.assets {
			supported := entry.Enabled && (direction.receive && entry.Receive || !direction.receive && entry.Send && entry.Refund)
			if entry.Network == account.Network && !supported && entry.Reason != "" {
				nodes = append(nodes, label(direction.label+" "+entry.Symbol+": "+entry.Reason))
			}
		}
	}
	_, canQuote := a.intentsRequest()
	nodes = append(nodes, row(a.button("intentsRefreshAssets", "Refresh supported assets", locked || r.loading), a.button("intentsQuote", "Get quote", locked || immutable || r.uncertain || r.loading || !canQuote), a.button("intentsCancelRead", "Cancel read", locked || !r.loading)))
	if r.reason != "" {
		nodes = append(nodes, label(r.reason))
	}
	for _, kind := range []string{"assets", "quote", "status", "open", "list", "listMore"} {
		if reason := r.readReasons[kind]; reason != "" {
			nodes = append(nodes, label(reason))
		}
	}
	nodes = append(nodes, a.swapPendingNodes("intents", r.pending)...)
	if r.openingWorkflow != "" {
		nodes = append(nodes, a.button("intentsStatus", "Check original swap status", locked || r.loading))
	}
	if r.result != nil {
		flow := r.result
		state := intentsStatusLabel(flow.State)
		nodes = append(nodes, heading("Swap progress"), intentsProgress(*flow), label("Current status: "+state), label("Expected received: "+flow.ExpectedOutput+" "+flow.TargetCoin), label("Minimum received: "+flow.MinimumOutput+" "+flow.TargetCoin))
		gas := flow.GasFee
		if gas == "" {
			gas = "Unavailable until exact review"
		}
		nodes = append(nodes, label("Source network fee: "+gas))
		for _, cost := range flow.Costs {
			nodes = append(nodes, label("Cost: "+cost))
		}
		nodes = append(nodes, label("Quote expires: "+time.Unix(flow.ExpiresAt, 0).UTC().Format(time.RFC3339)))
		if flow.Message != "" {
			nodes = append(nodes, label(flow.Message))
		}
		if flow.ProviderStatus != "" {
			nodes = append(nodes, label("Provider status: "+flow.ProviderStatus))
		}
		if flow.DepositOperationID != "" {
			nodes = append(nodes, label("Original payment: "+flow.DepositOperationID))
		}
		if flow.DepositTransaction != "" {
			nodes = append(nodes, label("Original transaction: "+flow.DepositTransaction))
		}
		if flow.DepositOperationID != "" {
			nodes = append(nodes, label(intentsObservationTime("Source status last checked", flow.SourceObservedAt)), label(intentsObservationTime("Provider status last checked", flow.ProviderObservedAt)))
		}
		if flow.DeliveryTransaction != "" {
			nodes = append(nodes, label("Receiving transaction: "+flow.DeliveryTransaction))
		}
		if flow.RefundTransaction != "" {
			nodes = append(nodes, label("Refund transaction: "+flow.RefundTransaction))
		}
		if r.uncertain {
			nodes = append(nodes, label("The original payment may need a status check. A new review cannot repeat this payment."))
		}
		if nativeIntentsIdleActive(*flow) {
			nodes = append(nodes, a.button("intentsStopTracking", "Stop tracking", locked || r.trackingStopped == flow.ID))
		}
		nodes = append(nodes, row(a.button("intentsReview", "Review swap", locked || r.loading || r.uncertain || flow.State != "PREVIEW" || flow.ExpiresAt <= time.Now().Unix()), a.button("intentsStatus", "Check original swap status", locked || r.loading || flow.State == "PREVIEW" && !r.uncertain), a.button("intentsNew", "New swap", locked || r.loading || r.uncertain)))
	}
	nodes = append(nodes, heading("Saved swaps"), a.button("intentsRefreshSaved", "Refresh saved swaps", locked || r.loading))
	if r.unavailable > 0 {
		nodes = append(nodes, label(strconv.Itoa(r.unavailable)+" saved swaps are retained but unavailable because a participating owned wallet is hidden. Restore that wallet to reopen their progress."))
	}
	for _, saved := range r.saved {
		nodes = append(nodes, row(label(saved.Amount+" "+saved.SourceCoin+" → "+saved.TargetCoin+" · "+saved.State), a.button("intentsOpen/"+saved.ID, "Open saved swap", locked)))
	}
	if r.nextCursor != "" {
		nodes = append(nodes, a.button("intentsOlder", "Load older swaps", locked || r.loading))
	}
	return nodes
}

func (a *App) clearIntentsDraft(r *intentsUI) {
	if a.intents != r {
		return
	}
	a.stopIntentsReads()
	r.result = nil
	r.pending = nil
	r.openingWorkflow, r.openingOperation = "", nil
	r.uncertain = false
	r.idleUncertain = false
	r.reason = ""
	delete(r.readReasons, "quote")
	delete(r.readReasons, "status")
	r.revision++
	a.render()
}

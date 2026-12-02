package nativewallet

import (
	"strings"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/uiprompt"
	"localwallet/internal/webui"
)

// A blocker is an observation of the original wallet reservation, never a
// substitute payment or permission to advance either swap.
type swapPendingUI struct {
	accountID       string
	expectedID      string
	expectedManaged string
	response        pendingPaymentResponse
	reason          string
}

// A read cannot downgrade an already observed managed binding into an ordinary
// Send/Retry path. Durable workflow ownership is immutable for an original ID.
func (a *App) knownManagedPending(accountID, operationID string) (string, bool) {
	workflow, consistent := "", true
	consider := func(value string) {
		if value == "" {
			return
		}
		if !uiprompt.ValidID(value) || workflow != "" && workflow != value {
			consistent = false
		}
		workflow = value
	}
	consider(a.walletHistory[accountID].Local.ManagedIntents[operationID])
	var observations []*swapPendingUI
	if a.intents != nil {
		observations = append(observations, a.intents.pending)
		// These accepted coordinator observations retain immutable ownership
		// even after an Open replaces the original blocker panel/history page.
		rememberFlow := func(flow intentsFlow) {
			if flow.SourceAccountID == accountID && flow.DepositOperationID == operationID {
				consider(flow.ID)
			}
		}
		if a.intents.result != nil {
			rememberFlow(*a.intents.result)
		}
		for _, flow := range a.intents.saved {
			rememberFlow(flow)
		}
		for _, flow := range a.intents.checkedFlows {
			rememberFlow(flow)
		}
	}
	if a.autoSwap != nil {
		observations = append(observations, a.autoSwap.pending)
	}
	for _, pending := range observations {
		if pending != nil && pending.accountID == accountID && pending.expectedID == operationID {
			consider(pending.expectedManaged)
		}
	}
	return workflow, consistent
}

func (a *App) validPendingOriginal(account model.Account, response pendingPaymentResponse, expectedID string) bool {
	op := response.Operation
	if op == nil {
		return response.ManagedIntents == ""
	}
	if !a.walletHistoryOperation(account, *op) || journal.Terminal(op.State) || expectedID != "" && op.Plan.ID != expectedID || response.ManagedIntents != "" && !uiprompt.ValidID(response.ManagedIntents) {
		return false
	}
	knownWorkflow, consistent := a.knownManagedPending(account.ID, op.Plan.ID)
	if !consistent || knownWorkflow != "" && knownWorkflow != response.ManagedIntents {
		return false
	}
	switch op.State {
	case "PREPARED", "AWAITING_CONFIRMATION", "SIGNED_NOT_SUBMITTED", "SUBMITTING", "SUBMITTED", "UNKNOWN", "REORGED":
	default:
		return false
	}
	atomic, err := amount.Atomic(op.Plan.Amount)
	return err == nil && atomic.Sign() >= 0 && atomic.BitLen() <= 256 && historyText(op.Plan.Recipient, 4096) && historyText(op.Plan.Memo, 4096) && (op.Receipt == nil || historyText(op.Receipt.Identity, 512))
}

func (a *App) readSwapPending(g uint64, accountID string) (pendingPaymentResponse, error) {
	var response pendingPaymentResponse
	err := a.callAt(g, "pendingPayment", map[string]string{"accountId": accountID}, &response)
	return response, err
}

func (a *App) applySwapPending(accountID string, response pendingPaymentResponse, readErr error) *swapPendingUI {
	pending := &swapPendingUI{accountID: accountID}
	account, owned := a.account(accountID)
	if readErr != nil || !owned || account.Hidden || !a.validPendingOriginal(account, response, "") {
		pending.reason = "The original pending payment could not be loaded safely. Refresh its details; no new payment was prepared or sent."
		if ipc.PublicErrorCode(readErr) == "PAYMENT_PENDING_UNAVAILABLE" {
			pending.reason = safeError(readErr)
		}
		return pending
	}
	pending.response = response
	if response.Operation != nil {
		pending.expectedID = response.Operation.Plan.ID
		pending.expectedManaged = response.ManagedIntents
	}
	if response.Operation == nil {
		pending.reason = "This wallet has no unresolved local payment. Request a fresh quote before reviewing another swap."
	}
	return pending
}

func (a *App) swapPendingNodes(kind string, pending *swapPendingUI) []webui.Node {
	if pending == nil {
		return nil
	}
	nodes := []webui.Node{heading("Original pending payment")}
	account, owned := a.account(pending.accountID)
	if owned {
		nodes = append(nodes, label("Wallet: "+a.accountScopeTitle(account)+" · "+a.network(account.Network).Name), label("Wallet address: "+account.Address))
	}
	if pending.reason != "" {
		nodes = append(nodes, label(pending.reason))
	}
	if op := pending.response.Operation; op != nil && owned && a.validPendingOriginal(account, pending.response, op.Plan.ID) {
		nodes = append(nodes, label(a.pendingSummary(*op)))
		if workflow := pending.response.ManagedIntents; workflow != "" {
			nodes = append(nodes, label("Near intents workflow: "+workflow))
		}
		nodes = append(nodes, a.button("swapPendingResolve/"+kind, "Open / resolve original payment", a.busy || a.state.Locked || !a.state.RecoveryConfirmed))
	}
	nodes = append(nodes, a.button("swapPendingRefresh/"+kind, "Refresh original pending payment", a.busy || !owned || a.state.Locked || !a.state.RecoveryConfirmed))
	return nodes
}

func (a *App) swapPendingAction(id, value string) bool {
	action, kind, ok := strings.Cut(id, "/")
	if !ok || action != "swapPendingResolve" && action != "swapPendingRefresh" {
		return false
	}
	var pending *swapPendingUI
	if kind == "intents" && a.active == "intents" && a.intents != nil {
		pending = a.intents.pending
	}
	if kind == "bybit" && a.active == "exchange" && a.bybitAutomaticScreen() && a.autoSwap != nil {
		pending = a.autoSwap.pending
	}
	if value != "" || pending == nil || a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed {
		return true
	}
	account, owned := a.account(pending.accountID)
	if !owned || account.Hidden {
		return true
	}
	expectedID := pending.expectedID
	if action == "swapPendingResolve" {
		if expectedID != "" && pending.response.Operation != nil && a.validPendingOriginal(account, pending.response, expectedID) {
			a.openOriginalPendingPayment(account.ID, expectedID)
		}
		return true
	}
	a.workWithFeedback("Reading the original pending payment…", func(g uint64) (func(), error) {
		response, readErr := a.readSwapPending(g, account.ID)
		return func() {
			var current **swapPendingUI
			if kind == "intents" && a.intents != nil {
				current = &a.intents.pending
			}
			if kind == "bybit" && a.autoSwap != nil {
				current = &a.autoSwap.pending
			}
			if current == nil || *current != pending {
				return
			}
			// A different operation cannot silently replace the explicitly selected one.
			if readErr == nil && response.Operation != nil && !a.validPendingOriginal(account, response, expectedID) {
				readErr = ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
			}
			*current = a.applySwapPending(account.ID, response, readErr)
			if expectedID != "" {
				(*current).expectedID = expectedID
				(*current).expectedManaged = pending.expectedManaged
			}
		}, nil
	}, nil)
	return true
}

// This is an explicit navigation action. It never treats opening an original
// payment as consent to sign or broadcast it, even if no history page is cached.
func (a *App) openOriginalPendingPayment(accountID, expectedID string) {
	account, owned := a.account(accountID)
	if !owned || account.Hidden || a.closed || a.busy || a.state.Locked || !a.state.RecoveryConfirmed || expectedID != "" && !historyText(expectedID, 128) {
		return
	}
	a.stopFreeObservationReads()
	a.stopIntentsReads()
	a.walletEvent("open/" + account.ID)
	if a.active != "wallet/"+account.ID {
		return
	}
	a.resolvePendingPaymentMode(account, nil, a.planRevision, expectedID, true)
}

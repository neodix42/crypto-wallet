package nativewallet

import (
	"time"

	"localwallet/internal/journal"
)

func intentsObservationBinding(older, newer intentsFlow) bool {
	return intentsSameBinding(older, newer) && intentsNumericEqual(older.ExpectedOutput, newer.ExpectedOutput, 36) && intentsNumericEqual(older.MinimumOutput, newer.MinimumOutput, 36)
}

func copyIntentsFlow(flow intentsFlow) intentsFlow {
	flow.Costs = append([]string(nil), flow.Costs...)
	return flow
}

// Direct original-status observations take precedence over a saved-list
// snapshot which may have been collected before the status was reconciled.
func (a *App) rememberIntentsFlow(r *intentsUI, flow intentsFlow) bool {
	if checked, ok := r.checkedFlows[flow.ID]; ok && !intentsObservationBinding(checked, flow) {
		return false
	}
	if checked, ok := r.checkedFlows[flow.ID]; ok && (checked.State == "CONFIRMED" || checked.State == "REFUNDED") && flow.State != checked.State {
		return false
	}
	for _, saved := range r.saved {
		if saved.ID == flow.ID && !intentsObservationBinding(saved, flow) {
			return false
		}
	}
	if r.checkedFlows == nil {
		r.checkedFlows = map[string]intentsFlow{}
	}
	if flow.DepositOperationID != "" && (len(r.checkedFlows) < 1000 || r.checkedFlows[flow.ID].ID != "") {
		r.checkedFlows[flow.ID] = copyIntentsFlow(flow)
	}
	for i, saved := range r.saved {
		if saved.ID == flow.ID {
			r.saved[i] = copyIntentsFlow(flow)
		}
	}
	r.savedChecked = time.Time{}
	a.refreshIntentsReceiptHistory(r, flow)
	a.selectIntentsIdle(r, flow)
	return true
}

func newerIntentsListObservation(list, checked intentsFlow) bool {
	// An independently verified receipt is durable and cannot be demoted by
	// an older provider/source-pending list snapshot.
	if (checked.State == "CONFIRMED" || checked.State == "REFUNDED") && list.State != checked.State {
		return false
	}
	if (list.State == "CONFIRMED" || list.State == "REFUNDED") && checked.State != list.State {
		return true
	}
	return list.ProviderObservedAt > checked.ProviderObservedAt && list.SourceObservedAt >= checked.SourceObservedAt || list.SourceObservedAt > checked.SourceObservedAt && list.ProviderObservedAt >= checked.ProviderObservedAt
}

func (a *App) refreshIntentsReceiptHistory(r *intentsUI, flow intentsFlow) {
	accountID, identity := "", ""
	switch flow.State {
	case "CONFIRMED":
		accountID, identity = flow.TargetAccountID, flow.DeliveryTransaction
	case "REFUNDED":
		accountID, identity = flow.SourceAccountID, flow.RefundTransaction
	default:
		return
	}
	if _, owned := a.account(accountID); !owned {
		return
	}
	key := flow.ID + "/" + flow.State + "/" + identity
	if r.historyReceipts[key] {
		return
	}
	if r.historyReceipts == nil {
		r.historyReceipts = map[string]bool{}
	}
	if len(r.historyReceipts) < 2000 {
		r.historyReceipts[key] = true
	}
	state := a.walletHistory[accountID]
	if state.Loading || state.Request != "" && state.Request != "refresh" {
		state.DirtyChain = true
		a.walletHistory[accountID] = state
		a.fields["historyRows/"+accountID] = "0"
		return
	}
	if state.Request == "refresh" {
		return
	}
	a.queueWalletHistory(accountID, "refresh")
}

func intentsSourceNeedsFinality(flow intentsFlow) bool {
	return flow.DepositOperationID != "" && intentsTerminal(flow.State) && !journal.Terminal(flow.SourceState)
}

package nativewallet

import "localwallet/internal/uiprompt"

// This notice reports an already returned operation. Closing it grants no
// authority and cannot change or retry the durable transfer.
func (a *App) freeTransferResultDialog(result wizardResult, message string) {
	if a.closed || a.state.Locked || !a.state.RecoveryConfirmed {
		return
	}
	title := "Transfer status"
	if result.State == "CONFIRMED" {
		title = "Transfer completed"
	}
	epoch, generation := a.epoch, a.core.Generation()
	a.stopFreeObservationReads()
	a.busy = true
	a.render()
	ui := uiprompt.UI{Exchange: a.ui.Prompt}
	ui.Notice(title, message)
	if a.closed || a.epoch != epoch {
		return
	}
	if a.core.Generation() != generation {
		a.lock()
		return
	}
	a.busy = false
}

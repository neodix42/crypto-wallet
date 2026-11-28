package nativewallet

import (
	"context"
	"reflect"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/webui"
)

type freeDepositMaximum struct {
	identity      freeAutomaticIdentity
	account       model.Account
	draft         model.Transfer
	value, reason string
	at            time.Time
	loading       bool
	serial        uint64
	ctx           context.Context
}

func (a *App) freeDepositMaxDraft() (model.Account, model.Asset, model.Transfer, bool) {
	account, asset, ok := a.freeSource()
	if !ok || !a.freePreviewCurrent() {
		return account, asset, model.Transfer{}, false
	}
	p := a.freeData().preview
	return account, asset, model.Transfer{AccountID: account.ID, Asset: asset.ID, Recipient: p.Address, Memo: p.Memo}, true
}

func (a *App) nextFreeDepositMax() bool {
	if a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background || a.active != "exchange" || a.selectedExchangeProvider().ID != "bybit" || a.wizard == nil || a.wizard.viewStep > 1 {
		return false
	}
	account, _, draft, ok := a.freeDepositMaxDraft()
	if !ok {
		return false
	}
	r := a.freeData().depositMax
	if r != nil && r.identity == a.freeAutomaticIdentity() && reflect.DeepEqual(r.account, account) && r.draft == draft {
		if r.loading && r.ctx != nil && r.ctx.Err() == nil {
			return false
		}
		if !r.loading && !r.at.IsZero() && time.Since(r.at) < 30*time.Second {
			return false
		}
	}
	return a.startFreeDepositMax(false)
}

func (a *App) startFreeDepositMax(clicked bool) bool {
	if a.closed || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background || a.active != "exchange" || a.selectedExchangeProvider().ID != "bybit" || a.wizard == nil || a.wizard.viewStep > 1 {
		return false
	}
	account, asset, draft, ok := a.freeDepositMaxDraft()
	if !ok {
		return false
	}
	u := a.freeData()
	if u.depositMax == nil {
		u.depositMax = &freeDepositMaximum{}
	}
	r := u.depositMax
	identity := a.freeAutomaticIdentity()
	if r.loading && r.ctx != nil && r.ctx.Err() == nil && r.identity == identity && r.draft == draft {
		return false
	}
	ctx, cancel := a.freeReadContext("depositMax")
	r.serial++
	r.identity, r.account, r.draft, r.ctx, r.loading = identity, account, draft, ctx, true
	r.at, r.reason = time.Now(), ""
	serial, epoch, generation, revision := r.serial, a.epoch, a.core.Generation(), u.readRevision
	clickRevision := a.exchangeRevision
	a.render()
	go func() {
		var plan model.Plan
		err := a.callPaymentQuote(ctx, generation, draft, true, &plan)
		a.ui.Dispatch(func() {
			defer cancel()
			if r.serial != serial {
				return
			}
			r.loading = false
			if a.closed || a.epoch != epoch || a.wizard == nil || a.wizard.free != u || u.depositMax != r {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				return
			}
			current, _, currentDraft, valid := a.freeDepositMaxDraft()
			if ctx.Err() != nil || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background || a.active != "exchange" || a.wizard.viewStep > 1 || u.readRevision != revision || a.freeAutomaticIdentity() != identity || !valid || !reflect.DeepEqual(current, account) || currentDraft != draft {
				return
			}
			if err == nil && !a.validPaymentQuote(plan, account, draft, true) {
				err = ipc.NewRequestError("PAYMENT_QUOTE_INVALID_PLAN")
			}
			r.at, r.value, r.reason = time.Now(), "", ""
			if err != nil {
				r.reason = safeError(err)
				if ipc.ClassifyErrorCode(err) == "PAYMENT_QUOTE_INSUFFICIENT_FUNDS" {
					r.value = "0"
				}
				if clicked {
					a.reportError("Calculate maximum deposit", err)
				}
			} else {
				value, e := amount.Format(plan.Amount, asset.Decimals)
				if e != nil || !wizardPositive(value, asset.Decimals) {
					r.reason = safeError(ipc.NewRequestError("PAYMENT_QUOTE_INVALID_PLAN"))
				} else {
					r.value = trimDecimal(value)
					if clicked && a.exchangeRevision == clickRevision {
						a.fields["freeDepositAmount"] = r.value
						a.exchangeRevision++
						a.render()
						return
					}
				}
			}
			a.render()
		})
	}()
	return true
}

func (a *App) freeDepositMaxButton(account model.Account, asset model.Asset, disabled bool) webui.Node {
	value, detail := "…", "The maximum uses verified wallet funds after network fees and required reserves. Clicking fills the deposit amount; use Deposit to review and confirm the payment."
	_, _, draft, available := a.freeDepositMaxDraft()
	r := a.freeData().depositMax
	if available && r != nil && r.identity == a.freeAutomaticIdentity() && reflect.DeepEqual(r.account, account) && r.draft == draft {
		if r.value != "" && time.Since(r.at) < time.Minute {
			value = r.value
		}
		if r.loading && r.ctx != nil && r.ctx.Err() == nil {
			detail = "Calculating the maximum deposit after network fees and required reserves…"
			disabled = true
		}
		if r.reason != "" {
			detail = r.reason
		}
		if r.value == "0" {
			disabled = true
		}
	}
	button := a.button("freeDepositMax", "Deposit max ("+value+")", disabled || !available)
	button.Tooltip = detail
	return button
}

func (a *App) freeDepositMaxAction(id string) bool {
	if id != "freeDepositMax" {
		return false
	}
	a.startFreeDepositMax(true)
	return true
}

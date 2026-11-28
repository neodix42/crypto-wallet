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
		var quote model.PaymentMaximumQuote
		err := a.callDepositMaximum(ctx, generation, draft, &quote)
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
			current, currentAsset, currentDraft, valid := a.freeDepositMaxDraft()
			if ctx.Err() != nil || a.state.Locked || !a.state.RecoveryConfirmed || a.busy || a.background || a.active != "exchange" || a.wizard.viewStep > 1 || u.readRevision != revision || a.freeAutomaticIdentity() != identity || !valid || !reflect.DeepEqual(current, account) || currentAsset != asset || currentDraft != draft {
				return
			}
			if err == nil && !validDepositMaximumQuote(quote, account, asset, draft) {
				err = ipc.NewRequestError("PAYMENT_QUOTE_INVALID_PLAN")
			}
			r.at, r.value, r.reason = time.Now(), "", ""
			if err != nil {
				r.reason = safeError(err)
				code := ipc.ClassifyErrorCode(err)
				if code == "PAYMENT_QUOTE_INSUFFICIENT_FUNDS" || code == "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT" && asset.Contract == "" {
					r.value = "0"
				}
				if clicked {
					a.reportError("Calculate maximum deposit", err)
				}
			} else {
				value, formatErr := amount.Format(quote.Amount, asset.Decimals)
				if formatErr != nil || !wizardPositive(value, asset.Decimals) {
					r.reason = safeError(ipc.NewRequestError("PAYMENT_QUOTE_INVALID_PLAN"))
				} else {
					r.value = trimDecimal(value)
					if !quote.FeeReady {
						r.reason = safeError(ipc.NewRequestError(quote.FeeCode))
					}
					if clicked && a.exchangeRevision == clickRevision {
						a.fields["freeDepositAmount"] = r.value
						a.exchangeRevision++
					}
				}
			}
			a.render()
		})
	}()
	return true
}

func (a *App) callDepositMaximum(ctx context.Context, generation uint64, draft model.Transfer, out *model.PaymentMaximumQuote) error {
	body := paymentQuoteRequest{AccountID: draft.AccountID, Asset: draft.Asset, Recipient: draft.Recipient, Memo: draft.Memo, Maximum: true, AmountOnly: true}
	if core, ok := a.core.(interface {
		CallPaymentQuoteAt(context.Context, uint64, any, any) error
	}); ok {
		return core.CallPaymentQuoteAt(ctx, generation, body, out)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return a.callAt(generation, "quotePayment", body, out)
}

func validDepositMaximumQuote(quote model.PaymentMaximumQuote, account model.Account, asset model.Asset, draft model.Transfer) bool {
	observed := quote.Account
	if !reflect.DeepEqual(observed, account) {
		var err error
		observed.Parameters, err = publicPlanPayload(observed.Parameters)
		if err != nil {
			return false
		}
		account.Parameters, err = publicPlanPayload(account.Parameters)
		if err != nil || !reflect.DeepEqual(observed, account) {
			return false
		}
	}
	if quote.Asset != asset.ID || quote.Asset != draft.Asset || quote.Memo != draft.Memo || !quoteRecipientEqual(account, draft.Recipient, quote.Recipient) || quote.Expires <= time.Now().Unix() || quote.Expires > time.Now().Add(30*time.Minute).Unix() {
		return false
	}
	value, err := amount.Atomic(quote.Amount)
	if err != nil || value.Sign() <= 0 || value.BitLen() > 256 {
		return false
	}
	return quote.FeeReady && quote.FeeCode == "" || !quote.FeeReady && quote.FeeCode == "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT" && asset.Contract != ""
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

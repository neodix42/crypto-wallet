package walletcore

import (
	"errors"
	"reflect"

	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func swapReconciliationEligible(op journal.Operation) bool {
	if op.Signed == nil || op.Signed.Identity == "" || len(op.Signed.Bytes) == 0 {
		return false
	}
	switch op.State {
	case "SUBMITTING", "SUBMITTED", "UNKNOWN", "REORGED":
		return true
	default:
		return false
	}
}

func sameSwapOriginal(before, after journal.Operation) bool {
	return reflect.DeepEqual(before, after)
}

func sameSwapAccount(before, after model.Account) bool {
	before.Hidden, after.Hidden = false, false
	return reflect.DeepEqual(before, after)
}

func validSwapReconciliationReceipt(op journal.Operation, receipt model.Receipt) bool {
	if op.Signed == nil || receipt.Identity != op.Signed.Identity {
		return false
	}
	switch receipt.State {
	case "CONFIRMED", "FAILED", "SUBMITTED", "UNKNOWN", "REPLACED", "REORGED":
		return true
	default:
		return false
	}
}

// Only explicit new swap Review/Execute actions may check this exact earlier
// signed payment automatically. Chain reads never sign, resend or cancel it.
// The signer must durably record terminal original-identity evidence and release
// its account reservation before a fresh workflow may be prepared.
func (c *core) swapPaymentReservationAt(epoch uint64, account model.Account) (*journal.Operation, error) {
	original, err := c.accountPaymentReservationAt(epoch, account)
	if err != nil || original == nil || !swapReconciliationEligible(*original) {
		return original, err
	}
	if _, err = c.paymentAtOriginal("reconcile", original.Plan.ID, epoch, "", original); err != nil {
		return nil, err
	}
	var current journal.Operation
	if err = c.childCallAt(epoch, "operation", struct {
		ID string `json:"id"`
	}{original.Plan.ID}, &current); err != nil {
		return nil, err
	}
	// State and its checked receipt are the only fields a reconciliation changes.
	immutable := current
	immutable.State, immutable.Receipt = original.State, original.Receipt
	if !sameSwapOriginal(*original, immutable) || current.Receipt == nil || !validSwapReconciliationReceipt(current, *current.Receipt) || current.Receipt.State != current.State {
		return nil, errors.New("original swap reconciliation changed its immutable record")
	}
	reservation, err := c.accountPaymentReservationAt(epoch, account)
	if err != nil || reservation != nil {
		return reservation, err
	}
	if !journal.Terminal(current.State) {
		return nil, errors.New("original swap reservation lacks terminal evidence")
	}
	return nil, nil
}

package walletcore

import (
	"bytes"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"testing"
)

func TestBitcoinReconciliationReopensReservationOnlyForObservedOriginalReorg(t *testing.T) {
	operation := journal.Operation{Plan: model.Plan{Account: model.Account{ID: "owned-bitcoin", Family: "bitcoin"}}, State: "CONFIRMED", Signed: &model.Signed{Identity: "original", Bytes: []byte("original signed bytes")}}
	receipt := bitcoinReconciliationReceipt(operation, model.Receipt{Identity: "original", State: "SUBMITTED"})
	if receipt.State != "REORGED" || operation.Transition(receipt.State) != nil || !journal.Conflicts([]journal.Operation{operation}, operation.Plan) || !bytes.Equal(operation.Signed.Bytes, []byte("original signed bytes")) {
		t.Fatal("observed reorg lost the original transaction or reservation")
	}
	if operation.Transition("CONFIRMED") != nil || journal.Conflicts([]journal.Operation{operation}, operation.Plan) {
		t.Fatal("reconfirmed original retained a stale reservation")
	}
	for _, state := range []string{"UNKNOWN", "CONFIRMED"} {
		observed := bitcoinReconciliationReceipt(operation, model.Receipt{Identity: "original", State: state})
		if observed.State != state {
			t.Fatal("unavailable or confirmed observation invented a reorg")
		}
	}
	if observed := bitcoinReconciliationReceipt(operation, model.Receipt{Identity: "foreign", State: "SUBMITTED"}); observed.State != "SUBMITTED" {
		t.Fatal("unrelated transaction changed the original state")
	}
	operation.Plan.Account.Family = "evm"
	if observed := bitcoinReconciliationReceipt(operation, model.Receipt{Identity: "original", State: "SUBMITTED"}); observed.State != "SUBMITTED" {
		t.Fatal("Bitcoin reconciliation changed another network")
	}
}

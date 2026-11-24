package walletcore

import (
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

// A positive observation of the original Bitcoin transaction below the
// confirmation threshold reopens its reservation after an earlier confirmation.
// Unavailable providers and missing transactions do not establish a reorg.
func bitcoinReconciliationReceipt(operation journal.Operation, receipt model.Receipt) model.Receipt {
	if operation.Plan.Account.Family == "bitcoin" && operation.State == "CONFIRMED" && operation.Signed != nil && receipt.Identity == operation.Signed.Identity && receipt.State == "SUBMITTED" {
		receipt.State = "REORGED"
		receipt.Detail = "The original Bitcoin transaction is now observed below six confirmations. Its original bytes and account reservation are retained; no replacement is authorized."
	}
	return receipt
}

package evm

import "errors"

// ErrInsufficientPendingFunds is not a fee quote or retry capability. The
// pending ledger no longer covers the exact native value and verified gas
// reserve, so callers must refresh or resolve the original pending operation.
var ErrInsufficientPendingFunds = errors.New("insufficient pending spendable gas currency balance")

// Token shortages are locally checked against the exact confirmed/pending
// token identity. They are distinct from missing native gas and RPC failures.
var (
	ErrInsufficientTokenBalance        = errors.New("insufficient verified token balance")
	ErrInsufficientPendingTokenBalance = errors.New("insufficient pending spendable token balance")
)

var (
	ErrPaymentGasEstimate       = errors.New("EVM payment gas estimation failed")
	ErrPaymentSimulation        = errors.New("EVM payment simulation failed")
	ErrPaymentExecutionReverted = errors.New("EVM payment simulation reverted")
	ErrPaymentUnsupportedMemo   = errors.New("EVM payments do not support a memo")
	ErrPaymentRecipientPolicy   = errors.New("EVM payment recipient is a protected contract")
)

// InsufficientFeeBalanceError is a local preparation result emitted only after
// the adapter has computed and checked its exact fee reserve. No partial plan,
// signature or authority is returned. Max may use this quote to prepare a
// smaller native transfer again; RPC failures never create this error.
type InsufficientFeeBalanceError struct {
	FeeAsset string
	MaxFee   string
}

func (*InsufficientFeeBalanceError) Error() string {
	return "insufficient gas currency balance"
}

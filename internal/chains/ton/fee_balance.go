package ton

import "errors"

// ErrInsufficientTokenBalance describes a locally verified canonical token
// shortage, separately from issuer/RPC failures or missing native execution fees.
var ErrInsufficientTokenBalance = errors.New("insufficient verified USDT token balance")

// InsufficientNativeFeeBalanceError is emitted only after preparation computes
// its exact GRAM fee estimate and fixed account-storage reserve. It exposes no
// partial plan or signature and is not an RPC error. Token preparation can report
// missing GRAM, but Max may use this quote only for the selected native asset.
type InsufficientNativeFeeBalanceError struct {
	MaxFee         string
	StorageReserve string
}

func (*InsufficientNativeFeeBalanceError) Error() string {
	return "insufficient GRAM for payment, fees and storage reserve"
}

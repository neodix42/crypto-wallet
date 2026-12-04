package near

// InsufficientFeeBalanceError is emitted only after current native account
// state, protocol costs, gas price and required storage have been checked.
// It is a local preparation result, not a failed provider fee observation or
// authority to change/retry an original payment. Values are public atomic NEAR.
type InsufficientFeeBalanceError struct {
	FeeAsset       string
	MaxFee         string
	StorageReserve string
	Available      string
}

func (*InsufficientFeeBalanceError) Error() string {
	return "insufficient spendable NEAR including storage and fee reserve"
}

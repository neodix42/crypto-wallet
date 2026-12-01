package bybit

import "errors"

// SpotResponseError identifies only a fixed validation category. Authenticated
// values, response bodies and provider-controlled field names are never kept.
type SpotResponseError struct{ field string }

func NewSpotResponseError(field string) *SpotResponseError {
	err := &SpotResponseError{field: field}
	err.field = err.Field()
	return err
}

func (*SpotResponseError) Error() string { return "Bybit spot response could not be verified" }
func (*SpotResponseError) Unwrap() error { return ErrInvalidResponse }
func (e *SpotResponseError) Field() string {
	if e != nil {
		switch e.field {
		case "RESPONSE", "PAGE", "CURSOR", "CATEGORY", "IDENTITY", "SIDE", "ORDER_TYPE", "ORDER_QTY", "MARKET_UNIT", "LEVERAGE", "CUM_EXEC_QTY", "CUM_EXEC_VALUE", "CUM_EXEC_FEE", "AVG_PRICE", "ORDER_STATUS", "REJECT_REASON", "EXEC_PRICE", "EXEC_QTY", "EXEC_VALUE", "EXEC_FEE", "FEE_CURRENCY", "EXTRA_FEES":
			return e.field
		}
	}
	return "RESPONSE"
}

func spotResponseReadFailure(err error) error {
	if errors.Is(err, ErrInvalidResponse) && !errors.Is(err, ErrAuthorization) {
		return NewSpotResponseError("RESPONSE")
	}
	return err
}

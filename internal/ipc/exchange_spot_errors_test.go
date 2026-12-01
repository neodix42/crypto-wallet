package ipc

import (
	"errors"
	"testing"
)

func TestSpotResponseDiagnosticsAdmitOnlyFixedFieldsAndOriginalReadStages(t *testing.T) {
	fields := []string{"RESPONSE", "PAGE", "CURSOR", "CATEGORY", "IDENTITY", "SIDE", "ORDER_TYPE", "ORDER_QTY", "MARKET_UNIT", "LEVERAGE", "CUM_EXEC_QTY", "CUM_EXEC_VALUE", "CUM_EXEC_FEE", "AVG_PRICE", "ORDER_STATUS", "REJECT_REASON", "EXEC_PRICE", "EXEC_QTY", "EXEC_VALUE", "EXEC_FEE", "FEE_CURRENCY", "EXTRA_FEES"}
	for _, stage := range []string{"EXECUTIONS", "ORDER_STATUS"} {
		for _, field := range fields {
			cause := "SPOT_" + field
			code := PublicErrorCode(NewExchangeReadError(stage, cause))
			parsedStage, parsedCause, ok := ExchangeReadErrorParts(code)
			if !ok || parsedStage != stage || parsedCause != cause || SafeErrorCode(code) != code {
				t.Fatal("fixed spot field lost", stage, field, code)
			}
			if PublicErrorCode(errors.New(code)) != "REQUEST_FAILED_STATE_UNKNOWN" {
				t.Fatal("untyped provider text gained diagnostic authority")
			}
		}
	}
	for _, stage := range []string{"KEY", "BALANCE", "COIN", "FEE", "TICKER", "DEPOSIT_CREDIT", "WITHDRAWALS", "TRANSFER_STATUS", "POST_ORDER"} {
		for _, field := range fields {
			if PublicErrorCode(NewExchangeReadError(stage, "SPOT_"+field)) != "REQUEST_FAILED_STATE_UNKNOWN" {
				t.Fatal("spot field escaped its original order/execution read stage", stage, field)
			}
		}
	}
	for _, cause := range []string{"SPOT_PRIVATE_BODY_CANARY", "SPOT_EXEC_QTY/private", "SPOT_EXEC_FEE\nsecret", "SPOT_EXEC_QTY__BYBIT_10005", "SPOT_execQty"} {
		if PublicErrorCode(NewExchangeReadError("EXECUTIONS", cause)) != "REQUEST_FAILED_STATE_UNKNOWN" {
			t.Fatal("provider text became a spot diagnostic", cause)
		}
	}
}

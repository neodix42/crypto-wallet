package walletcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
)

func TestSpotValidationDiagnosticsKeepOnlyReviewedFieldsInOriginalReadStages(t *testing.T) {
	for _, field := range []string{"RESPONSE", "PAGE", "CURSOR", "CATEGORY", "IDENTITY", "SIDE", "ORDER_TYPE", "ORDER_QTY", "MARKET_UNIT", "LEVERAGE", "CUM_EXEC_QTY", "CUM_EXEC_VALUE", "CUM_EXEC_FEE", "AVG_PRICE", "ORDER_STATUS", "REJECT_REASON", "EXEC_PRICE", "EXEC_QTY", "EXEC_VALUE", "EXEC_FEE", "FEE_CURRENCY", "EXTRA_FEES"} {
		cause := fmt.Errorf("PRIVATE_BODY_CANARY credentials: %w", bybit.NewSpotResponseError(field))
		for _, stage := range []string{"EXECUTIONS", "ORDER_STATUS"} {
			classified := exchangeReadFailure(stage, cause)
			if code := ipc.PublicErrorCode(classified); code != "EXCHANGE_READ_"+stage+"__SPOT_"+field || strings.Contains(classified.Error(), "CANARY") {
				t.Fatal("spot diagnostic lost its fixed field or disclosed provider text", stage, field, code)
			}
		}
		if code := ipc.PublicErrorCode(exchangeReadFailure("KEY", cause)); code != "EXCHANGE_READ_KEY__PROVIDER_INVALID_RESPONSE" {
			t.Fatal("spot field escaped its read stage", code)
		}
	}
	unknown := bybit.NewSpotResponseError("PRIVATE_BODY_CANARY")
	if code := ipc.PublicErrorCode(exchangeReadFailure("EXECUTIONS", unknown)); code != "EXCHANGE_READ_EXECUTIONS__SPOT_RESPONSE" || strings.Contains(unknown.Error(), "CANARY") {
		t.Fatal("unknown spot field escaped sanitization", code)
	}
	for _, cause := range []error{errors.Join(bybit.ErrAuthorization, bybit.NewSpotResponseError("RESPONSE")), errors.Join(ipc.NewRequestError("REQUEST_CANCELLED"), bybit.NewSpotResponseError("RESPONSE")), errors.Join(ipc.NewRequestError("REQUEST_DENIED"), bybit.NewSpotResponseError("RESPONSE")), errors.Join(ipc.NewRequestError("WALLET_LOCKED"), bybit.NewSpotResponseError("RESPONSE"))} {
		code := ipc.PublicErrorCode(exchangeReadFailure("EXECUTIONS", cause))
		if strings.Contains(code, "SPOT_") || code != "REQUEST_CANCELLED" && code != "EXCHANGE_READ_EXECUTIONS__PROVIDER_AUTHENTICATION_FAILED" && code != "EXCHANGE_READ_EXECUTIONS__REQUEST_DENIED" && code != "EXCHANGE_READ_EXECUTIONS__WALLET_LOCKED" {
			t.Fatal("response field masked cancellation or private authentication failure", code)
		}
	}
}

func TestVerifiedBybitExecutionFailuresRetainFixedFieldsWithoutPartialBudgets(t *testing.T) {
	for _, test := range []struct {
		name, field string
		edit        func(*bybit.ExecutionPage, *bybit.Order)
	}{
		{"category", "CATEGORY", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.Category = "linear" }},
		{"identity", "IDENTITY", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].OrderID = "foreign" }},
		{"duplicate", "IDENTITY", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List = append(p.List, p.List[0]) }},
		{"side", "SIDE", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].Side = "Buy" }},
		{"type", "ORDER_TYPE", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].OrderType = "Limit" }},
		{"quantity", "EXEC_QTY", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].ExecQty = "PRIVATE_AMOUNT_CANARY" }},
		{"value", "EXEC_VALUE", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].ExecValue = "0" }},
		{"price", "EXEC_PRICE", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].ExecPrice = "0" }},
		{"fee", "EXEC_FEE", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].ExecFee = "PRIVATE_FEE_CANARY" }},
		{"fee-currency", "FEE_CURRENCY", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].FeeCurrency = "MNT" }},
		{"missing-extra-fees", "EXTRA_FEES", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].ExtraFees = nil }},
		{"unknown-extra-fees", "EXTRA_FEES", func(p *bybit.ExecutionPage, _ *bybit.Order) {
			p.List[0].ExtraFees = json.RawMessage(`[{"feeCoin":"USDT","feeType":"PRIVATE_TAX_CANARY","subFeeType":"PRIVATE_TAX_CANARY","feeRate":"0.01","fee":"0.01"}]`)
		}},
		{"extra-fee-currency", "FEE_CURRENCY", func(p *bybit.ExecutionPage, _ *bybit.Order) {
			p.List[0].ExtraFees = json.RawMessage(`[{"feeCoin":"MNT","feeType":"GST","subFeeType":"IND_GST","feeRate":"0.01","fee":"0.01"}]`)
		}},
		{"cumulative-quantity", "CUM_EXEC_QTY", func(_ *bybit.ExecutionPage, o *bybit.Order) { o.CumExecQty = "0.2" }},
		{"cumulative-value", "CUM_EXEC_VALUE", func(_ *bybit.ExecutionPage, o *bybit.Order) { o.CumExecValue = "201" }},
		{"excess-fee", "EXEC_FEE", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List[0].ExecFee = "201" }},
		{"empty-page-continuation", "PAGE", func(p *bybit.ExecutionPage, _ *bybit.Order) { p.List, p.NextPageCursor = []bybit.Execution{}, "next" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := fixtureRemoteOrder()
			order := fixtureOrderRecord(request)
			page := bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{fixtureExecution(request)}}
			test.edit(&page, &order)
			api := newFixtureExchangeAPI()
			api.executions = func(_, _, _ string) (bybit.ExecutionPage, error) { return page, nil }
			base, quote, fees, err := verifiedExchangeExecutions(context.Background(), api, request, order)
			var field *bybit.SpotResponseError
			if !errors.As(err, &field) || field.Field() != test.field || base != "" || quote != "" || fees != nil || api.posts != 0 {
				t.Fatal("failed execution gained a partial budget or lost its fixed cause", base, quote, fees, err)
			}
			if code := ipc.PublicErrorCode(exchangeReadFailure("EXECUTIONS", err)); code != "EXCHANGE_READ_EXECUTIONS__SPOT_"+test.field || strings.Contains(code+err.Error(), "CANARY") {
				t.Fatal("execution failure exposed values or lost the failed field", code)
			}
		})
	}
}

func TestVerifiedBybitZeroOrderMetadataRetainsExactPositiveFillAndFeeBudget(t *testing.T) {
	request := fixtureRemoteOrder()
	order := fixtureOrderRecord(request)
	api := newFixtureExchangeAPI()
	api.executions = func(_, _, _ string) (bybit.ExecutionPage, error) {
		fill := fixtureExecution(request)
		fill.OrderQty = "0.000000"
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{fill}}, nil
	}
	base, quote, fees, err := verifiedExchangeExecutions(context.Background(), api, request, order)
	if err != nil || base != "0.1" || quote != "200" || fees["USDT"] != "0.2" || api.posts != 0 {
		t.Fatal("zero nonspending metadata changed exact actual fill or fees", base, quote, fees, err)
	}
	api.endpoint = "https://api.binance.com"
	api.executions = func(_, _, _ string) (bybit.ExecutionPage, error) {
		fill := fixtureExecution(request)
		fill.ExecQty = "invalid"
		return bybit.ExecutionPage{Category: "spot", List: []bybit.Execution{fill}}, nil
	}
	_, _, _, err = verifiedExchangeExecutions(context.Background(), api, request, order)
	if !errors.Is(err, errExchange) {
		t.Fatal("Bybit diagnostics changed another provider's failure classification", err)
	}
}

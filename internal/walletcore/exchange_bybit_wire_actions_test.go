package walletcore

// Synthetic public HTTP fixtures exercise the real Bybit request builder,
// authenticated response parser, core policies, and inherited-pipe journal.
// There are no real credentials, venue requests, wallet funds or signatures.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

type bybitCoreWire struct {
	t              *testing.T
	path, action   string
	accountID      string
	memberMode     string
	failure        string
	balanceQueries []url.Values
	posts          int
	transfer       bybit.TransferRequest
	transferCursor string
	transferFields map[string]string
	transferReads  []url.Values
	order          bybit.SpotOrder
	withdrawal     bybit.WithdrawalRequest
}

func (w *bybitCoreWire) response(request *http.Request, result any) (*http.Response, error) {
	raw, err := json.Marshal(map[string]any{"retCode": 0, "retMsg": "OK", "result": result, "retExtInfo": map[string]any{}, "time": 1700000000000})
	if err != nil {
		return nil, err
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(string(raw))), Request: request}, nil
}

func (w *bybitCoreWire) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != "https" || request.URL.Host != "api.bybit.com" {
		w.t.Error("fixture escaped the reviewed Bybit endpoint", request.URL)
	}
	query := request.URL.Query()
	if request.Method == "GET" {
		switch request.URL.Path {
		case "/v5/user/query-api":
			return w.response(request, map[string]any{"userID": 123, "readOnly": 0, "isMaster": true, "uta": 1, "permissions": map[string]any{"Spot": []string{"SpotTrade"}, "Wallet": []string{"AccountTransfer", "Withdraw"}}})
		case "/v5/asset/transfer/query-account-coin-balance":
			w.balanceQueries = append(w.balanceQueries, query)
			kind, coin := query.Get("accountType"), query.Get("coin")
			amounts := map[string]any{"coin": coin, "walletBalance": "1549.606", "transferBalance": "1549.606", "transferSafeAmount": "", "ltvTransferSafeAmount": ""}
			if w.action == "withdraw" {
				amounts["transferSafeAmount"] = "1549.606"
			}
			result := map[string]any{"accountType": kind, "bizType": 1, "memberId": "123", "balance": amounts}
			switch w.memberMode {
			case "omitted":
				delete(result, "memberId")
			case "empty":
				result["memberId"] = ""
			case "null":
				result["memberId"] = nil
			case "number":
				result["memberId"] = json.Number("123")
			case "zero-string":
				result["memberId"] = "0"
			case "zero-number":
				result["memberId"] = json.Number("0")
			case "number-mismatch":
				result["memberId"] = json.Number("999")
			case "fraction":
				result["memberId"] = json.Number("123.0")
			case "exponent":
				result["memberId"] = json.Number("123e0")
			case "bool":
				result["memberId"] = true
			}
			if w.accountID != "omitted" {
				result["accountId"] = w.accountID
			}
			authorized := false
			if strings.HasSuffix(w.failure, "-after-confirmation") {
				operations, _ := readPublicState(w.t, w.path)["exchangeOps"].([]any)
				for _, operation := range operations {
					authorized = authorized || operation.(map[string]any)["state"] == "AUTHORIZED"
				}
			}
			switch w.failure {
			case "uid":
				result["memberId"] = "999"
			case "coin":
				amounts["coin"] = "OTHER"
			case "pool":
				result["accountType"] = "CONTRACT"
			case "zero":
				amounts["transferBalance"] = "0"
			case "safe-zero":
				amounts["transferSafeAmount"] = "0"
			case "safe-missing":
				delete(amounts, "transferSafeAmount")
			case "safe-malformed":
				amounts["transferSafeAmount"] = "PRIVATE_PROVIDER_VALUE"
			case "ltv-zero":
				amounts["ltvTransferSafeAmount"] = "0"
			case "uid-after-confirmation":
				if authorized {
					result["memberId"] = "999"
				}
			case "cap-after-confirmation":
				if authorized {
					if w.action == "withdraw" {
						amounts["transferSafeAmount"] = "0"
					} else {
						amounts["transferBalance"] = "0"
					}
				}
			}
			return w.response(request, result)
		case "/v5/market/instruments-info":
			instrument := map[string]any{"symbol": "VVVUSDT", "baseCoin": "VVV", "quoteCoin": "USDT", "status": "Trading", "lotSizeFilter": map[string]string{"basePrecision": "0.01", "quotePrecision": "0.000001", "minOrderAmt": "5", "maxMarketOrderQty": "1000000"}, "priceFilter": map[string]string{"tickSize": "0.0001"}}
			return w.response(request, map[string]any{"category": "spot", "list": []any{instrument}})
		case "/v5/market/tickers":
			return w.response(request, map[string]any{"category": "spot", "list": []any{map[string]string{"symbol": "VVVUSDT", "lastPrice": "5", "bid1Price": "5", "ask1Price": "5"}}})
		case "/v5/account/fee-rate":
			return w.response(request, map[string]any{"list": []any{map[string]string{"symbol": "VVVUSDT", "takerFeeRate": "0.001", "makerFeeRate": "0.001"}}})
		case "/v5/asset/coin/query-info":
			chain := map[string]string{"chain": "TON", "chainType": "TON", "contractAddress": ton.USDTMaster, "chainDeposit": "1", "chainWithdraw": "1", "confirmation": "1", "safeConfirmNumber": "1", "depositMin": "0", "withdrawMin": "1", "withdrawMax": "100000", "withdrawFee": "0.1", "withdrawPercentageFee": "0", "minAccuracy": "6"}
			return w.response(request, map[string]any{"rows": []any{map[string]any{"coin": "USDT", "name": "Tether", "chains": []any{chain}}}})
		case "/v5/asset/transfer/query-inter-transfer-list":
			w.transferReads = append(w.transferReads, query)
			row := map[string]string{"transferId": w.transfer.TransferID, "coin": w.transfer.Coin, "amount": w.transfer.Amount, "fromAccountType": w.transfer.FromAccountType, "toAccountType": w.transfer.ToAccountType, "status": "SUCCESS"}
			for field, value := range w.transferFields {
				row[field] = value
			}
			return w.response(request, map[string]any{"list": []any{row}, "nextPageCursor": w.transferCursor})
		case "/v5/order/realtime":
			return w.response(request, map[string]any{"category": "spot", "list": []any{map[string]string{"orderId": "public-order", "orderLinkId": w.order.OrderLinkID, "symbol": w.order.Symbol, "side": w.order.Side, "orderType": "Market", "marketUnit": w.order.MarketUnit, "isLeverage": "0", "qty": w.order.Qty, "orderStatus": "New", "cumExecQty": "0", "cumExecValue": "0", "avgPrice": "0"}}, "nextPageCursor": ""})
		case "/v5/asset/withdraw/query-record":
			return w.response(request, map[string]any{"rows": []any{}, "nextPageCursor": ""})
		}
	}
	if request.Method == "POST" {
		raw, err := io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
		// The actual client may emit a write only after its exact original
		// payload has crossed the inherited-pipe authorization boundary.
		matches := 0
		operations, _ := readPublicState(w.t, w.path)["exchangeOps"].([]any)
		for _, item := range operations {
			op := item.(map[string]any)
			if op["payload"] == string(raw) && op["state"] == "SUBMITTING" {
				matches++
			}
		}
		if matches != 1 || request.Header.Get("X-BAPI-SIGN") == "" || request.Header.Get("X-BAPI-API-KEY") == "" {
			w.t.Error("HTTP POST lacked a unique durably authorized original payload", matches)
		}
		w.posts++
		switch request.URL.Path {
		case "/v5/asset/transfer/inter-transfer":
			if err := json.Unmarshal(raw, &w.transfer); err != nil {
				return nil, err
			}
			return w.response(request, map[string]string{"transferId": w.transfer.TransferID, "status": "SUCCESS"})
		case "/v5/order/create":
			if err := json.Unmarshal(raw, &w.order); err != nil {
				return nil, err
			}
			return w.response(request, map[string]string{"orderId": "public-order", "orderLinkId": w.order.OrderLinkID})
		case "/v5/asset/withdraw/create":
			if err := json.Unmarshal(raw, &w.withdrawal); err != nil {
				return nil, err
			}
			return w.response(request, map[string]string{"id": "public-withdrawal"})
		}
	}
	return nil, fmt.Errorf("unplanned synthetic HTTP path: %s %s", request.Method, request.URL.Path)
}

func wireBybitCoordinator(t *testing.T, action, accountID string) (*core, *bybitCoreWire, string) {
	t.Helper()
	c, _, adapter, path := venueCoordinator(t)
	adapter.networks = []model.Network{{ID: "ton-mainnet", Family: "ton", Assets: []model.Asset{{ID: "ton-mainnet:USDT", Symbol: "USDT", Decimals: 6, Contract: ton.USDTMaster}}}}
	state := readPublicState(t, path)
	state["accounts"] = []model.Account{{ID: "owned-ton", Network: "ton-mainnet", Family: "ton", Address: "UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ"}}
	writePublicState(t, path, state)
	wire := &bybitCoreWire{t: t, path: path, action: action, accountID: accountID}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		return bybit.NewWithTransport(endpoint, func(ctx context.Context, request bybit.AuthRequest) (bybit.Auth, error) {
			auth, err := authorize(ctx, request)
			if err == nil && wire.failure == "changed-key" && request.Path == "/v5/asset/transfer/query-account-coin-balance" {
				auth.APIKey = "differentPublicFixtureKey"
			}
			return auth, err
		}, wire)
	}
	return c, wire, path
}

func wireBybitAction(action string) (string, map[string]any) {
	switch action {
	case "funding":
		return "exchangeVenueTransfer", map[string]any{"coin": "USDT", "amount": "10", "fromAccountType": "FUND"}
	case "return":
		return "exchangeVenueTransfer", map[string]any{"coin": "USDT", "amount": "10", "fromAccountType": "UNIFIED"}
	case "spot":
		return "exchangeSpotOrder", map[string]any{"symbol": "VVVUSDT", "side": "Buy", "amount": "10", "slippage": "0.5"}
	default:
		return "exchangeWithdraw", map[string]any{"accountId": "owned-ton", "assetId": "ton-mainnet:USDT", "amount": "10", "existingFunds": true, "fundingOnly": true}
	}
}

func TestBybitDocumentedHTTPBalancesReachCoreForBothMovesVVVSpotAndTONUSDTWithdrawal(t *testing.T) {
	for _, action := range []string{"funding", "return", "spot", "withdraw"} {
		for _, accountID := range []string{"omitted", "", "1631385"} {
			t.Run(action+"/account-id-"+accountID, func(t *testing.T) {
				c, wire, path := wireBybitCoordinator(t, action, accountID)
				if action == "withdraw" {
					out, err := c.handle(message("exchangeWithdrawOptions", map[string]any{"coin": "USDT", "sourceAccountId": "owned-ton", "existingFunds": true, "coinBased": true}))
					if err != nil {
						t.Fatal("TON USDT receiving routes failed through HTTP parser", err)
					}
					options := out.(exchangeCoinWithdrawOptions)
					if options.FundingState != "ready" || options.FundingAvailable != "1549.606" || len(options.Destinations) != 1 || options.Destinations[0].AccountID != "owned-ton" || options.Destinations[0].AssetID != "ton-mainnet:USDT" || options.Destinations[0].Chain != "TON" {
						t.Fatal("real parsed balance did not enable the exact owned TON route", options)
					}
				}
				method, request := wireBybitAction(action)
				out, err := c.handle(message(method, request))
				if err != nil || wire.posts != 1 || independentExchangeOperationCount(t, path) != 1 {
					t.Fatal("documented HTTP balance could not reach its normal authorized action", out, err, wire.posts)
				}
				result := out.(exchangeResult)
				if result.State != "CONFIRMED" && result.State != "PENDING" {
					t.Fatal("accepted fixture action lost its exact operation", result)
				}
				for _, q := range wire.balanceQueries {
					if q.Get("withTransferSafeAmount") != "1" || q.Get("memberId") != "" || q.Get("toMemberId") != "" {
						t.Fatal("balance purpose introduced cross-UID or unprotected reads", q)
					}
					if action == "spot" || action == "withdraw" {
						if q.Get("toAccountType") != "" || q.Get("withLtvTransferSafeAmount") != "" || q.Get("accountType") != map[string]string{"spot": "UNIFIED", "withdraw": "FUND"}[action] {
							t.Fatal("spot/withdraw balance read targeted an unrelated account", q)
						}
					} else {
						to, ltv := "UNIFIED", ""
						if q.Get("accountType") == "UNIFIED" {
							to, ltv = "FUND", "1"
						}
						if q.Get("toAccountType") != to || q.Get("withLtvTransferSafeAmount") != ltv {
							t.Fatal("internal transfer omitted its direction or LTV exit query", q)
						}
					}
				}
				if len(wire.balanceQueries) < map[string]int{"funding": 2, "return": 2, "spot": 2, "withdraw": 3}[action] {
					t.Fatal("fresh balance observations or post-confirmation recheck were skipped", action, wire.balanceQueries)
				}
				if action == "spot" && (wire.order.Symbol != "VVVUSDT" || wire.order.Side != "Buy" || wire.order.Qty != "10" || wire.order.MarketUnit != "quoteCoin" || wire.order.IsLeverage != 0) {
					t.Fatal("spot fixture acquired borrowing or changed the chosen instrument", wire.order)
				}
				if action == "withdraw" && (wire.withdrawal.Coin != "USDT" || wire.withdrawal.Chain != "TON" || wire.withdrawal.Address != "UQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAJKZ" || wire.withdrawal.Amount != "10" || wire.withdrawal.AccountType != "FUND") {
					t.Fatal("withdrawal changed its owned network/destination or source", wire.withdrawal)
				}
			})
		}
	}
}

func TestBybitHTTPTransferWithCursorConfirmsBothDirectionsAndSelectedCoins(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		for _, coin := range []string{"APT", "USDT"} {
			t.Run(from+"/"+coin, func(t *testing.T) {
				c, wire, path := wireBybitCoordinator(t, "funding", "omitted")
				wire.transferCursor = "eyJtaW5JRCI6MTIzLCJtYXhJRCI6MTIzfQ=="
				out, err := c.handle(message("exchangeVenueTransfer", map[string]string{"coin": coin, "amount": "10", "fromAccountType": from}))
				if err != nil {
					t.Fatal(err)
				}
				result := out.(exchangeResult)
				if result.State != "CONFIRMED" || result.Code != "" || result.RemoteID != wire.transfer.TransferID || wire.posts != 1 || independentExchangeOperationCount(t, path) != 1 {
					t.Fatal("exact successful transfer with pagination metadata was not confirmed", result, wire.posts)
				}
				operation := readPublicState(t, path)["exchangeOps"].([]any)[0].(map[string]any)
				var payload bybit.TransferRequest
				if err := json.Unmarshal([]byte(operation["payload"].(string)), &payload); err != nil {
					t.Fatal(err)
				}
				to := map[string]string{"FUND": "UNIFIED", "UNIFIED": "FUND"}[from]
				if operation["id"] != result.ID || operation["state"] != "CONFIRMED" || operation["externalId"] != result.RemoteID || payload != wire.transfer || payload.Coin != coin || payload.Amount != "10" || payload.FromAccountType != from || payload.ToAccountType != to {
					t.Fatal("transfer status changed the original durable identity or payload", operation, payload)
				}
				if len(wire.transferReads) != 1 || wire.transferReads[0].Get("transferId") != payload.TransferID || wire.transferReads[0].Get("limit") != "50" {
					t.Fatal("status lookup did not use the exact original transfer ID", wire.transferReads)
				}
			})
		}
	}
}

func TestBybitHTTPTransferCursorPreservesPendingUntilExactReadOnlyRecovery(t *testing.T) {
	for _, from := range []string{"FUND", "UNIFIED"} {
		for _, failure := range []string{"cursor", "transferId", "coin", "amount", "direction"} {
			t.Run(from+"/"+failure, func(t *testing.T) {
				c, wire, path := wireBybitCoordinator(t, "funding", "omitted")
				wire.transferCursor = "opaque-cursor"
				switch failure {
				case "cursor":
					wire.transferCursor = "invalid\ncursor"
				case "direction":
					wire.transferFields = map[string]string{"fromAccountType": map[string]string{"FUND": "UNIFIED", "UNIFIED": "FUND"}[from], "toAccountType": from}
				default:
					wire.transferFields = map[string]string{failure: map[string]string{"transferId": "00000000-0000-0000-0000-000000000099", "coin": "USDT", "amount": "11"}[failure]}
				}
				out, err := c.handle(message("exchangeVenueTransfer", map[string]string{"coin": "APT", "amount": "10", "fromAccountType": from}))
				if err != nil {
					t.Fatal(err)
				}
				first := out.(exchangeResult)
				before := readPublicState(t, path)["exchangeOps"].([]any)[0].(map[string]any)
				if first.State != "PENDING" || first.Code != "EXCHANGE_READ_TRANSFER_STATUS__PROVIDER_INVALID_RESPONSE" || first.RemoteID != wire.transfer.TransferID || before["state"] != "PENDING" || before["externalId"] != first.RemoteID || wire.posts != 1 {
					t.Fatal("invalid follow-up certified completion or erased the acknowledgement", first, before)
				}
				wire.transferCursor, wire.transferFields = "opaque-cursor", nil
				out, err = c.handle(message("exchangeReconcile", map[string]string{"id": first.ID, "provider": "bybit"}))
				if err != nil {
					t.Fatal(err)
				}
				final := out.(exchangeResult)
				after := readPublicState(t, path)["exchangeOps"].([]any)[0].(map[string]any)
				if final.State != "CONFIRMED" || final.Code != "" || final.ID != first.ID || final.RemoteID != first.RemoteID || after["state"] != "CONFIRMED" || after["externalId"] != first.RemoteID || before["payload"] != after["payload"] || before["digest"] != after["digest"] || wire.posts != 1 || independentExchangeOperationCount(t, path) != 1 {
					t.Fatal("read-only recovery replaced or resubmitted the original transfer", first, final, after, wire.posts)
				}
				if len(wire.transferReads) != 2 {
					t.Fatal("unexpected transfer status reads", wire.transferReads)
				}
				for _, query := range wire.transferReads {
					if query.Get("transferId") != wire.transfer.TransferID || query.Get("limit") != "50" {
						t.Fatal("read-only recovery changed the original request identity", query)
					}
				}
			})
		}
	}
}

func TestBybitHTTPBalanceIdentityAndPurposeCapsRefuseBeforePreparation(t *testing.T) {
	for _, action := range []string{"funding", "return", "spot", "withdraw"} {
		for _, failure := range []string{"uid", "coin", "pool", "zero", "safe-malformed"} {
			t.Run(action+"/"+failure, func(t *testing.T) {
				c, wire, path := wireBybitCoordinator(t, action, "omitted")
				wire.failure = failure
				method, request := wireBybitAction(action)
				if _, err := c.handle(message(method, request)); err == nil || wire.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
					t.Fatal("invalid HTTP balance acquired custody authority", action, failure, err)
				}
			})
		}
	}
	for _, failure := range []string{"safe-zero", "safe-missing"} {
		t.Run("withdraw/"+failure, func(t *testing.T) {
			c, wire, path := wireBybitCoordinator(t, "withdraw", "omitted")
			wire.failure = failure
			method, request := wireBybitAction("withdraw")
			if _, err := c.handle(message(method, request)); err == nil || wire.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("withdrawal substituted ledger balance for an unknown/zero safe cap", failure, err)
			}
		})
	}
	c, wire, path := wireBybitCoordinator(t, "return", "omitted")
	wire.failure = "ltv-zero"
	method, request := wireBybitAction("return")
	if _, err := c.handle(message(method, request)); err == nil || wire.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("UNIFIED exit ignored its real zero LTV cap", err)
	}
}

func TestBybitLegacyQuoteCannotUseAnotherUIDEvenWithBusinessAccountID(t *testing.T) {
	c, api, _, path := fixtureExchangeCoordinator(t)
	api.balanceHook = func(kind, coin string) (bybit.Balance, error) {
		balance := ownTransferBalance(kind, coin)
		balance.MemberID, balance.AccountID = "999", "trusted-looking-but-unmatched"
		return balance, nil
	}
	if _, err := c.handle(exchangeMessage("exchangeQuote", map[string]any{"side": "Sell"})); err == nil || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("a business account ID substituted for the fresh API-key UID", err)
	}
	if _, err := c.ensureExchangeFunds(c.epoch, api, api.info, "exchange-account", "ethereum-mainnet:native", "ETH", "0.1", "FUND"); err == nil {
		t.Fatal("legacy sufficient-funds shortcut skipped its ownership proof")
	}
	if independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("foreign balance caused a preparation")
	}
}

func TestBybitHTTPBalanceRechecksFreshIdentityAndCapAfterConfirmation(t *testing.T) {
	for _, action := range []string{"spot", "withdraw"} {
		for _, failure := range []string{"uid-after-confirmation", "cap-after-confirmation"} {
			t.Run(action+"/"+failure, func(t *testing.T) {
				c, wire, path := wireBybitCoordinator(t, action, "omitted")
				wire.failure = failure
				method, request := wireBybitAction(action)
				if _, err := c.handle(message(method, request)); err == nil || wire.posts != 0 {
					t.Fatal("post-confirmation balance changes reached HTTP submission", action, failure, err)
				}
				operations, _ := readPublicState(t, path)["exchangeOps"].([]any)
				if len(operations) != 1 || operations[0].(map[string]any)["state"] != "CANCELLED" {
					t.Fatal("fresh refusal did not retain the original unsigned cancelled record", operations)
				}
			})
		}
	}
}

func TestBybitSignedOwnHTTPBalancesAcceptImplicitUIDForAllFourActions(t *testing.T) {
	for _, action := range []string{"funding", "return", "spot", "withdraw"} {
		for _, member := range []string{"omitted", "empty", "null", "zero-string", "zero-number", "number"} {
			t.Run(action+"/"+member, func(t *testing.T) {
				c, wire, path := wireBybitCoordinator(t, action, "omitted")
				wire.memberMode = member
				method, request := wireBybitAction(action)
				out, err := c.handle(message(method, request))
				if err != nil || wire.posts != 1 || independentExchangeOperationCount(t, path) != 1 {
					t.Fatal("authenticated own-account response without a repeated UID was rejected", out, err, wire.posts)
				}
				result := out.(exchangeResult)
				if result.State != "CONFIRMED" && result.State != "PENDING" {
					t.Fatal("own-query proof lost the original operation", result)
				}
				if action == "withdraw" && (wire.withdrawal.Chain != "TON" || wire.withdrawal.Coin != "USDT" || wire.withdrawal.AccountType != "FUND") {
					t.Fatal("implicit UID changed the selected owned withdrawal route", wire.withdrawal)
				}
			})
		}
	}
}

func TestBybitOwnHTTPProofRefusesMalformedMismatchAndChangedCredential(t *testing.T) {
	for _, action := range []string{"funding", "return", "spot", "withdraw"} {
		for _, member := range []string{"number-mismatch", "fraction", "exponent", "bool", "changed-key", "changed-key-explicit"} {
			t.Run(action+"/"+member, func(t *testing.T) {
				c, wire, path := wireBybitCoordinator(t, action, "omitted")
				wire.memberMode = member
				if member == "changed-key" {
					wire.memberMode, wire.failure = "omitted", "changed-key"
				} else if member == "changed-key-explicit" {
					wire.memberMode, wire.failure = "", "changed-key"
				}
				method, request := wireBybitAction(action)
				_, err := c.handle(message(method, request))
				if err == nil || wire.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
					t.Fatal("unmatched own-account proof reached economic preparation", member, err)
				}
				category := "TYPE"
				if member == "number-mismatch" {
					category = "MISMATCH"
				} else if strings.HasPrefix(member, "changed-key") {
					category = "MISSING"
				}
				if code := ipc.PublicErrorCode(err); code != "EXCHANGE_READ_BALANCE__BALANCE_MEMBER_ID_"+category {
					t.Fatal("own-account refusal lost its precise safe category", member, code)
				}
			})
		}
	}
}

func TestBybitImplicitUIDProofRequiresFreshMatchingSignedQueryAndCannotBeSerialized(t *testing.T) {
	c, wire, _ := wireBybitCoordinator(t, "spot", "omitted")
	wire.memberMode = "omitted"
	client, _, err := c.exchangeClientAt(c.epoch)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx := context.Background()
	info, err := client.APIKeyInfo(ctx)
	if err != nil {
		t.Fatal(err)
	}
	balance, err := exchangeBalanceForPurpose(ctx, client, "UNIFIED", "USDT", bybit.BalancePurposeSpot)
	if err != nil || balance.MemberID != "" || exchangeBalanceIdentityError(balance, info, client.Endpoint(), "UNIFIED", "USDT") != nil {
		t.Fatal("real own-query proof could not establish the implicit UID", balance, err)
	}
	for _, change := range []string{"endpoint", "pool", "coin", "key-info", "key-info-uid", "serialized-balance", "explicit-mismatch"} {
		t.Run(change, func(t *testing.T) {
			candidate, key, endpoint, pool, coin := balance, info, client.Endpoint(), "UNIFIED", "USDT"
			switch change {
			case "endpoint":
				endpoint = "https://api.bytick.com"
			case "pool":
				pool = "FUND"
			case "coin":
				coin = "VVV"
			case "key-info":
				raw, _ := json.Marshal(info)
				key = bybit.APIKeyInformation{}
				_ = json.Unmarshal(raw, &key)
			case "key-info-uid":
				key.UserID = 999
			case "serialized-balance":
				raw, _ := json.Marshal(balance)
				candidate = bybit.Balance{}
				_ = json.Unmarshal(raw, &candidate)
			case "explicit-mismatch":
				candidate.MemberID = "999"
			}
			var classified *bybit.BalanceResponseError
			if err := exchangeBalanceIdentityError(candidate, key, endpoint, pool, coin); !errors.As(err, &classified) || !errors.Is(err, bybit.ErrInvalidResponse) {
				t.Fatal("implicit UID proof was reused outside its original signed scope", change, err)
			}
			if change == "explicit-mismatch" && classified.Field != bybit.BalanceResponseMemberIDMismatch {
				t.Fatal("explicit foreign UID fell back to the implicit proof", classified)
			}
			if change != "explicit-mismatch" && classified.Field != bybit.BalanceResponseMemberIDMissing {
				t.Fatal("unmatched request provenance was not classified as missing ownership proof", classified)
			}
		})
	}
	legacy := ownTransferBalance("UNIFIED", "USDT")
	legacy.MemberID = ""
	if err := exchangeBalanceIdentityError(legacy, info, client.Endpoint(), "UNIFIED", "USDT"); err == nil {
		t.Fatal("plain compatibility balance manufactured an implicit own-query proof")
	}
	legacy.MemberID = "123"
	if err := exchangeBalanceIdentityError(legacy, bybit.APIKeyInformation{UserID: 123}, client.Endpoint(), "UNIFIED", "USDT"); err != nil {
		t.Fatal("explicit exact-UID compatibility balance lost its identity", err)
	}
}

func TestBybitPublicActionsCannotRequestForeignUIDBalanceSelectors(t *testing.T) {
	for _, action := range []string{"funding", "return", "spot", "withdraw"} {
		for _, selector := range []string{"memberId", "toMemberId"} {
			c, wire, path := wireBybitCoordinator(t, action, "omitted")
			wire.memberMode = "omitted"
			method, request := wireBybitAction(action)
			request[selector] = "999"
			if _, err := c.handle(message(method, request)); err == nil || len(wire.balanceQueries) != 0 || wire.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
				t.Fatal("caller selected a foreign UID while requesting implicit own identity", action, selector, err)
			}
		}
	}
}

func TestBybitExplicitUIDCannotDowngradeChangedSignedReadToLegacyIdentity(t *testing.T) {
	c, _, _ := wireBybitCoordinator(t, "spot", "omitted")
	client, _, err := c.exchangeClientAt(c.epoch)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	info, err := client.APIKeyInfo(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	balance, err := exchangeBalanceForPurpose(context.Background(), client, "UNIFIED", "USDT", bybit.BalancePurposeSpot)
	if err != nil || exchangeBalanceIdentityError(balance, info, client.Endpoint(), "UNIFIED", "USDT") != nil {
		t.Fatal("explicit signed owner response was not usable", err)
	}
	for _, change := range []string{"endpoint", "pool", "coin", "key-info", "key-info-and-member", "serialized-balance", "amount"} {
		t.Run(change, func(t *testing.T) {
			candidate, key, endpoint, pool, coin := balance, info, client.Endpoint(), "UNIFIED", "USDT"
			switch change {
			case "endpoint":
				endpoint = "https://api.bytick.com"
			case "pool":
				pool = "FUND"
			case "coin":
				coin = "VVV"
			case "key-info":
				raw, _ := json.Marshal(info)
				key = bybit.APIKeyInformation{}
				_ = json.Unmarshal(raw, &key)
			case "key-info-and-member":
				key.UserID, candidate.MemberID = 999, "999"
			case "serialized-balance":
				raw, _ := json.Marshal(balance)
				candidate = bybit.Balance{}
				_ = json.Unmarshal(raw, &candidate)
			case "amount":
				candidate.Balance.TransferBalance = "999999"
			}
			var classified *bybit.BalanceResponseError
			if err := exchangeBalanceIdentityError(candidate, key, endpoint, pool, coin); !errors.As(err, &classified) || classified.Field != bybit.BalanceResponseMemberIDMissing {
				t.Fatal("matching explicit UID bypassed its original signed query snapshot", change, err)
			}
		})
	}
}

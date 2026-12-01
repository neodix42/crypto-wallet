package walletcore

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

// Real coordinator, signer process, encrypted checkpoints and Bybit client;
// only HTTP responses are synthetic. No external connection is possible.
type automaticRecoveryHTTP struct {
	t                                        *testing.T
	c                                        *core
	record                                   vault.AutomaticSwapRecord
	balances                                 map[string]string
	order                                    bybit.SpotOrder
	transfer                                 bybit.TransferRequest
	withdrawal                               bybit.WithdrawalRequest
	rejectFee, rejectWrite, loseAck, visible bool
	invalidOrderCursor                       bool
	invalidExecutionFee                      bool
	getHMACs, postHMACs, orderLookups        int
	orderPosts, transferPosts, withdrawPosts int
	inputs, confirmations                    int
}

func (w *automaticRecoveryHTTP) adjust(pool, coin, quantity string, add bool) {
	w.t.Helper()
	current, err := exchangeAtomic(w.balances[pool+":"+coin])
	value, otherErr := exchangeAtomic(quantity)
	if err != nil || otherErr != nil {
		w.t.Fatal("invalid synthetic custody arithmetic", err, otherErr)
	}
	if add {
		current.Add(current, value)
	} else {
		current.Sub(current, value)
	}
	if current.Sign() < 0 {
		w.t.Fatal("synthetic custody underflow")
	}
	w.balances[pool+":"+coin], _ = exchangeDecimal(current)
}

func (w *automaticRecoveryHTTP) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Scheme != "https" || request.URL.Host != "api.bybit.com" {
		w.t.Fatal("HTTP escaped the fixed synthetic Bybit endpoint")
	}
	raw := []byte(request.URL.RawQuery)
	if request.Method == "POST" {
		var err error
		raw, err = io.ReadAll(request.Body)
		if err != nil {
			return nil, err
		}
	}
	if !strings.HasPrefix(request.URL.Path, "/v5/market/") {
		key := request.Header.Get("X-BAPI-API-KEY")
		mac := hmac.New(sha256.New, []byte("PUBLIC-stage-three-secret-74318"))
		_, _ = fmt.Fprintf(mac, "%s%s%s%s", request.Header.Get("X-BAPI-TIMESTAMP"), key, request.Header.Get("X-BAPI-RECV-WINDOW"), raw)
		if key != "PUBLIC-stage-three-key-74318" || request.Header.Get("X-BAPI-SIGN") != hex.EncodeToString(mac.Sum(nil)) {
			w.t.Fatal("actual signer HMAC did not bind the exact HTTP payload")
		}
		if request.Method == "POST" {
			w.postHMACs++
		} else {
			w.getHMACs++
		}
	}
	response := func(result any) (*http.Response, error) {
		encoded, err := json.Marshal(map[string]any{"retCode": 0, "result": result})
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(encoded)), Request: request}, err
	}
	query := request.URL.Query()
	if request.Method == "GET" {
		switch request.URL.Path {
		case "/v5/user/query-api":
			return response(map[string]any{"userID": 123, "readOnly": 0, "isMaster": true, "uta": 1, "permissions": map[string]any{"Spot": []string{"SpotTrade"}, "Wallet": []string{"AccountTransfer", "Withdraw"}}})
		case "/v5/asset/coin/query-info":
			return response(map[string]any{"rows": []bybit.Coin{{Coin: "APT", Name: "Aptos", Chains: []bybit.Chain{{Chain: "APTOS", ChainType: "Aptos", Confirmation: "1", SafeConfirmNumber: "1", ChainDeposit: "1", ChainWithdraw: "1", DepositMin: "0.001", WithdrawMin: "0.01", WithdrawMax: "100000", WithdrawFee: "0.01", WithdrawPercentageFee: "0", MinAccuracy: "8"}}}}})
		case "/v5/asset/transfer/query-account-coin-balance":
			value := w.balances[query.Get("accountType")+":"+query.Get("coin")]
			return response(map[string]any{"accountType": query.Get("accountType"), "accountId": "10001", "memberId": "123", "balance": map[string]string{"coin": query.Get("coin"), "walletBalance": value, "transferBalance": value, "transferSafeAmount": value, "ltvTransferSafeAmount": value}})
		case "/v5/asset/withdraw/query-address":
			return response(map[string]any{"rows": []bybit.WithdrawalAddress{{Coin: "APT", Chain: "APTOS", Address: w.record.TargetAccount.Address, AddressType: 0, Verified: 1}}, "nextPageCursor": ""})
		case "/v5/market/instruments-info":
			instrument := bybit.Instrument{Symbol: "APTUSDT", BaseCoin: "APT", QuoteCoin: "USDT", Status: "Trading"}
			instrument.LotSizeFilter.BasePrecision, instrument.LotSizeFilter.QuotePrecision = "0.01", "0.000001"
			instrument.LotSizeFilter.MinOrderAmt, instrument.LotSizeFilter.MaxMarketOrderQty, instrument.PriceFilter.TickSize = "5", "86800", "0.0001"
			return response(map[string]any{"category": "spot", "list": []bybit.Instrument{instrument}})
		case "/v5/market/tickers":
			return response(map[string]any{"category": "spot", "list": []bybit.Ticker{{Symbol: "APTUSDT", LastPrice: "3.757", Bid1Price: "3.757", Ask1Price: "3.758"}}})
		case "/v5/account/fee-rate":
			return response(map[string]any{"list": []bybit.FeeRate{{Symbol: "APTUSDT", TakerFeeRate: "0.001", MakerFeeRate: "0.001"}}})
		case "/v5/order/realtime", "/v5/order/history":
			w.orderLookups++
			if query.Get("orderLinkId") != w.order.OrderLinkID || query.Get("symbol") != "APTUSDT" {
				w.t.Fatal("recovery queried a different order identity", query)
			}
			// Use independent wire fields rather than serializing the receiving
			// DTO: the real API returns a cursor even for a single exact order.
			rows := []map[string]any{}
			if w.visible {
				rows = append(rows, map[string]any{"orderId": "accepted-original-order", "orderLinkId": w.order.OrderLinkID, "symbol": "APTUSDT", "side": "Buy", "orderType": "Market", "qty": "100", "marketUnit": "quoteCoin", "isLeverage": "0", "orderStatus": "Filled", "cumExecQty": "26.49", "cumExecValue": "99.997101", "cumExecFee": "0.02649", "avgPrice": "3.7749", "rejectReason": "EC_NoError", "timeInForce": "IOC", "createdTime": "1796122797000", "updatedTime": "1796122798000"})
			}
			cursor := "page_args%3Doriginal%26symbol%3DAPTUSDT%26"
			if w.invalidOrderCursor {
				cursor = "invalid\ncursor"
			}
			return response(map[string]any{"category": "spot", "list": rows, "nextPageCursor": cursor})
		case "/v5/execution/list":
			// A quoteCoin Market Buy may report zero non-spending orderQty
			// metadata. The actual positive fills, fees and original order still
			// supply every spending and proceeds check, through real HTTP JSON.
			fill := map[string]any{"orderId": "accepted-original-order", "orderLinkId": w.order.OrderLinkID, "symbol": "APTUSDT", "side": "Buy", "orderType": "Market", "orderQty": "0", "execId": "original-fill", "execQty": "26.49", "execValue": "99.997101", "execPrice": "3.7749", "execFee": "0.02649", "feeCurrency": "APT", "extraFees": ""}
			if w.invalidExecutionFee {
				fill["execFee"] = nil
			}
			return response(map[string]any{"category": "spot", "list": []map[string]any{fill}, "nextPageCursor": ""})
		case "/v5/asset/transfer/query-inter-transfer-list":
			return response(map[string]any{"list": []bybit.TransferRecord{{TransferID: w.transfer.TransferID, Coin: "APT", Amount: w.transfer.Amount, FromAccountType: "UNIFIED", ToAccountType: "FUND", Status: "SUCCESS"}}, "nextPageCursor": ""})
		case "/v5/asset/withdraw/query-record":
			return response(bybit.WithdrawalPage{Rows: []bybit.WithdrawalRecord{{WithdrawID: "original-withdrawal", Coin: "APT", Chain: "APTOS", Amount: "26.45351", WithdrawFee: "0.01", Status: "success", ToAddress: w.record.TargetAccount.Address, WithdrawType: 0}}})
		}
	}
	if request.Method == "POST" {
		var fields map[string]json.RawMessage
		_ = json.Unmarshal(raw, &fields)
		id := ""
		for _, key := range []string{"orderLinkId", "transferId", "requestId"} {
			if json.Unmarshal(fields[key], &id) == nil && id != "" {
				break
			}
		}
		var operation vault.ExchangeOperation
		if err := w.c.childCallAt(w.c.epoch, "exchangeOperation", map[string]string{"id": strings.ReplaceAll(id, "-", "")}, &operation); err != nil || operation.State != "SUBMITTING" || operation.Payload != string(raw) || operation.Digest != vault.ExchangeDigest(operation) {
			w.t.Fatal("HTTP write preceded its exact durable SUBMITTING original", operation, err)
		}
		switch request.URL.Path {
		case "/v5/order/create":
			w.orderPosts++
			_ = json.Unmarshal(raw, &w.order)
			w.adjust("UNIFIED", "USDT", "99.997101", false)
			w.adjust("UNIFIED", "APT", "26.46351", true)
			if w.loseAck {
				w.loseAck = false
				return nil, errors.New("PRIVATE_LOST_ACK_CANARY")
			}
			return response(bybit.OrderAcknowledgement{OrderID: "accepted-original-order", OrderLinkID: w.order.OrderLinkID})
		case "/v5/asset/transfer/inter-transfer":
			w.transferPosts++
			_ = json.Unmarshal(raw, &w.transfer)
			if w.transfer.Coin != "APT" || w.transfer.FromAccountType != "UNIFIED" || w.transfer.ToAccountType != "FUND" {
				w.t.Fatal("recovery repeated the already completed Funding transfer")
			}
			w.adjust("UNIFIED", "APT", w.transfer.Amount, false)
			w.adjust("FUND", "APT", w.transfer.Amount, true)
			return response(bybit.TransferAcknowledgement{TransferID: w.transfer.TransferID, Status: "SUCCESS"})
		case "/v5/asset/withdraw/create":
			w.withdrawPosts++
			_ = json.Unmarshal(raw, &w.withdrawal)
			w.adjust("FUND", "APT", w.withdrawal.Amount, false)
			return response(bybit.WithdrawalAcknowledgement{ID: "original-withdrawal"})
		}
	}
	return nil, fmt.Errorf("unexpected synthetic Bybit path %s %s", request.Method, request.URL.Path)
}

func TestAutomaticHTTPFailuresResumeWithActualSignerAndOriginalOnlyRecovery(t *testing.T) {
	for _, scenario := range []string{"typed-read-authorization", "typed-write-authorization", "accepted-order-lost-ack", "accepted-order-invalid-status", "accepted-order-invalid-executions"} {
		t.Run(scenario, func(t *testing.T) {
			dir, record, signed := stageThreeEncryptedFixture(t)
			child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
			var chainIO atomic.Int32
			adapters := chains.All()
			for i, adapter := range adapters {
				adapters[i] = stageThreeOfflineAdapter{Adapter: adapter, calls: &chainIO}
			}
			c := &core{child: child, adapters: adapters, last: time.Now()}
			t.Cleanup(c.lock)
			w := &automaticRecoveryHTTP{t: t, c: c, record: record, rejectFee: scenario == "typed-read-authorization", rejectWrite: scenario == "typed-write-authorization", loseAck: scenario == "accepted-order-lost-ack", visible: scenario != "accepted-order-lost-ack", invalidOrderCursor: scenario == "accepted-order-invalid-status", balances: map[string]string{"FUND:USDT": "1535.606", "UNIFIED:USDT": "100", "FUND:APT": "7", "UNIFIED:APT": "9"}}
			w.invalidExecutionFee = scenario == "accepted-order-invalid-executions"
			var publicWire bytes.Buffer
			c.publicChannel = &ipc.Channel{W: &publicWire}
			child.OnPrompt = func(raw json.RawMessage) error {
				if err := c.relayPrompt(raw); err != nil {
					return err
				}
				frame, err := (&ipc.Channel{R: &publicWire}).Read()
				if err != nil {
					return err
				}
				prompt, err := uiprompt.DecodePrompt(frame.Body)
				if err != nil {
					return err
				}
				reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
				if prompt.Kind == "input" {
					w.inputs++
					reply.Values = []string{tonProfileTestPassword}
				} else if prompt.Kind == "confirm" && prompt.Title == "Resume automatic Bybit swap" && strings.Contains(prompt.Summary, record.Policy.MinimumReceive) {
					w.confirmations++
				} else {
					return fmt.Errorf("unexpected recovery prompt")
				}
				body, _ := json.Marshal(reply)
				return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: body})
			}
			call := func(method string, body any) any {
				t.Helper()
				request := message(method, body)
				request.Session = "actual-http-recovery"
				result, err := c.handle(request)
				if err != nil {
					t.Fatal(method, err)
				}
				return result
			}
			view := func(method string) automaticSwapView {
				return call(method, map[string]string{"id": record.ID}).(automaticSwapView)
			}
			call("unlock", struct{}{})
			c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
				return bybit.NewWithTransport(endpoint, func(ctx context.Context, request bybit.AuthRequest) (bybit.Auth, error) {
					if w.rejectWrite && request.Method == "POST" {
						w.rejectWrite = false
						request.TimestampMS -= time.Minute.Milliseconds()
						_, err := authorize(ctx, request)
						if err == nil {
							t.Fatal("actual signer accepted stale POST authority")
						}
						return bybit.Auth{}, fmt.Errorf("PRIVATE_AUTH_CANARY: %w", errors.Join(err, &bybit.APIError{Code: 10001}))
					}
					if w.rejectFee && request.Path == "/v5/account/fee-rate" {
						w.rejectFee = false
						request.TimestampMS -= time.Minute.Milliseconds()
						_, err := authorize(ctx, request) // Actual signer denies this stale read.
						if err == nil {
							t.Fatal("actual signer accepted stale read authority")
						}
						// A nested numeric cause is NOT a Bybit HTTP rejection and
						// must not trigger time recovery or replace REQUEST_DENIED.
						return bybit.Auth{}, fmt.Errorf("PRIVATE_AUTH_CANARY: %w", errors.Join(err, &bybit.APIError{Code: 10002}))
					}
					return authorize(ctx, request)
				}, w)
			}
			view("exchangeAutomaticSwapStatus")
			view("exchangeAutomaticSwapResume")
			stopped := view("exchangeAutomaticSwapTick")
			if stopped.State != "STOPPED" || stopped.Stage != 3 || strings.Contains(stopped.Message, "CANARY") || chainIO.Load() != 0 {
				t.Fatal("first stage-three failure was hidden or changed chain authority", stopped)
			}
			var unsigned vault.ExchangeOperation
			if scenario == "typed-read-authorization" {
				if stopped.Code != "EXCHANGE_READ_FEE__REQUEST_DENIED" || w.orderPosts != 0 || w.postHMACs != 0 || stopped.Steps[2].OperationID != "" {
					t.Fatal("typed private read failure was lost or created a mutation", stopped)
				}
			} else if scenario == "typed-write-authorization" {
				if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": stopped.Steps[2].OperationID}, &unsigned); err != nil || unsigned.State != "AUTHORIZED" || unsigned.RejectionCode != 0 || unsigned.ExternalID != "" || stopped.Code != "REQUEST_DENIED" || w.orderPosts != 0 || w.postHMACs != 0 {
					t.Fatal("local POST denial became a remote rejection or reached HTTP", unsigned, stopped, err)
				}
			} else if scenario == "accepted-order-invalid-status" || scenario == "accepted-order-invalid-executions" {
				id := stopped.Steps[2].OperationID
				var original vault.ExchangeOperation
				wantCode := "EXCHANGE_READ_ORDER_STATUS__SPOT_CURSOR"
				if scenario == "accepted-order-invalid-executions" {
					wantCode = "EXCHANGE_READ_EXECUTIONS__SPOT_EXEC_FEE"
				}
				if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": id}, &original); err != nil || original.State != "PENDING" || original.ExternalID != "accepted-original-order" || stopped.Code != wantCode || w.orderPosts != 1 || w.postHMACs != 1 {
					t.Fatal("invalid status erased an acknowledged original or its precise failure", original, stopped, err)
				}
				for range 2 {
					unchanged := view("exchangeAutomaticSwapStatus")
					if unchanged.State != "STOPPED" || unchanged.Code != stopped.Code || unchanged.Steps[2].OperationID != id || w.orderPosts != 1 || w.postHMACs != 1 {
						t.Fatal("read-only status replayed the accepted original", unchanged)
					}
				}
				w.invalidOrderCursor = false
				w.invalidExecutionFee = false
			} else {
				id := stopped.Steps[2].OperationID
				var original vault.ExchangeOperation
				if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": id}, &original); err != nil || original.State != "UNKNOWN" || original.ExternalID != "" || w.orderPosts != 1 || w.postHMACs != 1 {
					t.Fatal("lost acknowledgement erased the already accepted original", original, err)
				}
				view("exchangeAutomaticSwapResume")
				missing := view("exchangeAutomaticSwapTick")
				if missing.State != "STOPPED" || missing.Code != "EXCHANGE_AUTOMATIC_ORDER_UNCONFIRMED" || missing.Steps[2].OperationID != id || w.orderLookups != 2 || w.orderPosts != 1 || w.postHMACs != 1 {
					t.Fatal("invisible exact original was replaced or lost its uncertainty reason", missing)
				}
				w.visible = true
			}
			view("exchangeAutomaticSwapResume")
			var final automaticSwapView
			for range 3 {
				final = view("exchangeAutomaticSwapTick")
			}
			confirmations := 2
			if scenario == "accepted-order-lost-ack" {
				confirmations = 3
			}
			if final.State != "COMPLETED" || w.orderPosts != 1 || w.transferPosts != 1 || w.withdrawPosts != 1 || w.postHMACs != 3 || w.getHMACs == 0 || w.inputs != 1 || w.confirmations != confirmations || chainIO.Load() != 0 || w.order.SlippageTolerance != "0.45" {
				t.Fatal("explicit resume did not complete only the original authorized stages", final, w.orderPosts, w.transferPosts, w.withdrawPosts)
			}
			if w.balances["FUND:USDT"] != "1535.606" || w.balances["UNIFIED:USDT"] != "0.002899" || w.balances["FUND:APT"] != "7" || w.balances["UNIFIED:APT"] != "9" {
				t.Fatal("recovery spent unrelated balances or original-quote remainder", w.balances)
			}
			var saved []vault.AutomaticSwapRecord
			if err := c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &saved); err != nil || len(saved) != 1 || saved[0].Policy != record.Policy || saved[0].StageIDs[0] != record.StageIDs[0] || saved[0].StageIDs[1] != record.StageIDs[1] || saved[0].StageIDs[2] != w.order.OrderLinkID || saved[0].NextStage != 6 {
				t.Fatal("recovery altered frozen policy or original completed IDs", err)
			}
			if scenario == "typed-write-authorization" {
				var cancelled vault.ExchangeOperation
				if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": unsigned.ID}, &cancelled); err != nil || cancelled.State != "CANCELLED" || cancelled.RejectionCode != 0 || cancelled.ID == w.order.OrderLinkID || cancelled.Payload != unsigned.Payload || cancelled.Digest != unsigned.Digest {
					t.Fatal("fresh approval erased or replayed the provably unsigned original", cancelled, err)
				}
			}
			var payment journal.Operation
			if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": record.Policy.DepositID}, &payment); err != nil || payment.Signed == nil || !bytes.Equal(payment.Signed.Bytes, signed.Bytes) {
				t.Fatal("HTTP recovery changed the original TON signed bytes", err)
			}
			if again := view("exchangeAutomaticSwapTick"); again.State != "COMPLETED" || w.postHMACs != 3 {
				t.Fatal("completed HTTP recovery replayed a mutation")
			}
		})
	}
}

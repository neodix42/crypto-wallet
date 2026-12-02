package walletcore

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
)

func TestBybitExactWithdrawalHTTPRecordMayHaveOpaqueCursor(t *testing.T) {
	for _, scenario := range []string{"success", "Pending", "foreign-id", "foreign-coin", "foreign-chain", "foreign-address", "foreign-memo", "invalid-fee", "off-chain", "duplicate", "missing", "invalid-cursor", "missing-ack"} {
		t.Run(scenario, func(t *testing.T) {
			c, _, _, path := fixtureExchangeCoordinator(t)
			request := bybit.WithdrawalRequest{Coin: "APT", Chain: "APTOS", Address: "0x" + strings.Repeat("3", 64), Amount: "130.34952", FeeType: 1, ForceChain: 1, AccountType: "FUND", RequestID: strings.Repeat("1", 32)}
			op := fixtureRemoteOperation("withdraw", request)
			op.State, op.ExternalID = "PENDING", "public-original-withdrawal-52987"
			row := map[string]any{"withdrawId": op.ExternalID, "coin": "APT", "chain": "APTOS", "amount": "130.33952", "withdrawFee": "0.01", "status": "success", "toAddress": request.Address, "tag": "", "withdrawType": 0, "txID": "0x" + strings.Repeat("b", 64), "createTime": "1796217642000", "updateTime": "1796217662000", "fee": "", "tax": "", "taxRate": "", "taxType": ""}
			cursor := "eyJtaW5JRCI6MTMxNjAzNDU4LCJtYXhJRCI6MTMxNjI5MDc2fQ=="
			rows := []any{row}
			switch scenario {
			case "Pending":
				row["status"] = "Pending"
			case "foreign-id":
				row["withdrawId"] = "foreign-withdrawal"
			case "foreign-coin":
				row["coin"] = "ETH"
			case "foreign-chain":
				row["chain"] = "ETH"
			case "foreign-address":
				row["toAddress"] = "0x" + strings.Repeat("4", 64)
			case "foreign-memo":
				row["tag"] = "foreign-memo"
			case "invalid-fee":
				row["withdrawFee"] = "invalid-public-fee"
			case "off-chain":
				row["withdrawType"] = 1
			case "duplicate":
				rows = append(rows, row)
			case "missing":
				rows = []any{}
			case "invalid-cursor":
				cursor = "invalid\ncursor"
			case "missing-ack":
				op.State, op.ExternalID = "UNKNOWN", ""
			}
			storeFixtureOperation(t, path, op)
			calls := 0
			const key, secret = "PUBLIC-withdrawal-key-52987", "PUBLIC-withdrawal-secret-52987"
			client, err := bybit.NewWithTransport("https://api.bybit.com", func(_ context.Context, auth bybit.AuthRequest) (bybit.Auth, error) {
				if auth.Method != "GET" || auth.Path != "/v5/asset/withdraw/query-record" {
					t.Error("status read requested write authority")
				}
				return bybit.HMAC(key, []byte(secret), auth)
			}, tokenIndexerTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				q := r.URL.Query()
				if r.Method != "GET" || r.URL.Host != "api.bybit.com" || r.URL.Path != "/v5/asset/withdraw/query-record" || q.Get("coin") != "APT" || q.Get("withdrawID") != op.ExternalID || q.Get("withdrawType") != "0" || q.Get("txID") != "" || q.Get("cursor") != "" {
					t.Error("status read left the exact acknowledged original identity", r.Method, r.URL.Path)
				}
				mac := hmac.New(sha256.New, []byte(secret))
				_, _ = fmt.Fprintf(mac, "%s%s%s%s", r.Header.Get("X-BAPI-TIMESTAMP"), key, r.Header.Get("X-BAPI-RECV-WINDOW"), r.URL.RawQuery)
				if r.Header.Get("X-BAPI-SIGN") != hex.EncodeToString(mac.Sum(nil)) {
					t.Error("GET HMAC did not bind its exact original query")
				}
				raw, _ := json.Marshal(map[string]any{"retCode": 0, "result": map[string]any{"rows": rows, "nextPageCursor": cursor}})
				return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(string(raw))), Request: r}, nil
			}))
			if err != nil {
				t.Fatal(err)
			}
			defer client.Close()
			result, err := c.reconcileExchangeAt(c.epoch, client, op)
			if err != nil {
				t.Fatal(err)
			}
			want := "PENDING"
			if scenario == "success" {
				want = "EXCHANGE_COMPLETED"
			} else if scenario == "missing-ack" {
				want = "UNKNOWN"
			}
			if result.State != want || result.RemoteID != op.ExternalID || calls > 1 || scenario == "missing-ack" && calls != 0 {
				t.Fatal("opaque metadata hid exact completion or changed an original", result.State, want, result.RemoteID, calls)
			}
			if scenario == "success" && (result.ReportedAmount != "130.33952" || result.ReportedFee != "0.01" || result.TransactionID == "" || !strings.Contains(result.Message, "does not independently")) {
				t.Fatal("original withdrawal evidence or chain-finality distinction lost", result)
			}
			if scenario != "success" && result.State == "EXCHANGE_COMPLETED" {
				t.Fatal("foreign, incomplete or unresolved record supplied completion")
			}
		})
	}
}

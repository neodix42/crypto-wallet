package bybit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestInventoryEnumeratesFundingAndUnifiedWithoutInventingAvailability(t *testing.T) {
	ctx := context.Background()
	client := testClient(t, "{}")
	requests := []string{}
	client.http.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != "GET" || request.Header.Get("X-BAPI-SIGN") == "" {
			t.Fatal("inventory was not an authenticated read")
		}
		requests = append(requests, request.URL.RequestURI())
		switch request.URL.Path {
		case "/v5/account/wallet-balance":
			return resultResponse(`{"list":[{"accountType":"UNIFIED","coin":[{"coin":"BTC","walletBalance":"0.123456789123456789","equity":"-0.01","borrowAmount":"0.2","spotBorrow":"0.1","availableToWithdraw":"999999"},{"coin":"DEBT","walletBalance":"-1","borrowAmount":"1"}]}]}`), nil
		default:
			kind := request.URL.Query().Get("accountType")
			if kind == "UNIFIED" {
				return resultResponse(`{"accountType":"UNIFIED","memberId":"123","balance":[{"coin":"BTC","walletBalance":"0.123456789123456789","transferBalance":"0.1"}]}`), nil
			}
			return resultResponse(`{"accountType":"FUND","memberId":"123","balance":[{"coin":"BTC","walletBalance":"1.234567891234567891","transferBalance":"1.2"},{"coin":"XYZ","walletBalance":"3"},{"coin":"USDT","walletBalance":"0","transferBalance":"0"}]}`), nil
		}
	})
	funding, err := client.FundingInventory(ctx)
	if err != nil || len(funding.Rows) != 3 || funding.Rows[0].WalletBalance != "1.234567891234567891" || !funding.Rows[0].TransferKnown || funding.Rows[1].TransferKnown || funding.Rows[2].TransferBalance != "0" {
		t.Fatal(funding, err)
	}
	unified, err := client.UnifiedInventory(ctx)
	if err != nil || len(unified.Rows) != 2 || unified.Rows[0].TransferKnown || unified.Rows[0].TransferBalance != "" || unified.Rows[1].WalletBalance != "-1" {
		t.Fatal(unified, err)
	}
	transfers, err := client.UnifiedTransferBalances(ctx, []string{"USDT", "BTC"})
	if err != nil || len(transfers.Rows) != 1 || transfers.Rows[0].TransferBalance != "0.1" {
		t.Fatal(transfers, err)
	}
	if strings.Join(requests, "\n") != "/v5/asset/transfer/query-account-coins-balance?accountType=FUND\n/v5/account/wallet-balance?accountType=UNIFIED\n/v5/asset/transfer/query-account-coins-balance?accountType=UNIFIED&coin=BTC%2CUSDT" {
		t.Fatal("inventory request scope changed", requests)
	}
}

func TestInventoryFailsClosedOnMalformedListsAmountsAndIdentities(t *testing.T) {
	for _, raw := range []string{
		`{}`, `null`,
		`[{"coin":"BTC","walletBalance":"1"},{"coin":"BTC","walletBalance":"2"}]`,
		`[{"coin":"BTC","walletBalance":1}]`,
		`[{"coin":"BTC","walletBalance":"1e2"}]`,
		`[{"coin":"BTC","walletBalance":"-1"}]`,
		`[{"coin":"BTC","walletBalance":"1","transferBalance":null}]`,
		`[{"coin":"BTC","walletBalance":"1","transferBalance":"-1"}]`,
		`[{"Coin":"BTC","walletBalance":"1"}]`,
	} {
		if _, err := parseInventoryRows(json.RawMessage(raw), false); err == nil {
			t.Fatal("accepted malformed Funding inventory", raw)
		}
	}
	for _, raw := range []string{
		`{"accountType":"UNIFIED","memberId":"123","balance":[]}`,
		`{"accountType":"FUND","memberId":"0123","balance":[]}`,
		`{"accountType":"FUND","memberId":"123","balance":null}`,
	} {
		if _, err := testClient(t, raw).FundingInventory(context.Background()); err == nil {
			t.Fatal("accepted different account/list", raw)
		}
	}
	if _, err := testClient(t, `{"accountType":"UNIFIED","memberId":"123","balance":[{"coin":"ETH","walletBalance":"1"}]}`).UnifiedTransferBalances(context.Background(), []string{"BTC"}); err == nil {
		t.Fatal("batch admitted an unsolicited coin")
	}
}

func TestInventorySupports4096RowsAndBoundsCoinBatchesBeforeHTTP(t *testing.T) {
	rows := make([]map[string]string, 4096)
	for i := range rows {
		rows[i] = map[string]string{"coin": fmt.Sprintf("C%04d", i), "walletBalance": "1", "transferBalance": "1"}
	}
	raw, _ := json.Marshal(rows)
	if parsed, err := parseInventoryRows(raw, false); err != nil || len(parsed) != 4096 {
		t.Fatal("all-held inventory truncated", len(parsed), err)
	}
	rows = append(rows, map[string]string{"coin": "OVER", "walletBalance": "1"})
	raw, _ = json.Marshal(rows)
	if _, err := parseInventoryRows(raw, false); err == nil {
		t.Fatal("unbounded rows accepted")
	}
	for _, coins := range [][]string{nil, {"BTC", "BTC"}, {"btc"}, {"C0", "C1", "C2", "C3", "C4", "C5", "C6", "C7", "C8", "C9", "C10"}} {
		client := testClient(t, `{}`)
		client.http.Transport = roundTripFunc(func(*http.Request) (*http.Response, error) {
			t.Fatal("invalid batch reached provider")
			return nil, nil
		})
		if _, err := client.UnifiedTransferBalances(context.Background(), coins); err == nil {
			t.Fatal("invalid batch accepted", coins)
		}
	}
}

func TestInventoryRejectsWrongAccountAndMissingOrDuplicateUnifiedLists(t *testing.T) {
	ctx := context.Background()
	for _, result := range []string{
		`{"list":[]}`, `{"list":null}`, `{"list":[{"accountType":"FUND","coin":[]}]}`,
		`{"list":[{"accountType":"UNIFIED","coin":null}]}`,
		`{"list":[{"accountType":"UNIFIED","coin":[]},{"accountType":"UNIFIED","coin":[]}]}`,
		`{"list":[{"accountType":"UNIFIED","coin":[{"coin":"BTC","walletBalance":"1","borrowAmount":"-1"}]}]}`,
	} {
		if _, err := testClient(t, result).UnifiedInventory(ctx); err == nil {
			t.Fatal("ambiguous Unified scope accepted", result)
		}
	}
	for _, result := range []string{
		`{"accountType":"UNIFIED","memberId":"123","balance":[]}`,
		`{"accountType":"FUND","balance":[]}`,
		`{"accountType":"FUND","memberId":"123","balance":null}`,
		`{"accountType":"FUND","memberId":123,"balance":[]}`,
	} {
		if _, err := testClient(t, result).FundingInventory(ctx); err == nil {
			t.Fatal("unbound Funding scope accepted", result)
		}
	}
	for _, kind := range []string{"FUND", "UNIFIED"} {
		client := testClient(t, `{"accountType":"`+kind+`","memberId":"123","balance":[]}`)
		var result InventoryAccount
		var err error
		if kind == "FUND" {
			result, err = client.FundingInventory(ctx)
		} else {
			result, err = client.UnifiedTransferBalances(ctx, []string{"BTC"})
		}
		if err != nil || result.Rows == nil || len(result.Rows) != 0 {
			t.Fatal("explicit empty scope rejected", result, err)
		}
	}
}

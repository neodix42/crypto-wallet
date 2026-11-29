package walletcore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
)

type fixtureInventoryAPI struct {
	*fixtureExchangeAPI
	funding, unified                    bybit.InventoryAccount
	fundingErr, unifiedErr, transferErr error
	fundingReads, unifiedReads          int
	metadataReads                       int
	batches                             [][]string
	transfers                           map[string]bybit.InventoryBalance
	metadata                            map[string]bybit.Coin
	metadataErrors                      map[string]error
	onRead                              func(context.Context)
}

func (a *fixtureInventoryAPI) FundingInventory(ctx context.Context) (bybit.InventoryAccount, error) {
	a.fundingReads++
	if a.onRead != nil {
		a.onRead(ctx)
	}
	return a.funding, a.fundingErr
}
func (a *fixtureInventoryAPI) UnifiedInventory(context.Context) (bybit.InventoryAccount, error) {
	a.unifiedReads++
	return a.unified, a.unifiedErr
}
func (a *fixtureInventoryAPI) UnifiedTransferBalances(_ context.Context, coins []string) (bybit.InventoryAccount, error) {
	a.batches = append(a.batches, append([]string(nil), coins...))
	result := bybit.InventoryAccount{AccountType: "UNIFIED", MemberID: "123", Rows: []bybit.InventoryBalance{}}
	for _, coin := range coins {
		if value, ok := a.transfers[coin]; ok {
			result.Rows = append(result.Rows, value)
		}
	}
	return result, a.transferErr
}
func (a *fixtureInventoryAPI) CoinInfo(ctx context.Context, coin string) (bybit.Coin, error) {
	a.metadataReads++
	if err := a.metadataErrors[coin]; err != nil {
		return bybit.Coin{}, err
	}
	if value, ok := a.metadata[coin]; ok {
		return value, nil
	}
	return a.fixtureExchangeAPI.CoinInfo(ctx, coin)
}

func inventoryCoordinator(t *testing.T) (*core, *fixtureInventoryAPI, string) {
	t.Helper()
	c, base, _, path := fixtureExchangeCoordinator(t)
	api := &fixtureInventoryAPI{fixtureExchangeAPI: base, funding: bybit.InventoryAccount{AccountType: "FUND", MemberID: "123", Rows: []bybit.InventoryBalance{}}, unified: bybit.InventoryAccount{AccountType: "UNIFIED", Rows: []bybit.InventoryBalance{}}, transfers: map[string]bybit.InventoryBalance{}, metadata: map[string]bybit.Coin{}, metadataErrors: map[string]error{}}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		base.endpoint, base.authorize = endpoint, authorize
		return api, nil
	}
	return c, api, path
}
func inventoryBalance(coin, wallet, transfer string) bybit.InventoryBalance {
	return bybit.InventoryBalance{Coin: coin, WalletBalance: wallet, TransferBalance: transfer, TransferKnown: transfer != ""}
}
func inventoryCall(t *testing.T, c *core, cursor string) exchangeInventoryPage {
	t.Helper()
	out, err := c.handle(message("exchangeInventory", map[string]string{"cursor": cursor}))
	if err != nil {
		t.Fatal(err)
	}
	return out.(exchangeInventoryPage)
}
func inventoryRowsByCoin(page exchangeInventoryPage) map[string]exchangeInventoryRow {
	rows := map[string]exchangeInventoryRow{}
	for _, row := range page.Rows {
		rows[row.Coin] = row
	}
	return rows
}

func TestExchangeInventoryLedgerOnlySkipsNetworkReadsUntilRequested(t *testing.T) {
	c, api, _ := inventoryCoordinator(t)
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("ETH", "1.234", "1")}
	api.transfers["ETH"] = inventoryBalance("ETH", "0.5", "0.4")
	api.metadataErrors["ETH"] = bybit.ErrInvalidResponse
	out, err := c.handle(message("exchangeInventory", map[string]any{"cursor": "", "ledgerOnly": true}))
	if err != nil {
		t.Fatal(err)
	}
	ledger := out.(exchangeInventoryPage)
	if ledger.State != "observed" || len(ledger.Rows) != 1 || ledger.Rows[0].Coin != "ETH" || ledger.Rows[0].Funding.WalletBalance != "1.234" || ledger.Rows[0].Unified.Available != "0.4" || ledger.Rows[0].NetworkState != "not-loaded" || len(ledger.Rows[0].Networks) != 0 || api.metadataReads != 0 || api.posts != 0 {
		t.Fatal("balance-only request loaded metadata or lost exact ledger observations", ledger, api.metadataReads)
	}
	full := inventoryCall(t, c, "")
	if api.metadataReads != 1 || len(full.Rows) != 1 || full.State != "partial" || full.Rows[0].NetworkState != "unknown" || api.posts != 0 {
		t.Fatal("explicit full inventory did not read and report its network metadata", full, api.metadataReads)
	}
	for _, body := range []string{`{"ledgerOnly":null}`, `{"ledgerOnly":"true"}`, `{"ledgerOnly":1}`, `{"LedgerOnly":true}`, `{"ledgerOnly":true,"ledgerOnly":false}`} {
		if _, err := c.exchangeInventoryAt(0, []byte(body)); err == nil {
			t.Fatal("malformed ledger-only selection changed the observation scope", body)
		}
	}
}

func TestExchangeInventoryIncludesUnsupportedHoldingsAndExactAvailableWithoutWrites(t *testing.T) {
	c, api, path := inventoryCoordinator(t)
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("ETH", "1.234567891234567891", "1.2"), inventoryBalance("XYZ", "7", ""), inventoryBalance("USDT", "0", "0"), inventoryBalance("EMPTY", "0", "0")}
	api.unified.Rows = []bybit.InventoryBalance{{Coin: "DEBT", WalletBalance: "-1", BorrowAmount: "1"}, inventoryBalance("ETH", "3", "")}
	api.transfers["ETH"] = inventoryBalance("ETH", "3", "2.000000000000000001")
	api.metadata["XYZ"] = bybit.Coin{Coin: "XYZ", Chains: []bybit.Chain{{Chain: "EXTERNAL", ChainType: "Unsupported ledger", ChainDeposit: "1", ChainWithdraw: "1"}}}
	page := inventoryCall(t, c, "")
	rows := inventoryRowsByCoin(page)
	if page.Total != 5 || len(rows) != 5 || page.NextCursor != "" || page.ObservedAt == "" || page.LedgerObservedAt == "" {
		t.Fatal(page)
	}
	if rows["ETH"].Funding.Available != "1.2" || rows["ETH"].Funding.WalletBalance != "1.234567891234567891" || rows["ETH"].Unified.Available != "2.000000000000000001" || rows["ETH"].Unified.AvailableKind != "transferable" {
		t.Fatal(rows["ETH"])
	}
	if rows["XYZ"].Funding.Available != "" || rows["XYZ"].Funding.State != "observed" || len(rows["XYZ"].Networks) != 1 || len(rows["XYZ"].Networks[0].OwnedRoutes) != 0 {
		t.Fatal("unsupported holding omitted or granted owned route", rows["XYZ"])
	}
	if rows["USDT"].Funding.Available != "0" || rows["USDT"].Unified.State != "not-reported" || rows["DEBT"].Unified.WalletBalance != "-1" || rows["DEBT"].Unified.Available != "" {
		t.Fatal("unknown/zero/debt confused", rows)
	}
	if rows["EMPTY"].Funding.Available != "0" || rows["EMPTY"].Funding.State != "observed" || rows["EMPTY"].Unified.Available != "" || rows["EMPTY"].Unified.State != "not-reported" {
		t.Fatal("provider-reported zero asset was omitted or missing pool invented", rows["EMPTY"])
	}
	if len(rows["ETH"].Networks[0].OwnedRoutes) != 1 || rows["ETH"].Networks[0].OwnedRoutes[0].AccountID != "exchange-account" {
		t.Fatal("exact owned route missing", rows["ETH"])
	}
	if api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("inventory changed economic state")
	}
	encoded, _ := json.Marshal(page)
	if strings.Contains(string(encoded), "credential") || strings.Contains(string(encoded), "fixtureApi") || strings.Contains(string(encoded), "availableToWithdraw") {
		t.Fatal("private/execution data leaked")
	}
}

func TestExchangeInventoryKeepsBalancesWhenPoolsOrMetadataAreUnavailable(t *testing.T) {
	for _, failure := range []string{"funding", "unified", "transfer", "metadata", "invalid-chain", "uid"} {
		t.Run(failure, func(t *testing.T) {
			c, api, _ := inventoryCoordinator(t)
			api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("ETH", "5", "4")}
			api.unified.Rows = []bybit.InventoryBalance{inventoryBalance("ETH", "3", "")}
			api.transfers["ETH"] = inventoryBalance("ETH", "3", "2")
			switch failure {
			case "funding":
				api.fundingErr = &bybit.APIError{Code: 10005}
			case "unified":
				api.unifiedErr = errors.New("synthetic private response must not escape")
			case "transfer":
				api.transferErr = bybit.ErrUnavailable
			case "metadata":
				api.metadataErrors["ETH"] = &bybit.CoinMetadataError{Field: "IDENTITY"}
			case "invalid-chain":
				api.metadata["ETH"] = bybit.Coin{Coin: "ETH", Chains: []bybit.Chain{api.chain}, InvalidChains: map[string]string{"ETH": "WITHDRAWAL_LIMIT"}}
			case "uid":
				api.funding.MemberID = "456"
			}
			page := inventoryCall(t, c, "")
			if page.State != "partial" || len(page.Rows) != 1 {
				t.Fatal(page)
			}
			row := page.Rows[0]
			if failure == "funding" || failure == "uid" {
				if row.Funding.State != "unknown" || row.Funding.Available != "" || row.Unified.WalletBalance != "3" {
					t.Fatal(row)
				}
			} else if row.Funding.Available != "4" {
				t.Fatal(row)
			}
			if failure == "transfer" && (row.Unified.Available != "" || row.Unified.WalletBalance != "3" || row.Unified.Error == "") {
				t.Fatal(row)
			}
			if failure == "metadata" && (row.NetworkState != "unknown" || len(row.Networks) != 0 || row.Funding.Available != "4") {
				t.Fatal(row)
			}
			if failure == "invalid-chain" && (row.Networks[0].State != "unknown" || row.Networks[0].WithdrawEnabled || len(row.Networks[0].OwnedRoutes) != 0) {
				t.Fatal(row)
			}
			encoded, _ := json.Marshal(page)
			if strings.Contains(string(encoded), "private response") {
				t.Fatal("raw provider error exposed")
			}
		})
	}
}

func TestExchangeInventoryExplicitRefreshReportsBothPoolFailuresAndRetriesFreshBalances(t *testing.T) {
	c, api, path := inventoryCoordinator(t)
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("USDT", "12.345678", "12.345678")}
	api.unified.Rows = []bybit.InventoryBalance{inventoryBalance("SLP", "4", "")}
	first := inventoryCall(t, c, "")
	if first.FundingState != "observed" || first.UnifiedState != "observed" || len(first.Rows) != 2 || api.fundingReads != 1 || api.unifiedReads != 1 {
		t.Fatal("initial holdings not observed", first)
	}
	// An explicit refresh must query both ledgers again. A failed read is an
	// unknown observation for the UI to mark stale, never a fresh zero balance.
	api.fundingErr = &bybit.APIError{Code: 10005}
	api.unifiedErr = errors.New("synthetic private response must remain hidden")
	failed := inventoryCall(t, c, "")
	if failed.Provider != "bybit" || failed.State != "partial" || failed.FundingState != "unknown" || failed.UnifiedState != "unknown" || failed.FundingError != "EXCHANGE_READ_BALANCE__BYBIT_10005" || failed.UnifiedError == "" || failed.Rows == nil || len(failed.Rows) != 0 || failed.Total != 0 || failed.Cursor == "" || failed.LedgerObservedAt == "" || failed.ObservedAt == "" || api.fundingReads != 2 || api.unifiedReads != 2 {
		t.Fatal("failed ledgers became an observed empty balance snapshot", failed)
	}
	encoded, _ := json.Marshal(failed)
	if strings.Contains(string(encoded), "private response") || strings.Contains(string(encoded), "walletBalance") {
		t.Fatal("read failure leaked provider detail or invented balance", string(encoded))
	}
	api.fundingErr, api.unifiedErr = nil, nil
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("USDT", "9.123456", "9.123456")}
	api.unified.Rows = []bybit.InventoryBalance{inventoryBalance("SLP", "7", "")}
	recovered := inventoryCall(t, c, "")
	rows := inventoryRowsByCoin(recovered)
	if recovered.FundingState != "observed" || recovered.UnifiedState != "observed" || recovered.FundingError != "" || recovered.UnifiedError != "" || rows["USDT"].Funding.WalletBalance != "9.123456" || rows["SLP"].Unified.WalletBalance != "7" || api.fundingReads != 3 || api.unifiedReads != 3 {
		t.Fatal("explicit retry reused failed or old ledger observation", recovered)
	}
	if api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("inventory refresh changed economic state")
	}
}

func TestExchangeInventoryPagesEveryHoldingBeyond256AndFreezesLedger(t *testing.T) {
	c, api, path := inventoryCoordinator(t)
	for i := 0; i < 300; i++ {
		api.funding.Rows = append(api.funding.Rows, inventoryBalance(fmt.Sprintf("C%04d", i), "1", "0.5"))
	}
	page := inventoryCall(t, c, "")
	seen := map[string]bool{}
	firstCursor := page.NextCursor
	for {
		if page.Total != 300 || len(page.Rows) > 32 {
			t.Fatal("held assets silently limited", page.Total, len(page.Rows))
		}
		for _, row := range page.Rows {
			if seen[row.Coin] || row.Funding.WalletBalance != "1" {
				t.Fatal("duplicate or mixed snapshot", row)
			}
			seen[row.Coin] = true
		}
		if page.NextCursor == "" {
			break
		}
		api.funding.Rows[0].WalletBalance = "999"
		page = inventoryCall(t, c, page.NextCursor)
	}
	if len(seen) != 300 || api.fundingReads != 1 || api.unifiedReads != 1 || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("enumeration was mixed or mutated", len(seen), api.fundingReads, api.unifiedReads)
	}
	for _, batch := range api.batches {
		if len(batch) == 0 || len(batch) > 10 {
			t.Fatal("unbounded Unified batch")
		}
	}
	inventoryCall(t, c, "")
	body, _ := json.Marshal(map[string]string{"cursor": firstCursor})
	if _, err := c.exchangeInventoryAt(0, body); err == nil {
		t.Fatal("superseded snapshot cursor remained usable")
	}
}

func TestExchangeInventoryPreviousUsesOpaqueFirstPageCursorWithoutRefreshingLedger(t *testing.T) {
	c, api, _ := inventoryCoordinator(t)
	for i := 0; i < 33; i++ {
		api.funding.Rows = append(api.funding.Rows, inventoryBalance(fmt.Sprintf("C%04d", i), "1", "1"))
	}
	first := inventoryCall(t, c, "")
	if first.Cursor == "" || first.NextCursor == "" {
		t.Fatal("missing current or next opaque cursor")
	}
	second := inventoryCall(t, c, first.NextCursor)
	api.funding.Rows[0].WalletBalance = "999"
	previous := inventoryCall(t, c, first.Cursor)
	if len(second.Rows) != 1 || len(previous.Rows) != 32 || previous.Cursor != first.Cursor || previous.NextCursor != first.NextCursor || previous.LedgerObservedAt != first.LedgerObservedAt || previous.Rows[0].Funding.WalletBalance != "1" || api.fundingReads != 1 || api.unifiedReads != 1 {
		t.Fatal("Previous silently refreshed or mixed enumeration", api.fundingReads, previous)
	}
	if len(c.inventory.cursors) != 2 {
		t.Fatal("repeated navigation grew cursor cache")
	}
}

func TestExchangeInventoryEmptySnapshotStillHasReusableOpaqueCurrentCursor(t *testing.T) {
	c, api, _ := inventoryCoordinator(t)
	first := inventoryCall(t, c, "")
	if first.Cursor == "" || first.NextCursor != "" || first.Total != 0 {
		t.Fatal(first)
	}
	again := inventoryCall(t, c, first.Cursor)
	if len(again.Rows) != 0 || again.Cursor != first.Cursor || api.fundingReads != 1 || api.unifiedReads != 1 {
		t.Fatal("empty page cursor refreshed ledger")
	}
}

func TestExchangeInventoryCursorExpiryScopeAndInvalidInputsFailClosed(t *testing.T) {
	for _, change := range []string{"expiry", "uid", "credential", "endpoint", "epoch", "lock", "foreigncursor"} {
		t.Run(change, func(t *testing.T) {
			c, api, path := inventoryCoordinator(t)
			for i := 0; i < 33; i++ {
				api.funding.Rows = append(api.funding.Rows, inventoryBalance(fmt.Sprintf("C%04d", i), "1", "1"))
			}
			page := inventoryCall(t, c, "")
			switch change {
			case "expiry":
				c.inventory.created = time.Now().Add(-11 * time.Minute)
			case "uid":
				api.info.UserID = 456
			case "credential":
				c.inventory.credential = "different-credential"
			case "endpoint":
				state := readPublicState(t, path)
				state["exchangeEndpoint"] = "https://api.bytick.com"
				writePublicState(t, path, state)
			case "epoch":
				c.epoch++
			case "lock":
				c.lock()
			case "foreigncursor":
				page.NextCursor = strings.Repeat("f", 48)
			}
			body, _ := json.Marshal(map[string]string{"cursor": page.NextCursor})
			if _, err := c.exchangeInventoryAt(0, body); err == nil {
				t.Fatal("stale/foreign inventory accepted", change)
			}
			if api.posts != 0 {
				t.Fatal("cursor caused economic action")
			}
		})
	}
	c, _, _ := inventoryCoordinator(t)
	for _, body := range []string{`{"cursor":null}`, `{"cursor":1}`, `{"coin":"ETH"}`, `{"Cursor":""}`, `{"cursor":"a","cursor":"b"}`} {
		if _, err := c.exchangeInventoryAt(0, []byte(body)); err == nil {
			t.Fatal("unreviewed request accepted", body)
		}
	}
}

func TestExchangeInventoryPreservesExplicitZeroInOtherPoolAndPartialNetworkEvidence(t *testing.T) {
	c, api, _ := inventoryCoordinator(t)
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("ETH", "0", "0")}
	api.unified.Rows = []bybit.InventoryBalance{inventoryBalance("ETH", "3", "")}
	bad := api.chain
	bad.WithdrawFee = "unvalidated-provider-fee-text"
	api.metadata["ETH"] = bybit.Coin{Coin: "ETH", Chains: []bybit.Chain{bad}, InvalidChains: map[string]string{"ETH": "WITHDRAWAL_LIMIT"}, UnidentifiedChains: []bybit.UnidentifiedChain{{ChainType: "Ethereum", ChainTypeKnown: true, ContractKnown: true}}}
	page := inventoryCall(t, c, "")
	row := page.Rows[0]
	if row.Funding.Available != "0" || row.Funding.WalletBalance != "0" || row.NetworkState != "partial" || len(row.Networks) != 2 || row.Networks[0].WithdrawFee != "" || row.Networks[0].MinWithdraw != "" || row.Networks[1].Chain != "" || row.Networks[1].State != "unknown" {
		t.Fatal(row)
	}
	encoded, _ := json.Marshal(page)
	if strings.Contains(string(encoded), "unvalidated-provider") {
		t.Fatal("malformed metadata became an amount")
	}
}

func TestExchangeInventoryAvailabilityIsExactTransferableMinimumAndNeverGuessed(t *testing.T) {
	for _, test := range []struct{ wallet, transfer, want string }{
		{"1.000000000000000001", "9", "1.000000000000000001"},
		{"9", "0", "0"},
		{"0", "9", "0"},
		{"1", "", ""},
		{"-1", "9", ""},
	} {
		pool := inventoryPool(inventoryBalance("BTC", test.wallet, test.transfer))
		if pool.Available != test.want || (pool.AvailableKind == "transferable") != (test.want != "") {
			t.Fatal(test, pool)
		}
	}
}

func TestExchangeInventoryNetworkBudgetIsResumableWithoutDroppingCoins(t *testing.T) {
	c, api, _ := inventoryCoordinator(t)
	for i := 0; i < 9; i++ {
		coin := fmt.Sprintf("C%04d", i)
		api.funding.Rows = append(api.funding.Rows, inventoryBalance(coin, "1", "1"))
		metadata := bybit.Coin{Coin: coin}
		for j := 0; j < 128; j++ {
			metadata.Chains = append(metadata.Chains, bybit.Chain{Chain: fmt.Sprintf("N%03d", j), ChainType: "Unsupported", ChainDeposit: "1", ChainWithdraw: "0"})
		}
		api.metadata[coin] = metadata
	}
	seen := map[string]bool{}
	cursor := ""
	for {
		page := inventoryCall(t, c, cursor)
		count := 0
		for _, row := range page.Rows {
			if seen[row.Coin] {
				t.Fatal("repeated coin")
			}
			seen[row.Coin] = true
			count += len(row.Networks)
		}
		if count > 512 || len(page.Rows) == 0 {
			t.Fatal("network budget lost forward progress", count)
		}
		encoded, _ := json.Marshal(page)
		if len(encoded) >= ipc.MaxFrame {
			t.Fatal("inventory exceeded public IPC frame")
		}
		cursor = page.NextCursor
		if cursor == "" {
			break
		}
	}
	if len(seen) != 9 {
		t.Fatal("network budget dropped coins", len(seen))
	}
}

func TestExchangeInventoryDiscardsResultsAfterConnectionChangesDuringRead(t *testing.T) {
	c, api, path := inventoryCoordinator(t)
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("ETH", "1", "1")}
	api.onRead = func(context.Context) {
		state := readPublicState(t, path)
		state["exchangeConnected"] = false
		writePublicState(t, path, state)
	}
	if _, err := c.handle(message("exchangeInventory", struct{}{})); err == nil {
		t.Fatal("disconnected inventory was published")
	}
	if api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("failed read changed journal")
	}
}

func TestExchangeInventoryCancellationStopsReadWithoutEndingSession(t *testing.T) {
	c, api, path := inventoryCoordinator(t)
	started := make(chan context.Context, 1)
	api.onRead = func(ctx context.Context) { started <- ctx; <-ctx.Done() }
	request := message("exchangeInventory", struct{}{})
	other, stop := c.networkContext(time.Minute)
	defer stop()
	result := make(chan error, 1)
	go func() { _, err := c.handle(request); result <- err }()
	var active context.Context
	select {
	case active = <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("inventory did not reach provider")
	}
	foreign := historyControlMessage(request)
	foreign.ID += "-foreign"
	if c.cancelHistory(foreign) == nil || active.Err() != nil {
		t.Fatal("foreign read identity cancelled inventory")
	}
	if err := c.cancelHistory(historyControlMessage(request)); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if publicRequestErrorCode(err) != "REQUEST_CANCELLED" {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("inventory cancellation stalled")
	}
	if other.Err() != nil || !c.active || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("read cancellation affected wallet or records")
	}
	if _, err := c.handle(message("status", struct{}{})); err != nil {
		t.Fatal("session unusable after inventory cancellation", err)
	}
	api.onRead = nil
	api.funding.Rows = []bybit.InventoryBalance{inventoryBalance("USDT", "11.123456", "11.123456")}
	retry := message("exchangeInventory", struct{}{})
	retry.ID += "-retry"
	out, err := c.handle(retry)
	if err != nil {
		t.Fatal("cancelled read poisoned the next explicit inventory refresh", err)
	}
	page := out.(exchangeInventoryPage)
	if page.FundingState != "observed" || len(page.Rows) != 1 || page.Rows[0].Funding.WalletBalance != "11.123456" || api.fundingReads != 2 || api.posts != 0 || independentExchangeOperationCount(t, path) != 0 {
		t.Fatal("retry did not read fresh balances without economic effects", page)
	}
}

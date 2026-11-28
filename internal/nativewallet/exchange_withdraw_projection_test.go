package nativewallet

import (
	"strings"
	"testing"
)

func TestFreeWithdrawalTableProjectsFundingAndFiltersOnlyVerifiedFundingZeros(t *testing.T) {
	a, _, _ := nativeInventoryFixture(t)
	autoStatus(t, a)
	connection, _, _ := a.freeTrackingStatus()
	page := nativeInventoryPage("USDT", "ZERO", "UNKNOWN", "UNREPORTED", "DEBT")
	for i := range page.Rows {
		page.Rows[i].Unified = freeInventoryPool{State: "observed", WalletBalance: "999.123456789"}
	}
	page.Rows[0].Funding.WalletBalance = "1549.606"
	page.Rows[1].Funding.WalletBalance = "0.000000"
	page.Rows[2].Funding = freeInventoryPool{State: "unavailable"}
	page.Rows[3].Funding = freeInventoryPool{State: "not-reported"}
	page.Rows[4].Funding = freeInventoryPool{State: "observed", WalletBalance: "-0.123456789"}
	a.freeData().inventory = &freeExchangeInventory{page: &page, connection: connection}
	beforeCalls := len(a.freeData().operations)
	nodes := a.freeInventoryNodes(5, false)
	table, ok := findNode(nodes, "freeExchangeBalancesTable")
	if !ok || len(table.Children) != 5 || len(table.Children[0].Children) != 2 || table.Children[0].Children[1].Text != "Funding balance" {
		t.Fatal("withdrawal did not expose the Funding-only table", table)
	}
	if strings.Contains(viewText(table), "Unified") || strings.Contains(viewText(table), "999.123456789") {
		t.Fatal("withdrawal table exposed unrelated Unified holdings", table)
	}
	for _, coin := range []string{"USDT", "UNKNOWN", "UNREPORTED", "DEBT"} {
		row, found := findNode(table.Children, "freeBalance/"+coin)
		if !found || len(row.Children) != 2 || row.Children[0].Kind != "button" || row.Children[0].ID != "freeSelectWithdrawal/"+coin || row.Children[0].Disabled != (coin != "USDT") {
			t.Fatal("Funding-only projection changed exact row-selection authority", coin, row)
		}
	}
	usdt, _ := findNode(table.Children, "freeBalance/USDT")
	if usdt.Children[1].Text != "1549.606" {
		t.Fatal("Funding-only display changed the exact observed amount", usdt)
	}
	if _, found := findNode(table.Children, "freeBalance/ZERO"); found {
		t.Fatal("positive Unified holdings kept a verified zero Funding row visible")
	}
	a.fields["freeShowZeroBalances"] = "true"
	shown, _ := findNode(a.freeInventoryNodes(5, false), "freeExchangeBalancesTable")
	zero, found := findNode(shown.Children, "freeBalance/ZERO")
	if !found || len(zero.Children) != 2 || !zero.Children[0].Disabled || zero.Children[1].Text != "0.000000" {
		t.Fatal("Show zero balances did not restore an inert exact Funding zero", zero)
	}
	if table.Value != "" || a.fields["freeWithdrawCoin"] != "" || len(a.freeData().operations) != beforeCalls {
		t.Fatal("reading Funding-only balances selected an asset or created an operation")
	}
}

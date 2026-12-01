package nativewallet

import (
	"strings"
	"testing"
	"time"

	"localwallet/internal/vault"
	"localwallet/internal/webui"
)

func TestBybitAutomaticBalanceComparisonsShowOriginalBeforeAndLatestAfterWithoutControls(t *testing.T) {
	a, _, _, _, result := automaticSwapNativeFixture(t)
	result.State, result.Progress = "WAITING", 0
	result.BalanceChecks = []vault.AutomaticBalanceCheck{
		{Stage: 1, OperationID: "original-deposit", Coin: "USDT", BeforeFunding: "1535.606", BeforeUnified: "0", AfterFunding: "2535.606", AfterUnified: "0", State: "MATCHED", ObservedAt: time.Now().Unix()},
		{Stage: 2, OperationID: "original-funding-transfer", Coin: "USDT", BeforeFunding: "2535.606", BeforeUnified: "0", AfterFunding: "1535.606", AfterUnified: "1000", State: "MATCHED", ObservedAt: time.Now().Unix()},
		{Stage: 4, OperationID: "original-return-transfer", Coin: "APT", BeforeFunding: "5", BeforeUnified: "120", AfterFunding: "125", AfterUnified: "0", State: "MATCHED", ObservedAt: time.Now().Unix()},
		{Stage: 5, OperationID: "original-withdrawal", Coin: "APT", BeforeFunding: "125", BeforeUnified: "0", AfterFunding: "5", AfterUnified: "0", State: "MATCHED", ObservedAt: time.Now().Unix()},
	}
	a.bybitAutomaticData().result = &result
	page := a.exchangePage()
	group, found := findNode(page, "bybitAutomaticBalanceChecks")
	if !found || len(group.Children) != 6 || group.Value != result.ID {
		t.Fatal("before/after comparisons did not include all four transfer stages", group)
	}
	deposit, found := findNode(page, "automaticBalanceCheck/1")
	if !found || len(deposit.Children) < 5 || deposit.Children[2].Children[1].Text != "1535.606" || deposit.Children[2].Children[2].Text != "2535.606" || deposit.Children[3].Children[1].Text != "0" || deposit.Children[3].Children[2].Text != "0" {
		t.Fatal("deposit before/after Funding or Unified values were changed", deposit)
	}
	metadata := deposit.Children[0]
	if metadata.Kind != "row" || metadata.ID != "automaticBalanceHeading/1" || len(metadata.Children) != 3 || metadata.Children[1].Text != "USDT" || metadata.Children[2].Text != "Balance change matched" {
		t.Fatal("compact disclosure lost stage, asset or status metadata", metadata)
	}
	move, _ := findNode(page, "automaticBalanceCheck/2")
	if move.Children[2].Children[1].Text != "2535.606" || move.Children[2].Children[2].Text != "1535.606" || move.Children[3].Children[2].Text != "1000" {
		t.Fatal("Funding-to-Unified before/after comparison lost the exact original 1000 transfer", move)
	}
	var inert func(webui.Node)
	inert = func(node webui.Node) {
		if node.Kind != "column" && node.Kind != "row" && node.Kind != "heading" && node.Kind != "label" {
			t.Fatal("balance observations introduced an action control", node.Kind)
		}
		for _, child := range node.Children {
			inert(child)
		}
	}
	inert(group)
	if !strings.Contains(viewText(group), "exact original operation IDs") || !strings.Contains(viewText(group), "original-withdrawal") || a.autoSwap.driving || a.autoSwap.result.Progress != 0 || a.autoSwap.result.State != "WAITING" {
		t.Fatal("matched balances replaced original-operation proof or started progression")
	}
}

func TestBybitAutomaticUnavailableBalanceComparisonsNeverBecomeZero(t *testing.T) {
	_, _, _, _, result := automaticSwapNativeFixture(t)
	result.BalanceChecks = []vault.AutomaticBalanceCheck{{Stage: 1, Coin: "USDT", BeforeFunding: "", BeforeUnified: "0", AfterFunding: "", AfterUnified: "", State: "UNAVAILABLE", Message: "Funding balance could not be read.", ObservedAt: time.Now().Unix()}}
	nodes := automaticSwapBalanceCheckNodes(&result)
	deposit, found := findNode(nodes, "automaticBalanceCheck/1")
	if !found || deposit.Children[2].Children[1].Text != "unavailable" || deposit.Children[2].Children[2].Text != "unavailable" || deposit.Children[3].Children[1].Text != "0" || deposit.Children[3].Children[2].Text != "unavailable" {
		t.Fatal("unknown balance was displayed as verified zero", deposit)
	}
	if !strings.Contains(viewText(nodes), "Balance check unavailable") || !strings.Contains(viewText(nodes), "Funding balance could not be read.") {
		t.Fatal("unavailable comparison lost its safe reason")
	}
	result.BalanceChecks = nil
	if len(automaticSwapBalanceCheckNodes(&result)) != 0 {
		t.Fatal("legacy workflow without balance observations acquired fabricated comparisons")
	}
}

func TestBybitAutomaticSavedBalanceComparisonsSurviveReadOnlyStatusAndWaitForExplicitResume(t *testing.T) {
	a, ui, backend, _, result := automaticSwapNativeFixture(t)
	result.State = "STOPPED"
	result.BalanceChecks = []vault.AutomaticBalanceCheck{{Stage: 1, OperationID: "original-deposit", Coin: "ETH", BeforeFunding: "5", BeforeUnified: "0", AfterFunding: "", AfterUnified: "", State: "BEFORE", ObservedAt: time.Now().Unix()}}
	r := a.bybitAutomaticData()
	r.saved.swaps = []bybitAutomaticSwapResult{result}
	methods := []string{}
	backend.handler = func(_ uint64, method string, body, out any) error {
		methods = append(methods, method)
		if method != "exchangeAutomaticSwapStatus" || freeRequestFields(t, body)["id"] != result.ID {
			t.Error("opening balance observations acquired mutation authority", method)
		}
		result.BalanceChecks[0].AfterFunding, result.BalanceChecks[0].AfterUnified, result.BalanceChecks[0].State = "5.1", "0", "MATCHED"
		return answer(out, result)
	}
	a.openSavedAutomaticSwap(result.ID)
	ui.apply(t)
	deposit, found := findNode(a.exchangePage(), "automaticBalanceCheck/1")
	if !found || deposit.Children[2].Children[1].Text != "5" || deposit.Children[2].Children[2].Text != "5.1" || !strings.Contains(viewText(deposit), "Balance change matched") || len(methods) != 1 || r.driving || r.result.State != "STOPPED" {
		t.Fatal("restored comparison changed its baseline or resumed the stopped workflow", deposit, methods)
	}
}

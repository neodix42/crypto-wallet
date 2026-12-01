package nativewallet

import (
	"strconv"
	"time"

	"localwallet/internal/webui"
)

func automaticBalanceAmount(value string) string {
	if value == "" {
		return "unavailable"
	}
	return value
}

func automaticSwapBalanceCheckNodes(result *bybitAutomaticSwapResult) []webui.Node {
	if result == nil || len(result.BalanceChecks) == 0 {
		return nil
	}
	group := node("column", "bybitAutomaticBalanceChecks", "Funding and Unified balance checks", result.ID)
	group.Children = append(group.Children, heading("Funding and Unified balance checks"), label("Balances accompany verification of the exact original operation IDs. Each stage keeps its original before balances and shows the latest after balances."))
	states := map[string]string{"BEFORE": "Before balances recorded", "AFTER": "After balances recorded", "MATCHED": "Balance change matched", "WAITING": "Waiting for balance change", "UNAVAILABLE": "Balance check unavailable", "MISMATCH": "Balance change needs review"}
	for _, check := range result.BalanceChecks {
		stage := strconv.Itoa(check.Stage)
		title := "Stage " + stage
		if check.Stage >= 1 && check.Stage <= len(result.Steps) {
			title += ": " + result.Steps[check.Stage-1].Label
		}
		state := states[check.State]
		if state == "" {
			state = "Balance check unavailable"
		}
		comparison := node("column", "automaticBalanceCheck/"+stage, title, check.State)
		metadata := node("row", "automaticBalanceHeading/"+stage, "", "")
		metadata.Children = []webui.Node{label(title), label(check.Coin), label(state)}
		comparison.Children = append(comparison.Children, metadata, row(label("Account"), label("Before"), label("After")), row(label("Funding"), label(automaticBalanceAmount(check.BeforeFunding)), label(automaticBalanceAmount(check.AfterFunding))), row(label("Unified"), label(automaticBalanceAmount(check.BeforeUnified)), label(automaticBalanceAmount(check.AfterUnified))))
		if check.OperationID != "" {
			comparison.Children = append(comparison.Children, label("Original operation: "+check.OperationID))
		}
		if check.Message != "" {
			comparison.Children = append(comparison.Children, label(check.Message))
		}
		if check.ObservedAt > 0 {
			comparison.Children = append(comparison.Children, label("Last checked (UTC): "+time.Unix(check.ObservedAt, 0).UTC().Format("2006-01-02 15:04:05")))
		}
		group.Children = append(group.Children, comparison)
	}
	return []webui.Node{group}
}

package walletcore

import (
	"strings"
	"testing"

	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func TestAutomaticSavedStageThreeListExcludesZeroTONDeploymentAndKeepsPositivePayment(t *testing.T) {
	c, api, adapter, path, request := automaticTON1000Coordinator(t, "source-token")
	out, err := c.handle(message("exchangeAutomaticSwapQuote", request))
	if err != nil {
		t.Fatal(err)
	}
	quote := out.(automaticSwapView)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	api.credited, api.balances["FUND:USDT"] = true, "2535.606"
	automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	stageThree := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	if stageThree.Stage != 3 || stageThree.Progress != 2 || stageThree.Steps[1].OperationID == "" {
		t.Fatal("fixture did not retain the completed deposit and Funding transfer", stageThree)
	}
	record := saveAutomaticFixtureRecord(t, c, path)
	automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
	c.automaticSwap = nil
	state := readPublicState(t, path)
	// TON deployment sends no value and targets the owned wallet itself. It
	// stays in the immutable journal but cannot be an original deposit.
	deployment := model.Plan{ID: strings.Repeat("d", 64), Account: api.source, Asset: "ton-mainnet:TON", Recipient: api.source.Address, Amount: "0"}
	payment := deployment
	payment.ID, payment.Amount = strings.Repeat("e", 64), "1"
	state["ops"] = append(state["ops"].([]any), journal.Operation{Plan: deployment, State: "CONFIRMED"}, journal.Operation{Plan: payment, State: "CONFIRMED"})
	writePublicState(t, path, state)
	prepares, submits, posts := adapter.prepares, adapter.submits, api.posts

	out, err = c.handle(message("exchangeAutomaticSwapList", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	list := out.(automaticSwapList)
	if len(list.Swaps) != 1 || list.Swaps[0].ID != record.ID || list.Swaps[0].Stage != 3 || list.Swaps[0].Progress != 2 || list.Swaps[0].State != "STOPPED" || list.Swaps[0].Steps[0].OperationID != record.StageIDs[0] || list.Swaps[0].Steps[1].OperationID != record.StageIDs[1] {
		t.Fatal("saved stage-three workflow lost its original completed operations", list.Swaps)
	}
	if len(list.Deposits) != 1 || list.Deposits[0].ID != payment.ID || list.Deposits[0].Amount != "0.000000001" {
		t.Fatal("zero-value TON deployment poisoned the saved list or a positive payment was hidden", list.Deposits)
	}
	if adapter.prepares != prepares || adapter.submits != submits || api.posts != posts || c.automaticSwap != nil {
		t.Fatal("listing saved swaps restored authority or created an operation")
	}
	if len(readPublicState(t, path)["ops"].([]any)) != 3 {
		t.Fatal("listing removed original journal records")
	}
}

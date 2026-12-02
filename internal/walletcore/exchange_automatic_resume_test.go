package walletcore

import (
	"encoding/json"
	"errors"
	"testing"
	"time"

	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

type historicalAutomaticAdapter struct{ model.Adapter }

func (a historicalAutomaticAdapter) ValidatePlan(p model.Plan) error {
	if p.Expires <= time.Now().Unix() {
		return errors.New("unsigned plan expired")
	}
	return a.Adapter.ValidatePlan(p)
}

func TestAutomaticLegacyDepositRecoveryDoesNotPrepareSignOrSubmitAnotherDeposit(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	depositID := c.automaticSwap.plan.ID
	automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
	prepares, submits, posts := adapter.prepares, adapter.submits, api.posts
	c.automaticSwap = nil // The upgraded application has no old session metadata.
	out, err := c.handle(message("exchangeAutomaticSwapList", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	list := out.(automaticSwapList)
	if len(list.Swaps) != 0 || len(list.Deposits) != 1 || list.Deposits[0].ID != depositID {
		t.Fatal("original deposit unavailable after upgrade", list)
	}
	// Real TON/Aptos preparation validators reject expired unsigned plans.
	// Recovery observes an already signed historical plan without changing its
	// expiry, digest or original bytes and must not invoke signing validation.
	state := readPublicState(t, path)
	for _, entry := range state["ops"].([]any) {
		op := entry.(map[string]any)
		plan := op["plan"].(map[string]any)
		if plan["id"] == depositID {
			plan["expires"] = float64(time.Now().Add(-time.Hour).Unix())
			raw, _ := json.Marshal(plan)
			var historical model.Plan
			_ = json.Unmarshal(raw, &historical)
			op["digest"] = journal.Digest(historical)
		}
	}
	writePublicState(t, path, state)
	c.adapters = []model.Adapter{historicalAutomaticAdapter{adapter}}
	adapter.prepareError = true // Recovery must not even prepare a second payment.
	out, err = c.handle(message("exchangeAutomaticSwapQuote", map[string]string{"sourceAccountId": "exchange-account", "sourceAssetId": "ethereum-mainnet:usdt", "targetAssetId": "ethereum-mainnet:native", "amount": "200", "slippage": "0.5", "originalDepositId": depositID}))
	if err != nil {
		t.Fatal(err)
	}
	recovery := out.(automaticSwapView)
	if recovery.OriginalDepositID != depositID || adapter.prepares != prepares || adapter.submits != submits || api.posts != posts {
		t.Fatal("recovery quote gained economic authority")
	}
	view := automaticCall(t, c, "exchangeAutomaticSwapExecute", recovery.ID)
	if view.State != "WAITING" || view.Steps[0].OperationID != depositID || adapter.prepares != prepares || adapter.submits != submits || api.posts != posts {
		t.Fatal("recovery replayed the deposit", view)
	}
	state = readPublicState(t, path)
	if state["automaticRecoveries"] != float64(1) {
		t.Fatal("recovery skipped fresh private approval")
	}
	adapter.receiptState = "CONFIRMED"
	view = automaticCall(t, c, "exchangeAutomaticSwapTick", recovery.ID)
	if view.Stage != 2 || view.Steps[0].OperationID != depositID || adapter.submits != submits {
		t.Fatal("recovery did not attribute the original credit", view)
	}
	view = automaticCall(t, c, "exchangeAutomaticSwapTick", recovery.ID)
	if api.posts != posts+1 || view.Steps[1].OperationID == "" || adapter.submits != submits {
		t.Fatal("remaining workflow failed or deposited twice", view)
	}
}

func saveAutomaticFixtureRecord(t *testing.T, c *core, path string) vault.AutomaticSwapRecord {
	t.Helper()
	f := c.automaticSwap
	target, err := c.account(f.view.TargetAccountID)
	if err != nil {
		t.Fatal(err)
	}
	record := vault.AutomaticSwapRecord{ID: f.workflowID, Policy: automaticPolicy(f), DepositPlan: f.plan, SourceAccount: f.plan.Account, TargetAccount: target, SourceAsset: f.source, TargetAsset: f.target, Endpoint: f.status.Endpoint, CredentialID: f.status.CredentialID, DepositDigest: journal.Digest(f.plan), NextStage: f.view.Stage, Budget: f.inputBudget}
	record.BalanceChecks = append([]vault.AutomaticBalanceCheck(nil), f.view.BalanceChecks...)
	if record.Budget == "" {
		record.Budget = f.view.Amount
	}
	if f.view.Stage >= 4 && f.outputBudget != "" {
		record.Budget = f.outputBudget
	}
	for i := 0; i < f.view.Progress; i++ {
		record.StageAmounts[i] = f.inputBudget
		if i >= 2 {
			record.StageAmounts[i] = f.outputBudget
		}
	}
	for i, step := range f.view.Steps {
		record.StageIDs[i] = step.OperationID
	}
	if id := record.StageIDs[record.NextStage-1]; id != "" {
		record.PendingStage, record.PendingID = record.NextStage, id
		record.PendingAmount = record.Budget
	}
	state := readPublicState(t, path)
	encoded, err := json.Marshal([]vault.AutomaticSwapRecord{record})
	if err != nil {
		t.Fatal(err)
	}
	var records any
	if err = json.Unmarshal(encoded, &records); err != nil {
		t.Fatal(err)
	}
	state["automaticRecords"] = records
	writePublicState(t, path, state)
	return record
}

func TestAutomaticSavedResumeReconcilesOriginalPendingTransferWithoutReplay(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	adapter.receiptState = "CONFIRMED"
	quote := automaticQuote(t, c)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	api.pending = true
	waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	if waiting.Stage != 2 || waiting.Steps[1].OperationID == "" || api.posts != 1 {
		t.Fatal(waiting)
	}
	record := saveAutomaticFixtureRecord(t, c, path)
	automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
	c.automaticSwap = nil
	prepares, submits, posts := adapter.prepares, adapter.submits, api.posts
	view := automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
	if view.State != "STOPPED" || view.Steps[1].OperationID != record.StageIDs[1] || c.automaticSwap.active.Load() {
		t.Fatal("status resumed or changed original IDs", view)
	}
	view = automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
	if view.State != "WAITING" || api.posts != posts || adapter.submits != submits {
		t.Fatal("resume replayed a submitted stage", view)
	}
	view = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
	if view.State != "WAITING" || view.Steps[1].OperationID != record.StageIDs[1] || api.posts != posts {
		t.Fatal("pending original transfer repeated", view)
	}
	api.pending = false
	view = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
	if view.Stage != 3 || api.posts != posts {
		t.Fatal("original transfer could not advance", view)
	}
	view = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
	if api.posts != posts+1 || adapter.prepares != prepares || adapter.submits != submits {
		t.Fatal("resumed trade repeated a prior stage", view)
	}
}

func TestAutomaticResumeRejectsChangedConnectionBeforeAnyOperation(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	record := saveAutomaticFixtureRecord(t, c, path)
	automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
	c.automaticSwap = nil
	state := readPublicState(t, path)
	state["exchangeCredentialId"] = "different-key"
	writePublicState(t, path, state)
	posts, submits := api.posts, adapter.submits
	if _, err := c.handle(message("exchangeAutomaticSwapResume", map[string]string{"id": record.ID})); err == nil {
		t.Fatal("changed credential resumed the original workflow")
	}
	if api.posts != posts || adapter.submits != submits {
		t.Fatal("rejected resume performed an economic operation")
	}
}

func TestAutomaticStopDuringResumeEligibilityPreventsFreshAuthority(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	record := saveAutomaticFixtureRecord(t, c, path)
	automaticCall(t, c, "exchangeAutomaticSwapCancel", quote.ID)
	c.automaticSwap = nil
	automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
	flow := c.automaticSwap
	ready, release := make(chan struct{}), make(chan struct{})
	api.onWithdrawalAddresses = func() { close(ready); <-release }
	resumeResult := make(chan error, 1)
	go func() {
		_, err := c.handle(message("exchangeAutomaticSwapResume", map[string]string{"id": record.ID}))
		resumeResult <- err
	}()
	select {
	case <-ready:
	case <-time.After(5 * time.Second):
		t.Fatal("resume eligibility did not start")
	}
	stopResult := make(chan error, 1)
	go func() {
		_, err := c.handle(message("exchangeAutomaticSwapCancel", map[string]string{"id": record.ID}))
		stopResult <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for !flow.cancelled.Load() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if !flow.cancelled.Load() {
		close(release)
		t.Fatal("Stop did not interrupt resume")
	}
	close(release)
	if err := <-resumeResult; err != nil {
		t.Fatal(err)
	}
	if err := <-stopResult; err != nil {
		t.Fatal(err)
	}
	state := readPublicState(t, path)
	if state["automaticResumes"] != nil || flow.active.Load() || flow.view.State != "CANCELLED" || api.posts != 0 || adapter.submits != 1 {
		t.Fatal("resume erased a concurrent Stop or released authority", flow.view)
	}
}

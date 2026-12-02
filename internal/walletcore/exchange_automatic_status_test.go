package walletcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/vault"
)

type automaticStatusAPI struct {
	*automaticFixtureAPI
	pending, foreign bool
	reads            int
	readErr          error
	onRead           func()
}

func (a *automaticStatusAPI) WithdrawalRecords(ctx context.Context, coin, id, cursor string) (bybit.WithdrawalPage, error) {
	a.reads++
	if a.onRead != nil {
		a.onRead()
	}
	page, err := a.automaticFixtureAPI.WithdrawalRecords(ctx, coin, id, cursor)
	if a.readErr != nil {
		return bybit.WithdrawalPage{}, a.readErr
	}
	if a.pending {
		page.Rows[0].Status = "Pending"
	}
	if a.foreign {
		page.Rows[0].ToAddress = "foreign-address"
	}
	page.NextPageCursor = "opaque/page%3Dwithdrawal%26"
	return page, err
}

func TestAutomaticConfirmedWithdrawalCompletesWithoutCurrentConnectionOrAPIRead(t *testing.T) {
	c, api, adapter, path, waiting := automaticWaitingWithdrawalFixture(t)
	var original vault.ExchangeOperation
	if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": waiting.Steps[4].OperationID}, &original); err != nil {
		t.Fatal(err)
	}
	api.pending = false
	if result, err := c.reconcileExchangeAt(c.epoch, api, original); err != nil || result.State != "EXCHANGE_COMPLETED" {
		t.Fatal("fixture original did not acquire durable terminal proof", result, err)
	}
	state := readPublicState(t, path)
	state["exchangeConnected"] = false
	writePublicState(t, path, state)
	c.newExchange = func(string, bybit.Authorizer) (exchangeAPI, error) {
		t.Error("durable withdrawal completion requested new API authority")
		return nil, errors.New("forbidden")
	}
	reads := api.reads
	complete := automaticCall(t, c, "exchangeAutomaticSwapStatus", waiting.ID)
	if complete.State != "COMPLETED" || api.reads != reads || api.posts != 4 || adapter.submits != 1 {
		t.Fatal("cached exact finality depended on a current exchange connection", complete)
	}
}

func TestAutomaticStopDuringStatusCannotFinalizeUntilLaterExplicitObservation(t *testing.T) {
	c, api, adapter, path, waiting := automaticWaitingWithdrawalFixture(t)
	api.pending = false
	api.onRead = func() {
		c.automaticSwap.cancelSequence.Add(1)
		c.automaticSwap.cancelled.Store(true)
	}
	view := automaticCall(t, c, "exchangeAutomaticSwapStatus", waiting.ID)
	if view.State == "COMPLETED" || readPublicState(t, path)["automaticCompletions"] != nil || api.posts != 4 || adapter.submits != 1 {
		t.Fatal("status completion overrode a newly requested Stop", view)
	}
	api.onRead = nil
	automaticCall(t, c, "exchangeAutomaticSwapCancel", waiting.ID)
	complete := automaticCall(t, c, "exchangeAutomaticSwapStatus", waiting.ID)
	if complete.State != "COMPLETED" || api.posts != 4 || adapter.submits != 1 {
		t.Fatal("later explicit observation could not retain the original terminal proof", complete)
	}
}

func automaticWaitingWithdrawalFixture(t *testing.T) (*core, *automaticStatusAPI, *publicAdapter, string, automaticSwapView) {
	t.Helper()
	c, api, adapter, path := automaticCoordinator(t)
	wire := &automaticStatusAPI{automaticFixtureAPI: api, pending: true}
	c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
		api.endpoint, api.authorize = endpoint, authorize
		checkpointAutomaticFixture(t, c, path)
		return wire, nil
	}
	adapter.receiptState = "CONFIRMED"
	quote := automaticQuote(t, c)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	var waiting automaticSwapView
	for range 5 {
		waiting = automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	}
	if waiting.Stage != 5 || waiting.State != "WAITING" || waiting.Progress != 4 || waiting.Steps[4].OperationID == "" || api.posts != 4 {
		t.Fatal("fixture did not retain the one submitted original withdrawal", waiting)
	}
	return c, wire, adapter, path, waiting
}

func TestAutomaticStatusCompletesOnlyOriginalWithdrawalAfterPauseWithoutNewAuthority(t *testing.T) {
	for _, lifecycle := range []string{"paused", "expired", "stopped", "restarted"} {
		t.Run(lifecycle, func(t *testing.T) {
			c, api, adapter, path, waiting := automaticWaitingWithdrawalFixture(t)
			id := waiting.ID
			switch lifecycle {
			case "expired":
				c.automaticSwap.grantExpiry = time.Now().Add(-time.Minute)
			case "stopped":
				automaticCall(t, c, "exchangeAutomaticSwapCancel", id)
			case "restarted":
				id = c.automaticSwap.workflowID
				c.automaticSwap = nil
			}
			beforePosts, beforeSubmits := api.posts, adapter.submits
			api.pending = false
			complete := automaticCall(t, c, "exchangeAutomaticSwapStatus", id)
			if complete.State != "COMPLETED" || complete.Progress != 5 || complete.Code != "" || complete.Steps[4].OperationID != waiting.Steps[4].OperationID || complete.ID != id || api.posts != beforePosts || adapter.submits != beforeSubmits || c.automaticSwap.active.Load() {
				t.Fatal("status did not complete the exact original without replay", complete)
			}
			state := readPublicState(t, path)
			if state["automaticCompletions"] != float64(1) || state["automaticResumes"] != nil || state["automaticBegins"] != float64(1) {
				t.Fatal("status minted a fresh grant or repeated finality")
			}
			reads := api.reads
			automaticCall(t, c, "exchangeAutomaticSwapStatus", id)
			if api.reads != reads || api.posts != beforePosts {
				t.Fatal("terminal status reread or replayed a completed withdrawal")
			}
		})
	}
}

func TestAutomaticWithdrawalStatusRetainsUnresolvedOriginalAndRejectsReturnedAccountChanges(t *testing.T) {
	for _, scenario := range []string{"pending", "read-error", "foreign-address", "source-descriptor", "target-id", "target-address", "target-network"} {
		t.Run(scenario, func(t *testing.T) {
			c, api, adapter, path, waiting := automaticWaitingWithdrawalFixture(t)
			posts, submits := api.posts, adapter.submits
			state := readPublicState(t, path)
			api.pending = scenario == "pending"
			switch scenario {
			case "read-error":
				api.readErr = errors.New("public synthetic status unavailable")
			case "foreign-address":
				api.foreign = true
			case "source-descriptor", "target-id", "target-address", "target-network":
				var records []vault.AutomaticSwapRecord
				raw, _ := json.Marshal(state["automaticRecords"])
				_ = json.Unmarshal(raw, &records)
				target, source := records[0].TargetAccount, records[0].SourceAccount
				override := map[string]any{}
				if scenario == "source-descriptor" {
					source.PublicKey = "foreign-public-key"
					override["sourceAccount"] = source
				} else {
					switch scenario {
					case "target-id":
						target.ID = "foreign-account"
					case "target-address":
						target.Address = "0x" + strings.Repeat("4", 40)
					case "target-network":
						target.Network = "base-mainnet"
					}
					override["targetAccount"] = target
				}
				state["automaticCompletionOverrides"] = override
				writePublicState(t, path, state)
			}
			out, err := c.handle(message("exchangeAutomaticSwapStatus", map[string]string{"id": waiting.ID}))
			if err == nil && out.(automaticSwapView).State == "COMPLETED" || api.posts != posts || adapter.submits != submits {
				t.Fatal("unverified original or returned account supplied completion or replayed funds", out, err)
			}
		})
	}
}

func TestAutomaticFinalWithdrawalCompletionDoesNotRequireTelemetryOrUnexpiredGrant(t *testing.T) {
	for _, failure := range []string{"after-balance-unavailable", "after-check-denied", "grant-expired"} {
		t.Run(failure, func(t *testing.T) {
			c, api, adapter, path, waiting := automaticWaitingWithdrawalFixture(t)
			before := c.automaticSwap.view.BalanceChecks
			state := readPublicState(t, path)
			switch failure {
			case "after-balance-unavailable":
				api.fail["balance"] = errors.New("public unavailable telemetry")
			case "after-check-denied":
				state["reject"] = []string{"exchangeAutomaticBalanceCheck"}
				writePublicState(t, path, state)
			case "grant-expired":
				c.automaticSwap.grantExpiry = time.Now().Add(-time.Minute)
			}
			api.pending = false
			complete := automaticCall(t, c, "exchangeAutomaticSwapTick", waiting.ID)
			if complete.State != "COMPLETED" || complete.Progress != 5 || api.posts != 4 || adapter.submits != 1 || complete.Steps[4].OperationID != waiting.Steps[4].OperationID {
				t.Fatal("telemetry or old grant hid an exact terminal withdrawal", complete)
			}
			last, found := automaticBalanceForStage(c.automaticSwap, 5)
			if !found || failure == "after-balance-unavailable" && (last.State != "UNAVAILABLE" || last.AfterFunding != "" || last.AfterUnified != "") || failure != "after-balance-unavailable" && (last.State != "BEFORE" || last.AfterFunding != "" || last.AfterUnified != "") {
				t.Fatal("fixture did not preserve the actual missing/denied after observation", last)
			}
			for _, old := range before {
				for _, current := range complete.BalanceChecks {
					if old.Stage == current.Stage && (old.BeforeFunding != current.BeforeFunding || old.BeforeUnified != current.BeforeUnified) {
						t.Fatal("terminal finality rewrote a saved before observation")
					}
				}
			}
		})
	}
}

func TestAutomaticWithdrawalTrackingStateBindsDurableAcknowledgementAndStopsWithoutIt(t *testing.T) {
	for _, scenario := range []struct{ state, acknowledgement, want string }{
		{"PENDING", "withdrawal-1", "PENDING"},
		{"UNKNOWN", "withdrawal-1", "PENDING"},
		{"UNKNOWN", "", "UNACKNOWLEDGED"},
		{"PREPARED", "", "UNSIGNED"},
		{"AUTHORIZED", "", "UNSIGNED"},
		{"FAILED", "withdrawal-1", "FAILED"},
		{"CANCELLED", "", "FAILED"},
	} {
		t.Run(scenario.state+"/"+scenario.want, func(t *testing.T) {
			c, api, adapter, path, waiting := automaticWaitingWithdrawalFixture(t)
			stored := readPublicState(t, path)
			for _, item := range stored["exchangeOps"].([]any) {
				op := item.(map[string]any)
				if op["id"] == waiting.Steps[4].OperationID {
					op["state"], op["externalId"] = scenario.state, scenario.acknowledgement
				}
			}
			writePublicState(t, path, stored)
			c.setSwapIdleHold(c.epoch, "bybit/"+waiting.ID, false)
			reads := api.reads
			view := automaticCall(t, c, "exchangeAutomaticSwapStatus", waiting.ID)
			if view.WithdrawalState != scenario.want || view.Steps[4].OperationID != waiting.Steps[4].OperationID || api.posts != 4 || adapter.submits != 1 {
				t.Fatal("final tracking inferred acknowledgement, changed identity or replayed funds", view)
			}
			if scenario.want == "PENDING" {
				if !c.swapIdleHolds["bybit/"+waiting.ID] || api.reads != reads+1 {
					t.Fatal("exact acknowledged pending original did not retain its read-only tracking hold")
				}
			} else if view.State != "STOPPED" || c.automaticSwap.active.Load() || c.swapIdleHolds["bybit/"+waiting.ID] || api.reads != reads {
				t.Fatal("unsigned, unacknowledged or terminal original retained active tracking or queried by a guessed identity", view)
			}
		})
	}
}

func TestAutomaticAcknowledgedWithdrawalRetainsIdleHoldBeforeClientReadFailure(t *testing.T) {
	c, api, adapter, _, waiting := automaticWaitingWithdrawalFixture(t)
	c.automaticSwap.active.Store(false)
	c.automaticSwap.view.State = "STOPPED"
	c.setSwapIdleHold(c.epoch, "bybit/"+waiting.ID, false)
	c.newExchange = func(string, bybit.Authorizer) (exchangeAPI, error) {
		return nil, errors.New("public synthetic unavailable original reader")
	}
	if _, err := c.handle(message("exchangeAutomaticSwapStatus", map[string]string{"id": waiting.ID})); err == nil {
		t.Fatal("fixture did not fail the provider-client read")
	}
	if !c.swapIdleHolds["bybit/"+waiting.ID] || c.automaticSwap.view.WithdrawalState != "PENDING" || c.automaticSwap.active.Load() || api.posts != 4 || adapter.submits != 1 {
		t.Fatal("read failure released the independently bound pending hold or restored spending authority")
	}
	automaticCall(t, c, "exchangeAutomaticSwapCancel", waiting.ID)
	if c.swapIdleHolds["bybit/"+waiting.ID] {
		t.Fatal("explicit Stop did not release the runtime tracking hold")
	}
}

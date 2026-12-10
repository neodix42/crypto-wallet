package walletcore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
)

func automaticFaultablePrivateChild(t *testing.T, c *core, additionalMethods ...string) {
	t.Helper()
	raw, err := os.ReadFile(c.child.Path)
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	for _, method := range append([]string{"exchangeStatus", "exchangeAuth"}, additionalMethods...) {
		branch := " elif method=='" + method + "':"
		if strings.Count(script, branch) != 1 {
			t.Fatal("synthetic private fault branch is ambiguous", method)
		}
		script = strings.Replace(script, branch, " elif method=='"+method+"' and state.get('"+method+"Failure'):error=state['"+method+"Failure']\n"+branch, 1)
	}
	if err = os.WriteFile(c.child.Path, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(script))
	manifest, _ := json.Marshal(map[string]string{"wallet-signer": hex.EncodeToString(hash[:])})
	if err = os.WriteFile(filepath.Join(filepath.Dir(c.child.Path), "manifest.json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticStageOneBalanceDenialCannotAdvanceWithoutExactCredit(t *testing.T) {
	c, api, adapter, path := automaticCoordinator(t)
	automaticFaultablePrivateChild(t, c, "exchangeAutomaticBalanceCheck")
	quote := automaticQuote(t, c)
	original := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	depositID := original.Steps[0].OperationID
	if original.State != "WAITING" || depositID == "" || adapter.submits != 1 {
		t.Fatal("fixture did not submit its one original deposit", original)
	}
	api.credited = false
	api.balances["FUND:USDT"] = "1200"
	state := readPublicState(t, path)
	state["exchangeAutomaticBalanceCheckFailure"] = "REQUEST_DENIED"
	writePublicState(t, path, state)
	waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	if waiting.State != "WAITING" || waiting.Code != "" || waiting.Stage != 1 || waiting.Progress != 0 || waiting.Steps[0].OperationID != depositID || adapter.submits != 1 || api.posts != 0 {
		t.Fatal("unavailable telemetry stopped, credited or repeated the original deposit", waiting)
	}
	telReads, telWrites := 0, len(readPublicState(t, path)["automaticBalanceChecks"].([]any))
	for _, method := range readPublicState(t, path)["calls"].([]any) {
		if method == "exchangeAutomaticBalanceCheck" {
			telReads++
		}
	}
	if telReads <= telWrites || telWrites != 1 {
		t.Fatal("fixture did not deny an after-deposit observation while preserving the original baseline", telReads, telWrites)
	}
	api.credited = true
	observed := automaticCall(t, c, "exchangeAutomaticSwapStatus", quote.ID)
	if observed.Stage != 1 || observed.Progress != 0 || observed.Steps[0].OperationID != depositID || !strings.Contains(observed.Steps[0].Detail, "exact original deposit credited") || adapter.submits != 1 || api.posts != 0 || readPublicState(t, path)["automaticAdvances"] != nil {
		t.Fatal("explicit status did not refresh exact credit read-only", observed)
	}
	advanced := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
	if advanced.Stage != 2 || advanced.Progress != 1 || advanced.Steps[0].OperationID != depositID || adapter.submits != 1 || api.posts != 0 || c.automaticSwap.inputBudget != "200" {
		t.Fatal("exact original credit could not advance while auxiliary balance check stayed denied", advanced)
	}
}

func TestAutomaticStageOneConfirmedDepositRetainsProofAcrossTransientChainRead(t *testing.T) {
	for _, recheck := range []string{"rpc-error", "node-missing-finality", "verified-reorg"} {
		t.Run(recheck, func(t *testing.T) {
			c, api, adapter, path := automaticCoordinator(t)
			quote := automaticQuote(t, c)
			original := automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
			depositID := original.Steps[0].OperationID
			var durable journal.Operation
			if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": depositID}, &durable); err != nil || durable.State != "CONFIRMED" || durable.Receipt == nil || durable.Signed == nil || durable.Receipt.Identity != durable.Signed.Identity {
				t.Fatal("fixture did not save the exact confirmed deposit", durable, err)
			}
			state := readPublicState(t, path)
			state["strictTransitions"] = true
			state["transitionPolicy"] = map[string][]string{"CONFIRMED": {"REORGED"}}
			writePublicState(t, path, state)
			api.credited = true
			switch recheck {
			case "rpc-error":
				adapter.reconcileError = true
			case "node-missing-finality":
				adapter.receiptState = "SUBMITTED"
			case "verified-reorg":
				adapter.receiptState = "REORGED"
			}
			checks := adapter.reconciles
			waiting := automaticCall(t, c, "exchangeAutomaticSwapTick", quote.ID)
			if waiting.Stage != 1 || waiting.Progress != 0 || waiting.Steps[0].OperationID != depositID || adapter.submits != 1 || api.posts != 0 || adapter.reconciles != checks+1 {
				t.Fatal("Bybit credit advanced or repeated the deposit despite a failed chain recheck", waiting)
			}
			var current journal.Operation
			if err := c.childCallAt(c.epoch, "operation", map[string]string{"id": depositID}, &current); err != nil || current.Digest != durable.Digest || current.Receipt == nil || current.Receipt.Identity != durable.Receipt.Identity {
				t.Fatal("chain recheck changed the original deposit identity", current, err)
			}
			if recheck == "verified-reorg" {
				if waiting.State != "STOPPED" || current.State != "REORGED" || current.Receipt.State != "REORGED" {
					t.Fatal("verified reorg was treated as an inconclusive chain read", waiting, current)
				}
				return
			}
			if waiting.State != "WAITING" || waiting.Code != "" || current.State != "CONFIRMED" || current.Receipt.State != "CONFIRMED" {
				t.Fatal("inconclusive chain read replaced durable confirmed evidence", waiting, current)
			}
		})
	}
}

func TestAutomaticStageThreePrivateStatusFailureCanResumeWithoutRepeatingCompletedStages(t *testing.T) {
	for _, code := range []string{"NETWORK_TIMEOUT", "REQUEST_DENIED", "STORAGE_UNAVAILABLE"} {
		t.Run(code, func(t *testing.T) {
			c, api, adapter, path, request := automaticSlipCoordinator(t, "Buy", 8)
			automaticFaultablePrivateChild(t, c)
			ready := automaticSlipReachTrade(t, c, api, request)
			record := saveAutomaticFixtureRecord(t, c, path)
			state := readPublicState(t, path)
			state["exchangeStatusFailure"] = code
			writePublicState(t, path, state)
			stopped := automaticCall(t, c, "exchangeAutomaticSwapTick", ready.ID)
			if stopped.State != "STOPPED" || stopped.Stage != 3 || stopped.Progress != 2 || stopped.Code != code || api.posts != 1 || adapter.submits != 1 {
				t.Fatal("private failure lost its classified reason or completed stages", stopped)
			}
			delete(state, "exchangeStatusFailure")
			writePublicState(t, path, state)
			c.automaticSwap = nil
			opened := automaticCall(t, c, "exchangeAutomaticSwapStatus", record.ID)
			resumed := automaticCall(t, c, "exchangeAutomaticSwapResume", record.ID)
			if opened.Stage != 3 || resumed.Stage != 3 || resumed.State != "WAITING" || resumed.Code != "" || api.posts != 1 || adapter.submits != 1 || resumed.Steps[0].OperationID != ready.Steps[0].OperationID || resumed.Steps[1].OperationID != ready.Steps[1].OperationID {
				t.Fatal("read/open/resume replayed completed originals or retained a stale failure", opened, resumed)
			}
			automaticSlipFreshFill(t, api, "3.757", "0.001")
			var final automaticSwapView
			for range 3 {
				final = automaticCall(t, c, "exchangeAutomaticSwapTick", record.ID)
			}
			if final.State != "COMPLETED" || api.posts != 4 || adapter.submits != 1 || len(api.moves) != 2 || final.Steps[0].OperationID != ready.Steps[0].OperationID || final.Steps[1].OperationID != ready.Steps[1].OperationID || c.automaticSwap.minimumTradeOutput != record.Policy.MinimumReceive {
				t.Fatal("recovered status failure did not complete only the remaining original workflow", final)
			}
		})
	}
}

func TestExchangeClientKeepsPrivateAuthorizationAndContextCauses(t *testing.T) {
	c, api, _, path := fixtureExchangeCoordinator(t)
	automaticFaultablePrivateChild(t, c)
	state := readPublicState(t, path)
	state["exchangeAuthFailure"] = "REQUEST_DENIED"
	writePublicState(t, path, state)
	client, _, err := c.exchangeClientAt(c.epoch)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	request := bybit.AuthRequest{Endpoint: client.Endpoint(), Method: "GET", Path: "/v5/user/query-api"}
	_, err = api.authorize(context.Background(), request)
	if ipc.PublicErrorCode(err) != "REQUEST_DENIED" {
		t.Fatal("private denial was replaced by a generic exchange error", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = api.authorize(ctx, request)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled authorization lost its context", err)
	}
	request.Endpoint = "https://api.bybit.ae"
	_, err = api.authorize(context.Background(), request)
	if ipc.PublicErrorCode(err) != "EXCHANGE_STATE_INVALID" {
		t.Fatal("authorization admitted another endpoint", err)
	}
}

func TestAutomaticFailureClassifiesStructuralCausesWithoutProviderText(t *testing.T) {
	for _, scenario := range []struct {
		name, code string
		err        error
	}{
		{"exchange", "EXCHANGE_STATE_INVALID", errExchange},
		{"cancelled", "REQUEST_CANCELLED", context.Canceled},
		{"deadline", "NETWORK_TIMEOUT", context.DeadlineExceeded},
		{"denied", "REQUEST_DENIED", ipc.NewRequestError("REQUEST_DENIED")},
		{"provider", "PROVIDER_UNAVAILABLE", bybit.ErrUnavailable},
		{"raw", "REQUEST_FAILED_STATE_UNKNOWN", errors.New("PRIVATE_FAILURE_CANARY")},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			c, api, adapter, path, request := automaticSlipCoordinator(t, "Buy", 8)
			ready := automaticSlipReachTrade(t, c, api, request)
			minimum := c.automaticSwap.minimumTradeOutput
			c.automaticSwapFailure(c.epoch, c.automaticSwap, fmt.Errorf("PRIVATE_FAILURE_CANARY: %w", scenario.err))
			stopped := automaticCall(t, c, "exchangeAutomaticSwapStatus", ready.ID)
			wire, _ := json.Marshal(stopped)
			if stopped.Code != scenario.code || stopped.State != "STOPPED" || stopped.Progress != 2 || stopped.Stage != 3 || strings.Contains(string(wire), "CANARY") || api.posts != 1 || adapter.submits != 1 || c.automaticSwap.minimumTradeOutput != minimum || independentExchangeOperationCount(t, path) != 1 {
				t.Fatal("known safe cause was lost, private text exposed or original operations changed", stopped)
			}
		})
	}
}

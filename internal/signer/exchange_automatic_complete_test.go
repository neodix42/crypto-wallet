package signer

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/vault"
)

func automaticPendingFinalWithdrawal(t *testing.T) (*Engine, *bybitSessionUI, AutomaticSwapGrant, vault.ExchangeOperation) {
	t.Helper()
	e, ui, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	automaticDepositConfirmed(t, e, plan, grant)
	for stage := 2; stage <= 4; stage++ {
		automaticRemoteConfirmed(t, e, grant, account, stage)
	}
	op, err := e.PrepareAutomaticExchange(grant.ID, 5, automaticIntent(account, 5))
	if err != nil {
		t.Fatal("prepare original withdrawal", err)
	}
	op, err = e.AuthorizeAutomaticExchange(grant.ID, 5, op.ID)
	if err != nil {
		t.Fatal("authorize original withdrawal", err)
	}
	if _, err = e.ExchangeAuth(exchangeRequest(op)); err != nil {
		t.Fatal("sign original withdrawal POST", err)
	}
	if err = e.UpdateExchange(op.ID, "PENDING", "public-original-withdrawal"); err != nil {
		t.Fatal("record original acknowledgement", err)
	}
	op, err = e.ExchangeOperation(op.ID)
	if err != nil {
		t.Fatal(err)
	}
	return e, ui, grant, op
}

func TestAutomaticFinalWithdrawalCanCompleteReadOnlyWithoutSpendingGrant(t *testing.T) {
	for _, mode := range []string{"active", "expired", "stopped", "restart", "hidden-wallet", "credential-rotated"} {
		t.Run(mode, func(t *testing.T) {
			e, ui, grant, original := automaticPendingFinalWithdrawal(t)
			if _, err := e.CompleteAutomaticWithdrawal(grant.ID, original.ID); err == nil {
				t.Fatal("pending acknowledgement supplied finality")
			}
			switch mode {
			case "expired":
				e.automaticSwap.expires = time.Now().Add(-time.Minute).Unix()
			case "stopped":
				if err := e.CancelAutomaticSwap(grant.ID); err != nil {
					t.Fatal(err)
				}
			case "restart":
				e = automaticRestart(t, e, ui)
			case "hidden-wallet":
				for i := range e.data.Accounts {
					e.data.Accounts[i].Hidden = true
				}
			case "credential-rotated":
				e.data.Exchange.Credentials.APIKey = []byte("REPLACED_PUBLIC_FIXTURE_API_KEY")
			}
			if err := e.UpdateExchange(original.ID, "CONFIRMED", original.ExternalID); err != nil {
				t.Fatal(err)
			}
			before := *e.data.Exchange.AutomaticSwaps[0]
			inputs, confirms := ui.inputCalls, ui.confirmCalls
			result, err := e.CompleteAutomaticWithdrawal(grant.ID, original.ID)
			if err != nil || result.NextStage != 6 || result.PendingStage != 0 || result.PreparedStage != 0 || result.PendingID != "" || result.PreparedID != "" || result.PendingAmount != "" || result.StageAmounts[4] != "2.4" || result.Budget != "2.4" || result.Beneficiary != nil {
				t.Fatal("exact confirmed original did not finish its saved workflow", err)
			}
			if result.Policy != before.Policy || result.StageIDs != before.StageIDs || !reflect.DeepEqual(result.DepositPlan, before.DepositPlan) || !reflect.DeepEqual(result.BalanceChecks, before.BalanceChecks) || ui.inputCalls != inputs || ui.confirmCalls != confirms || e.automaticSwap != nil || len(e.data.Exchange.Operations) != 4 {
				t.Fatal("read-only finalization changed original policy, requested consent or created authority")
			}
			stored, err := e.ExchangeOperation(original.ID)
			if err != nil || stored.State != "CONFIRMED" || stored.Payload != original.Payload || stored.Digest != original.Digest || stored.ExternalID != original.ExternalID {
				t.Fatal("finalization replaced the original withdrawal", err)
			}
			if _, err = e.ExchangeAuth(exchangeRequest(original)); err == nil {
				t.Fatal("finalization recreated POST authority")
			}
			ciphertext, err := e.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = e.CompleteAutomaticWithdrawal(grant.ID, original.ID); err != nil {
				t.Fatal("repeated status was not idempotent", err)
			}
			after, _ := e.Files.Read("vault.lwv")
			if !bytes.Equal(ciphertext, after) {
				t.Fatal("repeated completion rewrote encrypted history")
			}
			fresh := automaticRestart(t, e, ui)
			saved, err := fresh.SavedAutomaticSwaps()
			if err != nil || len(saved) != 1 || saved[0].NextStage != 6 || saved[0].StageIDs != before.StageIDs {
				t.Fatal("restart lost terminal original checkpoint", err)
			}
			if _, err = fresh.ResumeAutomaticSwap(grant.ID); err == nil {
				t.Fatal("completed workflow acquired another spending grant")
			}
		})
	}
}

func TestAutomaticFinalWithdrawalRejectsOtherOperationsAndPolicyChanges(t *testing.T) {
	e, _, grant, original := automaticPendingFinalWithdrawal(t)
	if err := e.UpdateExchange(original.ID, "CONFIRMED", original.ExternalID); err != nil {
		t.Fatal(err)
	}
	r := e.data.Exchange.AutomaticSwaps[0]
	op, _ := e.exchangeOperation(original.ID)
	baseRecord, baseOperation := *r, *op
	baseCap := e.automaticSwap
	for _, mode := range []string{"wrong-workflow", "wrong-operation", "earlier-stage", "archived", "pending", "missing-remote", "changed-payload", "changed-digest", "changed-target", "changed-fee", "changed-fee-coin", "changed-fee-mode", "changed-asset", "changed-ledger", "changed-budget", "changed-pending-amount", "other-credential", "different-active-capability"} {
		t.Run(mode, func(t *testing.T) {
			*r, *op = baseRecord, baseOperation
			e.automaticSwap = baseCap
			id, operationID := grant.ID, original.ID
			switch mode {
			case "wrong-workflow":
				id = strings.Repeat("f", 32)
			case "wrong-operation":
				operationID = r.StageIDs[3]
			case "earlier-stage":
				r.NextStage = 4
			case "archived":
				r.Archived = true
			case "pending":
				op.State = "PENDING"
			case "missing-remote":
				op.ExternalID = ""
			case "changed-payload":
				op.Payload = strings.Replace(op.Payload, `"amount":"2.4"`, `"amount":"2.5"`, 1)
			case "changed-digest":
				op.Digest = strings.Repeat("f", 64)
			case "changed-target":
				op.AccountID = "different-owned-account"
			case "changed-fee":
				op.Fee = "1.1"
				op.Digest = vault.ExchangeDigest(*op)
			case "changed-fee-coin":
				op.FeeCoin = "BTC"
				op.Digest = vault.ExchangeDigest(*op)
			case "changed-fee-mode":
				op.Payload = strings.TrimSuffix(op.Payload, "}") + `,"feeMode":"binance-native"}`
				op.Digest = vault.ExchangeDigest(*op)
			case "changed-asset":
				op.AssetID = "ethereum-mainnet:native"
				op.Digest = vault.ExchangeDigest(*op)
			case "changed-ledger":
				op.ChainType = "Arbitrum One"
				op.Digest = vault.ExchangeDigest(*op)
			case "changed-budget":
				r.Budget = "1"
			case "changed-pending-amount":
				r.PendingAmount = "2.3"
			case "other-credential":
				op.CredentialID = strings.Repeat("f", 64)
				op.Digest = vault.ExchangeDigest(*op)
			case "different-active-capability":
				other := *baseCap
				other.id = strings.Repeat("f", 32)
				e.automaticSwap = &other
			}
			before, _ := json.Marshal(e.data)
			if _, err := e.CompleteAutomaticWithdrawal(id, operationID); err == nil {
				t.Fatal("foreign, uncertain or changed original completed workflow")
			}
			after, _ := json.Marshal(e.data)
			if !bytes.Equal(before, after) {
				t.Fatal("rejected observation mutated the private journal")
			}
		})
	}
	*r, *op = baseRecord, baseOperation
	e.Lock()
	if _, err := e.CompleteAutomaticWithdrawal(grant.ID, original.ID); err == nil {
		t.Fatal("locked signer accepted completion")
	}
}

func TestAutomaticFinalWithdrawalPersistenceFailureKeepsOriginalAndLocks(t *testing.T) {
	e, _, grant, original := automaticPendingFinalWithdrawal(t)
	if err := e.UpdateExchange(original.ID, "CONFIRMED", original.ExternalID); err != nil {
		t.Fatal(err)
	}
	before, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	e.parameters = vault.Parameters{} // Actual sealing failure, before any write.
	if result, err := e.CompleteAutomaticWithdrawal(grant.ID, original.ID); err == nil || result.ID != "" {
		t.Fatal("undurable completion was returned as saved success")
	}
	after, err := e.Files.Read("vault.lwv")
	if err != nil || !bytes.Equal(before, after) || !e.Snapshot().Locked || !e.persistFailed || e.automaticSwap != nil {
		t.Fatal("failed final checkpoint changed durable originals or retained authority")
	}
}

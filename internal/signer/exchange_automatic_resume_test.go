package signer

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func automaticRestart(t *testing.T, original *Engine, ui *bybitSessionUI) *Engine {
	t.Helper()
	original.Lock()
	fresh := New(original.Files, ui, original.Adapters)
	fresh.parameters = original.parameters
	t.Cleanup(fresh.Lock)
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := fresh.Unlock(); err != nil {
		t.Fatal("saved workflow did not survive signer restart", err)
	}
	if fresh.automaticSwap != nil || len(fresh.exchangeAuthorizations) != 0 {
		t.Fatal("restart restored spending authority without consent")
	}
	return fresh
}

func TestAutomaticSwapResumeAtEveryStageRetainsOriginalsAndNeverReplays(t *testing.T) {
	for stage := 1; stage <= 5; stage++ {
		t.Run(fmt.Sprint(stage), func(t *testing.T) {
			e, ui, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
			if stage == 1 {
				signed, err := e.SignAutomaticDeposit(grant.ID, plan.ID)
				if err != nil {
					t.Fatal(err)
				}
				if err = e.Update(plan.ID, "SUBMITTING", nil); err != nil {
					t.Fatal(err)
				}
				if err = e.Update(plan.ID, "CONFIRMED", &model.Receipt{Identity: signed.Identity, State: "CONFIRMED"}); err != nil {
					t.Fatal(err)
				}
			} else {
				automaticDepositConfirmed(t, e, plan, grant)
			}
			for previous := 2; previous < stage; previous++ {
				automaticRemoteConfirmed(t, e, grant, account, previous)
			}
			var pending vault.ExchangeOperation
			if stage > 1 {
				var err error
				pending, err = e.PrepareAutomaticExchange(grant.ID, stage, automaticIntent(account, stage))
				if err != nil {
					t.Fatal(err)
				}
				pending, err = e.AuthorizeAutomaticExchange(grant.ID, stage, pending.ID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = e.ExchangeAuth(exchangeRequest(pending)); err != nil {
					t.Fatal(err)
				}
				if err = e.UpdateExchange(pending.ID, "UNKNOWN", ""); err != nil {
					t.Fatal(err)
				}
			}
			f := automaticRestart(t, e, ui)
			saved, err := f.SavedAutomaticSwaps()
			if err != nil || len(saved) != 1 || saved[0].ID != grant.ID || saved[0].NextStage != stage || saved[0].PendingStage != stage || saved[0].StageIDs[0] != plan.ID {
				t.Fatal("restart lost the exact workflow checkpoint", err)
			}
			before, err := f.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			ui.approve = false
			if _, err = f.ResumeAutomaticSwap(grant.ID); err == nil || f.automaticSwap != nil {
				t.Fatal("declined resume granted authority")
			}
			after, err := f.Files.Read("vault.lwv")
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("declined resume altered encrypted originals")
			}
			ui.approve = true
			resumed, err := f.ResumeAutomaticSwap(grant.ID)
			if err != nil || resumed.ID != grant.ID {
				t.Fatal("fresh exact resume approval failed", err)
			}
			if _, err = f.SignAutomaticDeposit(resumed.ID, plan.ID); err == nil {
				t.Fatal("resume allowed a second deposit signature")
			}
			if stage > 1 {
				if _, err = f.ExchangeAuth(exchangeRequest(pending)); err == nil {
					t.Fatal("resume replayed a submitted POST")
				}
				if _, err = f.PrepareAutomaticExchange(resumed.ID, stage, automaticIntent(account, stage)); err == nil {
					t.Fatal("ambiguous original was replaced before reconciliation")
				}
				if err = f.UpdateExchange(pending.ID, "CONFIRMED", "public-resumed-original"); err != nil {
					t.Fatal(err)
				}
			}
			value := map[int]string{1: "0.001", 2: "0.001", 3: "2.4", 4: "2.4", 5: "2.4"}[stage]
			originalID := plan.ID
			if stage > 1 {
				originalID = pending.ID
			}
			if err = f.AdvanceAutomaticSwap(resumed.ID, stage, originalID, value); err != nil {
				t.Fatal("checked original could not advance resumed workflow", err)
			}
			for next := stage + 1; next <= 5; next++ {
				automaticRemoteConfirmed(t, f, resumed, account, next)
			}
			if f.automaticSwap != nil || len(f.data.Operations) != 1 || f.data.Operations[0].Plan.ID != plan.ID || len(f.data.Exchange.Operations) != 4 || f.data.Exchange.AutomaticSwaps[0].NextStage != 6 {
				t.Fatal("resumed workflow lost originals or repeated a stage")
			}
		})
	}
}

func TestAutomaticSwapResumeReplacesOnlyProvablyUnsignedStageAfterFreshConsent(t *testing.T) {
	e, ui, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	automaticDepositConfirmed(t, e, plan, grant)
	unsigned, err := e.PrepareAutomaticExchange(grant.ID, 2, automaticIntent(account, 2))
	if err != nil {
		t.Fatal(err)
	}
	f := automaticRestart(t, e, ui)
	original, err := f.ExchangeOperation(unsigned.ID)
	if err != nil || original.State != "CANCELLED" {
		t.Fatal("restart did not preserve unsigned cancellation")
	}
	resumed, err := f.ResumeAutomaticSwap(grant.ID)
	if err != nil {
		t.Fatal(err)
	}
	replacement, err := f.PrepareAutomaticExchange(resumed.ID, 2, automaticIntent(account, 2))
	if err != nil || replacement.ID == unsigned.ID {
		t.Fatal("new consent did not create a distinct unsigned stage", err)
	}
	if _, err = f.ExchangeAuth(exchangeRequest(unsigned)); err == nil {
		t.Fatal("cancelled original gained a POST signature")
	}
	if len(f.data.Exchange.Operations) != 2 || f.data.Exchange.Operations[0] != original {
		t.Fatal("resuming unsigned stage erased its original record")
	}
}

func TestLegacyAutomaticDepositCanBeAdoptedOnceWithFreshExactConsent(t *testing.T) {
	e, ui, _, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	policy := e.automaticSwap.policy
	signed, err := e.SignAutomaticDeposit(grant.ID, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = e.Update(plan.ID, "SUBMITTING", nil); err != nil {
		t.Fatal(err)
	}
	if err = e.Update(plan.ID, "CONFIRMED", &model.Receipt{Identity: signed.Identity, State: "CONFIRMED"}); err != nil {
		t.Fatal(err)
	}
	// Emulate the deployed version: signed journal, no saved workflow policy.
	e.automaticSwap = nil
	e.data.Exchange.AutomaticSwaps = nil
	if err = e.persist(); err != nil {
		t.Fatal(err)
	}
	f := automaticRestart(t, e, ui)
	ui.approve = false
	if _, err = f.RecoverAutomaticSwap(policy); err == nil || len(f.data.Exchange.AutomaticSwaps) != 0 {
		t.Fatal("legacy recovery bypassed new approval")
	}
	ui.approve = true
	recovered, err := f.RecoverAutomaticSwap(policy)
	if err != nil || recovered.ID == "" || f.automaticSwap.pendingID != plan.ID || f.automaticSwap.nextStage != 1 || len(f.data.Operations) != 1 {
		t.Fatal("original deposit was not adopted exactly", err)
	}
	if summary := ui.summaries[len(ui.summaries)-1]; !strings.Contains(summary, "No new deposit will be signed or sent") || !strings.Contains(summary, policy.Symbol) || !strings.Contains(summary, policy.MinimumReceive) {
		t.Fatal("recovery consent omitted no-redeposit promise or new exact bounds")
	}
	if _, err = f.SignAutomaticDeposit(recovered.ID, plan.ID); err == nil {
		t.Fatal("legacy recovery signed another deposit")
	}
	if err = f.CancelAutomaticSwap(recovered.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = f.RecoverAutomaticSwap(policy); err == nil {
		t.Fatal("same deposit was adopted into a second workflow")
	}
	if _, err = f.ResumeAutomaticSwap(recovered.ID); err != nil {
		t.Fatal("saved legacy adoption could not be resumed", err)
	}
	if err = f.AdvanceAutomaticSwap(recovered.ID, 1, plan.ID, "0.001"); err != nil {
		t.Fatal(err)
	}
}

func TestAutomaticResumeRejectsChangedCredentialAndSanitizesPrivateBeneficiary(t *testing.T) {
	e, ui, _, plan, grant := automaticSwapEngine(t, "https://api.bybit.ae")
	automaticDepositConfirmed(t, e, plan, grant)
	f := automaticRestart(t, e, ui)
	saved, err := f.SavedAutomaticSwaps()
	if err != nil || len(saved) != 1 || saved[0].Beneficiary != nil || f.data.Exchange.AutomaticSwaps[0].Beneficiary == nil {
		t.Fatal("recovery list lost encrypted beneficiary or exposed private input")
	}
	f.data.Exchange.Credentials.APIKey = []byte("PUBLIC_CHANGED_RECOVERY_KEY_74123")
	if _, err = f.ResumeAutomaticSwap(grant.ID); err == nil || f.automaticSwap != nil {
		t.Fatal("saved workflow silently changed credential binding")
	}
}

func TestLegacyRecoveryCannotReusePossiblyConsumedDepositAsUnrelatedFunding(t *testing.T) {
	for _, state := range []string{"SUBMITTING", "PENDING", "UNKNOWN", "CONFIRMED"} {
		t.Run(state, func(t *testing.T) {
			e, ui, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
			policy := e.automaticSwap.policy
			automaticDepositConfirmed(t, e, plan, grant)
			original, err := e.PrepareAutomaticExchange(grant.ID, 2, automaticIntent(account, 2))
			if err != nil {
				t.Fatal(err)
			}
			original, err = e.AuthorizeAutomaticExchange(grant.ID, 2, original.ID)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = e.ExchangeAuth(exchangeRequest(original)); err != nil {
				t.Fatal(err)
			}
			if state != "SUBMITTING" {
				remote := "public-possibly-consumed-original"
				if state == "UNKNOWN" {
					remote = ""
				}
				if err = e.UpdateExchange(original.ID, state, remote); err != nil {
					t.Fatal(err)
				}
			}
			// An old application retained both original operations but no links.
			e.automaticSwap = nil
			e.data.Exchange.AutomaticSwaps = nil
			if err = e.persist(); err != nil {
				t.Fatal(err)
			}
			fresh := automaticRestart(t, e, ui)
			before, err := fresh.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			if _, err = fresh.RecoverAutomaticSwap(policy); err == nil || fresh.automaticSwap != nil || len(fresh.data.Exchange.AutomaticSwaps) != 0 {
				t.Fatal("legacy recovery granted another debit against a possibly spent deposit")
			}
			after, err := fresh.Files.Read("vault.lwv")
			if err != nil || !bytes.Equal(before, after) || len(fresh.data.Exchange.Operations) != 1 || fresh.data.Exchange.Operations[0].ID != original.ID {
				t.Fatal("ambiguous legacy recovery altered original durable evidence")
			}
		})
	}
}

func TestResumeUnsignedCancellationCommitsNormalizedCheckpointAtomically(t *testing.T) {
	e, _, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	automaticDepositConfirmed(t, e, plan, grant)
	unsigned, err := e.PrepareAutomaticExchange(grant.ID, 2, automaticIntent(account, 2))
	if err != nil {
		t.Fatal(err)
	}
	if err = e.CancelAutomaticSwap(grant.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = e.ResumeAutomaticSwap(grant.ID); err != nil {
		t.Fatal(err)
	}
	// The previous generation is the cancellation commit immediately before
	// the final resume checkpoint. Either must recover after an interruption.
	for _, name := range []string{"vault.lwv", "vault.previous.lwv"} {
		sealed, err := e.Files.Read(name)
		if err != nil {
			t.Fatal(err)
		}
		plain, err := vault.Open(sealed, []byte(syntheticPassword))
		if err != nil {
			t.Fatal(err)
		}
		disk, err := vault.Decode(plain)
		clear(plain)
		if err != nil {
			t.Fatal(err)
		}
		r := disk.Exchange.AutomaticSwaps[0]
		if r.StageIDs[1] != "" || r.PendingID != "" || r.PreparedID != "" || r.PendingStage != 0 || r.PreparedStage != 0 || disk.Exchange.Operations[0].ID != unsigned.ID || disk.Exchange.Operations[0].State != "CANCELLED" {
			t.Fatal("unsigned cancellation commit stranded a stage reference", name)
		}
		disk.Destroy()
	}
}

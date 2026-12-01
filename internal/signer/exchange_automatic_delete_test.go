package signer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"

	"localwallet/internal/vault"
)

func TestDeleteAutomaticSwapRetainsOriginalsRevokesAuthorityAndSurvivesRestart(t *testing.T) {
	for _, stage := range []int{1, 2, 3, 5} {
		t.Run(fmt.Sprint(stage), func(t *testing.T) {
			e, ui, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
			if stage > 1 {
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
				if stage == 5 {
					if _, err = e.ExchangeAuth(exchangeRequest(pending)); err != nil {
						t.Fatal(err)
					}
					if err = e.UpdateExchange(pending.ID, "UNKNOWN", ""); err != nil {
						t.Fatal(err)
					}
				}
			}
			e.checkpointAutomaticSwap()
			original := *e.data.Exchange.AutomaticSwaps[0]
			operations, _ := json.Marshal(e.data.Operations)
			exchangeOperations, _ := json.Marshal(e.data.Exchange.Operations)
			before, _ := e.Files.Read("vault.lwv")
			confirms := ui.confirmCalls
			ui.approve = false
			if err := e.DeleteAutomaticSwap(grant.ID); err == nil || e.data.Exchange.AutomaticSwaps[0].Archived || e.automaticSwap == nil || ui.confirmCalls != confirms+1 {
				t.Fatal("declined deletion changed saved policy or authority", err)
			}
			after, _ := e.Files.Read("vault.lwv")
			if !bytes.Equal(before, after) {
				t.Fatal("declined deletion wrote encrypted state")
			}
			ui.approve = true
			if err := e.DeleteAutomaticSwap(grant.ID); err != nil || e.automaticSwap != nil || e.automaticPreparing != nil || e.automaticDepositSigning != nil || len(e.exchangeAuthorizations) != 0 || ui.confirmCalls != confirms+2 {
				t.Fatal("confirmed deletion failed or retained workflow authority", err)
			}
			saved, err := e.SavedAutomaticSwaps()
			if err != nil || len(saved) != 1 || !saved[0].Archived {
				t.Fatal("deleted workflow was erased instead of retained", saved, err)
			}
			saved[0].Archived = false
			want, _ := json.Marshal(original)
			got, _ := json.Marshal(saved[0])
			currentOperations, _ := json.Marshal(e.data.Operations)
			currentExchange, _ := json.Marshal(e.data.Exchange.Operations)
			if !bytes.Equal(want, got) || !bytes.Equal(operations, currentOperations) || !bytes.Equal(exchangeOperations, currentExchange) {
				t.Fatal("deletion rewrote a checkpoint, original signed payment or prepared/submitted exchange request")
			}
			if _, err = e.ResumeAutomaticSwap(grant.ID); err == nil {
				t.Fatal("deleted workflow resumed")
			}
			if _, err = e.RecoverAutomaticSwap(original.Policy); err == nil {
				t.Fatal("deleted workflow's original deposit was adopted again")
			}
			if _, err = e.SignAutomaticDeposit(grant.ID, plan.ID); err == nil {
				t.Fatal("deleted workflow signed another deposit")
			}
			if stage > 1 {
				if _, err = e.ExchangeAuth(exchangeRequest(pending)); err == nil {
					t.Fatal("deleted workflow released an original POST signature")
				}
			}
			before, _ = e.Files.Read("vault.lwv")
			confirms = ui.confirmCalls
			if err = e.DeleteAutomaticSwap(grant.ID); err != nil || ui.confirmCalls != confirms {
				t.Fatal("repeated deletion was not idempotent", err)
			}
			after, _ = e.Files.Read("vault.lwv")
			if !bytes.Equal(before, after) {
				t.Fatal("repeated deletion wrote another generation")
			}
			fresh := automaticRestart(t, e, ui)
			restored, err := fresh.SavedAutomaticSwaps()
			if err != nil || len(restored) != 1 || !restored[0].Archived || restored[0].StageIDs != original.StageIDs || restored[0].DepositDigest != original.DepositDigest || restored[0].Policy != original.Policy {
				t.Fatal("encrypted restart lost the tombstone or original identity", restored, err)
			}
			if _, err = fresh.ResumeAutomaticSwap(grant.ID); err == nil {
				t.Fatal("restart restored deleted workflow authority")
			}
		})
	}
}

func TestDeleteAutomaticSwapRejectsForeignCompletedLockedAndStaleConsent(t *testing.T) {
	t.Run("stale", func(t *testing.T) {
		e, ui, _, _, grant := automaticSwapEngine(t, "https://api.bybit.com")
		ui.confirmHook = func() { e.data.Generation++ }
		if e.DeleteAutomaticSwap(grant.ID) == nil || e.data.Exchange.AutomaticSwaps[0].Archived {
			t.Fatal("stale confirmation archived the workflow")
		}
	})
	e, ui, account, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	confirms := ui.confirmCalls
	if e.DeleteAutomaticSwap("foreign") == nil || ui.confirmCalls != confirms {
		t.Fatal("unknown workflow opened a deletion prompt")
	}
	automaticDepositConfirmed(t, e, plan, grant)
	for stage := 2; stage <= 5; stage++ {
		automaticRemoteConfirmed(t, e, grant, account, stage)
	}
	confirms = ui.confirmCalls
	if e.DeleteAutomaticSwap(grant.ID) == nil || ui.confirmCalls != confirms || e.data.Exchange.AutomaticSwaps[0].Archived {
		t.Fatal("completed workflow was deleted")
	}
	e.Lock()
	if e.DeleteAutomaticSwap(grant.ID) == nil || ui.confirmCalls != confirms {
		t.Fatal("locked deletion crossed the private boundary")
	}
}

package signer

import (
	"bytes"
	"encoding/json"
	"testing"
	"time"

	"localwallet/internal/vault"
)

func TestAutomaticBalanceObservationPreservesBaselineWithoutAuthorizingProgress(t *testing.T) {
	e, ui, _, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	before := vault.AutomaticBalanceCheck{Stage: 1, OperationID: plan.ID, Coin: "ETH", BeforeFunding: "1535.606", BeforeUnified: "0", State: "BEFORE", Message: "PUBLIC_BALANCE_OBSERVATION_74318", ObservedAt: time.Now().Unix()}
	if err := e.RecordAutomaticBalanceCheck(grant.ID, before); err != nil {
		t.Fatal(err)
	}
	// Persisting the exact pre-send telemetry must keep its private deposit
	// preparation valid, without refreshing any unrelated signing grant.
	if _, err := e.SignAutomaticDeposit(grant.ID, plan.ID); err != nil {
		t.Fatal("pre-send observation invalidated its exact deposit", err)
	}
	after := before
	after.AfterFunding, after.AfterUnified, after.State = "1535.607", "0", "WAITING"
	if err := e.RecordAutomaticBalanceCheck(grant.ID, after); err != nil {
		t.Fatal(err)
	}
	if err := e.AdvanceAutomaticSwap(grant.ID, 1, plan.ID, "0.001"); err == nil {
		t.Fatal("balance increase replaced original deposit credit proof")
	}
	ciphertext, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	duplicate := after
	duplicate.ObservedAt++
	if err = e.RecordAutomaticBalanceCheck(grant.ID, duplicate); err != nil {
		t.Fatal(err)
	}
	repeated, err := e.Files.Read("vault.lwv")
	if err != nil || !bytes.Equal(ciphertext, repeated) {
		t.Fatal("unchanged balance polling rewrote encrypted storage")
	}
	public, _ := json.Marshal(e.Snapshot())
	if bytes.Contains(public, []byte(before.Message)) || bytes.Contains(ciphertext, []byte(before.Message)) || bytes.Contains(ciphertext, []byte(exchangeTestSecret)) {
		t.Fatal("private telemetry escaped encrypted storage or ordinary public state")
	}
	fresh := automaticRestart(t, e, ui)
	saved, err := fresh.SavedAutomaticSwaps()
	if err != nil || len(saved) != 1 || len(saved[0].BalanceChecks) != 1 || saved[0].BalanceChecks[0] != after {
		t.Fatal("restart lost exact before/after snapshot", err)
	}
	saved[0].BalanceChecks[0].BeforeFunding = "9999"
	if fresh.data.Exchange.AutomaticSwaps[0].BalanceChecks[0].BeforeFunding != before.BeforeFunding {
		t.Fatal("returned snapshot mutated the encrypted record")
	}
}

func TestAutomaticBalanceObservationRejectsForeignOutOfOrderAndRewrittenBaselines(t *testing.T) {
	e, _, _, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	before := vault.AutomaticBalanceCheck{Stage: 1, OperationID: plan.ID, Coin: "ETH", BeforeFunding: "0", BeforeUnified: "0", State: "BEFORE", ObservedAt: time.Now().Unix()}
	if err := e.RecordAutomaticBalanceCheck(grant.ID, before); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*vault.AutomaticBalanceCheck){
		func(c *vault.AutomaticBalanceCheck) { c.OperationID = "foreign-original" },
		func(c *vault.AutomaticBalanceCheck) { c.Stage = 2 },
		func(c *vault.AutomaticBalanceCheck) { c.Stage = 3 },
		func(c *vault.AutomaticBalanceCheck) { c.Coin = "USDT" },
		func(c *vault.AutomaticBalanceCheck) { c.BeforeFunding = "1" },
		func(c *vault.AutomaticBalanceCheck) { c.BeforeUnified = "1" },
		func(c *vault.AutomaticBalanceCheck) { c.BeforeFunding = "NaN" },
		func(c *vault.AutomaticBalanceCheck) { c.State = "CONFIRMED" },
		func(c *vault.AutomaticBalanceCheck) { c.ObservedAt = time.Now().Add(time.Hour).Unix() },
		func(c *vault.AutomaticBalanceCheck) { c.ObservedAt = time.Now().Add(-time.Hour).Unix() },
	} {
		check := before
		mutate(&check)
		if err := e.RecordAutomaticBalanceCheck(grant.ID, check); err == nil {
			t.Fatal("invalid telemetry changed the immutable workflow baseline")
		}
	}
	if err := e.RecordAutomaticBalanceCheck("foreign-workflow", before); err == nil {
		t.Fatal("foreign workflow accepted telemetry")
	}
	if err := e.CancelAutomaticSwap(grant.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.RecordAutomaticBalanceCheck(grant.ID, before); err == nil {
		t.Fatal("stopped capability accepted telemetry")
	}
}

func TestAutomaticBalanceCannotInventBeforeSnapshotAfterDeposit(t *testing.T) {
	e, _, _, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	if _, err := e.SignAutomaticDeposit(grant.ID, plan.ID); err != nil {
		t.Fatal(err)
	}
	check := vault.AutomaticBalanceCheck{Stage: 1, OperationID: plan.ID, Coin: "ETH", BeforeFunding: "0", BeforeUnified: "0", AfterFunding: "0.001", AfterUnified: "0", State: "MATCHED", ObservedAt: time.Now().Unix()}
	if err := e.RecordAutomaticBalanceCheck(grant.ID, check); err == nil {
		t.Fatal("post-deposit observation invented an earlier balance")
	}
	check.BeforeFunding, check.BeforeUnified, check.State = "", "", "UNAVAILABLE"
	if err := e.RecordAutomaticBalanceCheck(grant.ID, check); err != nil {
		t.Fatal("missing baseline prevented explicit latest observation", err)
	}
}

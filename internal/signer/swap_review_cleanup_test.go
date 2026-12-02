package signer

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func TestExpiredIntentsConsentCancelsOnlyExactUnsignedOriginal(t *testing.T) {
	e, base, plan, binding, _ := intentsSignerFixture(t)
	if err := e.PrepareIntents(plan, binding); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(e.data.Operations[0].Plan)
	u := &bybitSessionUI{testUI: base}
	u.confirmHook = func() {
		e.intentsNow = func() time.Time { return time.Now().Add(2 * time.Hour) }
	}
	e.UI = u
	signed, err := e.SignIntents(plan.ID)
	if err == nil || len(signed.Bytes) != 0 || u.confirmCalls != 1 || u.inputCalls != 0 {
		t.Fatal("expired exact review signed, repeated consent or requested a password", err)
	}
	op := e.data.Operations[0]
	after, _ := json.Marshal(op.Plan)
	if op.State != "CANCELLED" || op.Signed != nil || op.Receipt != nil || !bytes.Equal(before, after) || op.Digest != journal.Digest(plan) || journal.Conflicts(e.data.Operations, plan) {
		t.Fatal("expired unsigned native review retained its account reservation or changed its original", op.State)
	}
	raw, _ := e.Files.Read("vault.lwv")
	plain, err := vault.Open(raw, []byte(syntheticPassword))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	stored, err := vault.Decode(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer stored.Destroy()
	if stored.Operations[0].State != "CANCELLED" || stored.Operations[0].Signed != nil || stored.Intents[0].Binding.QuoteDigest != binding.QuoteDigest || !bytes.Equal(stored.Intents[0].Binding.Quote, binding.Quote) {
		t.Fatal("unsigned reservation cleanup was not durable or replaced signed quote evidence")
	}
}

func TestStaleUnsignedApprovalCanBeExplicitlyCancelledAndStaysCancelledAfterReopen(t *testing.T) {
	e, base, plan, binding, _ := intentsSignerFixture(t)
	if err := e.PrepareIntents(plan, binding); err != nil {
		t.Fatal(err)
	}
	// Model the durable state left by an older process after a rejected native
	// review. There is no active Sign call or released signature capability.
	if err := e.data.Operations[0].Transition("AWAITING_CONFIRMATION"); err != nil {
		t.Fatal(err)
	}
	if err := e.persist(); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(e.data.Operations[0].Plan)
	if err := e.CancelPrepared(plan.ID); err != nil {
		t.Fatal("explicit stale unsigned cancellation refused", err)
	}
	e.Lock()
	base.inputs = append(base.inputs, input(syntheticPassword))
	e.UI = base
	if err := e.Unlock(); err != nil {
		t.Fatal(err)
	}
	op := e.data.Operations[0]
	after, _ := json.Marshal(op.Plan)
	if op.State != "CANCELLED" || op.Signed != nil || op.Receipt != nil || !bytes.Equal(before, after) || op.Digest != journal.Digest(plan) || !bytes.Equal(e.data.Intents[0].Binding.Quote, binding.Quote) || journal.Conflicts(e.data.Operations, plan) {
		t.Fatal("reopen restored cancelled authority or changed original evidence")
	}
	if signed, err := e.SignIntents(plan.ID); err == nil || len(signed.Bytes) != 0 {
		t.Fatal("explicitly cancelled original was signed after reopen")
	}
}

func TestLiveOrdinaryAndPrivateReviewRejectCancellationAndSigningReentry(t *testing.T) {
	for _, managed := range []bool{false, true} {
		name := "ordinary"
		if managed {
			name = "intents"
		}
		t.Run(name, func(t *testing.T) {
			e, base, plan, binding, _ := intentsSignerFixture(t)
			var err error
			if managed {
				err = e.PrepareIntents(plan, binding)
			} else {
				err = e.Prepare(plan)
			}
			if err != nil {
				t.Fatal(err)
			}
			base.approve = false
			u := &bybitSessionUI{testUI: base}
			u.confirmHook = func() {
				before, _ := e.Files.Read("vault.lwv")
				if !e.signingInProgress.Load() || e.CancelPrepared(plan.ID) == nil {
					t.Fatal("live native review lost its cancellation guard")
				}
				if signed, err := e.Sign(plan.ID); err == nil || len(signed.Bytes) != 0 {
					t.Fatal("live native review was reentered")
				}
				after, _ := e.Files.Read("vault.lwv")
				if !bytes.Equal(before, after) || e.data.Operations[0].State != "AWAITING_CONFIRMATION" {
					t.Fatal("reentrant cancellation changed the live original")
				}
			}
			e.UI = u
			var signed model.Signed
			if managed {
				signed, err = e.SignIntents(plan.ID)
			} else {
				signed, err = e.Sign(plan.ID)
			}
			if err == nil || len(signed.Bytes) != 0 || u.confirmCalls != 1 || u.inputCalls != 0 || e.signingInProgress.Load() || e.data.Operations[0].State != "CANCELLED" {
				t.Fatal("declined original was signed or retained live authority", err)
			}
		})
	}
}

func TestDeniedReviewNeverCancelsChangedSignedForeignOrUncertainOriginal(t *testing.T) {
	for _, scenario := range []string{"owner", "environment", "generation", "recovery", "recovery-caps-cleared", "descriptor", "target-descriptor", "binding", "plan", "digest", "signed", "receipt", "state", "persist-failed"} {
		t.Run(scenario, func(t *testing.T) {
			e, base, plan, binding, _ := intentsSignerFixture(t)
			if err := e.PrepareIntents(plan, binding); err != nil {
				t.Fatal(err)
			}
			owner := e.data
			t.Cleanup(owner.Destroy)
			u := &bybitSessionUI{testUI: base}
			var before []byte
			u.confirmHook = func() {
				e.intentsNow = func() time.Time { return time.Now().Add(2 * time.Hour) }
				switch scenario {
				case "owner":
					copy := *e.data
					e.data = &copy
				case "environment":
					e.Environment = "testnet"
				case "generation":
					e.data.Generation++
				case "recovery":
					e.data.RecoveryConfirmed = false
				case "recovery-caps-cleared":
					e.data.RecoveryConfirmed = false
					e.intentsSigningAuth = nil
				case "descriptor", "target-descriptor":
					id := plan.Account.ID
					if scenario == "target-descriptor" {
						id = binding.Target.ID
					}
					for i := range e.data.Accounts {
						if e.data.Accounts[i].ID == id {
							e.data.Accounts[i].ImportedGroup++
						}
					}
				case "binding":
					e.data.Intents[0].Binding.Request.Amount = "1"
				case "plan":
					e.data.Operations[0].Plan.Amount = "1"
				case "digest":
					e.data.Operations[0].Digest = "public-altered-original-digest"
				case "signed":
					e.data.Operations[0].Signed = &model.Signed{Identity: "public-uncertain-original", Bytes: []byte("public-uncertain-original-bytes")}
				case "receipt":
					e.data.Operations[0].Receipt = &model.Receipt{Identity: "public-original", State: "UNKNOWN"}
				case "state":
					e.data.Operations[0].State = "SUBMITTING"
				case "persist-failed":
					e.persistFailed = true
				}
				before, _ = e.Files.Read("vault.lwv")
			}
			e.UI = u
			if signed, err := e.SignIntents(plan.ID); err == nil || len(signed.Bytes) != 0 {
				t.Fatal("invalidated approval released a signature")
			}
			after, _ := e.Files.Read("vault.lwv")
			if !bytes.Equal(before, after) || e.signingInProgress.Load() {
				t.Fatal("rejected review rewrote an uncertain, foreign or changed original")
			}
			if scenario == "plan" || scenario == "digest" {
				if e.data != nil || !e.Snapshot().Locked {
					t.Fatal("corrupted original was not quarantined without rewriting its durable evidence")
				}
			} else if e.data == nil || e.data.Operations[0].State == "CANCELLED" {
				t.Fatal("rejected review quarantined or cancelled a different context or uncertain original")
			}
		})
	}
}

func TestExplicitStaleApprovalCancellationRejectsEveryArtifactOrOwnershipMismatch(t *testing.T) {
	for _, scenario := range []string{"signed", "receipt", "digest", "foreign-account", "descriptor", "intents-cap", "bybit-cap", "automatic-cap", "persist-failed"} {
		t.Run(scenario, func(t *testing.T) {
			e, _, plan, binding, _ := intentsSignerFixture(t)
			if err := e.PrepareIntents(plan, binding); err != nil {
				t.Fatal(err)
			}
			e.data.Operations[0].State = "AWAITING_CONFIRMATION"
			op := &e.data.Operations[0]
			switch scenario {
			case "signed":
				op.Signed = &model.Signed{Identity: "public-original", Bytes: []byte("public-original-bytes")}
			case "receipt":
				op.Receipt = &model.Receipt{Identity: "public-original", State: "UNKNOWN"}
			case "digest":
				op.Digest = "changed"
			case "foreign-account":
				op.Plan.Account.ID = "foreign"
				op.Digest = journal.Digest(op.Plan)
			case "descriptor":
				op.Plan.Account.Address = "0x1111111111111111111111111111111111111111"
				op.Digest = journal.Digest(op.Plan)
			case "intents-cap":
				e.intentsSigningAuth = &intentsSigningAuthorization{}
			case "bybit-cap":
				e.bybitDepositSigning = &bybitDepositAuthorization{}
			case "automatic-cap":
				e.automaticSwap = &automaticSwapAuthorization{}
			case "persist-failed":
				e.persistFailed = true
			}
			before, _ := json.Marshal(op)
			ciphertext, _ := e.Files.Read("vault.lwv")
			if err := e.CancelPrepared(plan.ID); err == nil {
				t.Fatal("explicit cancellation discarded an unsafe original")
			}
			after, _ := json.Marshal(op)
			currentCiphertext, _ := e.Files.Read("vault.lwv")
			if !bytes.Equal(before, after) || !bytes.Equal(ciphertext, currentCiphertext) || e.signingInProgress.Load() {
				t.Fatal("rejected cancellation changed journal, ciphertext or authorization state")
			}
		})
	}
}

func TestReopenedSignedOriginalCannotBeCancelledAsStaleApproval(t *testing.T) {
	e, base, plan, binding, _ := intentsSignerFixture(t)
	if err := e.PrepareIntents(plan, binding); err != nil {
		t.Fatal(err)
	}
	signed, err := e.SignIntents(plan.ID)
	if err != nil || len(signed.Bytes) == 0 {
		t.Fatal(err)
	}
	originalSigned := bytes.Clone(signed.Bytes)
	e.Lock()
	base.inputs = append(base.inputs, input(syntheticPassword))
	e.UI = base
	if err = e.Unlock(); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(e.data.Operations[0])
	if e.CancelPrepared(plan.ID) == nil {
		t.Fatal("reopen exposed signed original as stale unsigned approval")
	}
	after, _ := json.Marshal(e.data.Operations[0])
	if !bytes.Equal(before, after) || !bytes.Equal(e.data.Operations[0].Signed.Bytes, originalSigned) || !journal.Conflicts(e.data.Operations, plan) {
		t.Fatal("rejected cancellation changed or released original signed bytes")
	}
}

func TestSignMarkerSurvivesLockAndReopenUntilOldNativeReviewReturns(t *testing.T) {
	for _, managed := range []bool{false, true} {
		name := "ordinary"
		if managed {
			name = "intents"
		}
		t.Run(name, func(t *testing.T) {
			e, base, plan, binding, _ := intentsSignerFixture(t)
			var err error
			if managed {
				err = e.PrepareIntents(plan, binding)
			} else {
				err = e.Prepare(plan)
			}
			if err != nil {
				t.Fatal(err)
			}
			u := &bybitSessionUI{testUI: base}
			var freshCiphertext []byte
			var replacement model.Plan
			u.confirmHook = func() {
				e.Lock()
				if !e.signingInProgress.Load() {
					t.Fatal("lock cleared the live Sign marker")
				}
				base.inputs = append(base.inputs, input(syntheticPassword))
				if err := e.Unlock(); err != nil {
					t.Fatal(err)
				}
				replacement = plan
				replacement.ID, replacement.Expires = "", plan.Expires+1
				replacement.ID = "evm:" + journal.Digest(replacement)
				if err := e.Prepare(replacement); err != nil {
					t.Fatal(err)
				}
				freshCiphertext, _ = e.Files.Read("vault.lwv")
				if signed, err := e.Sign(replacement.ID); err == nil || len(signed.Bytes) != 0 || e.CancelPrepared(replacement.ID) == nil {
					t.Fatal("reopened session reentered an older active review")
				}
			}
			e.UI = u
			var signed model.Signed
			if managed {
				signed, err = e.SignIntents(plan.ID)
			} else {
				signed, err = e.Sign(plan.ID)
			}
			after, _ := e.Files.Read("vault.lwv")
			if err == nil || len(signed.Bytes) != 0 || e.signingInProgress.Load() || !bytes.Equal(freshCiphertext, after) || len(e.data.Operations) != 2 || e.data.Operations[0].State != "CANCELLED" || e.data.Operations[1].State != "PREPARED" || e.data.Operations[1].Plan.ID != replacement.ID || e.data.Operations[1].Signed != nil {
				t.Fatal("old consent signed or rewrote a reopened session", err)
			}
		})
	}
}

func TestExpiredReviewCleanupPersistenceFailurePreservesDurableOriginalAndLocks(t *testing.T) {
	e, base, plan, binding, _ := intentsSignerFixture(t)
	if err := e.PrepareIntents(plan, binding); err != nil {
		t.Fatal(err)
	}
	u := &bybitSessionUI{testUI: base}
	var before []byte
	u.confirmHook = func() {
		before, _ = e.Files.Read("vault.lwv")
		e.intentsNow = func() time.Time { return time.Now().Add(2 * time.Hour) }
		e.parameters = vault.Parameters{} // Actual encrypted-persistence failure, before any write.
	}
	e.UI = u
	if signed, err := e.SignIntents(plan.ID); err == nil || len(signed.Bytes) != 0 {
		t.Fatal("undurable unsigned cleanup released a signature")
	}
	after, _ := e.Files.Read("vault.lwv")
	if !bytes.Equal(before, after) || !e.persistFailed || e.data != nil || !e.Snapshot().Locked || e.signingInProgress.Load() || e.CancelPrepared(plan.ID) == nil {
		t.Fatal("failed cleanup changed the durable original or left authority usable")
	}
}

func TestExpiredBybitNativeConsentCancelsExactUnsignedDeposit(t *testing.T) {
	e, base, account := exchangeEngine(t)
	e.Environment = "mainnet" // Match the production private signer, not the legacy helper's unset environment.
	plan := bybitDepositMainnetPlan(account)
	plan.ID, plan.Expires = "", time.Now().Add(20*time.Second).Unix()
	plan.ID = "evm:" + journal.Digest(plan)
	if err := e.PrepareBybitDeposit(plan); err != nil {
		t.Fatal(err)
	}
	before, _ := json.Marshal(plan)
	u := &bybitSessionUI{testUI: base}
	u.confirmHook = func() {
		// Exercise the actual wall-clock expiry, with no modified plan, digest
		// or capability. The wait happens inside the exact native review.
		time.Sleep(time.Until(time.Unix(plan.Expires, 0)) + 10*time.Millisecond)
	}
	e.UI = u
	signed, err := e.SignBybitDeposit(plan.ID)
	if err == nil || len(signed.Bytes) != 0 || u.confirmCalls != 1 || u.inputCalls != 0 || e.signingInProgress.Load() {
		t.Fatal("expired Bybit native consent released authority or repeated authentication", err)
	}
	op := e.data.Operations[0]
	after, _ := json.Marshal(op.Plan)
	if op.State != "CANCELLED" || op.Signed != nil || op.Receipt != nil || !bytes.Equal(before, after) || op.Digest != journal.Digest(plan) || journal.Conflicts(e.data.Operations, plan) {
		t.Fatal("expired exact Bybit deposit retained a reservation or changed original evidence")
	}
}

func TestStaleAutomaticApprovalCancellationRequiresGrantToBeStopped(t *testing.T) {
	e, _, _, plan, grant := automaticSwapEngine(t, "https://api.bybit.com")
	// Model an older denied SignAutomaticDeposit after SignBybitDeposit had
	// consumed its preparation. No signed result ever left that process.
	delete(e.bybitDepositPreparations, plan.ID)
	if err := e.data.Operations[0].Transition("AWAITING_CONFIRMATION"); err != nil {
		t.Fatal(err)
	}
	if err := e.persist(); err != nil {
		t.Fatal(err)
	}
	originalPlan, _ := json.Marshal(e.data.Operations[0].Plan)
	originalWorkflow, _ := json.Marshal(e.data.Exchange.AutomaticSwaps[0])
	before, _ := e.Files.Read("vault.lwv")
	if e.CancelPrepared(plan.ID) == nil {
		t.Fatal("live automatic capability allowed stale-approval cancellation")
	}
	after, _ := e.Files.Read("vault.lwv")
	if !bytes.Equal(before, after) {
		t.Fatal("refused automatic cancellation changed encrypted state")
	}
	if err := e.CancelAutomaticSwap(grant.ID); err != nil {
		t.Fatal(err)
	}
	if err := e.CancelPrepared(plan.ID); err != nil {
		t.Fatal("stopped automatic grant retained an exact unsigned approval", err)
	}
	currentPlan, _ := json.Marshal(e.data.Operations[0].Plan)
	currentWorkflow, _ := json.Marshal(e.data.Exchange.AutomaticSwaps[0])
	if !bytes.Equal(originalPlan, currentPlan) || !bytes.Equal(originalWorkflow, currentWorkflow) || e.data.Operations[0].State != "CANCELLED" || e.data.Operations[0].Signed != nil || e.data.Operations[0].Receipt != nil || journal.Conflicts(e.data.Operations, plan) {
		t.Fatal("stale unsigned cancellation deleted workflow evidence or retained spending authority")
	}
}

func TestStaleNativeDenialCannotRewriteReopenedWallet(t *testing.T) {
	for _, scenario := range []struct{ kind, phase string }{
		{"ordinary", "decline"}, {"intents", "decline"}, {"bybit", "decline"},
		{"ordinary", "input-error"}, {"ordinary", "wrong-password"},
	} {
		t.Run(scenario.kind+"/"+scenario.phase, func(t *testing.T) {
			var e *Engine
			var base *testUI
			var plan model.Plan
			var signOriginal func() (model.Signed, error)
			if scenario.kind == "bybit" {
				var account model.Account
				e, base, account = exchangeEngine(t)
				e.Environment = "mainnet"
				plan = bybitDepositMainnetPlan(account)
				if err := e.PrepareBybitDeposit(plan); err != nil {
					t.Fatal(err)
				}
				signOriginal = func() (model.Signed, error) { return e.SignBybitDeposit(plan.ID) }
			} else {
				fixtureEngine, fixtureUI, fixturePlan, intentBinding, _ := intentsSignerFixture(t)
				e, base, plan = fixtureEngine, fixtureUI, fixturePlan
				var err error
				if scenario.kind == "intents" {
					err = e.PrepareIntents(plan, intentBinding)
					signOriginal = func() (model.Signed, error) { return e.SignIntents(plan.ID) }
				} else {
					err = e.Prepare(plan)
					signOriginal = func() (model.Signed, error) { return e.Sign(plan.ID) }
				}
				if err != nil {
					t.Fatal(err)
				}
			}
			var replacement model.Plan
			var ciphertext, originalReplacement []byte
			var generation uint64
			reopen := func() {
				e.Lock()
				if !e.signingInProgress.Load() {
					t.Fatal("native denial lost the live Sign marker during lock")
				}
				base.inputs = append(base.inputs, input(syntheticPassword))
				if err := e.Unlock(); err != nil {
					t.Fatal(err)
				}
				replacement = plan
				replacement.ID, replacement.Expires = "", plan.Expires+1
				replacement.ID = "evm:" + journal.Digest(replacement)
				if err := e.Prepare(replacement); err != nil {
					t.Fatal(err)
				}
				ciphertext, _ = e.Files.Read("vault.lwv")
				originalReplacement, _ = json.Marshal(e.data.Operations[1])
				generation = e.data.Generation
				if !e.signingInProgress.Load() || e.CancelPrepared(replacement.ID) == nil {
					t.Fatal("stale native review exposed a replacement to cancellation")
				}
				if signed, err := e.Sign(replacement.ID); err == nil || len(signed.Bytes) != 0 {
					t.Fatal("stale native review allowed replacement signing reentry")
				}
			}
			if scenario.phase == "decline" {
				base.approve = false
				e.UI = &bybitSessionUI{testUI: base, confirmHook: reopen}
			} else {
				if scenario.phase == "wrong-password" {
					base.inputs = append(base.inputs, input("public-wrong-password-fixture"))
				}
				e.UI = &reviewInputUI{testUI: base, hook: func(title string) {
					if strings.HasPrefix(title, "Reauthenticate") {
						reopen()
					}
				}}
			}
			signed, err := signOriginal()
			after, _ := e.Files.Read("vault.lwv")
			currentReplacement, _ := json.Marshal(e.data.Operations[1])
			if err == nil || len(signed.Bytes) != 0 || len(ciphertext) == 0 || !bytes.Equal(ciphertext, after) || !bytes.Equal(originalReplacement, currentReplacement) || e.data.Generation != generation || e.signingInProgress.Load() || e.data.Operations[0].State != "CANCELLED" || e.data.Operations[1].Plan.ID != replacement.ID || e.data.Operations[1].State != "PREPARED" || e.data.Operations[1].Signed != nil {
				t.Fatal("stale native denial rewrote the reopened wallet or replacement operation")
			}
		})
	}
}

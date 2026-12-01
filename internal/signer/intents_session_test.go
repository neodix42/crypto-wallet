package signer

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"localwallet/internal/intents"
	"localwallet/internal/journal"
)

func TestIntentsSessionPrivatePathCannotAuthorizeOrdinarySendOrGenericSwapSign(t *testing.T) {
	for _, managed := range []bool{false, true} {
		t.Run(fmt.Sprint(managed), func(t *testing.T) {
			e, base, p, b, _ := intentsSignerFixture(t)
			var err error
			if managed {
				err = e.PrepareIntents(p, b)
			} else {
				err = e.Prepare(p)
			}
			if err != nil {
				t.Fatal(err)
			}
			u := &bybitSessionUI{testUI: base}
			e.UI = u
			before, _ := e.Files.Read("vault.lwv")
			if managed {
				if signed, err := e.Sign(p.ID); err == nil || len(signed.Bytes) != 0 {
					t.Fatal("generic signing bypassed private Intents economic review")
				}
			} else if signed, err := e.SignIntents(p.ID); err == nil || len(signed.Bytes) != 0 {
				t.Fatal("ordinary wallet transfer gained Intents session authority")
			}
			after, _ := e.Files.Read("vault.lwv")
			if !bytes.Equal(before, after) || u.inputCalls != 0 || u.confirmCalls != 0 || e.intentsSigningAuth != nil {
				t.Fatal("wrong private path changed authority or opened a prompt")
			}
			if !managed {
				if _, err := e.Sign(p.ID); err == nil || u.confirmCalls != 1 || u.inputCalls != 1 {
					t.Fatal("ordinary wallet transfer no longer requires its password")
				}
			}
		})
	}
}

func TestIntentsSessionReviewRejectsLockCancellationAndChangedOriginal(t *testing.T) {
	for _, scenario := range []string{"cancel", "lock", "generation", "source-descriptor", "target-descriptor", "target-hidden", "plan", "quote", "expired", "reentrant"} {
		t.Run(scenario, func(t *testing.T) {
			e, base, p, b, q := intentsSignerFixture(t)
			if err := e.PrepareIntents(p, b); err != nil {
				t.Fatal(err)
			}
			u := &bybitSessionUI{testUI: base}
			base.approve = scenario != "cancel"
			e.UI = u
			u.confirmHook = func() {
				switch scenario {
				case "lock":
					e.Lock()
				case "generation":
					e.data.Generation++
				case "source-descriptor", "target-descriptor", "target-hidden":
					id := b.Source.ID
					if scenario != "source-descriptor" {
						id = b.Target.ID
					}
					for i := range e.data.Accounts {
						if e.data.Accounts[i].ID == id {
							if scenario == "target-hidden" {
								e.data.Accounts[i].Hidden = true
							} else {
								e.data.Accounts[i].ImportedGroup++
							}
						}
					}
				case "plan":
					e.data.Operations[0].Plan.Amount = "1"
				case "quote":
					q.Quote.AmountOut, q.Quote.MinAmountOut = "2400000", "2388000"
					raw := signedIntentsFixture(t, q, intentsPublicKey)
					e.data.Intents[0].Binding.Quote = raw
					e.data.Intents[0].Binding.QuoteDigest = intents.Digest(raw)
				case "expired":
					e.intentsNow = func() time.Time { return time.Now().Add(2 * time.Hour) }
				case "reentrant":
					if again, err := e.SignIntents(p.ID); err == nil || len(again.Bytes) != 0 {
						t.Fatal("one-use review capability was reentered")
					}
					base.approve = false
				}
			}
			signed, err := e.SignIntents(p.ID)
			if scenario == "reentrant" {
				// The first consent was already returned before the hook changed
				// its test UI preference. Only the outer exact payment may sign.
				if err != nil || len(signed.Bytes) == 0 {
					t.Fatal("safe outer review was lost after rejected reentry", err)
				}
			} else if err == nil || len(signed.Bytes) != 0 {
				t.Fatal("changed, cancelled, expired or locked review authorized a swap", scenario, err)
			}
			if u.inputCalls != 0 || u.confirmCalls != 1 || e.intentsSigningAuth != nil {
				t.Fatal("Intents repeated its password/consent or retained authority", scenario)
			}
			if e.data != nil && scenario != "reentrant" && e.data.Operations[0].Signed != nil {
				t.Fatal("rejected review retained signed transaction bytes")
			}
		})
	}
}

func TestIntentsJournalOwnershipIsDerivedBoundedAndNeverChangesOriginals(t *testing.T) {
	e, _, p, b, _ := intentsSignerFixture(t)
	b.ID = strings.Repeat("a", 32)
	if err := e.PrepareIntents(p, b); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < PublicPageRecords; i++ {
		copy := p
		copy.ID = fmt.Sprintf("PUBLIC-unrelated-%d", i)
		e.data.Operations = append(e.data.Operations, journal.Operation{Plan: copy, Digest: journal.Digest(copy), State: "FAILED"})
	}
	before, _ := json.Marshal(e.data.Intents)
	first, err := e.JournalPage("", "", "")
	if err != nil || len(first.Operations) != PublicPageRecords || len(first.ManagedIntents) != 0 || first.NextCursor == "" {
		t.Fatal("ownership escaped its exact journal page", err)
	}
	last, err := e.JournalPage("", "", first.NextCursor)
	if err != nil || len(last.Operations) != 1 || len(last.ManagedIntents) != 1 || last.ManagedIntents[p.ID] != b.ID || last.Operations[0].Signed != nil || !last.Complete {
		t.Fatal("original Intents operation lost derived ownership or artifact privacy", err)
	}
	last.ManagedIntents[p.ID] = "foreign"
	after, _ := json.Marshal(e.data.Intents)
	if !bytes.Equal(before, after) || e.data.Operations[0].Plan.ID != p.ID || e.data.Operations[0].Digest != b.PlanDigest {
		t.Fatal("public ownership marker mutated durable original evidence")
	}
	page, err := e.JournalPage(p.Account.ID, p.Asset, "")
	if err != nil || len(page.ManagedIntents) != 0 {
		t.Fatal("account-filtered first page marked an absent old operation", err)
	}
}

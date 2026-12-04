package signer

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/decred/base58"
	"localwallet/internal/chains/near"
	"localwallet/internal/derivation"
	"localwallet/internal/journal"
	"localwallet/internal/model"
)

func defaultNEARUSDT(t *testing.T) model.NEP141Token {
	t.Helper()
	policies := near.DefaultTokenPolicies("near-mainnet")
	if len(policies) != 1 {
		t.Fatal("missing mainnet USDT default", policies)
	}
	return policies[0]
}

func TestNEARUSDTDefaultSignsExactTransferAndRegistrationWithoutImport(t *testing.T) {
	for _, registration := range []bool{false, true} {
		t.Run(map[bool]string{false: "transfer", true: "registration"}[registration], func(t *testing.T) {
			e, ui, _ := newEngine(t, []model.Adapter{near.New()})
			createImported(t, e, ui, "mainnet")
			account, token := findAccount(t, e, "near-mainnet"), defaultNEARUSDT(t)
			if _, _, err := e.exchangeAsset(account.ID, token.Asset.ID); err == nil {
				t.Fatal("default NEAR USDT gained unreviewed exchange authority")
			}
			if _, _, err := e.exchangeAsset(account.ID, account.Network+":native"); err != nil {
				t.Fatal("USDT default disabled the native NEAR exchange route", err)
			}
			// Even a direct signer request with the correct password available
			// must refuse duplicate default imports before asking for approval.
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			confirmations, summaries, generation := len(ui.inputs), len(ui.summaries), e.data.Generation
			if len(e.NEP141TokenPolicies()) != 0 || e.ImportNEP141Token(account.ID, token) == nil {
				t.Fatal("default required or accepted a local watch import")
			}
			if len(ui.inputs) != confirmations || len(ui.summaries) != summaries || e.data.Generation != generation {
				t.Fatal("duplicate default import prompted or changed the encrypted vault")
			}
			ui.inputs = ui.inputs[:len(ui.inputs)-1]
			plan := nearTokenSignerPlan(account, token, registration)
			if err := e.Prepare(plan); err != nil {
				t.Fatal(err)
			}
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			signed, err := e.Sign(plan.ID)
			if err != nil {
				t.Fatal(err)
			}
			assertExactNEARTokenSignature(t, plan, signed, token)
			summary := ui.summaries[len(ui.summaries)-1]
			for _, detail := range []string{near.USDTContract, near.USDTCodeHash, "decimals: 6", near.TokenGas, "NEAR protocol has no signed fee cap"} {
				if !strings.Contains(summary, detail) {
					t.Fatal("approval omitted exact USDT effect", detail, summary)
				}
			}
			if !registration && (!strings.Contains(summary, "Whole-token amount: 1.234567 USDT") || !strings.Contains(summary, "native NEAR gas and the 1 yoctoNEAR deposit are separate")) {
				t.Fatal("default approval omitted six-decimal amount or native charges", summary)
			}
			if registration && (!strings.Contains(summary, "Registration only: true") || !strings.Contains(summary, "transfers no tokens")) {
				t.Fatal("registration hid separate native storage deposit", summary)
			}
			if _, err := e.Sign(plan.ID); err == nil {
				t.Fatal("default approval replayed")
			}
		})
	}
}

func TestNEARUSDTDefaultRequiresCurrentPasswordConsentAndPinnedPolicy(t *testing.T) {
	for _, mode := range []string{"cancel", "password", "precision", "codehash", "contract", "method", "deposit"} {
		t.Run(mode, func(t *testing.T) {
			e, ui, _ := newEngine(t, []model.Adapter{near.New()})
			createImported(t, e, ui, "mainnet")
			plan := nearTokenSignerPlan(findAccount(t, e, "near-mainnet"), defaultNEARUSDT(t), false)
			if mode == "cancel" || mode == "password" {
				if err := e.Prepare(plan); err != nil {
					t.Fatal(err)
				}
				ui.approve = mode != "cancel"
				if mode == "password" {
					ui.inputs = append(ui.inputs, input("public-wrong-password"))
				}
				if signed, err := e.Sign(plan.ID); err == nil || len(signed.Bytes) != 0 {
					t.Fatal("default token bypassed ordinary authentication")
				}
				return
			}
			var payload near.Payload
			if err := json.Unmarshal(plan.Payload, &payload); err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "precision":
				payload.Token.Policy.Asset.Decimals = 18
			case "codehash":
				payload.Token.Policy.CodeHash = base58.Encode(bytes.Repeat([]byte{0x43}, 32))
			case "contract":
				payload.Token.Policy.Asset.Contract = "usdt.tether-token.fake.near"
			case "method":
				payload.Token.Method = "ft_transfer_call"
			case "deposit":
				payload.Token.Deposit = "2"
			}
			plan.Payload, _ = json.Marshal(payload)
			if e.Prepare(plan) == nil || len(e.Pending()) != 0 {
				t.Fatal("mutated USDT policy entered the durable signing queue")
			}
		})
	}
}

func TestNEARUSDTDefaultPreservesHistoricalPolicyUnknownBytesAndPhraseRecovery(t *testing.T) {
	e, ui, _ := newEngine(t, []model.Adapter{near.New()})
	createImported(t, e, ui, "mainnet")
	account, token := findAccount(t, e, "near-mainnet"), defaultNEARUSDT(t)
	plan := nearTokenSignerPlan(account, token, false)
	seed, err := derivation.Seed(e.data.Entropy, e.data.Passphrase)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := near.New().Sign(seed, plan)
	clear(seed)
	if err != nil {
		t.Fatal(err)
	}
	original := journal.Operation{Plan: plan, Digest: journal.Digest(plan), State: "UNKNOWN", Signed: &signed}
	historical := token
	historical.Asset.Symbol, historical.Asset.Decimals = "OLD_METADATA", 18
	historical.CodeHash = base58.Encode(bytes.Repeat([]byte{0x43}, 32))
	e.data.NEP141Tokens = []model.NEP141Token{historical}
	e.data.Operations = []journal.Operation{original}
	if err := e.persist(); err != nil {
		t.Fatal(err)
	}
	ciphertext, err := e.Files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	before := e.Snapshot().Accounts
	e.Lock()
	fresh := New(e.Files, ui, []model.Adapter{near.New()})
	fresh.parameters = e.parameters
	t.Cleanup(fresh.Lock)
	ui.inputs = append(ui.inputs, input(syntheticPassword))
	if err := fresh.Unlock(); err != nil {
		t.Fatal("historical imported default blocked unlock", err)
	}
	after, err := e.Files.Read("vault.lwv")
	if err != nil || !bytes.Equal(after, ciphertext) || !reflect.DeepEqual(fresh.NEP141TokenPolicies(), []model.NEP141Token{historical}) || !reflect.DeepEqual(fresh.Snapshot().Accounts, before) || !reflect.DeepEqual(fresh.data.Operations, []journal.Operation{original}) {
		t.Fatal("unlock changed ciphertext, keys, imported policy or original UNKNOWN operation", err)
	}
	summary := fresh.nearTokenApproval(plan)
	if !strings.Contains(summary, "Whole-token amount: 1.234567 USDT") || !strings.Contains(summary, near.USDTCodeHash) || strings.Contains(summary, "OLD_METADATA") || strings.Contains(summary, historical.CodeHash) {
		t.Fatal("old watch metadata overrode the current default approval", summary)
	}
	if fresh.ImportNEP141Token(account.ID, historical) == nil || fresh.Prepare(nearTokenSignerPlan(account, token, true)) == nil {
		t.Fatal("promotion allowed a duplicate import or released UNKNOWN reservation")
	}
	if _, err := fresh.Sign(plan.ID); err == nil || !reflect.DeepEqual(fresh.data.Operations[0], original) {
		t.Fatal("UNKNOWN operation was changed or reauthorized")
	}
	restored, restoreUI, _ := newEngine(t, []model.Adapter{near.New()})
	createImported(t, restored, restoreUI, "mainnet")
	if !reflect.DeepEqual(restored.Snapshot().Accounts, before) || len(restored.NEP141TokenPolicies()) != 0 {
		t.Fatal("phrase recovery changed accounts or restored local metadata")
	}
	adapter, err := restored.adapter(account.Network)
	if err != nil || adapter.ValidatePlan(nearTokenSignerPlan(account, token, false)) != nil {
		t.Fatal("phrase recovery failed to restore default USDT authority", err)
	}
}

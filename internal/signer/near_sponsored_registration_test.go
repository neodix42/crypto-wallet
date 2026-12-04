package signer

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/chains/near"
	"localwallet/internal/model"
)

func sponsoredNEARPlan(account model.Account, policy model.NEP141Token) model.Plan {
	plan := nearTokenSignerPlan(account, policy, false)
	var payload near.Payload
	_ = json.Unmarshal(plan.Payload, &payload)
	payload.Token.RegistrationDeposit = "1250000000000000000000"
	payload.Gas = "60000000000000"
	plan.Payload, _ = json.Marshal(payload)
	plan.MaxFee = "120000000000000000000000"
	return plan
}

func TestNEARUSDTSponsoredRecipientRegistrationRequiresExactApprovalAndKeepsOriginalBytes(t *testing.T) {
	for _, mode := range []string{"approve", "cancel", "password", "changed-deposit"} {
		t.Run(mode, func(t *testing.T) {
			e, ui, _ := newEngine(t, []model.Adapter{near.New()})
			createImported(t, e, ui, "mainnet")
			account, policy := findAccount(t, e, "near-mainnet"), defaultNEARUSDT(t)
			plan := sponsoredNEARPlan(account, policy)
			if err := e.Prepare(plan); err != nil {
				t.Fatal(err)
			}
			ui.approve = mode != "cancel"
			password := syntheticPassword
			if mode == "password" {
				password = "wrong-public-password"
			}
			if mode != "cancel" {
				ui.inputs = append(ui.inputs, input(password))
			}
			if mode == "changed-deposit" {
				e.UI = &tokenLifecycleUI{testUI: ui, inputHook: func() {
					var changed near.Payload
					_ = json.Unmarshal(e.data.Operations[0].Plan.Payload, &changed)
					changed.Token.RegistrationDeposit = "1250000000000000000001"
					e.data.Operations[0].Plan.Payload, _ = json.Marshal(changed)
				}}
			}
			signed, err := e.Sign(plan.ID)
			if mode != "approve" {
				if err == nil || len(signed.Bytes) != 0 {
					t.Fatal("unapproved sponsored deposit obtained a signature")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			assertExactNEARTokenSignature(t, plan, signed, policy)
			summary := ui.summaries[len(ui.summaries)-1]
			for _, detail := range []string{plan.Recipient, policy.Asset.Contract, "storage_deposit", "registration_only", "0.00125", "1250000000000000000000", "ft_transfer", "1.234567 USDT"} {
				if !strings.Contains(summary, detail) {
					t.Fatal("approval omitted sponsored transfer effect", detail, summary)
				}
			}
			if err := e.Update(plan.ID, "SUBMITTING", nil); err != nil {
				t.Fatal(err)
			}
			if err := e.Update(plan.ID, "UNKNOWN", &model.Receipt{Identity: signed.Identity, State: "UNKNOWN"}); err != nil {
				t.Fatal(err)
			}
			e.Lock()
			ui.inputs = append(ui.inputs, input(syntheticPassword))
			if err := e.Unlock(); err != nil {
				t.Fatal(err)
			}
			original, err := e.Operation(plan.ID)
			if err != nil || original.State != "UNKNOWN" || original.Signed == nil || !bytes.Equal(original.Signed.Bytes, signed.Bytes) || original.Signed.Identity != signed.Identity {
				t.Fatal("sponsored original lost identity or signed bytes", err)
			}
			if _, err := e.Sign(plan.ID); err == nil {
				t.Fatal("sponsored original was signed twice")
			}
			other := sponsoredNEARPlan(account, policy)
			other.ID = "forbidden-sponsored-replacement"
			if e.Prepare(other) == nil {
				t.Fatal("sponsored UNKNOWN original released its reservation")
			}
		})
	}
}

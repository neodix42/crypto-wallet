package nativewallet

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"localwallet/internal/chains/near"
	"localwallet/internal/model"
)

func TestPreparedStakingDisplaysExactArgumentsWithoutSerializedJSON(t *testing.T) {
	for _, method := range []string{"deposit_and_stake", "unstake", "unstake_all", "withdraw_all"} {
		a, _, _ := fixture(t)
		account := nearAccount(t, a)
		plan := stakingPlan(account, a.stakingPool(account), method)
		before := bytes.Clone(plan.Payload)
		a.stakingPending = map[string]model.Plan{account.ID: plan}
		nodes := a.stakingNodes(account)
		text := viewText(nodes)
		for _, required := range []string{"Exact contract: " + plan.Recipient, "Method: " + method, "Gas: " + near.StakingGas + " gas units", "Estimated fee reserve:"} {
			if !strings.Contains(text, required) {
				t.Fatal("prepared staking lost original exact details", required)
			}
		}
		if strings.Contains(text, `{"amount"`) || strings.Contains(text, "Arguments: {}") || !bytes.Equal(plan.Payload, before) {
			t.Fatal("prepared staking dumped or changed wire arguments", text)
		}
		if method == "unstake" && !strings.Contains(text, "Argument amount: "+plan.Amount+" yoctoNEAR") {
			t.Fatal("exact unstake amount omitted", text)
		}
		if _, ok := findNode(nodes, "stakingSend/"+account.ID); !ok {
			t.Fatal("known original staking plan lost its review action")
		}
	}
}

func TestPreparedStakingRejectsUnknownArgumentsWithoutOfferingApproval(t *testing.T) {
	a, _, _ := fixture(t)
	account := nearAccount(t, a)
	plan := stakingPlan(account, a.stakingPool(account), "unstake")
	var payload near.Payload
	_ = json.Unmarshal(plan.Payload, &payload)
	payload.Staking.Args = `{"amount":"1","unknown":"PRIVATE-canary"}`
	plan.Payload, _ = json.Marshal(payload)
	a.stakingPending = map[string]model.Plan{account.ID: plan}
	nodes := a.stakingNodes(account)
	text := viewText(nodes)
	if !strings.Contains(text, "Invalid staking effects") || strings.Contains(text, "PRIVATE-canary") {
		t.Fatal("unknown arguments were displayed as a known operation", text)
	}
	if _, ok := findNode(nodes, "stakingSend/"+account.ID); ok {
		t.Fatal("unknown staking arguments exposed review/approval")
	}
	if _, ok := findNode(nodes, "cancelPrepared/"+plan.ID); !ok {
		t.Fatal("unknown unsigned operation lost exact original cancellation")
	}
}

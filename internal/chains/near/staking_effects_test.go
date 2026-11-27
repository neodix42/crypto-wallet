package near

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestStakingEffectsUseExactReadableArgumentsAndPreservePlanBytes(t *testing.T) {
	for _, method := range []string{"deposit_and_stake", "unstake", "unstake_all", "withdraw_all"} {
		plan := stakingFixture(t, method)
		before := bytes.Clone(plan.Payload)
		text, ok := StakingEffects(plan)
		if !ok || !bytes.Equal(before, plan.Payload) || !strings.Contains(text, plan.Recipient) || !strings.Contains(text, "Method: "+method) || !strings.Contains(text, StakingGas) || strings.Contains(text, `{"`) || strings.Contains(text, "Arguments: {}") {
			t.Fatal("staking description omitted exact fields, dumped JSON or changed plan", method, text)
		}
		if method == "unstake" {
			if !strings.Contains(text, "Argument amount: "+plan.Amount+" yoctoNEAR") {
				t.Fatal("unstake lost exact atomic argument", text)
			}
		} else if !strings.Contains(text, "Arguments: none") {
			t.Fatal("empty wire arguments were not described", text)
		}
	}
}

func TestStakingArgumentDetailsRejectUnknownOrChangedWireArguments(t *testing.T) {
	for _, call := range []StakingCall{{Method: "unknown", Args: "{}"}, {Method: "deposit_and_stake", Args: `{"amount":"1"}`}, {Method: "unstake", Args: `{"amount":"1","extra":true}`}, {Method: "unstake", Args: `{"amount":"1","amount":"2"}`}, {Method: "unstake", Args: `{"amount":"01"}`}, {Method: "unstake", Args: `{"amount":"0"}`}} {
		if text, ok := StakingArgumentDetails(call); ok || text != "" {
			t.Fatal("unknown wire arguments acquired a readable approval", call.Method, text)
		}
	}
	plan := stakingFixture(t, "unstake")
	var payload Payload
	_ = json.Unmarshal(plan.Payload, &payload)
	payload.Staking.Args = `{"amount":"1"}`
	plan.Payload, _ = json.Marshal(payload)
	if _, ok := StakingEffects(plan); ok {
		t.Fatal("changed wire amount survived complete plan validation")
	}
}

func TestTokenEffectsUseExactTypedArgumentsWithoutChangingWirePayload(t *testing.T) {
	for _, registration := range []bool{false, true} {
		_, plan := tokenPlan(t, registration)
		before := bytes.Clone(plan.Payload)
		text, ok := TokenEffects(plan)
		if !ok || !bytes.Equal(before, plan.Payload) || strings.Contains(text, `{"`) {
			t.Fatal("token effects dumped or changed wire arguments", text)
		}
		if registration {
			if !strings.Contains(text, "Registration account argument: "+plan.Account.Address) || !strings.Contains(text, "Registration only: true") {
				t.Fatal("registration arguments were not exact", text)
			}
		} else if !strings.Contains(text, "Recipient argument: "+plan.Recipient) || !strings.Contains(text, "Amount argument: "+plan.Amount+" atomic token units") {
			t.Fatal("token transfer arguments were not exact", text)
		}
	}
}

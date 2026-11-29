package walletcore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"localwallet/internal/vault"
)

func TestAutomaticBalanceComparisonsUseExactSeparateCustodyDeltas(t *testing.T) {
	for _, test := range []struct {
		stage                                   int
		beforeF, beforeU, afterF, afterU, value string
	}{
		{1, "1535.606", "0", "2535.606", "0", "1000"},
		{2, "2535.606", "0", "1535.606", "1000", "1000"},
		{4, "0", "199.8", "199.8", "0", "199.8"},
		{5, "199.8", "0", "0", "0", "199.8"},
	} {
		check := vault.AutomaticBalanceCheck{Stage: test.stage, BeforeFunding: test.beforeF, BeforeUnified: test.beforeU, AfterFunding: test.afterF, AfterUnified: test.afterU}
		if !automaticBalanceDeltaMatches(check, test.value) {
			t.Fatal("exact original movement was not corroborated", test)
		}
		check.AfterFunding = "999999"
		if automaticBalanceDeltaMatches(check, test.value) {
			t.Fatal("unrelated balance change was attributed to original movement", test)
		}
		check.AfterFunding = ""
		if automaticBalanceDeltaMatches(check, test.value) {
			t.Fatal("unavailable balance was treated as a verified zero", test)
		}
	}
}

func TestAutomaticBalanceReadFailureRemainsUnavailableAndStablePollingDoesNotRewrite(t *testing.T) {
	c, api, _, path := automaticCoordinator(t)
	quote := automaticQuote(t, c)
	automaticCall(t, c, "exchangeAutomaticSwapExecute", quote.ID)
	flow := c.automaticSwap
	baseline, found := automaticBalanceForStage(flow, 1)
	if !found || baseline.State != "BEFORE" {
		t.Fatal("pre-send baseline absent")
	}
	count := func() int { return len(readPublicState(t, path)["automaticBalanceChecks"].([]any)) }
	initial := count()
	const privateCanary = "PRIVATE_PROVIDER_BALANCE_RESPONSE_18429"
	api.fail["balance"] = errors.New(privateCanary)
	if err := c.observeAutomaticBalanceAfterAt(context.Background(), c.epoch, api, flow, 1, "200", false); err != nil {
		t.Fatal(err)
	}
	check, _ := automaticBalanceForStage(flow, 1)
	if check.State != "UNAVAILABLE" || check.AfterFunding != "" || check.AfterUnified != "" || check.BeforeFunding != baseline.BeforeFunding || check.BeforeUnified != baseline.BeforeUnified {
		t.Fatal("failed read lost its baseline or fabricated zero", check)
	}
	if count() != initial+1 {
		t.Fatal("changed observation was not persisted once")
	}
	if err := c.observeAutomaticBalanceAfterAt(context.Background(), c.epoch, api, flow, 1, "200", false); err != nil {
		t.Fatal(err)
	}
	if count() != initial+1 {
		t.Fatal("identical polling added another encrypted write")
	}
	encoded, _ := json.Marshal(flow.view)
	if strings.Contains(string(encoded), privateCanary) {
		t.Fatal("raw provider failure escaped into public telemetry")
	}
	delete(api.fail, "balance")
	api.balances["FUND:USDT"] = "1200"
	if err := c.observeAutomaticBalanceAfterAt(context.Background(), c.epoch, api, flow, 1, "200", false); err != nil {
		t.Fatal(err)
	}
	check, _ = automaticBalanceForStage(flow, 1)
	if check.State != "WAITING" || flow.view.Stage != 1 || flow.view.Progress != 0 || flow.inputBudget != "" || api.posts != 0 {
		t.Fatal("recovered matching balance authorized unverified credit or changed original budget", check, flow.view)
	}
}

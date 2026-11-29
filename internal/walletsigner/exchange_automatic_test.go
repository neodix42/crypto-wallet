package walletsigner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/evm"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/signer"
	"localwallet/internal/vault"
)

func TestAutomaticSwapPrivateDispatchKeepsSingleConsentAndRejectsPublicSkipFlags(t *testing.T) {
	e, ui := dispatchEngine(t, "mainnet", true)
	ui.inputs = append(ui.inputs, publicInput(publicPassword))
	if err := e.Unlock(); err != nil {
		t.Fatal(err)
	}
	ui.inputs = append(ui.inputs, publicInput("PUBLIC_TEST_ONLY_APIKEY_92731", "PUBLIC_TEST_ONLY_SECRET_912735"))
	if _, err := handle(e, request("exchangeConnect", map[string]string{"endpoint": "https://api.bybit.com"}), "mainnet"); err != nil {
		t.Fatal(err)
	}
	var account model.Account
	for _, candidate := range e.Snapshot().Accounts {
		if candidate.Network == "ethereum-mainnet" {
			account = candidate
		}
	}
	plan := publicPlan(account)
	plan.Payload = []byte(strings.Replace(string(plan.Payload), `"chainId":"11155111"`, `"chainId":"1"`, 1))
	plan.ID = ""
	plan.ID = "evm:" + journal.Digest(plan)
	if _, err := handle(e, request("prepareBybitDeposit", plan), "mainnet"); err != nil {
		t.Fatal(err)
	}
	confirms, inputs := ui.confirmCalls, ui.inputCalls
	policy := signer.AutomaticSwapPolicy{DepositID: plan.ID, TargetAccountID: account.ID, TargetAssetID: evm.USDTAsset, Symbol: "ETHUSDT", Side: "Sell", Slippage: "0.5", MaxWithdrawalFee: "0.1", MinimumReceive: "1"}
	raw, err := handle(e, request("exchangeAutomaticBegin", policy), "mainnet")
	var grant signer.AutomaticSwapGrant
	if err != nil || json.Unmarshal(raw, &grant) != nil || grant.ID == "" || ui.confirmCalls != confirms+1 {
		t.Fatal("private automatic workflow did not obtain exact single consent", err)
	}
	if _, err = handle(e, request("exchangeAutomaticBalanceCheck", map[string]any{"workflowId": grant.ID, "check": vault.AutomaticBalanceCheck{Stage: 1, OperationID: plan.ID, Coin: "ETH", BeforeFunding: "0", BeforeUnified: "0", State: "BEFORE", ObservedAt: time.Now().Unix()}}), "mainnet"); err != nil {
		t.Fatal("private pre-send balance persistence failed", err)
	}
	for _, body := range []json.RawMessage{
		json.RawMessage(`{"id":"` + plan.ID + `","workflowId":"` + grant.ID + `","skipPassword":true}`),
		json.RawMessage(`{"id":"` + plan.ID + `","workflowId":"wrong"}`),
		json.RawMessage(`{"id":"` + plan.ID + `","workflowId":null}`),
	} {
		message := request("signAutomaticDeposit", struct{}{})
		message.Body = body
		if out, err := handle(e, message, "mainnet"); err == nil || len(out) != 0 {
			t.Fatal("malformed or foreign automatic capability acquired signing authority")
		}
	}
	raw, err = handle(e, request("signAutomaticDeposit", map[string]string{"workflowId": grant.ID, "id": plan.ID}), "mainnet")
	var signed model.Signed
	if err != nil || json.Unmarshal(raw, &signed) != nil || signed.Identity == "" || ui.confirmCalls != confirms+1 || ui.inputCalls != inputs {
		t.Fatal("approved private automatic deposit prompted again or failed signing", err)
	}
	if out, err := handle(e, request("signAutomaticDeposit", map[string]string{"workflowId": grant.ID, "id": plan.ID}), "mainnet"); err == nil || len(out) != 0 {
		t.Fatal("private automatic deposit signing replayed")
	}
	for _, method := range []string{"exchangeAutomaticPrepare", "exchangeAutomaticAuthorize", "exchangeAutomaticAdvance", "exchangeAutomaticCancel"} {
		if _, err := handle(e, request(method, map[string]any{"workflowId": "wrong", "skipConfirmation": true}), "mainnet"); err == nil {
			t.Fatal("generic confirmation bypass was accepted", method)
		}
	}
	raw, err = handle(e, request("exchangeAutomaticSaved", struct{}{}), "mainnet")
	var saved []vault.AutomaticSwapRecord
	if err != nil || json.Unmarshal(raw, &saved) != nil || len(saved) != 1 || saved[0].ID != grant.ID || saved[0].StageIDs[0] != plan.ID {
		t.Fatal("private read lost the encrypted workflow checkpoint", err)
	}
	if _, err = handle(e, request("exchangeAutomaticCancel", map[string]string{"workflowId": grant.ID}), "mainnet"); err != nil {
		t.Fatal(err)
	}
	confirms = ui.confirmCalls
	raw, err = handle(e, request("exchangeAutomaticResume", map[string]string{"id": grant.ID}), "mainnet")
	if err != nil || json.Unmarshal(raw, &grant) != nil || ui.confirmCalls != confirms+1 {
		t.Fatal("private resume omitted fresh exact consent", err)
	}
	if _, err = handle(e, request("signAutomaticDeposit", map[string]string{"workflowId": grant.ID, "id": plan.ID}), "mainnet"); err == nil {
		t.Fatal("private resume reopened deposit signing")
	}
	for _, method := range []string{"exchangeAutomaticSaved", "exchangeAutomaticResume", "exchangeAutomaticRecover", "exchangeAutomaticBalanceCheck"} {
		if _, err = handle(e, request(method, map[string]any{"id": grant.ID, "skipConfirmation": true}), "mainnet"); err == nil {
			t.Fatal("recovery accepted caller-supplied approval authority", method)
		}
	}
}

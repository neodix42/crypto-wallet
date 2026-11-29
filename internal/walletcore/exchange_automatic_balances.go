package walletcore

import (
	"context"
	"math/big"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/vault"
)

func automaticBalanceStage(stage int) bool {
	return stage == 1 || stage == 2 || stage == 4 || stage == 5
}

func automaticBalanceForStage(flow *automaticSwapFlow, stage int) (vault.AutomaticBalanceCheck, bool) {
	for _, check := range flow.view.BalanceChecks {
		if check.Stage == stage {
			return check, true
		}
	}
	return vault.AutomaticBalanceCheck{}, false
}

func (c *core) storeAutomaticBalanceCheckAt(epoch uint64, flow *automaticSwapFlow, check vault.AutomaticBalanceCheck) error {
	if !c.automaticSwapCurrent(epoch, flow) {
		return ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	if previous, found := automaticBalanceForStage(flow, check.Stage); found {
		comparison := check
		comparison.ObservedAt = previous.ObservedAt
		if comparison == previous {
			return nil
		}
	}
	if err := c.childCallAt(epoch, "exchangeAutomaticBalanceCheck", struct {
		WorkflowID string                      `json:"workflowId"`
		Check      vault.AutomaticBalanceCheck `json:"check"`
	}{flow.workflowID, check}, nil); err != nil {
		return err
	}
	for index, previous := range flow.view.BalanceChecks {
		if previous.Stage == check.Stage {
			flow.view.BalanceChecks[index] = check
			return nil
		}
	}
	flow.view.BalanceChecks = append(flow.view.BalanceChecks, check)
	return nil
}

func (c *core) captureAutomaticBalanceBeforeAt(ctx context.Context, epoch uint64, client exchangeAPI, flow *automaticSwapFlow, stage int) error {
	if !automaticBalanceStage(stage) {
		return nil
	}
	if _, found := automaticBalanceForStage(flow, stage); found {
		return nil
	}
	coin := flow.source.Symbol
	if stage >= 4 {
		coin = flow.target.Symbol
	}
	check := vault.AutomaticBalanceCheck{Stage: stage, OperationID: flow.view.Steps[stage-1].OperationID, Coin: coin, State: "BEFORE", ObservedAt: time.Now().Unix(), Message: "Saved safe available balances before this original operation. Balances corroborate its result; original confirmation is still required."}
	balances, err := exchangeOwnTransferBalances(ctx, client, coin)
	if err == nil {
		check.BeforeFunding, check.BeforeUnified = exchangeAvailable(balances, "FUND", coin), exchangeAvailable(balances, "UNIFIED", coin)
	}
	if err != nil || check.BeforeFunding == "" || check.BeforeUnified == "" {
		check.BeforeFunding, check.BeforeUnified = "", ""
		check.State, check.Message = "UNAVAILABLE", "Pre-operation safe balances were unavailable. No zero balance or operation completion is inferred."
	}
	return c.storeAutomaticBalanceCheckAt(epoch, flow, check)
}

func automaticBalanceDeltaMatches(check vault.AutomaticBalanceCheck, value string) bool {
	beforeF, e1 := exchangeAtomic(check.BeforeFunding)
	beforeU, e2 := exchangeAtomic(check.BeforeUnified)
	afterF, e3 := exchangeAtomic(check.AfterFunding)
	afterU, e4 := exchangeAtomic(check.AfterUnified)
	expected, e5 := exchangeAtomic(value)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil {
		return false
	}
	funding := new(big.Int).Sub(afterF, beforeF)
	unified := new(big.Int).Sub(afterU, beforeU)
	wantF, wantU := new(big.Int), new(big.Int)
	switch check.Stage {
	case 1:
		wantF.Set(expected)
	case 2:
		wantF.Neg(expected)
		wantU.Set(expected)
	case 4:
		wantF.Set(expected)
		wantU.Neg(expected)
	case 5:
		wantF.Neg(expected)
	default:
		return false
	}
	return funding.Cmp(wantF) == 0 && unified.Cmp(wantU) == 0
}

func (c *core) observeAutomaticBalanceAfterAt(ctx context.Context, epoch uint64, client exchangeAPI, flow *automaticSwapFlow, stage int, value string, originalConfirmed bool) error {
	if !automaticBalanceStage(stage) {
		return nil
	}
	check, found := automaticBalanceForStage(flow, stage)
	if !found {
		check = vault.AutomaticBalanceCheck{Stage: stage, Coin: flow.source.Symbol}
		if stage >= 4 {
			check.Coin = flow.target.Symbol
		}
	}
	check.OperationID = flow.view.Steps[stage-1].OperationID
	check.ObservedAt = time.Now().Unix()
	check.AfterFunding, check.AfterUnified = "", ""
	balances, err := exchangeOwnTransferBalances(ctx, client, check.Coin)
	if err == nil {
		check.AfterFunding, check.AfterUnified = exchangeAvailable(balances, "FUND", check.Coin), exchangeAvailable(balances, "UNIFIED", check.Coin)
	}
	switch {
	case err != nil || check.AfterFunding == "" || check.AfterUnified == "":
		check.AfterFunding, check.AfterUnified = "", ""
		check.State, check.Message = "UNAVAILABLE", "Latest safe balances are unavailable. Original operation evidence and its funds budget remain unchanged."
	case check.BeforeFunding == "" || check.BeforeUnified == "":
		check.State, check.Message = "UNAVAILABLE", "No saved pre-operation balances are available for comparison. The latest balances do not prove this original operation."
	case automaticBalanceDeltaMatches(check, value):
		if originalConfirmed {
			check.State, check.Message = "MATCHED", "The observed balance changes match the original operation's exact amount. Its independently checked original result supplies completion."
		} else {
			check.State, check.Message = "WAITING", "The balance change matches the expected amount. Waiting for the original transaction and exact exchange credit; this balance change cannot authorize the next stage."
		}
	default:
		check.State, check.Message = "MISMATCH", "The balance changes do not isolate this operation's amount. Provider lag, holds or other activity make this comparison inconclusive; original operation evidence remains required."
	}
	return c.storeAutomaticBalanceCheckAt(epoch, flow, check)
}

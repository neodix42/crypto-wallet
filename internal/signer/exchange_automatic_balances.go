package signer

import (
	"time"

	"localwallet/internal/vault"
)

// Balance telemetry never advances a stage, changes a workflow budget or
// supplies authority for a payment. Original credit/receipt checks remain required.
func (e *Engine) RecordAutomaticBalanceCheck(workflowID string, check vault.AutomaticBalanceCheck) error {
	c := e.automaticSwap
	if !e.automaticSwapCurrent(c) || c.record == nil || c.id != workflowID || check.Stage != c.nextStage || !vault.ValidAutomaticBalanceCheck(check) {
		return ErrDenied
	}
	coin := c.sourceCoin
	if check.Stage >= 4 {
		coin = c.targetCoin
	}
	if check.Coin != coin || check.ObservedAt > time.Now().Add(time.Minute).Unix() || check.ObservedAt < time.Now().Add(-15*time.Minute).Unix() {
		return ErrDenied
	}
	wantID := c.pendingID
	if wantID == "" {
		wantID = c.preparedID
	}
	if check.Stage == 1 {
		wantID = c.policy.DepositID
	}
	if check.OperationID != wantID {
		return ErrDenied
	}
	index := -1
	for i, old := range c.record.BalanceChecks {
		if old.Stage == check.Stage {
			index = i
			break
		}
	}
	if index >= 0 {
		old := c.record.BalanceChecks[index]
		if check.ObservedAt < old.ObservedAt || old.State != "BEFORE" && old.State != "UNAVAILABLE" && check.State == "BEFORE" {
			return ErrDenied
		}
		if old.BeforeFunding != "" || old.BeforeUnified != "" {
			if check.BeforeFunding == "" {
				check.BeforeFunding = old.BeforeFunding
			}
			if check.BeforeUnified == "" {
				check.BeforeUnified = old.BeforeUnified
			}
			if check.BeforeFunding != old.BeforeFunding || check.BeforeUnified != old.BeforeUnified {
				return ErrDenied
			}
		} else if c.pendingStage != 0 || c.preparedStage != 0 {
			if check.BeforeFunding != "" || check.BeforeUnified != "" {
				return ErrDenied
			}
		}
		comparison := check
		comparison.ObservedAt = old.ObservedAt
		if comparison == old {
			return nil
		}
		c.record.BalanceChecks[index] = check
	} else {
		if (check.State == "BEFORE" || check.BeforeFunding != "" || check.BeforeUnified != "") && (c.pendingStage != 0 || c.preparedStage != 0) {
			return ErrDenied
		}
		if len(c.record.BalanceChecks) >= 4 {
			return ErrDenied
		}
		c.record.BalanceChecks = append(c.record.BalanceChecks, check)
	}
	if err := e.persist(); err != nil {
		return err
	}
	// Only this exact still-unsigned private deposit is refreshed after storing
	// its pre-send observation; no other preparation or expired grant changes.
	if check.Stage == 1 && c.pendingStage == 0 {
		if deposit := e.bybitDepositPreparations[c.policy.DepositID]; deposit != nil && deposit.owner == e.data && deposit.exchange == c.exchange && deposit.digest == c.depositDigest && deposit.credential == c.credential && deposit.endpoint == c.endpoint {
			deposit.generation = e.data.Generation
		}
	}
	return nil
}

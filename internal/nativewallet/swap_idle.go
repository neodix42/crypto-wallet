package nativewallet

import (
	"strings"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/journal"
)

func (a *App) setSwapIdleHold(key string, held bool) {
	if held {
		if strings.HasPrefix(key, "intents/") {
			for prior := range a.swapIdleHolds {
				if strings.HasPrefix(prior, "intents/") && prior != key {
					delete(a.swapIdleHolds, prior)
				}
			}
		}
		if a.swapIdleHolds == nil {
			a.swapIdleHolds = map[string]bool{}
		}
		a.swapIdleHolds[key] = true
		a.swapIdlePaused = true
	} else {
		delete(a.swapIdleHolds, key)
	}
}
func nativeIntentsIdleActive(flow intentsFlow) bool {
	if flow.ID == "" || flow.DepositOperationID == "" || flow.State == "PREVIEW" || flow.SourceState == "PREPARED" || flow.SourceState == "AWAITING_CONFIRMATION" {
		return false
	}
	return !(intentsTerminal(flow.State) && journal.Terminal(flow.SourceState))
}
func (a *App) trackIntentsIdle(r *intentsUI, flow intentsFlow) {
	a.setSwapIdleHold("intents/"+flow.ID, r.trackingStopped != flow.ID && nativeIntentsIdleActive(flow))
}
func (a *App) selectIntentsIdle(r *intentsUI, flow intentsFlow) {
	if !a.validIntentsFlow(flow) {
		return
	}
	for key := range a.swapIdleHolds {
		if strings.HasPrefix(key, "intents/") {
			delete(a.swapIdleHolds, key)
		}
	}
	a.trackIntentsIdle(r, flow)
}
func (a *App) trackAutomaticIdle(r *bybitAutomaticSwapUI) {
	if r == nil || r.result == nil {
		return
	}
	held := !r.idleStopped && (r.starting || r.uncertain || r.result.State == "RUNNING" || r.result.State == "WAITING")
	if r.result.WithdrawalState == "FAILED" || r.result.WithdrawalState == "UNACKNOWLEDGED" || r.result.WithdrawalState == "UNSIGNED" {
		held = !r.idleStopped && r.starting
	} else if !r.idleStopped && r.result.State != "CANCELLED" && r.result.WithdrawalState == "PENDING" {
		held = true
	}
	a.setSwapIdleHold("bybit/"+r.result.ID, held)
}
func (a *App) pauseSwapIdle(now time.Time) bool {
	held := len(a.swapIdleHolds) > 0 || a.autoSwap != nil && a.autoSwap.starting && !a.autoSwap.idleStopped || a.intents != nil && (a.intents.reviewing || a.intents.idleUncertain)
	if held {
		a.swapIdlePaused = true
		return true
	}
	if a.swapIdlePaused {
		a.swapIdlePaused = false
		a.lastActivity = now
		return true
	}
	return false
}
func (a *App) stopIntentsTracking(after ...func()) {
	r := a.intentsData()
	if r.result == nil || !a.validIntentsFlow(*r.result) || !nativeIntentsIdleActive(*r.result) || r.trackingStopped == r.result.ID {
		return
	}
	id := r.result.ID
	a.stopIntentsReads()
	a.workWithFeedback("Stopping read-only swap tracking…", func(g uint64) (func(), error) {
		var response struct {
			ID      string `json:"id"`
			Stopped bool   `json:"stopped"`
		}
		err := a.callAt(g, "intentsStopTracking", map[string]string{"id": id}, &response)
		if err == nil && (response.ID != id || !response.Stopped) {
			err = ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		return func() {
			if a.intents != r || r.result == nil || r.result.ID != id {
				return
			}
			if err != nil {
				r.reason = "Read-only tracking remains active because its stop could not be confirmed. " + safeError(err)
				return
			}
			r.trackingStopped = id
			r.idleUncertain = false
			a.setSwapIdleHold("intents/"+id, false)
			r.reason = "Read-only tracking is paused. The original payment is unchanged and may still complete. Check status to resume tracking; ordinary inactivity locking now resumes."
			if len(after) > 0 && after[0] != nil {
				after[0]()
			}
		}, nil
	}, nil)
}

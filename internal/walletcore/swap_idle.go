package walletcore

import (
	"encoding/json"
	"strings"
	"time"

	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/strictjson"
)

// Runtime observation state only: no spending authority, persistence or public
// keep-unlocked flag. Only validated workflow operations can establish a hold.
func (c *core) setSwapIdleHold(epoch uint64, key string, hold bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch {
		return
	}
	if hold {
		if strings.HasPrefix(key, "intents/") {
			for prior := range c.swapIdleHolds {
				if strings.HasPrefix(prior, "intents/") && prior != key {
					delete(c.swapIdleHolds, prior)
				}
			}
		}
		if c.swapIdleHolds == nil {
			c.swapIdleHolds = map[string]bool{}
		}
		c.swapIdleHolds[key] = true
		c.swapIdlePaused = true
	} else {
		delete(c.swapIdleHolds, key)
	}
}
func (c *core) beginSwapIdleRequest(epoch uint64) func() {
	c.mu.Lock()
	if c.active && c.epoch == epoch {
		c.swapIdleRequests++
		c.swapIdlePaused = true
	}
	c.mu.Unlock()
	return func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.epoch == epoch && c.swapIdleRequests > 0 {
			c.swapIdleRequests--
		}
	}
}
func (c *core) swapIdleHeldLocked() bool {
	return c.swapIdleRequests > 0 || len(c.swapIdleHolds) > 0 || c.automaticSwap != nil && c.automaticSwap.epoch == c.epoch && c.automaticSwap.active.Load() && !c.automaticSwap.cancelled.Load()
}
func (c *core) bybitIdleHeldLocked() bool {
	for key, held := range c.swapIdleHolds {
		if held && strings.HasPrefix(key, "bybit/") {
			return true
		}
	}
	return false
}
func intentsIdleActive(view intentsFlow) bool {
	if view.ID == "" || view.DepositOperationID == "" || view.State == "PREVIEW" || view.SourceState == "PREPARED" || view.SourceState == "AWAITING_CONFIRMATION" {
		return false
	}
	return !((view.State == "CONFIRMED" || view.State == "REFUNDED" || view.State == "FAILED") && journal.Terminal(view.SourceState))
}
func (c *core) selectIntentsIdle(epoch uint64, view intentsFlow) {
	if len(view.ID) != 32 || !lowerHex(view.ID) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch {
		return
	}
	c.swapIdleIntents = view.ID
	for key := range c.swapIdleHolds {
		if strings.HasPrefix(key, "intents/") {
			delete(c.swapIdleHolds, key)
		}
	}
	if intentsIdleActive(view) {
		if c.swapIdleHolds == nil {
			c.swapIdleHolds = map[string]bool{}
		}
		c.swapIdleHolds["intents/"+view.ID] = true
		c.swapIdlePaused = true
	}
}
func (c *core) updateIntentsIdle(epoch uint64, view intentsFlow) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch || c.swapIdleIntents == "" || c.swapIdleIntents != view.ID {
		return
	}
	if intentsIdleActive(view) {
		if c.swapIdleHolds == nil {
			c.swapIdleHolds = map[string]bool{}
		}
		c.swapIdleHolds["intents/"+view.ID] = true
		c.swapIdlePaused = true
	} else {
		delete(c.swapIdleHolds, "intents/"+view.ID)
	}
}
func (c *core) observeSwapIdleResult(epoch uint64, method string, out any) {
	switch view := out.(type) {
	case intentsFlow:
		if method == "intentsReview" || method == "intentsStatus" {
			c.updateIntentsIdle(epoch, view)
		}
	case automaticSwapView:
		if strings.HasPrefix(method, "exchangeAutomaticSwap") {
			c.setSwapIdleHold(epoch, "bybit/"+view.ID, automaticSwapIdleActive(view))
		}
	}
}
func automaticSwapIdleActive(view automaticSwapView) bool {
	if view.WithdrawalState == "FAILED" || view.WithdrawalState == "UNACKNOWLEDGED" || view.WithdrawalState == "UNSIGNED" {
		return false
	}
	return view.State == "RUNNING" || view.State == "WAITING" || view.State != "CANCELLED" && view.WithdrawalState == "PENDING"
}
func (c *core) refreshIntentsIdleHold(epoch uint64, id string) {
	records, err := c.savedIntents(epoch)
	if err != nil {
		return
	}
	for _, record := range records {
		if record.Binding.ID == id {
			view, err := c.intentsView(epoch, record)
			if err == nil {
				c.updateIntentsIdle(epoch, view)
			}
			return
		}
	}
	c.updateIntentsIdle(epoch, intentsFlow{ID: id})
}

type intentsTrackingResult struct {
	ID      string `json:"id"`
	Stopped bool   `json:"stopped"`
}

func (c *core) stopIntentsTrackingAt(epoch uint64, body json.RawMessage) (intentsTrackingResult, error) {
	var request struct {
		ID strictjson.Text `json:"id"`
	}
	if strictjson.Decode(body, &request) != nil || len(request.ID) != 32 || !lowerHex(string(request.ID)) {
		return intentsTrackingResult{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	key := "intents/" + string(request.ID)
	c.mu.Lock()
	tracked := c.active && c.epoch == epoch && c.swapIdleHolds[key]
	c.mu.Unlock()
	if !tracked {
		return intentsTrackingResult{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	records, err := c.savedIntents(epoch)
	if err != nil {
		return intentsTrackingResult{}, err
	}
	for _, record := range records {
		if record.Binding.ID == string(request.ID) {
			view, err := c.intentsView(epoch, record)
			if err != nil {
				return intentsTrackingResult{}, err
			}
			if !intentsIdleActive(view) {
				return intentsTrackingResult{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
			}
			c.mu.Lock()
			defer c.mu.Unlock()
			if !c.active || c.epoch != epoch || !c.swapIdleHolds[key] {
				return intentsTrackingResult{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
			}
			delete(c.swapIdleHolds, key)
			c.swapIdleIntents = ""
			return intentsTrackingResult{ID: string(request.ID), Stopped: true}, nil
		}
	}
	return intentsTrackingResult{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
}

// Caller holds mu. Resume ordinary inactivity from a fresh full interval when
// the last active workflow finishes/stops; polling never impersonates input.
func (c *core) pauseSwapIdleLocked(now time.Time) bool {
	if c.swapIdleHeldLocked() {
		c.swapIdlePaused = true
		return true
	}
	if c.swapIdlePaused {
		c.swapIdlePaused = false
		c.last = now
		return true
	}
	return false
}

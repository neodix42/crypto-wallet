package bybit

import (
	"context"
	"strconv"
	"time"
)

const (
	maxClockAdjustmentMS int64 = 30_000
	clockObservationTTL        = time.Minute
)

// syncServerTime uses only the selected, TLS-authenticated authority. The server
// timestamp at response receipt is deliberately not advanced by half the round
// trip: asymmetric latency must not put a request into Bybit's narrow +1000ms
// future window. A small backward bias also absorbs millisecond rounding.
func (c *Client) syncServerTime(ctx context.Context) error {
	c.clockMu.Lock()
	defer c.clockMu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	started := c.now()
	var result struct {
		Second string `json:"timeSecond"`
		Nano   string `json:"timeNano"`
	}
	if err := c.doOnce(ctx, "GET", "/v5/market/time", nil, nil, false, &result, nil); err != nil {
		return err
	}
	finished := c.now()
	seconds, secondErr := strconv.ParseInt(result.Second, 10, 64)
	nanos, nanoErr := strconv.ParseInt(result.Nano, 10, 64)
	if secondErr != nil || nanoErr != nil || seconds <= 0 || nanos <= 0 || nanos/1_000_000_000 != seconds || strconv.FormatInt(seconds, 10) != result.Second || strconv.FormatInt(nanos, 10) != result.Nano || finished.Sub(started) < 0 || finished.Sub(started) > 2*time.Second {
		return ErrInvalidResponse
	}
	offset := nanos/1_000_000 - finished.UnixMilli() - 250
	if offset < -maxClockAdjustmentMS || offset > maxClockAdjustmentMS {
		return ErrInvalidResponse
	}
	c.clockOffsetMS, c.clockAt = offset, finished
	return nil
}

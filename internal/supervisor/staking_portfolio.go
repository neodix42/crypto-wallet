package supervisor

import (
	"context"
	"errors"
)

// CallStakingPortfolioAt can preempt only this read-only pool observation.
// It cannot cancel or authorize a staking transaction or another operation.
func (c *Child) CallStakingPortfolioAt(ctx context.Context, generation uint64, body, out any) error {
	if ctx == nil || c.SelfRole != "--internal-core" {
		return errors.New("staking portfolio requires a core context")
	}
	return c.callContext(&generation, "nearStakingPortfolio", body, out, ctx)
}

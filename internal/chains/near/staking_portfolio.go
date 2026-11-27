package near

import (
	"context"
	"errors"
	"math/big"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

const StakingPortfolioPoolLimit = 32
const StakingPoolUnavailable = "STAKING_POOL_UNAVAILABLE"

// StakingPoolResult is one read-only observation, never a signing intent.
// Unstaked includes both waiting and withdrawable funds; CanWithdraw does not
// describe an additional balance. Rewards are already included in Staked.
type StakingPoolResult struct {
	Pool  string        `json:"pool"`
	State *StakingState `json:"state,omitempty"`
	Error string        `json:"error,omitempty"`
}

type StakingPortfolio struct {
	AccountID   string              `json:"accountId"`
	Address     string              `json:"address"`
	Network     string              `json:"network"`
	BlockHash   string              `json:"blockHash"`
	BlockHeight string              `json:"blockHeight"`
	Pools       []StakingPoolResult `json:"pools"`
}

func stakingPortfolioPools(network string, pools []string) ([]string, error) {
	if len(pools) == 0 || len(pools) > StakingPortfolioPoolLimit {
		return nil, errInvalid
	}
	seen := map[string]bool{}
	unique := make([]string, 0, len(pools))
	for _, pool := range pools {
		if ValidateStakingPool(network, pool) != nil {
			return nil, errInvalid
		}
		if !seen[pool] {
			seen[pool] = true
			unique = append(unique, pool)
		}
	}
	return unique, nil
}

// ValidStakingPortfolio validates the complete request/result binding before
// display. Individual failures must remain explicit, not invented zero funds.
func ValidStakingPortfolio(result StakingPortfolio, account model.Account, pools []string, hash string) bool {
	unique, err := stakingPortfolioPools(account.Network, pools)
	if err != nil || !blockHash(hash) || result.AccountID != account.ID || result.Address != account.Address || result.Network != account.Network || result.BlockHash != hash || len(result.Pools) != len(unique) {
		return false
	}
	if _, err := chainutil.Uint(result.BlockHeight, 64); err != nil {
		return false
	}
	for index, pool := range unique {
		position := result.Pools[index]
		if position.Pool != pool {
			return false
		}
		if position.Error != "" {
			if position.Error != StakingPoolUnavailable || position.State != nil {
				return false
			}
			continue
		}
		state := position.State
		if state == nil || state.AccountID != account.Address || state.Validator != pool || state.BlockHash != hash || state.BlockHeight != result.BlockHeight || state.Rewards != "" {
			return false
		}
		staked, e1 := chainutil.Big(state.Staked, 128)
		unstaked, e2 := chainutil.Big(state.Unstaked, 128)
		if e1 != nil || e2 != nil || new(big.Int).Add(staked, unstaked).BitLen() > 128 {
			return false
		}
	}
	return true
}

// StakingPortfolio observes every requested pool at the exact native-balance
// block. This avoids combining liquid funds after a withdrawal with pool funds
// before it. Each pool is isolated so one unavailable contract does not erase
// another pool's successfully observed position.
func (a *Adapter) StakingPortfolio(ctx context.Context, account model.Account, pools []string, hash string) (StakingPortfolio, error) {
	var result StakingPortfolio
	unique, err := stakingPortfolioPools(account.Network, pools)
	if err != nil || !blockHash(hash) || a.account(account) != nil {
		return result, errInvalid
	}
	if err := a.identity(ctx, account.Network); err != nil {
		return result, err
	}
	block, err := a.tokenBlock(ctx, account.Network, hash)
	if err != nil {
		return result, err
	}
	result = StakingPortfolio{AccountID: account.ID, Address: account.Address, Network: account.Network, BlockHash: block.Hash, BlockHeight: block.Height, Pools: make([]StakingPoolResult, 0, len(unique))}
	for _, pool := range unique {
		if err := ctx.Err(); err != nil {
			return StakingPortfolio{}, err
		}
		state, err := a.stakingAt(ctx, account, pool, block.Hash, block.Height)
		if ctx.Err() != nil {
			return StakingPortfolio{}, ctx.Err()
		}
		position := StakingPoolResult{Pool: pool, Error: StakingPoolUnavailable}
		if err == nil {
			position.State, position.Error = &state, ""
		}
		result.Pools = append(result.Pools, position)
	}
	if !ValidStakingPortfolio(result, account, unique, hash) {
		return StakingPortfolio{}, errors.New("invalid NEAR staking portfolio observation")
	}
	return result, nil
}

package nativewallet

import (
	"context"
	"reflect"
	"strings"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/amount"
	"localwallet/internal/chains/near"
	"localwallet/internal/model"
)

const stakingPortfolioRefreshInterval = 30 * time.Second
const stakingPortfolioBalanceInterval = time.Minute

type stakingPortfolioEntry struct {
	account          model.Account
	hash             string
	pools            []string
	result           *near.StakingPortfolio
	attempted        time.Time
	queued           bool
	balanceAttempted time.Time
	balanceQueued    bool
}

type stakingPortfolioRun struct {
	id     string
	cancel context.CancelFunc
}

type stakingPortfolioCache struct {
	entries map[string]*stakingPortfolioEntry
	queue   []string
	run     *stakingPortfolioRun
}

func stakingPortfolioPools(account model.Account, selected string) []string {
	if account.Family != "near" || account.Network != "near-mainnet" || account.Hidden {
		return nil
	}
	pools := []string{astroStakersMainnet, atomicNodesMainnet}
	if selected != "" && selected != astroStakersMainnet && selected != atomicNodesMainnet && near.ValidateStakingPool(account.Network, selected) == nil {
		pools = append(pools, selected)
	}
	return pools
}

func (a *App) stakingPortfolioNativeHash(account model.Account) string {
	if a.balanceErrors[account.ID] {
		return ""
	}
	var hash string
	matches := 0
	for _, balance := range a.balances[account.ID] {
		if balance.Asset != account.Network+":native" {
			continue
		}
		matches++
		atomic, err := amount.Atomic(balance.Atomic)
		decoded := base58.Decode(balance.At)
		if !completeObservation(balance) || err != nil || atomic.BitLen() > 128 || len(decoded) != 32 || base58.Encode(decoded) != balance.At {
			return ""
		}
		hash = balance.At
	}
	if matches != 1 {
		return ""
	}
	return hash
}

// queueStakingPortfolio records an accepted native-balance attempt, including
// unavailable results. Failed accounts remain eligible for automatic retry.
func (a *App) queueStakingPortfolio(account model.Account) {
	a.syncStakingPortfolio(account, true)
}

func (a *App) syncStakingPortfolio(account model.Account, balanceObserved bool) {
	if a.closed || a.state.Locked || a.environment != "mainnet" {
		return
	}
	current, owned := a.account(account.ID)
	if !owned || !reflect.DeepEqual(current, account) {
		return
	}
	pools := stakingPortfolioPools(account, a.stakingPool(account))
	hash := a.stakingPortfolioNativeHash(account)
	if len(pools) == 0 {
		if a.stakingPortfolio != nil {
			if a.stakingPortfolio.run != nil && a.stakingPortfolio.run.id == account.ID {
				a.stopStakingPortfolio(false)
			}
			delete(a.stakingPortfolio.entries, account.ID)
		}
		return
	}
	if a.stakingPortfolio == nil {
		a.stakingPortfolio = &stakingPortfolioCache{entries: map[string]*stakingPortfolioEntry{}}
	}
	cache := a.stakingPortfolio
	entry := cache.entries[account.ID]
	if entry == nil || entry.hash != hash || !reflect.DeepEqual(entry.account, account) || !reflect.DeepEqual(entry.pools, pools) {
		queued := entry != nil && entry.queued
		var balanceAttempted time.Time
		balanceQueued := false
		if entry != nil {
			balanceAttempted, balanceQueued = entry.balanceAttempted, entry.balanceQueued
		}
		if cache.run != nil && cache.run.id == account.ID {
			a.stopStakingPortfolio(false)
		}
		account.Parameters = append([]byte(nil), account.Parameters...)
		entry = &stakingPortfolioEntry{account: account, hash: hash, pools: pools, queued: queued, balanceAttempted: balanceAttempted, balanceQueued: balanceQueued}
		cache.entries[account.ID] = entry
	}
	if balanceObserved {
		entry.balanceAttempted = time.Now()
		entry.balanceQueued = false
	}
	if hash == "" || entry.balanceQueued {
		entry.queued = false
		return
	}
	if entry.queued || cache.run != nil && cache.run.id == account.ID || !entry.attempted.IsZero() && time.Since(entry.attempted) < stakingPortfolioRefreshInterval {
		return
	}
	entry.queued = true
	cache.queue = append(cache.queue, account.ID)
}

func (a *App) stakingPortfolioBalancePending(id string) bool {
	for _, queued := range a.balanceQueue {
		if queued == id {
			return true
		}
	}
	if run := a.balanceRefresh; run != nil && !run.seen[id] {
		_, selected := run.accounts[id]
		return selected
	}
	return false
}

func (a *App) stopStakingPortfolio(requeue bool) {
	cache := a.stakingPortfolio
	if cache == nil || cache.run == nil {
		return
	}
	run := cache.run
	cache.run = nil
	run.cancel()
	a.background = false
	if entry := cache.entries[run.id]; requeue && entry != nil && !entry.queued {
		entry.attempted = time.Time{}
		entry.queued = true
		cache.queue = append([]string{run.id}, cache.queue...)
	}
}

func (a *App) clearStakingPortfolio() {
	a.stopStakingPortfolio(false)
	a.stakingPortfolio = nil
}

func (a *App) stakingPortfolioSendOpen() bool {
	return strings.HasPrefix(a.active, "wallet/") && a.sendForms[strings.TrimPrefix(a.active, "wallet/")]
}

// A periodic liquid read queued just before Send opens must not occupy its fee
// debounce interval. Preserve unrelated initial/user balance work; paused
// periodic accounts become due again when the overview scheduler resumes.
func (a *App) pauseStakingPortfolioBalances() {
	cache := a.stakingPortfolio
	if cache == nil || !a.stakingPortfolioSendOpen() {
		return
	}
	paused := map[string]bool{}
	queue := a.balanceQueue[:0]
	for _, id := range a.balanceQueue {
		entry := cache.entries[id]
		if paused[id] || entry != nil && entry.balanceQueued {
			paused[id] = true
			entry.balanceQueued, entry.queued = false, false
			continue
		}
		queue = append(queue, id)
	}
	a.balanceQueue = queue
}

// nextStakingPortfolio runs independently of the Staking page. Public pool
// reads do not acquire a signing prompt, mark foreground work busy, or reset
// user inactivity. Foreground work can cancel the exact read without locking.
func (a *App) nextStakingPortfolio() bool {
	cache := a.stakingPortfolio
	// Fee estimates are debounced. Do not fill their waiting interval with a
	// slow pool read or a periodic liquid refresh on the serialized core pipe.
	if a.closed || a.state.Locked || a.environment != "mainnet" || a.busy || a.background || a.stakingPortfolioSendOpen() || len(a.errorQueue) > 0 || cache == nil || cache.run != nil {
		return false
	}
	for _, account := range a.state.Accounts {
		if cache.entries[account.ID] != nil {
			a.syncStakingPortfolio(account, false)
		}
	}
	queuedBalances := false
	for _, account := range a.state.Accounts {
		entry := cache.entries[account.ID]
		if entry == nil || account.Hidden || !reflect.DeepEqual(entry.account, account) {
			continue
		}
		// Cancellation/replacement of a balance queue must not strand a
		// pending flag. An accepted success or failure also clears it above.
		if entry.balanceQueued && !a.stakingPortfolioBalancePending(account.ID) {
			entry.balanceQueued = false
		}
		if !entry.balanceAttempted.IsZero() && time.Since(entry.balanceAttempted) >= stakingPortfolioBalanceInterval {
			if !a.stakingPortfolioBalancePending(account.ID) {
				a.balanceQueue = append(a.balanceQueue, account.ID)
			}
			entry.balanceQueued, entry.queued = true, false
			queuedBalances = true
		}
	}
	if queuedBalances {
		// The next tick gives the existing liquid-balance queue priority.
		// Never retry pools against an aged native block in the meantime.
		return true
	}
	for len(cache.queue) > 0 {
		id := cache.queue[0]
		cache.queue = cache.queue[1:]
		entry := cache.entries[id]
		if entry == nil || !entry.queued || entry.balanceQueued || entry.hash == "" {
			continue
		}
		entry.queued = false
		account, owned := a.account(id)
		if !owned || account.Hidden || !reflect.DeepEqual(account, entry.account) || a.stakingPortfolioNativeHash(account) != entry.hash {
			delete(cache.entries, id)
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		run := &stakingPortfolioRun{id: id, cancel: cancel}
		cache.run, a.background = run, true
		entry.attempted = time.Now()
		epoch, generation := a.epoch, a.core.Generation()
		pools := append([]string(nil), entry.pools...)
		hash := entry.hash
		go func() {
			defer cancel()
			body := struct {
				AccountID string   `json:"accountId"`
				BlockHash string   `json:"blockHash"`
				Pools     []string `json:"pools"`
			}{account.ID, hash, pools}
			var result near.StakingPortfolio
			var err error
			if core, ok := a.core.(interface {
				CallStakingPortfolioAt(context.Context, uint64, any, any) error
			}); ok {
				err = core.CallStakingPortfolioAt(ctx, generation, body, &result)
			} else {
				err = a.callAt(generation, "nearStakingPortfolio", body, &result)
			}
			valid := err == nil && ctx.Err() == nil && near.ValidStakingPortfolio(result, account, pools, hash)
			a.ui.Dispatch(func() {
				if a.closed || a.epoch != epoch || a.state.Locked || a.stakingPortfolio != cache || cache.run != run {
					return
				}
				cache.run, a.background = nil, false
				if a.core.Generation() != generation {
					a.lock()
					return
				}
				current, owned := a.account(account.ID)
				if !owned || !reflect.DeepEqual(current, account) || cache.entries[account.ID] != entry || a.stakingPortfolioNativeHash(current) != hash || !reflect.DeepEqual(stakingPortfolioPools(current, a.stakingPool(current)), pools) {
					return
				}
				entry.result = nil
				if valid {
					entry.result = &result
				}
				a.render()
			})
		}()
		return true
	}
	return false
}

// Missing pools are explicit entries, so an unavailable observation can never
// masquerade as a fully valued zero position. Only the current liquid block is
// eligible; an old pool observation cannot be mixed with a new wallet balance.
func (a *App) stakingPortfolioPositions(account model.Account) ([]near.StakingPoolResult, bool) {
	pools := stakingPortfolioPools(account, a.stakingPool(account))
	if len(pools) == 0 || a.environment != "mainnet" || a.state.Locked {
		return nil, false
	}
	positions := make([]near.StakingPoolResult, 0, len(pools))
	for _, pool := range pools {
		positions = append(positions, near.StakingPoolResult{Pool: pool, Error: near.StakingPoolUnavailable})
	}
	hash := a.stakingPortfolioNativeHash(account)
	if a.stakingPortfolio == nil {
		return positions, hash != ""
	}
	entry := a.stakingPortfolio.entries[account.ID]
	if hash == "" {
		return positions, entry != nil && entry.balanceQueued
	}
	if entry == nil || entry.hash != hash || !reflect.DeepEqual(entry.account, account) || !reflect.DeepEqual(entry.pools, pools) {
		return positions, true
	}
	loading := entry.balanceQueued || entry.queued || a.stakingPortfolio.run != nil && a.stakingPortfolio.run.id == account.ID
	if entry.result != nil && near.ValidStakingPortfolio(*entry.result, account, pools, hash) {
		for index, result := range entry.result.Pools {
			positions[index] = result
			if result.State != nil {
				copy := *result.State
				positions[index].State = &copy
			}
		}
	}
	return positions, loading
}

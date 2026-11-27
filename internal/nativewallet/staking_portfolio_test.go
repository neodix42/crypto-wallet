package nativewallet

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/decred/base58"
	"localwallet/internal/chains/near"
	"localwallet/internal/model"
)

func stakingPortfolioFixture(t *testing.T) (*App, *testFrontend, *testBackend, model.Account, string) {
	t.Helper()
	a, ui, core := fixture(t)
	account, err := near.New().Derive(make([]byte, 64), 0, "near-mainnet")
	if err != nil {
		t.Fatal(err)
	}
	a.state.Accounts = []model.Account{account}
	hash := base58.Encode(make([]byte, 32))
	a.balances[account.ID] = []model.Balance{{Asset: account.Network + ":native", Atomic: "5000000000000000000000000", State: "FINAL", At: hash}}
	return a, ui, core, account, hash
}

func stakingPortfolioAnswer(account model.Account, hash string, pools []string) near.StakingPortfolio {
	result := near.StakingPortfolio{AccountID: account.ID, Address: account.Address, Network: account.Network, BlockHash: hash, BlockHeight: "123"}
	for _, pool := range pools {
		result.Pools = append(result.Pools, near.StakingPoolResult{Pool: pool, State: &near.StakingState{AccountID: account.Address, Validator: pool, Staked: "2000000000000000000000000", Unstaked: "1000000000000000000000000", CanWithdraw: true, BlockHash: hash, BlockHeight: "123"}})
	}
	return result
}

func TestStakingPortfolioRefreshesEveryOwnedRootAndIndexWithoutOpeningStaking(t *testing.T) {
	a, ui, core, account, hash := stakingPortfolioFixture(t)
	for index := uint32(1); index <= 3; index++ {
		derived, err := near.New().Derive(make([]byte, 64), index, "near-mainnet")
		if err != nil {
			t.Fatal(err)
		}
		if index == 2 {
			derived = model.WithImportedGroup(derived, 1)
		}
		derived.Hidden = index == 3
		a.state.Accounts = append(a.state.Accounts, derived)
		a.balances[derived.ID] = append([]model.Balance(nil), a.balances[account.ID]...)
	}
	a.fields["stakingPool/"+account.ID] = "custom.poolv1.near"
	lastActivity := a.lastActivity
	calls := 0
	core.handler = func(_ uint64, method string, body, out any) error {
		if method != "nearStakingPortfolio" {
			t.Error("automatic staking observation attempted another operation", method)
			return errors.New("unexpected operation")
		}
		var request struct {
			AccountID, BlockHash string
			Pools                []string
		}
		raw, _ := json.Marshal(body)
		_ = json.Unmarshal(raw, &request)
		selected, owned := a.account(request.AccountID)
		if !owned || selected.Hidden || request.BlockHash != hash {
			t.Error("staking request escaped the accepted owned-account/native-block scope")
		}
		want := []string{astroStakersMainnet, atomicNodesMainnet}
		if selected.ID == account.ID {
			want = append(want, "custom.poolv1.near")
		}
		if !reflect.DeepEqual(request.Pools, want) {
			t.Error("custom selection omitted a built-in pool", request.Pools)
		}
		calls++
		result := stakingPortfolioAnswer(selected, hash, request.Pools)
		if selected.ID == account.ID {
			result.Pools[1].State, result.Pools[1].Error = nil, near.StakingPoolUnavailable
		}
		return answer(out, result)
	}
	for _, selected := range a.state.Accounts {
		a.queueStakingPortfolio(selected)
	}
	for a.nextStakingPortfolio() {
		if a.busy || !a.background || a.lastActivity != lastActivity {
			t.Fatal("public staking read acquired foreground work or changed inactivity")
		}
		ui.apply(t)
	}
	if calls != 3 || a.background || a.active != "group/0" {
		t.Fatal("overview skipped owned roots/indices, queried hidden wallets, or required Staking navigation", calls)
	}
	positions, loading := a.stakingPortfolioPositions(account)
	if loading || len(positions) != 3 || positions[0].State == nil || positions[1].State != nil || positions[1].Error != near.StakingPoolUnavailable || positions[2].State == nil {
		t.Fatal("one failed pool erased other positions or became a verified zero", positions, loading)
	}
	if positions[0].State.Staked != "2000000000000000000000000" || positions[0].State.Unstaked != "1000000000000000000000000" || !positions[0].State.CanWithdraw {
		t.Fatal("waiting/withdrawable ownership fields were combined or changed")
	}
	positions[0].State.Staked = "999"
	again, _ := a.stakingPortfolioPositions(account)
	if again[0].State.Staked == "999" || a.nextStakingPortfolio() {
		t.Fatal("caller changed cached observations or refresh interval was ignored")
	}
}

func TestStakingPortfolioNativeHashChangeRejectsLateResultAndRefreshesExactBlock(t *testing.T) {
	a, ui, core, account, oldHash := stakingPortfolioFixture(t)
	var first byte = 1
	bytes := make([]byte, 32)
	bytes[0] = first
	newHash := base58.Encode(bytes)
	ready := make(chan struct{}, 2)
	core.handler = func(_ uint64, method string, body, out any) error {
		var request struct {
			BlockHash string
			Pools     []string
		}
		raw, _ := json.Marshal(body)
		_ = json.Unmarshal(raw, &request)
		if method != "nearStakingPortfolio" {
			t.Error("unexpected operation", method)
		}
		err := answer(out, stakingPortfolioAnswer(account, request.BlockHash, request.Pools))
		ready <- struct{}{}
		return err
	}
	a.queueStakingPortfolio(account)
	if !a.nextStakingPortfolio() {
		t.Fatal("initial pool read not queued")
	}
	<-ready
	a.balances[account.ID][0].At = newHash
	ui.apply(t)
	positions, _ := a.stakingPortfolioPositions(account)
	if positions[0].State != nil || positions[1].State != nil {
		t.Fatal("old pool state was mixed with new liquid funds after a withdrawal")
	}
	a.queueStakingPortfolio(account)
	if !a.nextStakingPortfolio() {
		t.Fatal("changed native hash did not invalidate the refresh interval")
	}
	<-ready
	ui.apply(t)
	positions, loading := a.stakingPortfolioPositions(account)
	if loading || positions[0].State == nil || positions[0].State.BlockHash != newHash || positions[0].State.BlockHash == oldHash {
		t.Fatal("new observations were not bound to the current native block")
	}
	a.balanceErrors[account.ID] = true
	a.queueStakingPortfolio(account)
	positions, _ = a.stakingPortfolioPositions(account)
	entry := a.stakingPortfolio.entries[account.ID]
	if positions[0].State != nil || entry == nil || entry.hash != "" || entry.balanceQueued || entry.balanceAttempted.IsZero() {
		t.Fatal("failed native balance retained stale pool funds or lost its automatic retry")
	}
}

func TestStakingPortfolioOpenOverviewPastTwoMinutesRefreshesLiquidBeforePools(t *testing.T) {
	a, ui, core, account, oldHash := stakingPortfolioFixture(t)
	newHash := base58.Encode(append([]byte{1}, make([]byte, 31)...))
	balanceCalls, poolCalls := 0, 0
	aged := false
	core.handler = func(_ uint64, method string, body, out any) error {
		if method == "balances" {
			balanceCalls++
			return answer(out, []model.Balance{{Asset: account.Network + ":native", Atomic: "6000000000000000000000000", State: "FINAL", At: newHash}})
		}
		if method != "nearStakingPortfolio" {
			t.Error("automatic overview refresh attempted another operation", method)
			return errors.New("unexpected operation")
		}
		var request struct {
			BlockHash string
			Pools     []string
		}
		raw, _ := json.Marshal(body)
		_ = json.Unmarshal(raw, &request)
		if aged && request.BlockHash == oldHash {
			t.Error("open overview retried pools against an aged native block")
		}
		poolCalls++
		return answer(out, stakingPortfolioAnswer(account, request.BlockHash, request.Pools))
	}
	a.queueStakingPortfolio(account)
	if !a.nextStakingPortfolio() {
		t.Fatal("initial portfolio read not queued")
	}
	ui.apply(t)
	entry := a.stakingPortfolio.entries[account.ID]
	// Age observations, not wall-clock sleeps or the user's inactivity clock.
	entry.balanceAttempted = time.Now().Add(-2*time.Minute - time.Second)
	entry.attempted = entry.balanceAttempted
	aged = true
	activity := a.lastActivity
	for range 2 {
		if !a.nextStakingPortfolio() || len(a.balanceQueue) != 1 || a.balanceQueue[0] != account.ID || !entry.balanceQueued || a.background {
			t.Fatal("periodic refresh skipped or duplicated its native-balance request")
		}
	}
	if _, loading := a.stakingPortfolioPositions(account); !loading {
		t.Fatal("pending liquid refresh was presented as a complete valuation")
	}
	a.nextBalance()
	ui.apply(t)
	if !a.nextStakingPortfolio() {
		t.Fatal("new liquid block did not queue coherent pool observations")
	}
	ui.apply(t)
	positions, loading := a.stakingPortfolioPositions(account)
	if loading || positions[0].State == nil || positions[0].State.BlockHash != newHash || positions[1].State == nil || positions[1].State.BlockHash != newHash || balanceCalls != 1 || poolCalls != 2 || a.lastActivity != activity || a.active != "group/0" {
		t.Fatal("automatic overview refresh lost coherent pool coverage or changed inactivity", balanceCalls, poolCalls)
	}
}

func TestStakingPortfolioFailedNativeReadRetriesAndDoesNotStrandQueuedFlag(t *testing.T) {
	a, ui, core, account, hash := stakingPortfolioFixture(t)
	a.balanceErrors[account.ID] = true
	delete(a.balances, account.ID)
	a.queueStakingPortfolio(account)
	entry := a.stakingPortfolio.entries[account.ID]
	if entry == nil || a.nextStakingPortfolio() {
		t.Fatal("failed native observation lost retry metadata or retried immediately")
	}
	balanceCalls, poolCalls := 0, 0
	core.handler = func(_ uint64, method string, body, out any) error {
		if method == "balances" {
			balanceCalls++
			if balanceCalls == 1 {
				return errors.New("public unavailable-native fixture")
			}
			return answer(out, []model.Balance{{Asset: account.Network + ":native", Atomic: "5000000000000000000000000", State: "FINAL", At: hash}})
		}
		if method != "nearStakingPortfolio" {
			t.Error("unexpected operation", method)
			return errors.New("unexpected operation")
		}
		poolCalls++
		return answer(out, stakingPortfolioAnswer(account, hash, []string{astroStakersMainnet, atomicNodesMainnet}))
	}
	for attempt := 0; attempt < 2; attempt++ {
		a.stakingPortfolio.entries[account.ID].balanceAttempted = time.Now().Add(-stakingPortfolioBalanceInterval - time.Second)
		if !a.nextStakingPortfolio() || len(a.balanceQueue) != 1 {
			t.Fatal("failed native read was not queued for automatic retry")
		}
		if attempt == 0 {
			// An intervening queue cancellation must not leave an orphan flag.
			a.balanceQueue = nil
			if !a.nextStakingPortfolio() || len(a.balanceQueue) != 1 {
				t.Fatal("cancelled native queue stranded the retry flag")
			}
		}
		a.nextBalance()
		ui.apply(t)
		entry = a.stakingPortfolio.entries[account.ID]
		if entry == nil || entry.balanceQueued {
			t.Fatal("accepted native result did not clear pending refresh state")
		}
		if attempt == 0 && (a.nextStakingPortfolio() || entry.hash != "" || !a.balanceErrors[account.ID]) {
			t.Fatal("another failure became pool funds or bypassed retry backoff")
		}
	}
	if !a.nextStakingPortfolio() {
		t.Fatal("successful native retry did not queue pools")
	}
	ui.apply(t)
	positions, loading := a.stakingPortfolioPositions(account)
	if loading || positions[0].State == nil || positions[1].State == nil || balanceCalls != 2 || poolCalls != 1 || a.balanceErrors[account.ID] {
		t.Fatal("native retry did not recover coherent staking observations", balanceCalls, poolCalls)
	}
}

func TestStakingPortfolioDoesNotFillFeeDebounceOrDelayMaxWhileSendIsOpen(t *testing.T) {
	a, ui, core, account, _ := stakingPortfolioFixture(t)
	a.queueStakingPortfolio(account)
	a.stakingPortfolio.entries[account.ID].balanceAttempted = time.Now().Add(-3 * time.Minute)
	if !a.nextStakingPortfolio() || len(a.balanceQueue) != 1 {
		t.Fatal("fixture did not queue a periodic liquid refresh on overview")
	}
	a.active = "wallet/" + account.ID
	a.sendForms[account.ID] = true
	a.fields["recipient/"+account.ID] = quoteRecipient(account)
	a.fields["amount/"+account.ID] = "1"
	quotes := 0
	core.handler = func(_ uint64, method string, body, out any) error {
		if method != "quotePayment" {
			t.Error("portfolio polling occupied a payment's foreground slot", method)
			return errors.New("unexpected operation")
		}
		quotes++
		return answer(out, quotePlan(a, account, body.(paymentQuoteRequest)))
	}
	if a.nextPaymentQuote() {
		t.Fatal("fee estimate skipped its debounce interval")
	}
	a.lastStatus = time.Now()
	a.tick()
	if a.nextStakingPortfolio() || a.background || len(a.balanceQueue) != 0 || quotes != 0 {
		t.Fatal("portfolio polling filled the Send form's fee debounce interval")
	}
	a.paymentQuote.Due = time.Now().Add(-time.Second)
	if !a.nextPaymentQuote() {
		t.Fatal("due fee estimate was blocked by pending portfolio work")
	}
	ui.apply(t)
	if a.paymentQuote.Plan == nil || a.nextStakingPortfolio() {
		t.Fatal("Send form did not retain payment priority after its estimate")
	}
	a.maximumPayment(account)
	ui.apply(t)
	if quotes != 2 || a.busy || a.background || a.paymentQuote.Plan == nil || a.fields["amount/"+account.ID] == "1" {
		t.Fatal("Max was blocked or replaced by automatic portfolio reads", quotes)
	}
	a.sendForms[account.ID] = false
	a.active = "group/0"
	if !a.nextStakingPortfolio() || len(a.balanceQueue) != 1 {
		t.Fatal("overview did not resume its periodic liquid/pool refresh after Send closed")
	}
}

func TestStakingPortfolioSendPausePreservesUnrelatedQueuedBalancesAndResumes(t *testing.T) {
	a, _, _, account, _ := stakingPortfolioFixture(t)
	a.queueStakingPortfolio(account)
	entry := a.stakingPortfolio.entries[account.ID]
	entry.balanceAttempted = time.Now().Add(-2 * time.Minute)
	if !a.nextStakingPortfolio() {
		t.Fatal("fixture did not queue periodic balance work")
	}
	// Other queued work must retain its order and ownership. Duplicate
	// periodic IDs are paused together, even after the first clears the flag.
	a.balanceQueue = []string{"initial-wallet", account.ID, "user-refresh", account.ID}
	a.active = "wallet/" + account.ID
	a.sendForms[account.ID] = true
	a.pauseStakingPortfolioBalances()
	if !reflect.DeepEqual(a.balanceQueue, []string{"initial-wallet", "user-refresh"}) || entry.balanceQueued || entry.queued {
		t.Fatal("Send paused unrelated work or retained an orphan periodic flag", a.balanceQueue)
	}
	if a.nextStakingPortfolio() {
		t.Fatal("Send immediately requeued its paused periodic read")
	}
	a.sendForms[account.ID] = false
	a.active = "group/0"
	if !a.nextStakingPortfolio() || !reflect.DeepEqual(a.balanceQueue, []string{"initial-wallet", "user-refresh", account.ID}) || !entry.balanceQueued {
		t.Fatal("overview did not resume the paused account after unrelated work", a.balanceQueue)
	}
}

type stakingPortfolioContextBackend struct {
	*testBackend
	read func(context.Context, uint64, any, any) error
}

func (b *stakingPortfolioContextBackend) CallStakingPortfolioAt(ctx context.Context, generation uint64, body, out any) error {
	return b.read(ctx, generation, body, out)
}

func TestStakingPortfolioForegroundCancellationAndClearRejectLateCallbacks(t *testing.T) {
	for _, clear := range []bool{false, true} {
		t.Run(map[bool]string{false: "preempt", true: "clear"}[clear], func(t *testing.T) {
			a, ui, core, account, hash := stakingPortfolioFixture(t)
			started := make(chan struct{}, 1)
			stopped := make(chan struct{}, 1)
			a.core = &stakingPortfolioContextBackend{testBackend: core, read: func(ctx context.Context, _ uint64, _, out any) error {
				started <- struct{}{}
				<-ctx.Done()
				_ = answer(out, stakingPortfolioAnswer(account, hash, []string{astroStakersMainnet, atomicNodesMainnet}))
				stopped <- struct{}{}
				return ctx.Err()
			}}
			a.queueStakingPortfolio(account)
			if !a.nextStakingPortfolio() {
				t.Fatal("read did not start")
			}
			<-started
			if clear {
				a.clearStakingPortfolio()
			} else {
				a.stopStakingPortfolio(true)
			}
			select {
			case <-stopped:
			case <-time.After(3 * time.Second):
				t.Fatal("foreground work could not preempt the original read")
			}
			ui.apply(t)
			positions, _ := a.stakingPortfolioPositions(account)
			if a.background || core.killed.Load() != 0 || positions[0].State != nil {
				t.Fatal("cancelled read repainted, retained background ownership or killed the signer")
			}
			if clear && a.stakingPortfolio != nil || !clear && !a.stakingPortfolio.entries[account.ID].queued {
				t.Fatal("clear retained the cache or preemption lost its unfinished account")
			}
		})
	}
}

func TestStakingPortfolioRejectsWrongDescriptorNetworkPoolAndMalformedDTO(t *testing.T) {
	for _, mode := range []string{"account", "address", "network", "pool", "block", "height", "sum-overflow", "failure-and-state"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, account, hash := stakingPortfolioFixture(t)
			core.handler = func(_ uint64, _ string, _, out any) error {
				result := stakingPortfolioAnswer(account, hash, []string{astroStakersMainnet, atomicNodesMainnet})
				switch mode {
				case "account":
					result.AccountID += "-foreign"
				case "address":
					result.Address = "foreign.near"
				case "network":
					result.Network = "near-testnet"
				case "pool":
					result.Pools[0].Pool = atomicNodesMainnet
				case "block":
					result.Pools[0].State.BlockHash = "unverified"
				case "height":
					result.Pools[0].State.BlockHeight = "124"
				case "sum-overflow":
					result.Pools[0].State.Staked = "340282366920938463463374607431768211455"
				case "failure-and-state":
					result.Pools[0].Error = near.StakingPoolUnavailable
				}
				return answer(out, result)
			}
			a.queueStakingPortfolio(account)
			if !a.nextStakingPortfolio() {
				t.Fatal("read did not start")
			}
			ui.apply(t)
			positions, loading := a.stakingPortfolioPositions(account)
			if loading || positions[0].State != nil || positions[1].State != nil || len(a.errorQueue) != 0 {
				t.Fatal("malformed DTO became valued funds or opened a foreground error")
			}
		})
	}
}

func TestStakingPortfolioSessionDescriptorAndPoolChangeRejectLateCallbacks(t *testing.T) {
	for _, mode := range []string{"lock", "generation", "descriptor", "hidden", "custom-pool"} {
		t.Run(mode, func(t *testing.T) {
			a, ui, core, account, hash := stakingPortfolioFixture(t)
			ready := make(chan struct{}, 1)
			core.handler = func(_ uint64, _ string, _, out any) error {
				err := answer(out, stakingPortfolioAnswer(account, hash, []string{astroStakersMainnet, atomicNodesMainnet}))
				ready <- struct{}{}
				return err
			}
			a.queueStakingPortfolio(account)
			if !a.nextStakingPortfolio() {
				t.Fatal("read did not start")
			}
			<-ready
			switch mode {
			case "lock":
				a.lock()
			case "generation":
				core.generation.Add(1)
			case "descriptor":
				a.state.Accounts[0].Address = "different-owned.near"
			case "hidden":
				a.state.Accounts[0].Hidden = true
			case "custom-pool":
				a.fields["stakingPool/"+account.ID] = "custom.poolv1.near"
			}
			ui.apply(t)
			current := account
			if len(a.state.Accounts) > 0 {
				current = a.state.Accounts[0]
			}
			positions, _ := a.stakingPortfolioPositions(current)
			for _, position := range positions {
				if position.State != nil {
					t.Fatal("changed session/descriptor/pool accepted a stale observation", mode)
				}
			}
			if mode == "generation" && !a.state.Locked {
				t.Fatal("ended coordinator generation retained an unlocked valuation")
			}
		})
	}
}

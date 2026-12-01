package near

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

func TestNEARHistoricalActionsRejectMalformedAmountsGasAndMethodEncodings(t *testing.T) {
	a := New()
	account, _ := a.Derive(seed(), 0, "near-testnet")
	for _, raw := range []string{
		`null`, `"DeleteAccount"`, `{}`, `{"Transfer":{"deposit":"1"},"FunctionCall":{}}`,
		`{"Transfer":{"deposit":1}}`, `{"Transfer":{"deposit":"-1"}}`,
		`{"FunctionCall":{"method_name":"","args":"e30=","gas":1,"deposit":"1"}}`,
		`{"FunctionCall":{"method_name":"send","args":"bad-base64","gas":1,"deposit":"1"}}`,
		`{"FunctionCall":{"method_name":"send","args":"e30=","gas":0,"deposit":"1"}}`,
		`{"FunctionCall":{"method_name":"send","args":"e30=","gas":1,"deposit":"-1"}}`,
	} {
		for _, includeDeposit := range []bool{false, true} {
			if effects, err := a.historicalNativeActions(account, "sender.testnet", account.Address, []json.RawMessage{json.RawMessage(raw)}, "exact-effect", includeDeposit); err == nil || len(effects) != 0 {
				t.Fatal("malformed chain action became an owned native credit", raw, effects, err)
			}
		}
	}
	if _, err := a.historicalNativeActions(account, account.Address, "receiver.testnet", nil, "empty", true); err == nil {
		t.Fatal("absent actions became a valid execution")
	}
	call := json.RawMessage(`{"FunctionCall":{"method_name":"send","args":"e30=","gas":1,"deposit":"123"}}`)
	if effects, err := a.historicalNativeActions(account, "sender.testnet", account.Address, []json.RawMessage{call}, "exact-effect", false); err != nil || len(effects) != 0 {
		t.Fatal("excluded function-call attachment became a native credit", effects, err)
	}
	unknown := json.RawMessage(`{"DeleteKey":{"public_key":"uninterpreted"}}`)
	if effects, err := a.historicalNativeActions(account, "sender.testnet", account.Address, []json.RawMessage{unknown}, "unknown-action", true); err != nil || len(effects) != 0 {
		t.Fatal("unknown action inferred a native transfer", effects, err)
	}
}

func TestNEARHistoricalCandidateAndReceiptBindingsRefuseForeignEvidence(t *testing.T) {
	f := newHistoricalFixture(t, true)
	if !f.adapter.HistoryPagesOverlap() {
		t.Fatal("overlapping complete observations lost their explicit contract")
	}
	for _, phase := range []string{"txns", "receipts", "ft-txns", "incoming", "unknown"} {
		observation := historicalObservation{Signer: "sender.testnet", Receiver: "receiver.testnet", Row: model.Receipt{Identity: historyHash(1)}, Receipts: map[string]historicalReceipt{}}
		candidate := historicalCandidate{Hash: historyHash(2), Signer: "foreign.testnet", Receiver: "foreign.testnet", Receipt: historyHash(3), Predecessor: "foreign.testnet", Contract: "token.testnet"}
		if err := validateHistoricalObservation(candidate, phase, observation); err == nil {
			t.Fatal("mismatched index candidate acquired receipt authority", phase)
		}
	}
	if err := checkHistoricalCandidateEffect(historicalCandidate{}, "txns", model.Receipt{}); err != nil {
		t.Fatal("non-token candidate incorrectly requires a token event", err)
	}
	if err := f.adapter.validateHistoricalCandidate(f.account, "unknown", historicalCandidate{}); err == nil {
		t.Fatal("unreviewed index phase accepted")
	}
	if err := f.adapter.validateHistoricalCandidate(f.account, "receipts", historicalCandidate{Hash: historyHash(1), Receipt: historyHash(2), Predecessor: "foreign.testnet", Receiver: "other.testnet"}); err == nil {
		t.Fatal("unowned receipt candidate accepted")
	}
	if sameHistoricalActions([]json.RawMessage{json.RawMessage(`{}`)}, nil) || sameHistoricalActions([]json.RawMessage{json.RawMessage(`{`)}, []json.RawMessage{json.RawMessage(`{}`)}) {
		t.Fatal("missing or malformed action bytes matched a verified receipt")
	}
	if f.adapter.historicalFailedGraph(f.account, execution{Status: json.RawMessage(`{"Failure":null}`)}) {
		t.Fatal("empty failure object passed complete receipt-graph checking")
	}
}

func TestNEARHistoryTimestampAndCursorCannotMoveFrozenEvidence(t *testing.T) {
	for _, mode := range []string{"hash", "rpc", "height", "future"} {
		t.Run(mode, func(t *testing.T) {
			a, server := nearServer(t, func(method string, _ map[string]json.RawMessage) (any, *rpcError) {
				if mode == "rpc" {
					return nil, &rpcError{Code: -32000}
				}
				hash, height, stamp := historyHash(1), any(1), any("1700000000000000000")
				if mode == "height" {
					height = -1
				}
				if mode == "future" {
					stamp = time.Now().Add(time.Hour).UnixNano()
				}
				if mode == "hash" {
					hash = historyHash(2)
				}
				return map[string]any{"header": map[string]any{"hash": hash, "height": height, "timestamp_nanosec": stamp}}, nil
			})
			defer server.Close()
			if _, err := a.historyTime(context.Background(), "near-testnet", historyHash(1)); err == nil {
				t.Fatal("unchecked timestamp or block made an old transfer fresh")
			}
			if _, err := a.historyTime(context.Background(), "near-testnet", "invalid-hash"); err == nil {
				t.Fatal("nontransaction block identity accepted")
			}
		})
	}
	f := newHistoricalFixture(t, false)
	position, err := f.adapter.historyPosition(context.Background(), f.account, "")
	if err != nil {
		t.Fatal(err)
	}
	position.Pinned = true
	for _, mode := range []string{"head", "height", "before", "large", "descriptor"} {
		p, account := position, f.account
		switch mode {
		case "head":
			p.Head = "invalid"
		case "height":
			p.Height = "-1"
		case "before":
			p.Before = "1"
		case "large":
			p.Next = strings.Repeat("x", 5000)
		case "descriptor":
			account.Address = "INVALID"
		}
		raw, _ := json.Marshal(p)
		cursor := base64.RawURLEncoding.EncodeToString(raw)
		if _, err := f.adapter.historyPosition(context.Background(), account, cursor); err == nil {
			t.Fatal("cursor changed frozen account/height/time evidence", mode)
		}
	}
	if _, err := encodeHistoricalPosition(historicalPosition{Next: strings.Repeat("x", 3001)}); err == nil {
		t.Fatal("unbounded continuation was serialized")
	}
	p := historicalPosition{Phase: "receipts", Next: "old"}
	historicalNextPhase(&p, false)
	if p.Phase != "" || p.Next != "" {
		t.Fatal("unsupported token phase or cursor survived exhaustion")
	}
}

func TestNEARHistoryFallbackRetainsScopeWithoutPromotingPartialReads(t *testing.T) {
	a, account := tokenHistoryFixture(t, nil, true)
	a.historyEndpoints[account.Network] = ""
	page, err := a.HistoryPage(context.Background(), account, "")
	if err != nil || page.Complete || len(page.Entries) == 0 || !strings.Contains(page.Scope, "only the last 12 final blocks") {
		t.Fatal("bounded fallback became empty/complete history", page, err)
	}
	if _, err = a.HistoryPage(context.Background(), account, "old-provider-cursor"); err == nil {
		t.Fatal("address-index cursor entered a different fallback scope")
	}
	a.historyEndpoints[account.Network] = "http://foreign.invalid"
	if _, err = a.HistoryPage(context.Background(), account, ""); err == nil {
		t.Fatal("untrusted index endpoint was accepted")
	}
	f := newHistoricalFixture(t, true)
	f.index = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }
	f.mutate = func(method string, result map[string]any) {
		if method == "block" {
			header := result["header"].(map[string]any)
			header["prev_hash"] = historyHash(0)
			if header["hash"] == historyHash(0) {
				header["height"] = 0
			}
		}
	}
	page, err = f.adapter.HistoryPage(context.Background(), f.account, "")
	if err != nil || page.Complete || !strings.Contains(page.Scope, "unavailable/incomplete") || page.NextCursor == "" {
		t.Fatal("unavailable address index erased bounded read scope", page, err)
	}
}

func TestNEARTokenHistoryRejectsFailedPendingOrUnattributedEffects(t *testing.T) {
	for _, mode := range []string{"failed-required", "failed-optional", "pending", "too-many-logs", "oversized-log", "missing-owned-required", "different-required", "invalid-transaction"} {
		t.Run(mode, func(t *testing.T) {
			fixture := newHistoricalFixture(t, true)
			a, account := fixture.adapter, fixture.account
			var execution execution
			raw, _ := json.Marshal(fixture.execution(41))
			_ = json.Unmarshal(raw, &execution)
			required, contract := historyHash(201), "token.testnet"
			switch mode {
			case "failed-required", "failed-optional":
				execution.Status = json.RawMessage(`{"Failure":{"ActionError":"failed"}}`)
				if mode == "failed-optional" {
					required = ""
				}
			case "pending":
				execution.Final = "EXECUTED"
			case "too-many-logs":
				execution.Receipts[0].Outcome.Logs = make([]string, 65)
			case "oversized-log":
				execution.Receipts[0].Outcome.Logs = []string{strings.Repeat("x", 16385)}
			case "missing-owned-required":
				for i := range execution.Receipts {
					execution.Receipts[i].Outcome.Logs = nil
				}
			case "different-required":
				required, contract = historyHash(99), "other.testnet"
			case "invalid-transaction":
				if _, err := a.tokenHistoryTransaction(context.Background(), account, "invalid", "sender.testnet", "", ""); err == nil {
					t.Fatal("malformed transaction identity queried")
				}
				return
			}
			rows, err := a.tokenHistoryExecution(context.Background(), account, historyHash(41), "sender.testnet", required, contract, execution)
			if mode == "failed-optional" {
				if err != nil || len(rows) != 0 {
					t.Fatal("failed optional event became a transfer", rows, err)
				}
			} else if err == nil || len(rows) != 0 {
				t.Fatal("failed, unfinalized or unattributed token observation accepted", mode, rows, err)
			}
		})
	}
}

func TestNEARFailedReceiptAndArchiveErrorsNeverBecomeAnEmptySuccessfulRead(t *testing.T) {
	f := newHistoricalFixture(t, false)
	for _, status := range []string{`1`, `{"Failure":null}`} {
		var observed execution
		raw, _ := json.Marshal(f.execution(1))
		_ = json.Unmarshal(raw, &observed)
		observed.Status = json.RawMessage(`{"Failure":{"ActionError":"failed"}}`)
		observed.Receipts[0].Outcome.Status = json.RawMessage(status)
		if f.adapter.historicalFailedGraph(f.account, observed) {
			t.Fatal("malformed child failure became a checked final graph", status)
		}
	}
	if _, err := f.adapter.historicalBlock(context.Background(), f.account.Network, "invalid", historicalPosition{}); err == nil {
		t.Fatal("malformed archive block identity accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.adapter.historicalBlock(ctx, f.account.Network, historyHash(1), historicalPosition{}); err == nil {
		t.Fatal("cancelled archive RPC became a successful final observation")
	}
	if _, err := f.adapter.tokenHistoryTransaction(ctx, f.account, historyHash(1), "sender.testnet", "", ""); err == nil {
		t.Fatal("cancelled transaction RPC became successful empty token history")
	}
	if !errors.Is(indexedHistoryError(chainutil.ErrInvalid), chainutil.ErrInvalid) {
		t.Fatal("malformed index JSON was mistaken for an availability fallback")
	}
	f.adapter.historyEndpoints[f.account.Network] = "http://foreign.invalid"
	if _, err := f.adapter.indexedTokenHistory(context.Background(), f.account, map[string]bool{}); err == nil {
		t.Fatal("invalid token index endpoint supplied observed effects")
	}
	if _, err := New().Prepare(context.Background(), f.account, model.Transfer{AccountID: f.account.ID, Asset: asset(f.account.Network), Recipient: "receiver.testnet", Amount: "1", Memo: "unsupported"}); err == nil {
		t.Fatal("native memo bypassed exact transfer validation")
	}
	tokens := newTokenRPC(t)
	transfer := tokens.transfer()
	transfer.Amount = "0"
	if _, err := tokens.adapter.Prepare(context.Background(), tokens.account, transfer); err == nil {
		t.Fatal("zero token amount gained a prepared gas/storage budget")
	}
}

func TestNEARStakingPortfolioRejectsForgedAccountingAndAuthority(t *testing.T) {
	a, account, hash, _ := portfolioAdapterFixture(t, "valid")
	pools := []string{"good.pool.f863973.m0"}
	valid, err := a.StakingPortfolio(context.Background(), account, pools, hash)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"account", "height", "pool", "arbitrary-error", "error-with-state", "missing-state", "state-block", "rewards", "negative", "sum-overflow"} {
		raw, _ := json.Marshal(valid)
		var candidate StakingPortfolio
		_ = json.Unmarshal(raw, &candidate)
		state := candidate.Pools[0].State
		switch mode {
		case "account":
			candidate.AccountID = "foreign"
		case "height":
			candidate.BlockHeight = "-1"
		case "pool":
			candidate.Pools[0].Pool = "other.pool.f863973.m0"
		case "arbitrary-error":
			candidate.Pools[0].State = nil
			candidate.Pools[0].Error = "PRIVATE_PROVIDER_ERROR"
		case "error-with-state":
			candidate.Pools[0].Error = StakingPoolUnavailable
		case "missing-state":
			candidate.Pools[0].State = nil
		case "state-block":
			state.BlockHash = historyHash(3)
		case "rewards":
			state.Rewards = "1"
		case "negative":
			state.Staked = "-1"
		case "sum-overflow":
			state.Staked, state.Unstaked = "340282366920938463463374607431768211455", "1"
		}
		if ValidStakingPortfolio(candidate, account, pools, hash) {
			t.Fatal("forged staking position became owned spendable funds", mode)
		}
	}
}

func TestNEARSignatureAndGasValidationRejectsChangedRecoveryOrInterpretedCall(t *testing.T) {
	a := New()
	p := fixturePlan(t, a)
	if _, err := a.Sign([]byte("FOREIGN-PUBLIC-TEST-SEED"), p); err == nil {
		t.Fatal("wrong recovery root signed the original account")
	}
	p.Payload = []byte(`{}`)
	if a.verify(p, model.Signed{}) == nil {
		t.Fatal("invalid exact plan bypassed signed-transaction validation")
	}
	for _, method := range []string{"deposit_and_stake", "unstake"} {
		p := stakingFixture(t, method)
		var d Payload
		_ = json.Unmarshal(p.Payload, &d)
		d.Staking.Deposit = "-1"
		if validateStaking(p, d) == nil {
			t.Fatal("negative staking attachment accepted")
		}
		d.Staking.Deposit = "0"
		p.Amount = "-1"
		if validateStaking(p, d) == nil {
			t.Fatal("negative staking effect amount accepted")
		}
	}
	_, p = tokenPlan(t, false)
	var d Payload
	_ = json.Unmarshal(p.Payload, &d)
	d.Gas = "-1"
	if validateToken(p, d) == nil {
		t.Fatal("invalid token gas accepted")
	}
	problem := &accountQueryFailure{cause: errors.New("PUBLIC-private-provider-canary")}
	if problem.Error() != "NEAR account query unavailable" || errors.Unwrap(problem) == nil {
		t.Fatal("safe account error lost its type or exposed provider text")
	}
	if _, err := accountBalance(model.Account{Network: "near-testnet"}, accountState{Amount: "1", Hash: "invalid"}); err == nil {
		t.Fatal("balance without a final block identity accepted")
	}
}

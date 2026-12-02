package walletcore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"math/big"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

type automaticSwapStep struct {
	Number      int    `json:"number"`
	Label       string `json:"label"`
	State       string `json:"state"`
	OperationID string `json:"operationId,omitempty"`
	Detail      string `json:"detail,omitempty"`
}

type automaticSwapView struct {
	BalanceChecks        []vault.AutomaticBalanceCheck `json:"balanceChecks,omitempty"`
	ID                   string                        `json:"id"`
	State                string                        `json:"state"`
	Stage                int                           `json:"stage"`
	SourceAccountID      string                        `json:"sourceAccountId"`
	SourceAssetID        string                        `json:"sourceAssetId"`
	TargetAccountID      string                        `json:"targetAccountId"`
	TargetAssetID        string                        `json:"targetAssetId"`
	WithdrawalNetwork    string                        `json:"withdrawalNetwork"`
	WithdrawalChain      string                        `json:"withdrawalChain"`
	WithdrawalState      string                        `json:"withdrawalState,omitempty"`
	SourceCoin           string                        `json:"sourceCoin"`
	TargetCoin           string                        `json:"targetCoin"`
	Symbol               string                        `json:"symbol"`
	Side                 string                        `json:"side"`
	Amount               string                        `json:"amount"`
	QuotePrice           string                        `json:"quotePrice,omitempty"`
	ReturnAddress        string                        `json:"returnAddress"`
	EstimatedOutput      string                        `json:"estimatedOutput"`
	MinimumOutput        string                        `json:"minimumOutput"`
	DepositFee           string                        `json:"depositFee"`
	TradeFee             string                        `json:"tradeFee"`
	MaximumWithdrawalFee string                        `json:"maximumWithdrawalFee"`
	ExpiresAt            string                        `json:"expiresAt"`
	Steps                []automaticSwapStep           `json:"steps"`
	Progress             int                           `json:"progress"`
	Code                 string                        `json:"code,omitempty"`
	Message              string                        `json:"message"`
	OriginalDepositID    string                        `json:"originalDepositId,omitempty"`
}

// This object is session-local. Durable original payment/exchange operations
// live in the signer journal; losing this object never repeats an operation.
type automaticSwapFlow struct {
	mu                                            sync.Mutex
	active                                        atomic.Bool
	cancelled                                     atomic.Bool
	cancelSequence                                atomic.Uint64
	deleted                                       bool // guarded by mu; invalidates already queued calls
	view                                          automaticSwapView
	epoch                                         uint64
	status                                        exchangePrivateStatus
	plan                                          model.Plan
	source, target                                model.Asset
	side, quoteCoin, slippage, minimumTradeOutput string
	withdrawChain                                 bybit.Chain
	withdrawPrecision                             uint8
	quoteExpiry                                   time.Time
	workflowID                                    string
	grantExpiry                                   time.Time
	inputBudget, outputBudget                     string
	recoverDeposit                                bool
}

type automaticSwapQuoteRequest struct {
	SourceAccountID   strictjson.Text `json:"sourceAccountId"`
	SourceAssetID     strictjson.Text `json:"sourceAssetId"`
	TargetAccountID   strictjson.Text `json:"targetAccountId,omitempty"`
	TargetAssetID     strictjson.Text `json:"targetAssetId"`
	WithdrawalChain   strictjson.Text `json:"withdrawalChain,omitempty"`
	Amount            strictjson.Text `json:"amount"`
	Slippage          strictjson.Text `json:"slippage"`
	Symbol            strictjson.Text `json:"symbol,omitempty"`
	Side              strictjson.Text `json:"side,omitempty"`
	OriginalDepositID strictjson.Text `json:"originalDepositId,omitempty"`
}

func (c *core) exchangeAutomaticSwapAt(message ipc.Message, epoch uint64) (any, error) {
	if message.Method == "exchangeAutomaticSwapList" {
		if strictjson.Decode(message.Body, &struct{}{}) != nil {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		return c.listAutomaticSwapsAt(epoch)
	}
	if message.Method == "exchangeAutomaticSwapQuote" {
		var request automaticSwapQuoteRequest
		if strictjson.Decode(message.Body, &request) != nil || !exactExchangeModeField(message.Body, "symbol") || !exactExchangeModeField(message.Body, "side") || !exactExchangeModeField(message.Body, "targetAccountId") || !exactExchangeModeField(message.Body, "withdrawalChain") {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(message.Body, &fields) != nil {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		_, symbolPresent := fields["symbol"]
		_, sidePresent := fields["side"]
		if symbolPresent != sidePresent || symbolPresent && (request.Symbol == "" || request.Side == "") {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		if _, present := fields["targetAccountId"]; present && request.TargetAccountID == "" {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		if _, present := fields["withdrawalChain"]; present && request.WithdrawalChain == "" {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		return c.quoteAutomaticSwapAt(epoch, request)
	}
	var request struct {
		ID strictjson.Text `json:"id"`
	}
	if strictjson.Decode(message.Body, &request) != nil || len(request.ID) != 32 || !lowerHex(string(request.ID)) {
		return nil, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if message.Method == "exchangeAutomaticSwapDelete" {
		return c.deleteAutomaticSwapAt(epoch, string(request.ID))
	}
	c.mu.Lock()
	flow := c.automaticSwap
	valid := c.active && c.epoch == epoch && flow != nil && flow.epoch == epoch && flow.view.ID == string(request.ID)
	c.mu.Unlock()
	if !valid && (message.Method == "exchangeAutomaticSwapStatus" || message.Method == "exchangeAutomaticSwapResume") {
		var err error
		flow, err = c.restoreAutomaticSwapAt(epoch, string(request.ID))
		if err != nil {
			return nil, err
		}
		valid = true
	}
	if !valid {
		return nil, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	cancelSequence := flow.cancelSequence.Load()
	if message.Method == "exchangeAutomaticSwapCancel" {
		// Set before waiting for an in-flight read: no later stage may begin.
		flow.cancelSequence.Add(1)
		flow.cancelled.Store(true)
		c.setSwapIdleHold(epoch, "bybit/"+flow.view.ID, false)
	}
	flow.mu.Lock()
	defer flow.mu.Unlock()
	if flow.deleted {
		return nil, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	if message.Method == "exchangeAutomaticSwapStatus" {
		return c.statusAutomaticSwapAt(epoch, flow)
	}
	if message.Method == "exchangeAutomaticSwapResume" {
		return c.resumeAutomaticSwapAt(epoch, flow, cancelSequence)
	}
	if flow.cancelled.Load() {
		c.stopAutomaticSwapAt(epoch, flow, "CANCELLED", "", "Automatic swap stopped. Original submitted operations remain in history; none will be resent.")
		return cloneAutomaticSwapView(flow.view), nil
	}
	if message.Method == "exchangeAutomaticSwapExecute" {
		if flow.view.State != "QUOTED" {
			return cloneAutomaticSwapView(flow.view), nil
		}
		flow.active.Store(true)
		flow.view.State = "RUNNING"
		if !time.Now().Before(flow.quoteExpiry) {
			c.stopAutomaticSwapAt(epoch, flow, "STOPPED", "EXCHANGE_STATE_INVALID", "The quote expired. Create a fresh quote before executing.")
			return cloneAutomaticSwapView(flow.view), nil
		}
		if flow.recoverDeposit {
			c.recoverAutomaticSwapAt(epoch, flow)
		} else {
			c.beginAutomaticSwapAt(epoch, flow)
		}
		return cloneAutomaticSwapView(flow.view), nil
	}
	if message.Method != "exchangeAutomaticSwapTick" {
		return nil, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if flow.view.State == "RUNNING" || flow.view.State == "WAITING" {
		c.advanceAutomaticSwapAt(epoch, flow)
	}
	return cloneAutomaticSwapView(flow.view), nil
}

func cloneAutomaticSwapView(view automaticSwapView) automaticSwapView {
	view.Steps = append([]automaticSwapStep(nil), view.Steps...)
	view.BalanceChecks = append([]vault.AutomaticBalanceCheck(nil), view.BalanceChecks...)
	return view
}

func (c *core) automaticSwapCurrent(epoch uint64, flow *automaticSwapFlow) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.active && c.epoch == epoch && c.automaticSwap == flow && !flow.cancelled.Load()
}

func (c *core) automaticSwapCapabilityCurrent(epoch uint64, workflowID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	flow := c.automaticSwap
	return c.active && c.epoch == epoch && flow != nil && flow.epoch == epoch && flow.workflowID == workflowID && flow.active.Load() && !flow.cancelled.Load() && flow.grantExpiry.After(time.Now())
}

// Called only by the serialized automatic stage holding flow.mu.
func (c *core) markAutomaticSwapOperation(epoch uint64, workflowID string, stage int, id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	flow := c.automaticSwap
	if flow != nil && c.epoch == epoch && flow.workflowID == workflowID && flow.view.Stage == stage && stage >= 1 && stage <= len(flow.view.Steps) {
		flow.view.Steps[stage-1].OperationID = id
	}
}

func (c *core) quoteAutomaticSwapAt(epoch uint64, request automaticSwapQuoteRequest) (automaticSwapView, error) {
	c.mu.Lock()
	old := c.automaticSwap
	busy := old != nil && old.active.Load() || c.bybitIdleHeldLocked()
	c.mu.Unlock()
	if busy {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	accountID, sourceID, targetID, value := string(request.SourceAccountID), string(request.SourceAssetID), string(request.TargetAssetID), string(request.Amount)
	account, source, adapter, err := c.exchangeAsset(accountID, sourceID)
	if err != nil {
		return automaticSwapView{}, err
	}
	targetAccountID := string(request.TargetAccountID)
	if targetAccountID == "" {
		targetAccountID = accountID
	}
	targetAccount, target, _, err := c.exchangeWithdrawalAsset(targetAccountID, targetID)
	if err != nil || account.Hidden || targetAccount.Hidden || account.GroupIndex() != targetAccount.GroupIndex() || source.Symbol == target.Symbol {
		return automaticSwapView{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	input, err := amount.Parse(value, source.Decimals)
	if err != nil || input == "0" {
		return automaticSwapView{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	var original *journal.Operation
	if request.OriginalDepositID != "" {
		var op journal.Operation
		if err := c.childCallAt(epoch, "operation", struct {
			ID string `json:"id"`
		}{string(request.OriginalDepositID)}, &op); err != nil {
			return automaticSwapView{}, err
		}
		if op.Plan.ID != string(request.OriginalDepositID) || op.Plan.Account.ID != accountID || op.Plan.Asset != sourceID || op.Plan.Amount != input || op.Signed == nil || op.Digest != journal.Digest(op.Plan) || op.State != "CONFIRMED" && op.State != "SUBMITTED" && op.State != "UNKNOWN" {
			return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
		}
		original = &op
	}
	side, quoteCoin, tradeAsset := "Sell", target.Symbol, source.ID
	selectedSymbol := string(request.Symbol)
	if request.Symbol != "" || request.Side != "" {
		base, quote, supported := bybit.SpotPair(selectedSymbol)
		if !supported || request.Side != "Buy" && request.Side != "Sell" {
			return automaticSwapView{}, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		side, quoteCoin = string(request.Side), quote
		if side == "Buy" {
			if source.Symbol != quote || target.Symbol != base {
				return automaticSwapView{}, ipc.NewRequestError("INVALID_ARGUMENT")
			}
			tradeAsset = target.ID
		} else if source.Symbol != base || target.Symbol != quote {
			return automaticSwapView{}, ipc.NewRequestError("INVALID_ARGUMENT")
		}
	} else if bybit.SpotQuote(source.Symbol) && !(source.Symbol == "USDC" && target.Symbol == "USDT") {
		side, quoteCoin, tradeAsset = "Buy", source.Symbol, target.ID
	} else if !bybit.SpotQuote(target.Symbol) {
		return automaticSwapView{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	if selectedSymbol == "" {
		base := source.Symbol
		if side == "Buy" {
			base = target.Symbol
		}
		selectedSymbol = base + quoteCoin
	}
	client, status, err := c.exchangeClientAt(epoch)
	if err != nil {
		return automaticSwapView{}, err
	}
	defer client.Close()
	if status.Provider == "" {
		status.Provider = "bybit"
	}
	if status.Provider != "bybit" || !exchangeWithdrawalRegionSupported(client.Endpoint()) {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	ctx, cancel := c.exchangeReadContextAt(90*time.Second, epoch, "exchangeAutomaticSwapQuote")
	defer cancel()
	deposit, err := c.exchangeDepositTargetContextAt(ctx, epoch, client, accountID, sourceID)
	if err != nil {
		return automaticSwapView{}, err
	}
	info := deposit.info
	if original != nil && (original.Plan.Recipient != deposit.deposit.Address || original.Plan.Memo != deposit.deposit.Tag) {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	if !info.IsMaster || info.UTA != 1 || !exchangePermission(info, "AccountTransfer") || !exchangePermission(info, "SpotTrade") || !exchangePermission(info, "Withdraw") {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WIZARD_PERMISSIONS")
	}
	if !exchangeAtLeast(value, deposit.chain.DepositMin) {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_DEPOSIT_BELOW_MINIMUM")
	}
	withdrawQuote, chain, _, err := c.exchangeWithdrawalQuoteAt(epoch, client, targetAccountID, targetID)
	if err != nil {
		return automaticSwapView{}, err
	}
	if !withdrawQuote.Route.Supported || !withdrawQuote.Route.WithdrawEnabled || request.WithdrawalChain != "" && string(request.WithdrawalChain) != chain.Chain {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	address, err := c.exchangeWithdrawalAddressStatusAt(epoch, ctx, client, targetAccountID, targetID)
	if err != nil {
		return automaticSwapView{}, err
	}
	if address.State != "listed" || address.Verified == nil || !*address.Verified || address.ReadError != "" || address.Address != targetAccount.Address || address.Chain != chain.Chain {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	tradeAccountID := accountID
	if side == "Buy" {
		tradeAccountID = targetAccountID
	}
	quote, _, _, err := c.exchangeQuoteModeAt(epoch, client, tradeAccountID, tradeAsset, side, true, quoteCoin)
	if err != nil {
		return automaticSwapView{}, err
	}
	if quote.Symbol != selectedSymbol || quote.Side != side || quote.TradingUnavailable != "" || validateExchangeOrder(quote, value, string(request.Slippage)) != nil {
		return automaticSwapView{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	precision, err := strconv.ParseUint(chain.MinAccuracy, 10, 8)
	if err != nil || precision > 36 {
		return automaticSwapView{}, exchangeReadFailure("COIN", bybit.ErrInvalidResponse)
	}
	if precision > uint64(target.Decimals) {
		precision = uint64(target.Decimals)
	}
	net, minimum, tradeFee, err := automaticSwapEstimate(quote, value, string(request.Slippage), uint8(precision))
	if err != nil {
		return automaticSwapView{}, err
	}
	withdrawFee, err := exchangeWithdrawalFee(net, chain.WithdrawFee, chain.WithdrawPercentageFee, uint8(precision))
	if err != nil || !exchangeAtLeast(minimum, chain.WithdrawMin) || chain.WithdrawMax != "-1" && !exchangeAtLeast(chain.WithdrawMax, net) {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_WITHDRAW_UNAVAILABLE")
	}
	estimatedOutput, err := automaticSwapSubtract(net, withdrawFee)
	if err != nil {
		return automaticSwapView{}, err
	}
	minimumOutput, err := automaticSwapSubtract(minimum, withdrawFee)
	if err != nil {
		return automaticSwapView{}, err
	}
	var plan model.Plan
	if original != nil {
		plan = original.Plan
	} else {
		plan, err = adapter.Prepare(ctx, account, model.Transfer{AccountID: accountID, Asset: sourceID, Recipient: deposit.deposit.Address, Amount: input, Memo: deposit.deposit.Tag})
	}
	if err != nil {
		return automaticSwapView{}, exchangeWalletFeeFailure(err)
	}
	if plan.Account.ID != accountID || plan.Asset != sourceID || plan.Amount != input || plan.Recipient != deposit.deposit.Address || plan.Memo != deposit.deposit.Tag || original == nil && adapter.ValidatePlan(plan) != nil {
		return automaticSwapView{}, ipc.NewRequestError("CHAIN_DATA_INVALID")
	}
	if plan.ID == "" {
		plan.ID, err = automaticSwapID()
		if err != nil {
			return automaticSwapView{}, err
		}
	}
	quoteExpiry := time.Now().Add(time.Minute)
	if original == nil && plan.Expires == 0 {
		plan.Expires = quoteExpiry.Unix()
	}
	if expiry := time.Unix(plan.Expires, 0); original == nil && expiry.Before(quoteExpiry) {
		quoteExpiry = expiry
	}
	if !quoteExpiry.After(time.Now()) {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	feeText := plan.MaxFee + " atomic units of " + plan.FeeAsset
	for _, network := range adapter.Networks() {
		if network.ID == account.Network {
			for _, asset := range network.Assets {
				if asset.ID == plan.FeeAsset {
					if formatted, e := amount.Format(plan.MaxFee, asset.Decimals); e == nil {
						feeText = formatted + " " + asset.Symbol
					}
				}
			}
		}
	}
	id, err := automaticSwapID()
	if err != nil {
		return automaticSwapView{}, err
	}
	flow := &automaticSwapFlow{epoch: epoch, status: status, plan: plan, source: source, target: target, side: side, quoteCoin: quoteCoin, slippage: string(request.Slippage), minimumTradeOutput: minimum, withdrawChain: chain, withdrawPrecision: uint8(precision), quoteExpiry: quoteExpiry}
	flow.view = automaticSwapView{ID: id, State: "QUOTED", Stage: 1, SourceAccountID: accountID, SourceAssetID: sourceID, TargetAccountID: targetAccountID, TargetAssetID: targetID, WithdrawalNetwork: targetAccount.Network, WithdrawalChain: chain.Chain, SourceCoin: source.Symbol, TargetCoin: target.Symbol, Amount: value, ReturnAddress: targetAccount.Address, EstimatedOutput: estimatedOutput, MinimumOutput: minimumOutput, DepositFee: feeText, TradeFee: tradeFee + " " + target.Symbol, MaximumWithdrawalFee: withdrawFee, ExpiresAt: quoteExpiry.UTC().Format(time.RFC3339), Message: "Review this complete workflow and selected withdrawal wallet/network before Execute. Quote creates no payment or reservation. Locking or restarting stops automation; original operations remain in history."}
	flow.view.Symbol, flow.view.Side = selectedSymbol, side
	flow.view.QuotePrice = quote.BidPrice
	if side == "Buy" {
		flow.view.QuotePrice = quote.AskPrice
	}
	if original != nil {
		flow.recoverDeposit = true
		flow.view.OriginalDepositID = plan.ID
		flow.view.Message = "Resume from the selected original deposit after fresh approval. The deposit will only be checked; it will not be signed or sent again."
	}
	for index, label := range []string{"Deposit to Bybit", "Funding → Unified", "Swap", "Unified → Funding", "Withdraw to selected wallet"} {
		flow.view.Steps = append(flow.view.Steps, automaticSwapStep{Number: index + 1, Label: label, State: "pending"})
	}
	if err := c.exchangeInventoryScopeAt(ctx, epoch, status); err != nil {
		return automaticSwapView{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch || c.automaticSwap != old || old != nil && old.active.Load() || c.bybitIdleHeldLocked() {
		return automaticSwapView{}, ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	c.automaticSwap = flow
	return cloneAutomaticSwapView(flow.view), nil
}

func automaticSwapID() (string, error) {
	var id [16]byte
	_, err := rand.Read(id[:])
	return hex.EncodeToString(id[:]), err
}

func automaticSwapSubtract(left, right string) (string, error) {
	a, err := exchangeAtomic(left)
	b, e := exchangeAtomic(right)
	if err != nil || e != nil || a.Cmp(b) <= 0 {
		return "", ipc.NewRequestError("EXCHANGE_STATE_INVALID")
	}
	return exchangeDecimal(new(big.Int).Sub(a, b))
}

func automaticSwapFloor(value string, precision uint8) (string, error) {
	n, err := exchangeAtomic(value)
	if err != nil || precision > 36 {
		return "", errExchange
	}
	step := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(36-precision)), nil)
	n.Div(n, step)
	n.Mul(n, step)
	if n.Sign() <= 0 {
		return "", errExchange
	}
	return exchangeDecimal(n)
}

func automaticSwapEstimate(quote exchangeQuote, value, slippage string, precision uint8) (string, string, string, error) {
	qty, err := exchangeAtomic(value)
	rate, e := exchangeAtomic(quote.FeeRate)
	slip, f := amount.Parse(slippage, 2)
	priceText := quote.BidPrice
	if quote.Side == "Buy" {
		priceText = quote.AskPrice
	}
	price, g := exchangeAtomic(priceText)
	bps, ok := new(big.Int).SetString(slip, 10)
	if err != nil || e != nil || f != nil || g != nil || !ok || qty.Sign() <= 0 || price.Sign() <= 0 || rate.Cmp(exchangeScale()) >= 0 || bps.Sign() <= 0 || bps.Cmp(big.NewInt(100)) > 0 {
		return "", "", "", errExchange
	}
	gross, worst := new(big.Int), new(big.Int)
	if quote.Side == "Buy" {
		gross.Div(new(big.Int).Mul(qty, exchangeScale()), price)
		worst.Div(new(big.Int).Mul(new(big.Int).Mul(qty, exchangeScale()), big.NewInt(10000)), new(big.Int).Mul(price, new(big.Int).Add(big.NewInt(10000), bps)))
		// A market buy receives whole base-asset lots. Withdrawal precision
		// alone can overstate the minimum by almost one trading lot.
		if err := automaticSwapBuyLots(quote, gross, worst); err != nil {
			return "", "", "", err
		}
	} else {
		gross.Div(new(big.Int).Mul(qty, price), exchangeScale())
		worst.Div(new(big.Int).Mul(new(big.Int).Mul(qty, price), new(big.Int).Sub(big.NewInt(10000), bps)), new(big.Int).Mul(exchangeScale(), big.NewInt(10000)))
	}
	fee := new(big.Int).Mul(gross, rate)
	fee.Add(fee, new(big.Int).Sub(exchangeScale(), big.NewInt(1)))
	fee.Div(fee, exchangeScale())
	net := new(big.Int).Sub(gross, fee)
	worst.Mul(worst, new(big.Int).Sub(exchangeScale(), rate))
	worst.Div(worst, exchangeScale())
	netText, err := exchangeDecimal(net)
	if err != nil {
		return "", "", "", err
	}
	netText, err = automaticSwapFloor(netText, precision)
	if err != nil {
		return "", "", "", err
	}
	// A wide tolerance can round to zero at either trading or withdrawal
	// precision while a tighter allowed percentage still meets the minimum.
	// Zero is a non-fitting candidate, not a reason to abort that search.
	step := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(36-precision)), nil)
	worst.Quo(worst, step).Mul(worst, step)
	worstText, err := exchangeDecimal(worst)
	if err != nil {
		return "", "", "", err
	}
	feeText, err := exchangeDecimal(fee)
	return netText, worstText, feeText, err
}

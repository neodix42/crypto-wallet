package walletcore

import (
	"bytes"
	"context"
	"encoding/json"
	"strconv"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/intents"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

func (c *core) storedIntentsQuote(raw []byte) (oneclick.QuoteResponse, error) {
	if c.verifyIntents != nil {
		return c.verifyIntents(raw)
	}
	return oneclick.VerifyQuote(raw)
}

func (c *core) validateIntentsQuote(q oneclick.QuoteResponse, request oneclick.QuoteRequest) error {
	verified, err := c.storedIntentsQuote(q.Raw)
	if err != nil {
		return intentsError(err)
	}
	if deadline, err := time.Parse(time.RFC3339Nano, request.Deadline); err == nil {
		request.Deadline = deadline.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	stamp, err := time.Parse(time.RFC3339Nano, q.Timestamp)
	now := c.intentsClock()
	if err != nil || stamp.Before(now.Add(-5*time.Minute)) || stamp.After(now.Add(time.Minute)) || !sameIntentsQuote(q, verified) || q.QuoteRequest != request || q.Quote.AmountIn != request.Amount || q.Quote.MinAmountIn != request.Amount {
		return ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	if !request.Dry && intents.QuoteExpiry(q) <= now.Add(10*time.Second).Unix() {
		return ipc.NewRequestError("INTENTS_QUOTE_EXPIRED")
	}
	return nil
}
func (c *core) intentsView(epoch uint64, record vault.IntentsSwap) (intentsFlow, error) {
	b := record.Binding
	q, err := c.storedIntentsQuote(b.Quote)
	if err != nil {
		return intentsFlow{}, intentsError(err)
	}
	op, err := c.intentsOperation(epoch, b.PaymentID)
	if err != nil || !b.MatchesPlan(op.Plan) || q.QuoteRequest != b.Request || !intents.FundingAddressMatches(op.Plan.Account.Network, q.Quote.DepositAddress, op.Plan.Recipient) || q.Quote.DepositMemo != op.Plan.Memo {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	input, _ := amount.Format(b.Request.Amount, b.SourceAsset.Decimals)
	expected, _ := amount.Format(q.Quote.AmountOut, b.TargetAsset.Decimals)
	minimum, _ := amount.Format(q.Quote.MinAmountOut, b.TargetAsset.Decimals)
	slip, _ := amount.Format(strconv.Itoa(b.Request.SlippageTolerance), 2)
	fee := op.Plan.MaxFee
	for _, adapter := range c.adaptersSnapshot() {
		for _, n := range adapter.Networks() {
			if n.ID == b.Source.Network {
				for _, asset := range n.Assets {
					if asset.ID == op.Plan.FeeAsset {
						if formatted, err := amount.Format(op.Plan.MaxFee, asset.Decimals); err == nil {
							fee = formatted + " " + asset.Symbol
						}
					}
				}
			}
		}
	}
	view := intentsFlow{ID: b.ID, State: record.State, SourceAccountID: b.Source.ID, SourceAssetID: b.SourceAsset.ID, TargetAccountID: b.Target.ID, TargetAssetID: b.TargetAsset.ID, SourceCoin: b.SourceAsset.Symbol, TargetCoin: b.TargetAsset.Symbol, Amount: input, Slippage: slip, ExpectedOutput: expected, MinimumOutput: minimum, GasFee: fee, Costs: []string{"No app fee. Provider, solver and cross-chain costs are included in the quote.", "Public API infrastructure fee may apply; actual source fees can differ from a reserve."}, RecipientAddress: b.Target.Address, RefundAddress: b.Source.Address, ExpiresAt: b.ExpiresAt, DepositOperationID: b.PaymentID, ProviderStatus: record.ProviderStatus}
	view.SourceState = op.State
	view.DeliveryTransaction, view.RefundTransaction = record.DeliveryHash, record.RefundHash
	if record.ProviderStatus != "" {
		view.ProviderObservedAt = record.UpdatedAt
	}
	if q.Quote.RefundFee != "" {
		value, _ := amount.Format(q.Quote.RefundFee, b.SourceAsset.Decimals)
		view.Costs = append(view.Costs, "Quoted refund fee: "+value+" "+b.SourceAsset.Symbol)
	}
	if q.Quote.WithdrawFee != "" {
		value, _ := amount.Format(q.Quote.WithdrawFee, b.TargetAsset.Decimals)
		view.Costs = append(view.Costs, "Quoted delivery withdrawal fee: "+value+" "+b.TargetAsset.Symbol)
	}
	if op.Signed != nil {
		view.DepositTransaction = op.Signed.Identity
	}
	if op.Receipt != nil && op.Receipt.SourceTransaction != "" {
		view.DepositTransaction = op.Receipt.SourceTransaction
	}
	if record.State != "CONFIRMED" && record.State != "REFUNDED" {
		switch op.State {
		case "CANCELLED", "FAILED", "REPLACED":
			view.State = "FAILED"
		case "PREPARED", "AWAITING_CONFIRMATION":
			view.State = "PREPARED"
		case "SIGNED_NOT_SUBMITTED", "SUBMITTING", "SUBMITTED", "UNKNOWN", "REORGED":
			if record.ProviderStatus == "" {
				view.State = "SOURCE_PENDING"
			}
		case "CONFIRMED":
			if record.ProviderStatus == "" {
				view.State = "WAITING"
			}
		}
	}
	view.Message = "The original source payment and quote are retained. Status reads never sign, rebroadcast, requote a funded deposit or top it up."
	switch view.State {
	case "PREPARED":
		view.Message = "An unsigned payment is recorded. Reopening checks it without signing. If its review was interrupted, unlock recovery cancels the unsigned payment before a fresh quote can be reviewed."
	case "SOURCE_PENDING":
		view.Message = "The original source outcome is pending or uncertain. Only its original identity is checked; no second payment is sent."
	case "PROVIDER_SUCCESS":
		view.Message = "1Click reports delivery. An independently confirmed matching destination transfer is not yet available."
	case "PROVIDER_REFUNDED":
		view.Message = "1Click reports a refund. An independently confirmed matching origin-chain refund is not yet available."
	case "CONFIRMED":
		view.Message = "A confirmed on-chain transfer matches the provider-reported payout, owned recipient, exact asset and approved minimum."
	case "REFUNDED":
		view.Message = "A confirmed on-chain transfer matches the provider-reported refund to the original owned wallet and its quoted refund bound."
	case "INCOMPLETE":
		view.Message = "1Click reports an incomplete deposit. No automatic top-up or replacement payment will be made."
	case "UNKNOWN":
		view.Message = "The provider or original chain observation is temporarily unavailable. Its last response does not establish delivery or failure."
	}
	return view, nil
}

func sameIntentsQuote(left, right oneclick.QuoteResponse) bool {
	left.Raw, right.Raw = nil, nil
	// The provider drops the unsigned request-tracing ID in saved status quotes.
	// It is neither a swap identity nor an authenticated economic term.
	left.CorrelationID, right.CorrelationID = "", ""
	x, _ := json.Marshal(left)
	y, _ := json.Marshal(right)
	return bytes.Equal(x, y)
}

func (c *core) statusIntents(ctx context.Context, epoch uint64, s *intentsSession, api intentsAPI, id string) (intentsFlow, error) {
	records, err := c.savedIntents(epoch)
	if err != nil {
		return intentsFlow{}, err
	}
	var record *vault.IntentsSwap
	for i := range records {
		if records[i].Binding.ID == id {
			record = &records[i]
			break
		}
	}
	if record == nil {
		if draft := s.drafts[id]; draft != nil {
			if draft.started {
				draft.view.State = "FAILED"
				draft.view.Message = "No durable payment exists for this reviewed draft. Start a new dry quote for a new explicit review."
			}
			return draft.view, nil
		}
		return intentsFlow{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	view, err := c.intentsView(epoch, *record)
	if err != nil {
		return view, err
	}
	c.selectIntentsIdle(epoch, view)
	view.SourceObservedAt = s.sourceObserved[id]
	applyIntentsReceiptFinality(s, &view)
	if next := s.poll[id]; !next.IsZero() && c.intentsClock().Before(next) {
		return view, nil
	}
	n := s.attempts[id]
	if n < 6 {
		n++
	}
	s.attempts[id] = n
	delay := time.Duration(1<<n) * time.Second
	if delay > time.Minute {
		delay = time.Minute
	}
	s.poll[id] = c.intentsClock().Add(delay)
	op, err := c.intentsOperation(epoch, record.Binding.PaymentID)
	if err != nil {
		return view, err
	}
	if op.Signed == nil {
		return view, nil
	}
	// Observe the provider and receiving chain first. Reserve a separate source
	// budget below: a paced TON trace must neither hide a completed delivery nor
	// be starved on every poll by an unavailable provider or receipt RPC.
	var observationErr error
	providerUnavailable := false
	if record.State != "CONFIRMED" && record.State != "REFUNDED" {
		providerCtx, stopProvider := context.WithTimeout(ctx, 20*time.Second)
		var awaitingFinality bool
		providerUnavailable, awaitingFinality, observationErr = c.observeIntentsProvider(providerCtx, epoch, api, id, record)
		stopProvider()
		if observationErr == nil && !providerUnavailable {
			if awaitingFinality {
				if s.awaitingReceiptFinality == nil {
					s.awaitingReceiptFinality = make(map[string]bool)
				}
				s.awaitingReceiptFinality[id] = true
				// The exact payout is already included. Recheck its finality
				// promptly even after a long wait for the provider to deliver.
				s.poll[id] = c.intentsClock().Add(12 * time.Second)
			} else {
				delete(s.awaitingReceiptFinality, id)
			}
		}
	}
	if op.State != "CONFIRMED" && op.State != "FAILED" && op.State != "CANCELLED" && op.State != "REPLACED" {
		adapter, err := c.adapter(op.Plan.Account.Network)
		if err != nil {
			return view, err
		}
		sourceBudget := 8 * time.Second
		if op.Plan.Account.Network == "ton-mainnet" {
			// Exact jetton confirmation needs up to eight checked public RPCs,
			// each paced after the preceding response. Eight seconds can expire
			// before that proof finishes even with a healthy network.
			sourceBudget = 25 * time.Second
		}
		sourceCtx, stopSource := context.WithTimeout(ctx, sourceBudget)
		receipt, readErr := adapter.Reconcile(sourceCtx, op.Plan, *op.Signed)
		stopSource()
		if readErr == nil && receipt.Identity == op.Signed.Identity {
			if _, err = c.recordAt(record.Binding.PaymentID, bitcoinReconciliationReceipt(op, receipt), epoch); err != nil {
				return view, err
			}
			if s.sourceObserved == nil {
				s.sourceObserved = map[string]int64{}
			}
			s.sourceObserved[id] = c.intentsClock().Unix()
		}
	}
	// Source finality and provider delivery are independent observations. Always
	// refresh the original source record, including after a verified payout, so
	// its reservation and progress can finish without resending anything.
	view, err = c.intentsView(epoch, *record)
	if err != nil {
		return view, err
	}
	view.SourceObservedAt = s.sourceObserved[id]
	if observationErr != nil {
		return view, observationErr
	}
	if providerUnavailable {
		view.State = "UNKNOWN"
		view.Message = "Provider status is temporarily unavailable. The original payment and last recorded result are retained; check this same swap later."
	}
	applyIntentsReceiptFinality(s, &view)
	return view, nil
}

func applyIntentsReceiptFinality(s *intentsSession, view *intentsFlow) {
	view.AwaitingReceiptFinality = (view.State == "PROVIDER_SUCCESS" || view.State == "PROVIDER_REFUNDED") && s.awaitingReceiptFinality[view.ID]
	if view.AwaitingReceiptFinality {
		view.Message = "The exact incoming transfer meets the approved minimum. The wallet will check the same transaction again as the network finalizes its block."
	}
}

func (c *core) observeIntentsProvider(ctx context.Context, epoch uint64, api intentsAPI, id string, record *vault.IntentsSwap) (unavailable bool, awaitingFinality bool, err error) {
	q, err := c.storedIntentsQuote(record.Binding.Quote)
	if err != nil {
		return false, false, intentsError(err)
	}
	observed, err := api.Status(ctx, q.Quote.DepositAddress, q.Quote.DepositMemo)
	if err != nil {
		return true, false, nil
	}
	if !sameIntentsQuote(q, observed.QuoteResponse) {
		return false, false, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	state := "UNKNOWN"
	switch observed.Status {
	case "PENDING_DEPOSIT", "KNOWN_DEPOSIT_TX":
		state = "WAITING"
	case "PROCESSING":
		state = "PROCESSING"
	case "INCOMPLETE_DEPOSIT":
		state = "INCOMPLETE"
	case "SUCCESS":
		state = "PROVIDER_SUCCESS"
	case "REFUNDED":
		state = "PROVIDER_REFUNDED"
	case "FAILED":
		state = "FAILED"
	}
	deliveryHash, refundHash := "", ""
	var proof *model.Receipt
	if state == "PROVIDER_SUCCESS" || state == "PROVIDER_REFUNDED" {
		account, asset, minimum := record.Binding.Target, record.Binding.TargetAsset, q.Quote.MinAmountOut
		candidates := observed.SwapDetails.DestinationChainTxHashes
		if state == "PROVIDER_REFUNDED" {
			account, asset, minimum = record.Binding.Source, record.Binding.SourceAsset, q.Quote.AmountIn
			candidates = observed.SwapDetails.OriginChainTxHashes
			if q.Quote.RefundFee != "" {
				input, _ := amount.Atomic(minimum)
				fee, _ := amount.Atomic(q.Quote.RefundFee)
				if fee != nil && input.Cmp(fee) > 0 {
					minimum = input.Sub(input, fee).String()
				}
			}
		}
		proof, awaitingFinality, err = c.verifyIntentsReceipt(ctx, account, asset, minimum, record.Binding.CreatedAt, candidates)
		if err == nil && proof != nil {
			if state == "PROVIDER_SUCCESS" {
				state, deliveryHash = "CONFIRMED", proof.Identity
			} else {
				state, refundHash = "REFUNDED", proof.Identity
			}
		}
	}
	if err = c.childCallAt(epoch, "intentsObserve", struct {
		ID           string         `json:"id"`
		State        string         `json:"state"`
		Provider     string         `json:"provider"`
		DeliveryHash string         `json:"deliveryHash"`
		RefundHash   string         `json:"refundHash"`
		Receipt      *model.Receipt `json:"receipt,omitempty"`
	}{id, state, observed.Status, deliveryHash, refundHash, proof}, nil); err != nil {
		return false, false, err
	}
	record.State, record.ProviderStatus, record.DeliveryHash, record.RefundHash, record.Receipt = state, observed.Status, deliveryHash, refundHash, proof
	record.UpdatedAt = c.intentsClock().Unix()
	return false, awaitingFinality, nil
}

func (c *core) verifyIntentsReceipt(ctx context.Context, account model.Account, asset model.Asset, minimum string, since int64, candidates []oneclick.TransactionDetails) (*model.Receipt, bool, error) {
	if len(candidates) == 0 || len(candidates) > 32 {
		return nil, false, nil
	}
	adapter, err := c.adapter(account.Network)
	if err != nil {
		return nil, false, err
	}
	if verifier, ok := adapter.(model.IncomingVerifier); ok {
		awaitingFinality := false
		for _, candidate := range candidates {
			receipt, err := verifier.VerifyIncoming(ctx, account, asset, candidate.Hash)
			if err != nil {
				continue
			}
			if intents.ReceiptMatches(receipt, candidate.Hash, account, asset, minimum, since) {
				return &receipt, false, nil
			}
			awaitingFinality = awaitingFinality || intents.ReceiptAwaitsFinality(receipt, candidate.Hash, account, asset, minimum, since)
		}
		if awaitingFinality {
			return nil, true, nil
		}
	}
	history, ok := adapter.(model.HistoryPager)
	if !ok {
		return nil, false, nil
	}
	cursor := ""
	seen := map[string]bool{}
	for pageIndex := 0; pageIndex < 8; pageIndex++ {
		page, err := history.HistoryPage(ctx, account, cursor)
		if err != nil {
			return nil, false, err
		}
		if len(page.Entries) > 256 {
			return nil, false, ipc.NewRequestError("CHAIN_DATA_INVALID")
		}
		for _, receipt := range page.Entries {
			for _, candidate := range candidates {
				if intents.ReceiptMatches(receipt, candidate.Hash, account, asset, minimum, since) {
					copy := receipt
					return &copy, false, nil
				}
			}
		}
		if page.NextCursor == "" {
			break
		}
		if seen[page.NextCursor] || len(page.NextCursor) > 4096 {
			return nil, false, ipc.NewRequestError("CHAIN_DATA_INVALID")
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	return nil, false, nil
}

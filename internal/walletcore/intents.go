package walletcore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strconv"
	"time"

	"localwallet/internal/amount"
	"localwallet/internal/intents"
	"localwallet/internal/intents/oneclick"
	"localwallet/internal/intents/routes"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
	"localwallet/internal/vault"
)

func intentsReadMethod(method string) bool {
	return method == "intentsAssets" || method == "intentsQuote" || method == "intentsList" || method == "intentsStatus"
}
func (c *core) intentsClock() time.Time {
	if c.intentsNow != nil {
		return c.intentsNow()
	}
	return time.Now()
}
func (c *core) intentsClient() intentsAPI {
	if c.newIntents != nil {
		return c.newIntents()
	}
	return oneclick.New()
}
func intentsError(err error) error {
	if err == nil {
		return nil
	}
	var api *oneclick.APIError
	if errors.Is(err, oneclick.ErrInvalidSignature) {
		return ipc.NewRequestError("INTENTS_SIGNATURE_INVALID")
	}
	if errors.Is(err, oneclick.ErrInvalidResponse) {
		return ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	if errors.As(err, &api) {
		switch api.HTTPStatus {
		case 429:
			return ipc.NewRequestError("PROVIDER_RATE_LIMITED")
		case 408, 504:
			return ipc.NewRequestError("NETWORK_TIMEOUT")
		case 400, 422:
			return ipc.NewRequestError("INTENTS_ROUTE_UNAVAILABLE")
		default:
			return ipc.NewRequestError("PROVIDER_UNAVAILABLE")
		}
	}
	if errors.Is(err, context.Canceled) {
		return ipc.NewRequestError("REQUEST_CANCELLED")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ipc.NewRequestError("NETWORK_TIMEOUT")
	}
	return ipc.NewRequestError("PROVIDER_UNAVAILABLE")
}
func (c *core) intentsAsset(accountID, assetID string) (model.Account, model.Asset, model.Adapter, error) {
	a, err := c.account(accountID)
	if err != nil || a.Hidden {
		return a, model.Asset{}, nil, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	adapter, err := c.adapter(a.Network)
	if err != nil {
		return a, model.Asset{}, nil, err
	}
	for _, n := range adapter.Networks() {
		if n.ID == a.Network && !n.Testnet {
			for _, asset := range n.Assets {
				if asset.ID == assetID {
					return a, asset, adapter, nil
				}
			}
		}
	}
	return a, model.Asset{}, nil, ipc.NewRequestError("INTENTS_ROUTE_UNAVAILABLE")
}
func (c *core) intentsSessionAt(epoch uint64) (*intentsSession, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active || c.epoch != epoch || c.child.Environment != "mainnet" {
		return nil, ipc.NewRequestError("INTENTS_MAINNET_REQUIRED")
	}
	if c.intents == nil {
		c.intents = &intentsSession{epoch: epoch, drafts: map[string]*intentsDraft{}, poll: map[string]time.Time{}, attempts: map[string]int{}}
		ctx, cancel := context.WithCancel(context.Background())
		c.intents.cancel = cancel
		go c.intents.cleanObservations(ctx)
	}
	return c.intents, nil
}
func (c *core) intentsCatalogue(ctx context.Context, s *intentsSession, api intentsAPI) ([]oneclick.Token, error) {
	if len(s.catalogue) > 0 && c.intentsClock().Sub(s.observed) < 5*time.Minute {
		return s.catalogue, nil
	}
	tokens, err := api.Tokens(ctx)
	if err != nil {
		return nil, intentsError(err)
	}
	s.catalogue, s.observed = append([]oneclick.Token(nil), tokens...), c.intentsClock()
	return s.catalogue, nil
}
func (c *core) intentsAt(m ipc.Message, epoch uint64) (any, error) {
	s, err := c.intentsSessionAt(epoch)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ctx, cancel := c.networkContextAt(45*time.Second, epoch)
	if intentsReadMethod(m.Method) {
		cancel()
		ctx, cancel = c.historyContextAt(45*time.Second, epoch, m.Session)
	}
	defer cancel()
	if ctx.Err() != nil {
		return nil, intentsError(ctx.Err())
	}
	api := c.intentsClient()
	switch m.Method {
	case "intentsAssets":
		if strictjson.Decode(m.Body, &struct{}{}) != nil {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		tokens, err := c.intentsCatalogue(ctx, s, api)
		if err != nil {
			return nil, err
		}
		result := intentsAssetsResult{Assets: []intentsAsset{}, ObservedAt: s.observed.Unix()}
		for _, adapter := range c.adaptersSnapshot() {
			for _, n := range adapter.Networks() {
				if n.Testnet {
					continue
				}
				for _, asset := range n.Assets {
					r := routes.Resolve(n.ID, asset, tokens)
					reason := r.SourceReason.Message()
					if reason == "" && !r.Refund {
						reason = r.RefundReason.Message()
					}
					if reason == "" && !r.Receive {
						reason = r.ReceiveReason.Message()
					}
					result.Assets = append(result.Assets, intentsAsset{AssetID: asset.ID, Network: n.ID, Symbol: asset.Symbol, Decimals: asset.Decimals, Enabled: r.Source && r.Refund || r.Receive, Reason: reason, Send: r.Source, Receive: r.Receive, Refund: r.Refund})
				}
			}
		}
		return result, nil
	case "intentsQuote":
		var request intentsQuoteRequest
		if strictjson.Decode(m.Body, &request) != nil {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		return c.quoteIntents(ctx, epoch, s, api, request)
	case "intentsList":
		var pageRequest struct {
			Cursor strictjson.Text `json:"cursor,omitempty"`
		}
		if strictjson.Decode(m.Body, &pageRequest) != nil {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		records, err := c.savedIntents(epoch)
		if err != nil {
			return nil, err
		}
		result := struct {
			Swaps      []intentsFlow `json:"swaps"`
			NextCursor string        `json:"nextCursor"`
		}{Swaps: []intentsFlow{}}
		offset := 0
		if pageRequest.Cursor != "" {
			offset, err = strconv.Atoi(string(pageRequest.Cursor))
			if err != nil || strconv.Itoa(offset) != string(pageRequest.Cursor) || offset < 0 || offset > len(records) {
				return nil, ipc.NewRequestError("INVALID_ARGUMENT")
			}
		}
		for index := len(records) - 1 - offset; index >= 0 && len(result.Swaps) < 100; index-- {
			view, err := c.intentsView(epoch, records[index])
			if err != nil {
				return nil, err
			}
			result.Swaps = append(result.Swaps, view)
		}
		if offset+len(result.Swaps) < len(records) {
			result.NextCursor = strconv.Itoa(offset + len(result.Swaps))
		}
		return result, nil
	case "intentsReview", "intentsStatus":
		var request struct {
			ID strictjson.Text `json:"id"`
		}
		if strictjson.Decode(m.Body, &request) != nil || len(request.ID) != 32 || !lowerHex(string(request.ID)) {
			return nil, ipc.NewRequestError("INVALID_ARGUMENT")
		}
		if m.Method == "intentsReview" {
			return c.reviewIntents(ctx, epoch, s, api, string(request.ID))
		}
		return c.statusIntents(ctx, epoch, s, api, string(request.ID))
	}
	return nil, ipc.NewRequestError("INVALID_ARGUMENT")
}
func (c *core) quoteIntents(ctx context.Context, epoch uint64, s *intentsSession, api intentsAPI, request intentsQuoteRequest) (intentsFlow, error) {
	source, input, _, err := c.intentsAsset(request.SourceAccountID, request.SourceAssetID)
	if err != nil {
		return intentsFlow{}, err
	}
	target, output, _, err := c.intentsAsset(request.TargetAccountID, request.TargetAssetID)
	if err != nil {
		return intentsFlow{}, err
	}
	atomic, err := amount.Parse(request.Amount, input.Decimals)
	slip, slipErr := amount.Parse(request.Slippage, 2)
	bps, bpsErr := strconv.Atoi(slip)
	if err != nil || atomic == "0" || slipErr != nil || bpsErr != nil || bps > 5000 {
		return intentsFlow{}, ipc.NewRequestError("INVALID_ARGUMENT")
	}
	tokens, err := c.intentsCatalogue(ctx, s, api)
	if err != nil {
		return intentsFlow{}, err
	}
	from, to := routes.Resolve(source.Network, input, tokens), routes.Resolve(target.Network, output, tokens)
	if routes.ValidatePair(from, to) != nil {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_ROUTE_UNAVAILABLE")
	}
	now := c.intentsClock()
	deadline := now.Add(2 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	qreq := oneclick.QuoteRequest{Dry: true, SwapType: "EXACT_INPUT", SlippageTolerance: bps, OriginAsset: from.Token.AssetID, DepositType: "ORIGIN_CHAIN", DestinationAsset: to.Token.AssetID, Amount: atomic, RefundTo: source.Address, RefundType: "ORIGIN_CHAIN", Recipient: target.Address, RecipientType: "DESTINATION_CHAIN", Deadline: deadline, Confidentiality: "public", DepositMode: "SIMPLE"}
	q, err := api.Quote(ctx, qreq)
	if err != nil {
		return intentsFlow{}, intentsError(err)
	}
	if err = c.validateIntentsQuote(q, qreq); err != nil {
		return intentsFlow{}, err
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return intentsFlow{}, err
	}
	view := intentsFlow{ID: hex.EncodeToString(id[:]), State: "PREVIEW", SourceAccountID: source.ID, SourceAssetID: input.ID, TargetAccountID: target.ID, TargetAssetID: output.ID, SourceCoin: input.Symbol, TargetCoin: output.Symbol, Amount: request.Amount, Slippage: request.Slippage, RecipientAddress: target.Address, RefundAddress: source.Address, ExpiresAt: now.Add(time.Minute).Unix(), GasFee: "Calculated for the exact deposit at Review", Costs: []string{"Provider/solver/bridge delivery costs are included in the quote; no app fee.", "The public API may include an additional 0.25% infrastructure fee. Refunds can deduct network costs."}, Message: "Indicative dry quote only. Review obtains fresh executable terms and exact source gas, then asks for native approval. No payment is prepared or authorized."}
	view.ExpectedOutput, err = amount.Format(q.Quote.AmountOut, output.Decimals)
	if err != nil {
		return intentsFlow{}, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	view.MinimumOutput, err = amount.Format(q.Quote.MinAmountOut, output.Decimals)
	if err != nil {
		return intentsFlow{}, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	for key, draft := range s.drafts {
		// Funded/reviewed payments have an atomic encrypted record, which
		// Status searches before this preview cache. Expired failed reviews
		// must not consume preview slots for the rest of an unlocked session.
		if draft.view.ExpiresAt < now.Unix() {
			delete(s.drafts, key)
		}
	}
	if len(s.drafts) >= 32 {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	s.drafts[view.ID] = &intentsDraft{view: view, request: request, source: source, target: target, input: input, output: output, quote: q, created: now}
	return view, nil
}
func (c *core) savedIntents(epoch uint64) ([]vault.IntentsSwap, error) {
	result := []vault.IntentsSwap{}
	cursor := ""
	seen := map[string]bool{}
	for pageNumber := 0; pageNumber < 1000; pageNumber++ {
		var page struct {
			Swaps      []vault.IntentsSwap `json:"swaps"`
			NextCursor string              `json:"nextCursor"`
		}
		if err := c.childCallAt(epoch, "intentsSaved", struct {
			Cursor string `json:"cursor,omitempty"`
		}{cursor}, &page); err != nil {
			return nil, err
		}
		if page.Swaps == nil || len(page.Swaps) > 4 || len(result)+len(page.Swaps) > 1000 || page.NextCursor != "" && (seen[page.NextCursor] || len(page.Swaps) == 0) {
			return nil, ipc.NewRequestError("INTENTS_STATE_INVALID")
		}
		result = append(result, page.Swaps...)
		if page.NextCursor == "" {
			return result, nil
		}
		seen[page.NextCursor] = true
		cursor = page.NextCursor
	}
	return nil, ipc.NewRequestError("INTENTS_STATE_INVALID")
}
func (c *core) intentsOperation(epoch uint64, id string) (journal.Operation, error) {
	var op journal.Operation
	err := c.childCallAt(epoch, "operation", map[string]string{"id": id}, &op)
	return op, err
}

func (c *core) reviewIntents(ctx context.Context, epoch uint64, s *intentsSession, api intentsAPI, id string) (intentsFlow, error) {
	draft := s.drafts[id]
	if draft == nil || draft.started || draft.view.ExpiresAt <= c.intentsClock().Unix() {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_QUOTE_EXPIRED")
	}
	// A known earlier reservation must not consume this dry preview or allocate
	// an executable deposit address. An explicit Review may check the exact
	// earlier submitted payment once, without signing, resending or cancelling it.
	{
		account, asset, _, err := c.intentsAsset(draft.source.ID, draft.input.ID)
		if err != nil {
			return intentsFlow{}, err
		}
		if account.Address != draft.source.Address || asset != draft.input {
			return intentsFlow{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
		}
		reservation, err := c.swapPaymentReservationAt(epoch, account)
		if err != nil {
			return intentsFlow{}, ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
		}
		if reservation != nil {
			return intentsFlow{}, ipc.NewRequestError("PAYMENT_PENDING")
		}
	}
	c.selectIntentsIdle(epoch, draft.view)
	finishIdleRequest := c.beginSwapIdleRequest(epoch)
	defer finishIdleRequest()
	defer c.refreshIntentsIdleHold(epoch, id)
	draft.started = true
	// Once review starts, that identity cannot produce another payment even if
	// the response, approval or broadcast acknowledgement is lost.
	req := draft.quote.QuoteRequest
	req.Dry = false
	req.Deadline = c.intentsClock().Add(2 * time.Hour).UTC().Format("2006-01-02T15:04:05.000Z")
	q, err := api.Quote(ctx, req)
	if err != nil {
		draft.view.State = "FAILED"
		return intentsFlow{}, intentsError(err)
	}
	if err = c.validateIntentsQuote(q, req); err != nil {
		draft.view.State = "FAILED"
		return intentsFlow{}, err
	}
	tokens, err := c.intentsCatalogue(ctx, s, api)
	if err != nil {
		return intentsFlow{}, err
	}
	from, to := routes.Resolve(draft.source.Network, draft.input, tokens), routes.Resolve(draft.target.Network, draft.output, tokens)
	if routes.ValidatePair(from, to) != nil || routes.ValidateFunding(from, q.Quote.DepositAddress, q.Quote.DepositMemo) != nil {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_ROUTE_UNAVAILABLE")
	}
	expiry := intents.QuoteExpiry(q)
	if !time.Unix(expiry, 0).After(c.intentsClock().Add(intents.FundingMargin(draft.source.Network))) {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_QUOTE_EXPIRED")
	}
	account, asset, adapter, err := c.intentsAsset(draft.source.ID, draft.input.ID)
	if err != nil {
		return intentsFlow{}, err
	}
	if account.Address != draft.source.Address || asset != draft.input {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	// Keep the second check: another original can reserve this account while
	// the executable quote is in flight. Never infer availability from preview.
	reservation, err := c.accountPaymentReservationAt(epoch, account)
	if err != nil {
		return intentsFlow{}, ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
	}
	if reservation != nil {
		return intentsFlow{}, ipc.NewRequestError("PAYMENT_PENDING")
	}
	if err = c.checkIntentsStorage(ctx, account, asset, adapter); err != nil {
		return intentsFlow{}, err
	}
	target, output, targetAdapter, targetErr := c.intentsAsset(draft.target.ID, draft.output.ID)
	if targetErr != nil || target.Address != draft.target.Address || output != draft.output {
		return intentsFlow{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
	}
	if err = c.checkIntentsStorage(ctx, target, output, targetAdapter); err != nil {
		return intentsFlow{}, err
	}
	p, err := adapter.Prepare(ctx, account, model.Transfer{AccountID: account.ID, Asset: asset.ID, Recipient: q.Quote.DepositAddress, Amount: q.Quote.AmountIn, Memo: q.Quote.DepositMemo})
	if err != nil {
		draft.view.State = "FAILED"
		return intentsFlow{}, ipc.NewIntentsSourcePrepareError(ipc.PublicErrorCode(paymentQuoteError(err)))
	}
	// The adapter may bind its canonical ID into plan validation. Preserve it;
	// the public workflow ID is a separate identity, not a replacement plan ID.
	if p.ID == "" {
		p.ID = id
	}
	if p.Expires == 0 {
		p.Expires = c.intentsClock().Add(5 * time.Minute).Unix()
	}
	if adapter.ValidatePlan(p) != nil {
		draft.view.State = "FAILED"
		return intentsFlow{}, ipc.NewIntentsSourcePrepareError("CHAIN_DATA_INVALID")
	}
	strip := func(t oneclick.Token) oneclick.Token {
		t.Price = ""
		t.PriceUpdatedAt = ""
		t.CoinGeckoID = ""
		return t
	}
	b := intents.Binding{ID: id, PaymentID: p.ID, Source: account, Target: draft.target, SourceAsset: asset, TargetAsset: draft.output, OriginToken: strip(from.Token), DestinationToken: strip(to.Token), Request: req, Quote: q.Raw, QuoteDigest: intents.Digest(q.Raw), PlanDigest: journal.Digest(p), CreatedAt: c.intentsClock().Unix(), ExpiresAt: expiry}
	if err = c.childCallAt(epoch, "intentsPrepare", struct {
		Plan    model.Plan      `json:"plan"`
		Binding intents.Binding `json:"binding"`
	}{p, b}, nil); err != nil {
		return intentsFlow{}, err
	}
	delete(s.drafts, id)
	c.setSwapIdleHold(epoch, "intents/"+id, true)
	draft.view.State = "PREPARED"
	if _, err = c.paymentAt("sendIntentsDeposit", p.ID, epoch); err != nil {
		return intentsFlow{}, err
	}
	records, err := c.savedIntents(epoch)
	if err != nil {
		return intentsFlow{}, err
	}
	for _, record := range records {
		if record.Binding.ID == id {
			return c.intentsView(epoch, record)
		}
	}
	return intentsFlow{}, ipc.NewRequestError("INTENTS_STATE_INVALID")
}

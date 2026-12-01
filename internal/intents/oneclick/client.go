package oneclick

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"time"
	"unicode/utf8"

	"localwallet/internal/chains/chainutil"
)

const maxResponseBytes = 2 << 20

type Client struct {
	http   *http.Client
	now    func() time.Time
	verify func([]byte) (QuoteResponse, error)
}

func New() *Client {
	transport := &http.Transport{Proxy: nil, DialContext: (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext, TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12}, ForceAttemptHTTP2: true, MaxIdleConns: 4, MaxConnsPerHost: 4, IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 20 * time.Second, MaxResponseHeaderBytes: 16 << 10, DisableCompression: true}
	c, _ := NewWithTransport(transport)
	return c
}

// NewWithTransport accepts only trusted Go wiring, never an endpoint, credential,
// signer option or public-key override supplied by the renderer or wallet file.
func NewWithTransport(transport http.RoundTripper) (*Client, error) {
	if transport == nil {
		return nil, ErrInvalidRequest
	}
	return &Client{http: &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}, now: time.Now, verify: VerifyQuote}, nil
}
func (c *Client) Close() { c.http.CloseIdleConnections() }

func (c *Client) do(ctx context.Context, method, path string, query url.Values, value any) ([]byte, error) {
	var body io.Reader
	if value != nil {
		raw, e := json.Marshal(value)
		if e != nil {
			return nil, ErrInvalidRequest
		}
		body = bytes.NewReader(raw)
	}
	endpoint := Endpoint + path
	if len(query) > 0 {
		endpoint += "?" + query.Encode()
	}
	request, e := http.NewRequestWithContext(ctx, method, endpoint, body)
	if e != nil {
		return nil, ErrInvalidRequest
	}
	request.GetBody = nil // No transport-level POST replay after a lost response.
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", "CryptoWallet/1Click")
	if method == http.MethodPost {
		request.Header.Set("Content-Type", "application/json")
	}
	response, e := c.http.Do(request)
	if e != nil {
		return nil, ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, &APIError{HTTPStatus: response.StatusCode}
	}
	raw, e := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if e != nil || len(raw) > maxResponseBytes || !utf8.Valid(raw) || chainutil.CheckJSON(raw) != nil {
		return nil, ErrInvalidResponse
	}
	return raw, nil
}

func (c *Client) Tokens(ctx context.Context) ([]Token, error) {
	raw, e := c.do(ctx, "GET", "/v0/tokens", nil, nil)
	if e != nil {
		return nil, e
	}
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || rows == nil || len(rows) == 0 || len(rows) > 10000 {
		return nil, ErrInvalidResponse
	}
	result := make([]Token, 0, len(rows))
	seen := map[string]bool{}
	fields := []string{"assetId", "decimals", "blockchain", "symbol", "price", "priceUpdatedAt", "contractAddress", "coingeckoId"}
	for _, row := range rows {
		obj, e := jsonObject(row)
		if e != nil {
			return nil, e
		}
		var token Token
		if project(obj, fields, fields[:6], &token) != nil || !text(token.AssetID, 512, false) || seen[token.AssetID] || token.Decimals > 36 || !text(token.Blockchain, 64, false) || !text(token.Symbol, 40, false) || !text(token.ContractAddress, 256, true) || !text(token.CoinGeckoID, 128, true) {
			return nil, ErrInvalidResponse
		}
		price, e := token.Price.Float64()
		if e != nil || price < 0 || math.IsInf(price, 0) || math.IsNaN(price) {
			return nil, ErrInvalidResponse
		}
		if _, e = instant(token.PriceUpdatedAt); e != nil {
			return nil, e
		}
		seen[token.AssetID] = true
		result = append(result, token)
	}
	return result, nil
}

func (c *Client) Quote(ctx context.Context, request QuoteRequest) (QuoteResponse, error) {
	if e := validateRequest(request, c.now()); e != nil {
		return QuoteResponse{}, e
	}
	request, e := canonicalRequest(request)
	if e != nil {
		return QuoteResponse{}, e
	}
	raw, e := c.do(ctx, "POST", "/v0/quote", nil, request)
	if e != nil {
		return QuoteResponse{}, e
	}
	response, e := c.verify(raw)
	if e != nil {
		return QuoteResponse{}, e
	}
	if e = validateQuoteBound(response, request, c.now()); e != nil {
		return QuoteResponse{}, e
	}
	return response, nil
}

func parseTransactions(raw json.RawMessage) ([]TransactionDetails, error) {
	var rows []json.RawMessage
	if json.Unmarshal(raw, &rows) != nil || len(rows) > 128 {
		return nil, ErrInvalidResponse
	}
	result := make([]TransactionDetails, 0, len(rows))
	for _, row := range rows {
		obj, e := jsonObject(row)
		if e != nil {
			return nil, e
		}
		var tx TransactionDetails
		if project(obj, []string{"hash", "explorerUrl"}, []string{"hash"}, &tx) != nil || !text(tx.Hash, 256, false) || !text(tx.ExplorerURL, 2048, true) {
			return nil, ErrInvalidResponse
		}
		if tx.ExplorerURL != "" {
			u, e := url.Parse(tx.ExplorerURL)
			if e != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
				return nil, ErrInvalidResponse
			}
		}
		result = append(result, tx)
	}
	return result, nil
}

func (c *Client) parseStatus(raw []byte, address, memo string) (StatusResponse, error) {
	var result StatusResponse
	root, e := jsonObject(raw)
	if e != nil {
		return result, e
	}
	if project(root, []string{"correlationId", "status", "updatedAt"}, []string{"correlationId", "status", "updatedAt"}, &result) != nil || !text(result.CorrelationID, 128, false) {
		return result, ErrInvalidResponse
	}
	result.QuoteResponse, e = c.verify(root["quoteResponse"])
	if e != nil {
		return StatusResponse{}, e
	}
	quote := result.QuoteResponse
	if quote.QuoteRequest.Dry || quote.Quote.DepositAddress != address || quote.Quote.DepositMemo != memo {
		return StatusResponse{}, ErrInvalidResponse
	}
	switch result.Status {
	case "KNOWN_DEPOSIT_TX", "PENDING_DEPOSIT", "INCOMPLETE_DEPOSIT", "PROCESSING", "SUCCESS", "REFUNDED", "FAILED":
	default:
		return StatusResponse{}, ErrInvalidResponse
	}
	if _, e = instant(result.UpdatedAt); e != nil {
		return StatusResponse{}, e
	}
	details, e := jsonObject(root["swapDetails"])
	if e != nil {
		return StatusResponse{}, e
	}
	fields := []string{"intentHashes", "nearTxHashes", "amountIn", "amountOut", "refundedAmount", "depositedAmount", "withdrawFee", "refundReason"}
	if project(details, fields, nil, &result.SwapDetails) != nil {
		return StatusResponse{}, ErrInvalidResponse
	}
	s := &result.SwapDetails
	for _, value := range []string{s.AmountIn, s.AmountOut, s.RefundedAmount, s.DepositedAmount, s.WithdrawFee} {
		if value != "" && !integer(value, false) {
			return StatusResponse{}, ErrInvalidResponse
		}
	}
	if !text(s.RefundReason, 512, true) || len(s.IntentHashes) > 128 || len(s.NEARTxHashes) > 128 {
		return StatusResponse{}, ErrInvalidResponse
	}
	for _, hash := range append(append([]string{}, s.IntentHashes...), s.NEARTxHashes...) {
		if !text(hash, 256, false) {
			return StatusResponse{}, ErrInvalidResponse
		}
	}
	if s.OriginChainTxHashes, e = parseTransactions(details["originChainTxHashes"]); e != nil {
		return StatusResponse{}, e
	}
	if s.DestinationChainTxHashes, e = parseTransactions(details["destinationChainTxHashes"]); e != nil {
		return StatusResponse{}, e
	}
	result.Raw = bytes.Clone(raw)
	return result, nil
}

func (c *Client) Status(ctx context.Context, address, memo string) (StatusResponse, error) {
	if !text(address, 256, false) || !text(memo, 512, true) {
		return StatusResponse{}, ErrInvalidRequest
	}
	query := url.Values{"depositAddress": {address}}
	if memo != "" {
		query.Set("depositMemo", memo)
	}
	raw, e := c.do(ctx, "GET", "/v0/status", query, nil)
	if e != nil {
		return StatusResponse{}, e
	}
	return c.parseStatus(raw, address, memo)
}
func (c *Client) SubmitDeposit(ctx context.Context, submission DepositSubmission) (StatusResponse, error) {
	if !text(submission.DepositAddress, 256, false) || !text(submission.Memo, 512, true) || !text(submission.TxHash, 256, false) || !text(submission.NearSenderAccount, 64, true) {
		return StatusResponse{}, ErrInvalidRequest
	}
	raw, e := c.do(ctx, "POST", "/v0/deposit/submit", nil, submission)
	if e != nil {
		return StatusResponse{}, e
	}
	return c.parseStatus(raw, submission.DepositAddress, submission.Memo)
}

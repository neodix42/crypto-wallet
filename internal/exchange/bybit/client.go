package bybit

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"localwallet/internal/chains/chainutil"
)

const maxResponseBytes = 1 << 20

type Client struct {
	endpoint      string
	authorize     Authorizer
	http          *http.Client
	now           func() time.Time
	clockMu       sync.Mutex
	clockOffsetMS int64
	clockAt       time.Time
}

// New never accepts arbitrary endpoints, environment proxies, cookies, or
// redirects. The secret-owning signer supplies only this request's signature.
func New(endpoint string, authorize Authorizer) (*Client, error) {
	transport := &http.Transport{
		Proxy:             nil,
		DialContext:       (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		TLSClientConfig:   &tls.Config{MinVersion: tls.VersionTLS12},
		ForceAttemptHTTP2: true, MaxIdleConns: 4, MaxConnsPerHost: 4,
		IdleConnTimeout: 60 * time.Second, TLSHandshakeTimeout: 10 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second, MaxResponseHeaderBytes: 16 << 10,
		DisableCompression: true,
	}
	return NewWithTransport(endpoint, authorize, transport)
}

// NewWithTransport permits trusted Go integrations to supply a transport while
// retaining the exact endpoint allowlist, bounded timeout and no-redirect policy.
// A transport is never an IPC or wallet-settings option.
func NewWithTransport(endpoint string, authorize Authorizer, transport http.RoundTripper) (*Client, error) {
	if ValidateEndpoint(endpoint) != nil || transport == nil {
		return nil, ErrInvalidRequest
	}
	return &Client{endpoint: endpoint, authorize: authorize, now: time.Now,
		http: &http.Client{Transport: transport, Timeout: 15 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (c *Client) Close()           { c.http.CloseIdleConnections() }
func (c *Client) Endpoint() string { return c.endpoint }

// APIError contains only numeric status information. Untrusted response text,
// HTTP error bodies and request headers are never propagated into logs or UI.
type APIError struct {
	Code       int64
	HTTPStatus int
}

func (e *APIError) Error() string {
	if e.HTTPStatus != 0 {
		return "Bybit rejected request (HTTP " + strconv.Itoa(e.HTTPStatus) + ")"
	}
	return "Bybit rejected request (code " + strconv.FormatInt(e.Code, 10) + ")"
}

// Keep the trusted authorizer's structural cause available for classification.
// Its text can contain private local context and must never enter diagnostics.
type authorizationError struct{ cause error }

func (*authorizationError) Error() string        { return ErrAuthorization.Error() }
func (e *authorizationError) Unwrap() error      { return e.cause }
func (*authorizationError) Is(target error) bool { return target == ErrAuthorization }

func (c *Client) do(ctx context.Context, method, path string, query url.Values, value any, private bool, out any) error {
	return c.doWithReadProof(ctx, method, path, query, value, private, out, nil)
}

func (c *Client) doWithReadProof(ctx context.Context, method, path string, query url.Values, value any, private bool, out any, proof *signedReadProof) error {
	if private && method == "POST" {
		c.clockMu.Lock()
		age := c.now().Sub(c.clockAt)
		stale := !c.clockAt.IsZero() && (age < 0 || age >= clockObservationTTL)
		c.clockMu.Unlock()
		// Approval may have remained open beyond the observation's lifetime.
		// Refresh before consuming mutation authority, never after submission.
		if stale {
			if err := c.syncServerTime(ctx); err != nil {
				return err
			}
		}
	}
	err := c.doOnce(ctx, method, path, query, value, private, out, proof)
	var api *APIError
	// Only a read may recover from a timestamp rejection. A POST may already
	// have consumed its one-use signer authority and is never signed or sent twice.
	if private && method == "GET" && !errors.Is(err, ErrAuthorization) && errors.As(err, &api) && api.Code == 10002 && c.syncServerTime(ctx) == nil {
		return c.doOnce(ctx, method, path, query, value, private, out, proof)
	}
	return err
}

func (c *Client) doOnce(ctx context.Context, method, path string, query url.Values, value any, private bool, out any, proof *signedReadProof) error {
	payload := query.Encode()
	if method == "POST" {
		b, e := json.Marshal(value)
		if e != nil {
			return ErrInvalidRequest
		}
		payload = string(b)
	}
	authRequest := AuthRequest{Endpoint: c.endpoint, Method: method, Path: path, Payload: payload, ReceiveWindowMS: 5000}
	if private {
		c.clockMu.Lock()
		// Sample after acquiring the observation lock: another request may have
		// just published a correction whose clockAt is later than a sample
		// taken before waiting. A POST must not drop that new correction.
		local := c.now()
		authRequest.TimestampMS = local.UnixMilli()
		if age := local.Sub(c.clockAt); !c.clockAt.IsZero() && age >= 0 && age < clockObservationTTL {
			authRequest.LocalTimestampMS = authRequest.TimestampMS
			authRequest.TimestampMS += c.clockOffsetMS
		}
		c.clockMu.Unlock()
	} else {
		authRequest.TimestampMS = c.now().UnixMilli()
	}
	if ValidateAuthRequest(authRequest) != nil {
		return ErrInvalidRequest
	}
	endpoint := c.endpoint + path
	var body io.Reader
	if method == "GET" && payload != "" {
		endpoint += "?" + payload
	}
	if method == "POST" {
		body = strings.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return ErrInvalidRequest
	}
	req.GetBody = nil // No automatic replay of a state-changing operation.
	req.Header.Set("Accept", "application/json")
	if method == "POST" {
		req.Header.Set("Content-Type", "application/json")
	}
	var readProof signedReadProof
	if private {
		if c.authorize == nil {
			return ErrAuthorization
		}
		a, e := c.authorize(ctx, authRequest)
		if e != nil {
			return &authorizationError{cause: e}
		}
		if !identifier(a.APIKey, 128) || len(a.Signature) != 64 {
			return ErrAuthorization
		}
		signature, e := hex.DecodeString(a.Signature)
		if e != nil || len(signature) != 32 || strings.ToLower(a.Signature) != a.Signature {
			return ErrAuthorization
		}
		req.Header.Set("X-BAPI-API-KEY", a.APIKey)
		req.Header.Set("X-BAPI-SIGN", a.Signature)
		req.Header.Set("X-BAPI-TIMESTAMP", strconv.FormatInt(authRequest.TimestampMS, 10))
		req.Header.Set("X-BAPI-RECV-WINDOW", "5000")
		if method == "GET" && proof != nil {
			readProof = newSignedReadProof(c.endpoint, a.APIKey)
		}
		defer req.Header.Del("X-BAPI-API-KEY")
		defer req.Header.Del("X-BAPI-SIGN")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &APIError{HTTPStatus: resp.StatusCode}
	}
	responseLimit := maxResponseBytes
	if method == "GET" && path == "/v5/market/instruments-info" && query.Get("category") == "spot" && query.Get("symbol") == "" {
		responseLimit = 8 << 20 // The documented complete, nonpaginated catalogue only.
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, int64(responseLimit)+1))
	if err != nil || len(b) > responseLimit || !utf8.Valid(b) || chainutil.CheckJSON(b) != nil {
		return ErrInvalidResponse
	}
	var envelope struct {
		RetCode *int64          `json:"retCode"`
		Result  json.RawMessage `json:"result"`
	}
	if json.Unmarshal(b, &envelope) != nil || envelope.RetCode == nil {
		return ErrInvalidResponse
	}
	if *envelope.RetCode != 0 {
		return &APIError{Code: *envelope.RetCode}
	}
	result := bytes.TrimSpace(envelope.Result)
	if len(result) == 0 || result[0] != '{' || json.Unmarshal(result, out) != nil {
		return ErrInvalidResponse
	}
	if proof != nil {
		*proof = readProof
	}
	return nil
}

func (c *Client) get(ctx context.Context, path string, query url.Values, private bool, out any) error {
	return c.do(ctx, "GET", path, query, nil, private, out)
}
func pairQuery(symbol string) url.Values { return url.Values{"category": {"spot"}, "symbol": {symbol}} }
func cursorQuery(q url.Values, cursor string) url.Values {
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return q
}
func validCursor(s string) bool { return boundedText(s, 1024, true) }
func required(b []byte, names ...string) bool {
	var obj map[string]json.RawMessage
	if json.Unmarshal(b, &obj) != nil {
		return false
	}
	for _, name := range names {
		v, ok := obj[name]
		if !ok || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return false
		}
	}
	return true
}

func (c *Client) APIKeyInfo(ctx context.Context) (APIKeyInformation, error) {
	var raw json.RawMessage
	var info APIKeyInformation
	var proof signedReadProof
	if e := c.doWithReadProof(ctx, "GET", "/v5/user/query-api", nil, nil, true, &raw, &proof); e != nil {
		return info, e
	}
	if !required(raw, "userID", "readOnly", "isMaster", "uta", "permissions") || json.Unmarshal(raw, &info) != nil || info.UserID <= 0 || (info.ReadOnly != 0 && info.ReadOnly != 1) || (info.UTA != 0 && info.UTA != 1) || len(info.Permissions.Spot) > 16 || len(info.Permissions.Wallet) > 16 {
		return APIKeyInformation{}, ErrInvalidResponse
	}
	info.readProof = apiKeyReadProof{read: proof, userID: info.UserID}
	for _, permission := range append(append([]string(nil), info.Permissions.Spot...), info.Permissions.Wallet...) {
		if !identifier(permission, 64) {
			return APIKeyInformation{}, ErrInvalidResponse
		}
	}
	return info, nil
}

func (c *Client) CoinInfo(ctx context.Context, coin string) (Coin, error) {
	return c.coinInfo(ctx, coin, false)
}

// Deposit metadata does not authorize a withdrawal. Unknown withdrawal fees
// or limits must not prevent an independently verified on-chain deposit, and
// are never replaced by zero/unlimited defaults.
func (c *Client) CoinInfoForDeposit(ctx context.Context, coin string) (Coin, error) {
	return c.coinInfo(ctx, coin, true)
}

func (c *Client) coinInfo(ctx context.Context, coin string, depositOnly bool) (Coin, error) {
	var raw json.RawMessage
	if e := c.get(ctx, "/v5/asset/coin/query-info", url.Values{"coin": {coin}}, true, &raw); e != nil {
		return Coin{}, e
	}
	var shape struct {
		Rows []struct {
			Name   string            `json:"name"`
			Coin   string            `json:"coin"`
			Chains []json.RawMessage `json:"chains"`
		} `json:"rows"`
	}
	if json.Unmarshal(raw, &shape) != nil {
		return Coin{}, &CoinMetadataError{Field: "IDENTITY"}
	}
	if len(shape.Rows) != 1 || shape.Rows[0].Coin != coin || !boundedText(shape.Rows[0].Name, 120, false) || len(shape.Rows[0].Chains) == 0 || len(shape.Rows[0].Chains) > 128 {
		return Coin{}, ErrInvalidResponse
	}
	result := Coin{Name: shape.Rows[0].Name, Coin: coin, InvalidChains: map[string]string{}, InvalidChainIdentities: map[string]UnidentifiedChain{}}
	seen := map[string]bool{}
	validCount := 0
	for _, rawChain := range shape.Rows[0].Chains {
		// A missing service identifier cannot authorize a request. Preserve its
		// independent identity evidence so route matching can still reject a
		// possible competing network while ignoring a provably foreign row.
		var identity struct {
			Chain           json.RawMessage `json:"chain"`
			ChainType       json.RawMessage `json:"chainType"`
			ContractAddress json.RawMessage `json:"contractAddress"`
		}
		var name string
		if json.Unmarshal(rawChain, &identity) != nil || !required(rawChain, "chain") || json.Unmarshal(identity.Chain, &name) != nil || !identifier(name, 40) {
			result.UnidentifiedChains = append(result.UnidentifiedChains, unidentifiedChain(identity.ChainType, identity.ContractAddress))
			continue
		}
		if seen[name] {
			return Coin{}, &CoinMetadataError{Field: "DUPLICATE_CHAIN"}
		}
		seen[name] = true
		var chain Chain
		var decodeErr error
		if depositOnly {
			chain, decodeErr = depositChain(rawChain)
		} else {
			decodeErr = json.Unmarshal(rawChain, &chain)
		}
		if decodeErr != nil {
			// Retain independently decoded route identity for ambiguity checks.
			// A malformed alternate route must not make a competing valid row
			// win by losing its matching label/contract. No limits or flags from
			// the partial decode can authorize a deposit or withdrawal.
			chain = Chain{Chain: name}
			if json.Unmarshal(identity.ChainType, &chain.ChainType) != nil || !boundedText(chain.ChainType, 120, false) {
				chain.ChainType = ""
			}
			if json.Unmarshal(identity.ContractAddress, &chain.ContractAddress) != nil || !boundedText(chain.ContractAddress, 256, true) {
				chain.ContractAddress = ""
			}
			result.Chains = append(result.Chains, chain)
			result.InvalidChains[name] = "IDENTITY"
			result.InvalidChainIdentities[name] = unidentifiedChain(identity.ChainType, identity.ContractAddress)
			continue
		}
		result.Chains = append(result.Chains, chain)
		field := ""
		switch {
		case !required(rawChain, "chainType", "contractAddress") || !boundedText(chain.ChainType, 120, false) || !boundedText(chain.ContractAddress, 256, true):
			field = "IDENTITY"
		case chain.ChainDeposit != "0" && chain.ChainDeposit != "1" || !depositOnly && chain.ChainWithdraw != "0" && chain.ChainWithdraw != "1":
			field = "FLAGS"
		case !decimal(chain.DepositMin, false):
			field = "DEPOSIT_LIMIT"
		case !depositOnly && (!decimal(chain.WithdrawMin, false) || (chain.WithdrawFee != "" && !decimal(chain.WithdrawFee, false)) || !decimal(chain.WithdrawPercentageFee, false) || chain.WithdrawMax != "-1" && !decimal(chain.WithdrawMax, false)):
			field = "WITHDRAWAL_LIMIT"
		}
		precision, e := strconv.ParseUint(chain.MinAccuracy, 10, 8)
		if field == "" && (e != nil || precision > 36 || strconv.FormatUint(precision, 10) != chain.MinAccuracy) {
			field = "PRECISION"
		}
		for _, count := range []string{chain.Confirmation, chain.SafeConfirmNumber} {
			if _, e := chainutil.Uint(count, 64); field == "" && e != nil {
				field = "CONFIRMATIONS"
			}
		}
		if field != "" {
			result.InvalidChains[chain.Chain] = field
			result.InvalidChainIdentities[chain.Chain] = unidentifiedChain(identity.ChainType, identity.ContractAddress)
		} else {
			validCount++
		}
	}
	if validCount == 0 {
		field := "IDENTITY"
		if len(result.Chains) != 0 {
			field = result.InvalidChains[result.Chains[0].Chain]
		}
		return Coin{}, &CoinMetadataError{Field: field}
	}
	return result, nil
}

func (c *Client) DepositAddress(ctx context.Context, coin, chain string) (Deposit, error) {
	var result struct {
		Coin   string            `json:"coin"`
		Chains []json.RawMessage `json:"chains"`
	}
	if e := c.get(ctx, "/v5/asset/deposit/query-address", url.Values{"coin": {coin}, "chainType": {chain}}, true, &result); e != nil {
		return Deposit{}, e
	}
	if result.Coin != coin || len(result.Chains) != 1 {
		return Deposit{}, ErrInvalidResponse
	}
	var d Deposit
	if !required(result.Chains[0], "chain", "chainType", "addressDeposit", "tagDeposit", "contractAddress", "batchReleaseLimit") || json.Unmarshal(result.Chains[0], &d) != nil {
		return Deposit{}, ErrInvalidResponse
	}
	d.MemoPresent = true
	if d.Chain != chain || !boundedText(d.Address, 256, false) || !boundedText(d.Tag, 120, true) || !boundedText(d.ChainType, 120, false) || !boundedText(d.ContractAddress, 256, true) || (d.BatchReleaseLimit != "-1" && !decimal(d.BatchReleaseLimit, false)) {
		return Deposit{}, ErrInvalidResponse
	}
	return d, nil
}

func (c *Client) SpotInstrument(ctx context.Context, symbol string) (Instrument, error) {
	if !symbolName(symbol) {
		return Instrument{}, ErrInvalidRequest
	}
	return c.VenueSpotInstrument(ctx, symbol)
}

func (c *Client) VenueSpotInstrument(ctx context.Context, symbol string) (Instrument, error) {
	var r struct {
		Category string       `json:"category"`
		List     []Instrument `json:"list"`
	}
	if e := c.get(ctx, "/v5/market/instruments-info", pairQuery(symbol), false, &r); e != nil {
		return Instrument{}, e
	}
	if r.Category == "spot" && r.List != nil && len(r.List) == 0 {
		return Instrument{}, ErrNotListed
	}
	if r.Category != "spot" || len(r.List) != 1 {
		return Instrument{}, ErrInvalidResponse
	}
	i := r.List[0]
	if i.Symbol != symbol || !validVenueSpotInstrument(i) {
		return Instrument{}, ErrInvalidResponse
	}
	return i, nil
}
func (c *Client) SpotTicker(ctx context.Context, symbol string) (Ticker, error) {
	if !symbolName(symbol) {
		return Ticker{}, ErrInvalidRequest
	}
	return c.VenueSpotTicker(ctx, symbol)
}

func (c *Client) VenueSpotTicker(ctx context.Context, symbol string) (Ticker, error) {
	var r struct {
		Category string   `json:"category"`
		List     []Ticker `json:"list"`
	}
	if e := c.get(ctx, "/v5/market/tickers", pairQuery(symbol), false, &r); e != nil {
		return Ticker{}, e
	}
	if r.Category != "spot" || len(r.List) != 1 {
		return Ticker{}, ErrInvalidResponse
	}
	t := r.List[0]
	if t.Symbol != symbol || !decimal(t.LastPrice, true) || !decimal(t.Bid1Price, true) || !decimal(t.Ask1Price, true) {
		return Ticker{}, ErrInvalidResponse
	}
	return t, nil
}
func (c *Client) SpotFeeRate(ctx context.Context, symbol string) (FeeRate, error) {
	if !symbolName(symbol) {
		return FeeRate{}, ErrInvalidRequest
	}
	return c.VenueSpotFeeRate(ctx, symbol)
}

func (c *Client) VenueSpotFeeRate(ctx context.Context, symbol string) (FeeRate, error) {
	var r struct {
		List []FeeRate `json:"list"`
	}
	if e := c.get(ctx, "/v5/account/fee-rate", pairQuery(symbol), true, &r); e != nil {
		return FeeRate{}, e
	}
	if len(r.List) != 1 || r.List[0].Symbol != symbol || !decimalRange(r.List[0].TakerFeeRate, 0, 100000000, 8) || !venueMakerFeeRate(r.List[0].MakerFeeRate) {
		return FeeRate{}, ErrInvalidResponse
	}
	return r.List[0], nil
}

func (c *Client) CreateOrder(ctx context.Context, order SpotOrder) (OrderAcknowledgement, error) {
	if ValidateSpotOrder(order) != nil {
		return OrderAcknowledgement{}, ErrInvalidRequest
	}
	return c.createVenueSpotOrder(ctx, order)
}

func (c *Client) CreateVenueSpotOrder(ctx context.Context, order SpotOrder, base, quote string) (OrderAcknowledgement, error) {
	if ValidateVenueSpotOrder(order, base, quote) != nil {
		return OrderAcknowledgement{}, ErrInvalidRequest
	}
	return c.createVenueSpotOrder(ctx, order)
}

func (c *Client) createVenueSpotOrder(ctx context.Context, order SpotOrder) (OrderAcknowledgement, error) {
	var r OrderAcknowledgement
	if e := c.do(ctx, "POST", "/v5/order/create", nil, order, true, &r); e != nil {
		return r, e
	}
	if !identifier(r.OrderID, 128) || r.OrderLinkID != order.OrderLinkID {
		return OrderAcknowledgement{}, ErrInvalidResponse
	}
	return r, nil
}
func (c *Client) FindOrder(ctx context.Context, symbol, linkID string) (*Order, error) {
	if !symbolName(symbol) {
		return nil, ErrInvalidRequest
	}
	return c.VenueFindOrder(ctx, symbol, linkID)
}

func (c *Client) VenueFindOrder(ctx context.Context, symbol, linkID string) (*Order, error) {
	q := pairQuery(symbol)
	q.Set("orderLinkId", linkID)
	for _, path := range []string{"/v5/order/realtime", "/v5/order/history"} {
		var r struct {
			Category       string  `json:"category"`
			List           []Order `json:"list"`
			NextPageCursor string  `json:"nextPageCursor"`
		}
		if e := c.get(ctx, path, q, true, &r); e != nil {
			return nil, spotResponseReadFailure(e)
		}
		// Both endpoints can include an opaque cursor beside one exact-ID
		// result. Validate that metadata without following it or weakening the
		// single original order's identity and economic checks below.
		if r.Category != "spot" {
			return nil, NewSpotResponseError("CATEGORY")
		}
		if r.List == nil || len(r.List) > 1 {
			return nil, NewSpotResponseError("PAGE")
		}
		if !validCursor(r.NextPageCursor) {
			return nil, NewSpotResponseError("CURSOR")
		}
		if len(r.List) == 0 {
			continue
		}
		o := r.List[0]
		unit := "baseCoin"
		if o.Side == "Buy" {
			unit = "quoteCoin"
		}
		if o.Symbol != symbol || o.OrderLinkID != linkID || !identifier(o.OrderID, 128) {
			return nil, NewSpotResponseError("IDENTITY")
		}
		if o.Side != "Buy" && o.Side != "Sell" {
			return nil, NewSpotResponseError("SIDE")
		}
		if o.OrderType != "Market" {
			return nil, NewSpotResponseError("ORDER_TYPE")
		}
		if o.MarketUnit != unit {
			return nil, NewSpotResponseError("MARKET_UNIT")
		}
		if o.IsLeverage != "0" {
			return nil, NewSpotResponseError("LEVERAGE")
		}
		for _, value := range []struct {
			field, value string
			positive     bool
		}{
			{"ORDER_QTY", o.Qty, true}, {"CUM_EXEC_QTY", o.CumExecQty, false}, {"CUM_EXEC_VALUE", o.CumExecValue, false},
		} {
			if !decimal(value.value, value.positive) {
				return nil, NewSpotResponseError(value.field)
			}
		}
		if o.CumExecFee != "" && !decimal(o.CumExecFee, false) {
			return nil, NewSpotResponseError("CUM_EXEC_FEE")
		}
		if o.AvgPrice != "" && !decimal(o.AvgPrice, false) {
			return nil, NewSpotResponseError("AVG_PRICE")
		}
		if !identifier(o.OrderStatus, 64) {
			return nil, NewSpotResponseError("ORDER_STATUS")
		}
		if !boundedText(o.RejectReason, 120, true) {
			return nil, NewSpotResponseError("REJECT_REASON")
		}
		return &o, nil
	}
	return nil, nil // Absence is not proof that a submission failed.
}
func (c *Client) Executions(ctx context.Context, symbol, linkID, cursor string) (ExecutionPage, error) {
	if !symbolName(symbol) {
		return ExecutionPage{}, ErrInvalidRequest
	}
	return c.VenueExecutions(ctx, symbol, linkID, cursor)
}

func (c *Client) VenueExecutions(ctx context.Context, symbol, linkID, cursor string) (ExecutionPage, error) {
	q := pairQuery(symbol)
	q.Set("orderLinkId", linkID)
	q.Set("limit", "100")
	var r ExecutionPage
	if e := c.get(ctx, "/v5/execution/list", cursorQuery(q, cursor), true, &r); e != nil {
		return ExecutionPage{}, spotResponseReadFailure(e)
	}
	if r.Category != "spot" {
		return ExecutionPage{}, NewSpotResponseError("CATEGORY")
	}
	if r.List == nil || len(r.List) > 100 {
		return ExecutionPage{}, NewSpotResponseError("PAGE")
	}
	if !validCursor(r.NextPageCursor) || r.NextPageCursor != "" && r.NextPageCursor == cursor {
		return ExecutionPage{}, NewSpotResponseError("CURSOR")
	}
	seen := map[string]bool{}
	for _, x := range r.List {
		// orderQty is non-spending order metadata. A zero value must not hide
		// positive executions; their own quantities/value/fees and the exact
		// original order still establish every reconciliation budget.
		if x.Symbol != symbol || x.OrderLinkID != linkID || !identifier(x.OrderID, 128) || !identifier(x.ExecID, 128) || seen[x.ExecID] {
			return ExecutionPage{}, NewSpotResponseError("IDENTITY")
		}
		if x.Side != "Buy" && x.Side != "Sell" {
			return ExecutionPage{}, NewSpotResponseError("SIDE")
		}
		if x.OrderType != "Market" {
			return ExecutionPage{}, NewSpotResponseError("ORDER_TYPE")
		}
		for _, value := range []struct {
			field, value string
			positive     bool
		}{
			{"ORDER_QTY", x.OrderQty, false}, {"EXEC_PRICE", x.ExecPrice, true}, {"EXEC_QTY", x.ExecQty, true}, {"EXEC_VALUE", x.ExecValue, true}, {"EXEC_FEE", x.ExecFee, false},
		} {
			if !decimal(value.value, value.positive) {
				return ExecutionPage{}, NewSpotResponseError(value.field)
			}
		}
		if !coinName(x.FeeCurrency) {
			return ExecutionPage{}, NewSpotResponseError("FEE_CURRENCY")
		}
		seen[x.ExecID] = true
	}
	return r, nil
}

func validTransferStatus(s string) bool {
	return s == "STATUS_UNKNOWN" || s == "SUCCESS" || s == "PENDING" || s == "FAILED"
}
func (c *Client) Transfer(ctx context.Context, transfer TransferRequest) (TransferAcknowledgement, error) {
	var r TransferAcknowledgement
	if e := c.do(ctx, "POST", "/v5/asset/transfer/inter-transfer", nil, transfer, true, &r); e != nil {
		return r, e
	}
	if r.TransferID != transfer.TransferID || !validTransferStatus(r.Status) {
		return TransferAcknowledgement{}, ErrInvalidResponse
	}
	return r, nil
}
func (c *Client) TransferStatus(ctx context.Context, id string) (*TransferRecord, error) {
	var r struct {
		List           []TransferRecord `json:"list"`
		NextPageCursor string           `json:"nextPageCursor"`
	}
	if e := c.get(ctx, "/v5/asset/transfer/query-inter-transfer-list", url.Values{"transferId": {id}, "limit": {"50"}}, true, &r); e != nil {
		return nil, e
	}
	// Bybit can return a cursor alongside the single UUID-filtered record.
	// Validate that metadata without treating its presence as a foreign result.
	if r.List == nil || len(r.List) > 1 || !validCursor(r.NextPageCursor) {
		return nil, ErrInvalidResponse
	}
	if len(r.List) == 0 {
		return nil, nil
	}
	t := r.List[0]
	if ValidateTransfer(TransferRequest{TransferID: t.TransferID, Coin: t.Coin, Amount: t.Amount, FromAccountType: t.FromAccountType, ToAccountType: t.ToAccountType}) != nil || t.TransferID != id || !validTransferStatus(t.Status) {
		return nil, ErrInvalidResponse
	}
	return &t, nil
}
func (c *Client) Withdraw(ctx context.Context, withdrawal WithdrawalRequest) (WithdrawalAcknowledgement, error) {
	var r WithdrawalAcknowledgement
	if e := c.do(ctx, "POST", "/v5/asset/withdraw/create", nil, withdrawal, true, &r); e != nil {
		return r, e
	}
	if !identifier(r.ID, 128) {
		return WithdrawalAcknowledgement{}, ErrInvalidResponse
	}
	return r, nil
}
func (c *Client) WithdrawalRecords(ctx context.Context, coin, id, cursor string) (WithdrawalPage, error) {
	var r WithdrawalPage
	q := url.Values{"coin": {coin}, "withdrawID": {id}, "withdrawType": {"0"}, "limit": {"50"}}
	if e := c.get(ctx, "/v5/asset/withdraw/query-record", cursorQuery(q, cursor), true, &r); e != nil {
		return r, e
	}
	if r.Rows == nil || len(r.Rows) > 1 || !validCursor(r.NextPageCursor) || (r.NextPageCursor != "" && r.NextPageCursor == cursor) {
		return WithdrawalPage{}, ErrInvalidResponse
	}
	for _, w := range r.Rows {
		if w.Coin != coin || w.WithdrawID != id || !identifier(w.Chain, 40) || !boundedText(w.ToAddress, 256, false) || !boundedText(w.Tag, 120, true) || !decimal(w.Amount, true) || !decimal(w.WithdrawFee, false) || !identifier(w.Status, 64) || w.WithdrawType != 0 || !boundedText(w.TxID, 256, true) {
			return WithdrawalPage{}, ErrInvalidResponse
		}
	}
	return r, nil
}
func (c *Client) DepositRecords(ctx context.Context, coin, txID, cursor string) (DepositPage, error) {
	var raw map[string]json.RawMessage
	r := DepositPage{Rows: []DepositRecord{}}
	q := url.Values{"coin": {coin}, "limit": {"50"}}
	if txID != "" {
		q.Set("txID", txID)
	}
	if e := c.get(ctx, "/v5/asset/deposit/query-record", cursorQuery(q, cursor), true, &raw); e != nil {
		return r, depositRecordResponseError(e)
	}
	return parseDepositRecords(raw, coin, txID, cursor)
}

// Some TON APIs return a 32-byte transaction hash as hex and others as base64.
// This accepts only that identical binary identity, never amount/time matches.
func SameDepositTransactionHash(a, b string) bool {
	if a == b {
		return a != ""
	}
	decode := func(s string) []byte {
		if len(s) == 64 {
			if value, e := hex.DecodeString(s); e == nil {
				return value
			}
		}
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			value, e := encoding.Strict().DecodeString(s)
			if e == nil && len(value) == 32 && encoding.EncodeToString(value) == s {
				return value
			}
		}
		return nil
	}
	x, y := decode(a), decode(b)
	return len(x) == 32 && len(y) == 32 && bytes.Equal(x, y)
}

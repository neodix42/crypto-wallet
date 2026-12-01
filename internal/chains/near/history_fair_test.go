package near

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"localwallet/internal/model"
)

func TestNEARFairHistoryPreparesOneFrozenArchiveAndTokenViewBeforeAllStreams(t *testing.T) {
	f := newHistoricalFixture(t, true)
	local, err := url.Parse(f.adapter.endpoints[f.account.Network])
	if err != nil {
		t.Fatal(err)
	}
	f.adapter.endpoints[f.account.Network] = "https://rpc.testnet.near.org"
	counts := map[string]int{}
	f.adapter.client.HTTP.Transport = balanceRoundTrip(func(req *http.Request) (*http.Response, error) {
		host := req.URL.Hostname()
		if host != "rpc.testnet.near.org" && host != "archival-rpc.testnet.fastnear.com" && host != "127.0.0.1" {
			return nil, fmt.Errorf("unexpected synthetic transport host")
		}
		copy := req.Clone(req.Context())
		if host != "127.0.0.1" {
			copy.URL.Scheme, copy.URL.Host, copy.Host = local.Scheme, local.Host, local.Host
		}
		if req.Method == http.MethodPost {
			raw, readErr := io.ReadAll(io.LimitReader(req.Body, 1<<20))
			if readErr != nil {
				return nil, readErr
			}
			copy.Body = io.NopCloser(bytes.NewReader(raw))
			var call struct {
				Method string                     `json:"method"`
				Params map[string]json.RawMessage `json:"params"`
			}
			// status uses [] params; the method remains valid even if that field
			// cannot decode as an object in this test-only inspection.
			_ = json.Unmarshal(raw, &call)
			key := host + "/" + call.Method
			if call.Method == "block" {
				key += "/" + stringParam(call.Params, "block_id")
			}
			if call.Method == "query" {
				key += "/" + stringParam(call.Params, "account_id") + "/" + stringParam(call.Params, "request_type") + "/" + stringParam(call.Params, "method_name")
			}
			counts[key]++
			if host == "archival-rpc.testnet.fastnear.com" && call.Method == "status" && counts[key] > 1 {
				return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("rate limited repeated preparation")), Request: req}, nil
			}
		}
		return http.DefaultTransport.RoundTrip(copy)
	})
	page, err := f.adapter.HistoryPage(context.Background(), f.account, "")
	if err != nil || page.Complete || page.NextCursor == "" {
		t.Fatal("redundant stream setup consumed rate limit or lost checked rows", page, err)
	}
	if counts["rpc.testnet.near.org/status"] != 1 || counts["archival-rpc.testnet.fastnear.com/status"] != 1 || counts["archival-rpc.testnet.fastnear.com/block/"+historyHash(200)] != 1 || counts["archival-rpc.testnet.fastnear.com/query/token.testnet/view_account/"] != 1 || counts["archival-rpc.testnet.fastnear.com/query/token.testnet/call_function/ft_metadata"] != 1 {
		t.Fatal("composite page repeated frozen archive identity/head/token preparation", counts)
	}
	seen := map[string]bool{}
	for _, row := range page.Entries {
		seen[row.Identity] = true
	}
	for _, id := range []byte{1, 31, 41} {
		if !seen[historyHash(id)] {
			t.Fatal("fair discovery lost an independently checked stream", id)
		}
	}
}

func TestNEARFairHistoryInitialPageIncludesContractPayoutAndTrackedTokens(t *testing.T) {
	f := newHistoricalFixture(t, true)
	page, err := f.adapter.HistoryPage(context.Background(), f.account, "")
	if err != nil || page.Complete || page.NextCursor == "" {
		t.Fatal("fair initial history failed", page, err)
	}
	seen := map[string]model.Receipt{}
	for _, row := range page.Entries {
		seen[row.Identity] = row
	}
	for _, id := range []byte{1, 31, 41} {
		if _, ok := seen[historyHash(id)]; !ok {
			t.Fatal("an older native index hid another index's current head", id)
		}
	}
	payout := seen[historyHash(31)].Transfers
	if len(payout) != 1 || payout[0].Source != "pool.testnet" || payout[0].Destination != f.account.Address || payout[0].Atomic != "555" || payout[0].ID != "native:"+historyHash(231)+":0" {
		t.Fatal("contract payout did not retain exact independently verified child receipt", payout)
	}
	p, err := f.adapter.historicalFairPosition(context.Background(), f.account, page.NextCursor)
	if err != nil || !p.Position.Pinned || p.Position.Tokens != 1 || p.Position.Partial || len(p.Streams) != 3 || !p.Streams[1].Done || p.Streams[0].Next == p.Streams[2].Next {
		t.Fatal("independent stream state or frozen token policy was lost", p, err)
	}
	total := 0
	indices := map[string]int{}
	for _, request := range f.requests {
		if !strings.Contains(request, "/accounts/") {
			continue
		}
		parts := strings.SplitN(request, "?", 2)
		phase := parts[0][strings.LastIndexByte(parts[0], '/')+1:]
		var limit int
		for _, pair := range strings.Split(parts[1], "&") {
			if strings.HasPrefix(pair, "limit=") {
				limit, _ = strconv.Atoi(strings.TrimPrefix(pair, "limit="))
			}
		}
		indices[phase]++
		total += limit
	}
	if total != 25 || len(indices) != 3 || indices["txns"] != 1 || indices["receipts"] != 1 || indices["ft-txns"] != 1 {
		t.Fatal("fair first page exceeded its combined budget or omitted an index", total, indices)
	}
	if strings.Contains(page.Scope, "positions are exhausted") {
		t.Fatal("one finished index claimed global exhaustion")
	}
	for page.NextCursor != "" {
		page, err = f.adapter.HistoryPage(context.Background(), f.account, page.NextCursor)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range page.Entries {
			if _, duplicate := seen[row.Identity]; duplicate {
				t.Fatal("unexpected cross-page duplicate", row.Identity)
			}
			seen[row.Identity] = row
		}
	}
	if len(seen) != 61 || page.Complete || !strings.Contains(page.Scope, "positions are exhausted") {
		t.Fatal("continuation lost independent native, contract or token observations", len(seen), page)
	}
}

func TestNEARFairHistoryCachedDuplicateCannotReReadOrReplaceVerifiedObservation(t *testing.T) {
	for _, mutation := range []string{"same", "amount", "timestamp", "block"} {
		t.Run(mutation, func(t *testing.T) {
			f := newHistoricalFixture(t, false)
			f.index = func(w http.ResponseWriter, r *http.Request) {
				phase := "txns"
				if strings.HasSuffix(r.URL.Path, "/receipts") {
					phase = "receipts"
				}
				if strings.HasPrefix(r.URL.Path, "/v3/txns/") {
					_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"transaction_hash": historyHash(1), "signer_account_id": "sender.testnet"}})
					return
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{f.candidate(1, phase)}})
			}
			reads := 0
			f.mutate = func(method string, value map[string]any) {
				if method == "tx" {
					reads++
				}
				if reads < 2 {
					return
				}
				if mutation == "amount" {
					if method == "tx" {
						value["transaction"].(map[string]any)["actions"].([]any)[0] = map[string]any{"Transfer": map[string]any{"deposit": "10002"}}
					}
					if method == "EXPERIMENTAL_receipt" {
						value["receipt"].(map[string]any)["Action"].(map[string]any)["actions"] = []json.RawMessage{json.RawMessage(`{"Transfer":{"deposit":"10002"}}`)}
					}
				}
				if mutation == "timestamp" && method == "block" && value["header"].(map[string]any)["hash"] != historyHash(200) {
					value["header"].(map[string]any)["timestamp_nanosec"] = "1690000001000000000"
				}
				if mutation == "block" && method == "tx" {
					value["transaction_outcome"].(map[string]any)["block_hash"] = historyHash(249)
					value["receipts_outcome"].([]any)[0].(map[string]any)["block_hash"] = historyHash(249)
				}
			}
			page, err := f.adapter.HistoryPage(context.Background(), f.account, "")
			if err != nil || len(page.Entries) != 1 || page.Entries[0].Transfers[0].Atomic != "10001" || page.Entries[0].Block != historyHash(250) || page.Entries[0].Timestamp != 1690000000 || reads != 1 {
				t.Fatal("duplicate re-read/replaced the exact previously checked transaction", mutation, page, err, reads)
			}
		})
	}
}

func TestNEARFairHistoryCachedGraphStillRejectsEveryContradictoryIndexBinding(t *testing.T) {
	for _, mutation := range []string{"signer", "receipt", "predecessor", "receiver"} {
		t.Run(mutation, func(t *testing.T) {
			f := newHistoricalFixture(t, false)
			f.index = func(w http.ResponseWriter, r *http.Request) {
				candidate := f.candidate(1, "txns")
				if strings.HasSuffix(r.URL.Path, "/receipts") {
					candidate = f.candidate(1, "receipts")
					switch mutation {
					case "signer":
						candidate["signer_account_id"] = "foreign.testnet"
					case "receipt":
						candidate["receipt_id"] = historyHash(102)
					case "predecessor":
						candidate["predecessor_account_id"] = "foreign.testnet"
					case "receiver":
						candidate["receiver_account_id"] = "foreign.testnet"
					}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{candidate}})
			}
			if _, err := f.adapter.HistoryPage(context.Background(), f.account, ""); err == nil {
				t.Fatal("cached graph bypassed contradictory candidate binding", mutation)
			}
		})
	}
}

func TestNEARFairHistoryVerifiesCurrentContractPayoutBeforeOldBacklogExhaustsRPCQuota(t *testing.T) {
	f := newHistoricalFixture(t, false)
	base := http.DefaultTransport
	indexHeads := map[string]bool{}
	transactions := []string{}
	f.adapter.client.HTTP.Transport = balanceRoundTrip(func(req *http.Request) (*http.Response, error) {
		if req.Method == http.MethodGet && strings.Contains(req.URL.Path, "/accounts/") {
			indexHeads[req.URL.Path[strings.LastIndexByte(req.URL.Path, '/')+1:]] = true
		}
		if req.Method == http.MethodPost && req.GetBody != nil {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			var call struct {
				Method string                     `json:"method"`
				Params map[string]json.RawMessage `json:"params"`
			}
			_ = json.NewDecoder(body).Decode(&call)
			body.Close()
			if call.Method == "tx" {
				if len(indexHeads) != 2 {
					t.Error("old RPC evidence was read before all bounded index heads", indexHeads)
				}
				transactions = append(transactions, stringParam(call.Params, "tx_hash"))
				if len(transactions) > 2 {
					return &http.Response{StatusCode: http.StatusTooManyRequests, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("synthetic historical RPC quota")), Request: req}, nil
				}
			}
		}
		return base.RoundTrip(req)
	})
	page, err := f.adapter.HistoryPage(context.Background(), f.account, "")
	if err != nil || len(page.Entries) != 2 || page.Complete || !strings.Contains(page.Scope, "unavailable") {
		t.Fatal("later old-history quota failures erased checked head observations", page, err)
	}
	if len(transactions) < 3 || transactions[0] != historyHash(1) || transactions[1] != historyHash(31) {
		t.Fatal("old index backlog starved current receipt head", transactions)
	}
	for _, row := range page.Entries {
		if row.Identity == historyHash(31) {
			if len(row.Transfers) != 1 || row.Transfers[0].Atomic != "555" || row.Transfers[0].Source != "pool.testnet" {
				t.Fatal("payout effect changed", row)
			}
			return
		}
	}
	t.Fatal("exact current contract payout missing from first bounded page", page)
}

func TestNEARFairHistoryCursorRejectsChangedBindingsStreamsAndBounds(t *testing.T) {
	for _, mutation := range []string{"valid", "account", "endpoint", "token-policy", "head", "height", "before", "outer-version", "position-version", "position-phase", "position-next", "unpinned", "stream-order", "stream-missing", "stream-extra", "stream-duplicate", "done-next", "revived-done", "url-next", "all-done", "unknown-field", "too-large"} {
		t.Run(mutation, func(t *testing.T) {
			f := newHistoricalFixture(t, true)
			first, err := f.adapter.HistoryPage(context.Background(), f.account, "")
			if err != nil {
				t.Fatal(err)
			}
			p, err := f.adapter.historicalFairPosition(context.Background(), f.account, first.NextCursor)
			if err != nil {
				t.Fatal(err)
			}
			account := f.account
			switch mutation {
			case "account":
				account, _ = f.adapter.Derive(seed(), 1, account.Network)
			case "endpoint":
				f.adapter.endpoints[account.Network] += "/changed"
			case "token-policy":
				f.adapter, _ = f.adapter.WithTokens(nil)
			case "head":
				p.Position.Head = "invalid"
			case "height":
				p.Position.Height = "999"
			case "before":
				p.Position.Before = "1700000000000000002"
			case "outer-version":
				p.Version = 1
			case "position-version":
				p.Position.Version = 2
			case "position-phase":
				p.Position.Phase = "receipts"
			case "position-next":
				p.Position.Next = base64.StdEncoding.EncodeToString([]byte("other"))
			case "unpinned":
				p.Position.Pinned = false
			case "stream-order":
				p.Streams[0], p.Streams[1] = p.Streams[1], p.Streams[0]
			case "stream-missing":
				p.Streams = p.Streams[:2]
			case "stream-extra":
				p.Streams = append(p.Streams, p.Streams[0])
			case "stream-duplicate":
				p.Streams[1].Phase = "txns"
			case "done-next":
				p.Streams[0].Done = true
			case "revived-done":
				p.Streams[1].Done = false
			case "url-next":
				p.Streams[0].Next = "https://foreign.invalid"
			case "all-done":
				for index := range p.Streams {
					p.Streams[index].Done = true
					p.Streams[index].Next = ""
				}
			case "too-large":
				for index := range p.Streams {
					p.Streams[index].Done = false
					p.Streams[index].Next = strings.Repeat("A", 1024)
				}
			}
			cursor, encodeErr := encodeHistoricalFairPosition(p)
			if mutation == "too-large" {
				if encodeErr == nil || cursor != "" {
					t.Fatal("oversized provider positions were truncated or emitted")
				}
				return
			}
			if encodeErr != nil {
				t.Fatal(encodeErr)
			}
			if mutation == "unknown-field" {
				raw, _ := base64.RawURLEncoding.DecodeString(cursor)
				cursor = base64.RawURLEncoding.EncodeToString(append(append(raw[:len(raw)-1], []byte(`,"url":"https://foreign.invalid"`)...), '}'))
			}
			_, err = f.adapter.HistoryPage(context.Background(), account, cursor)
			if mutation == "valid" {
				if err != nil {
					t.Fatal("valid continuation rejected", err)
				}
			} else if err == nil {
				t.Fatal("changed cursor was accepted", mutation)
			}
		})
	}
}

func TestNEARFairHistoryOutageRetainsOtherIndexPayoutAndPartialScope(t *testing.T) {
	f := newHistoricalFixture(t, true)
	f.mutate = func(method string, value map[string]any) {
		if method == "block" {
			header := value["header"].(map[string]any)
			header["prev_hash"] = historyHash(0)
			if header["hash"] == historyHash(0) {
				header["height"] = 0
			}
		}
	}
	f.index = func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/txns"):
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case strings.HasPrefix(r.URL.Path, "/v3/txns/"):
			hash := strings.TrimPrefix(r.URL.Path, "/v3/txns/")
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"transaction_hash": hash, "signer_account_id": "sender.testnet"}})
		case strings.HasSuffix(r.URL.Path, "/receipts"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{f.candidate(31, "receipts")}})
		case strings.HasSuffix(r.URL.Path, "/ft-txns"):
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{f.candidate(41, "ft-txns")}})
		default:
			t.Error("unexpected fair index request", r.URL.Path)
		}
	}
	page, err := f.adapter.HistoryPage(context.Background(), f.account, "")
	if err != nil || len(page.Entries) != 2 || page.Complete || page.NextCursor != "" || !strings.Contains(page.Scope, "unavailable/incomplete") || !strings.Contains(page.Scope, "scan has unavailable") {
		t.Fatal("failed native index hid independent checked payout/token or claimed complete history", page, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = f.adapter.HistoryPage(ctx, f.account, ""); !errors.Is(err, context.Canceled) {
		t.Fatal("cancellation did not terminate discovery", err)
	}
}

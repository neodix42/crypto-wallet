package near

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

type historicalStreamPosition struct {
	Phase string `json:"phase"`
	Next  string `json:"next,omitempty"`
	Done  bool   `json:"done,omitempty"`
}

// One frozen source/account/token context is shared by independent index
// positions. No transaction payload, amount or external URL enters a cursor.
type historicalFairPosition struct {
	Version  int                        `json:"version"`
	Position historicalPosition         `json:"position"`
	Streams  []historicalStreamPosition `json:"streams"`
}

func (a *Adapter) historicalStreams(network string) []historicalStreamPosition {
	streams := []historicalStreamPosition{{Phase: "txns"}, {Phase: "receipts"}}
	if len(a.networkTokens(network)) > 0 {
		streams = append(streams, historicalStreamPosition{Phase: "ft-txns"})
	}
	return streams
}

func encodeHistoricalFairPosition(p historicalFairPosition) (string, error) {
	raw, err := json.Marshal(p)
	if err != nil || len(raw) > 3072 {
		return "", errors.New("NEAR combined history continuation exceeds its bound; refresh history")
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	if len(encoded) > 4096 {
		return "", errInvalid
	}
	return encoded, nil
}

func (a *Adapter) historicalFairPosition(ctx context.Context, ac model.Account, cursor string) (historicalFairPosition, error) {
	p := historicalFairPosition{Version: 2, Streams: a.historicalStreams(ac.Network)}
	if cursor == "" {
		var err error
		p.Position, err = a.historyPosition(ctx, ac, "")
		p.Position.Phase = ""
		return p, err
	}
	var err error
	p, err = decodeHistoricalFairPosition(cursor, a.historicalStreams(ac.Network))
	if err != nil {
		return p, err
	}
	// Reuse the original strict account/provider/head/token binding and block
	// validation rather than trusting the outer composite cursor's context.
	check := p.Position
	check.Phase = "txns"
	legacy, err := encodeHistoricalPosition(check)
	if err != nil {
		return p, err
	}
	if _, err := a.historyPosition(ctx, ac, legacy); err != nil {
		return p, err
	}
	return p, nil
}

func decodeHistoricalFairPosition(cursor string, expected []historicalStreamPosition) (historicalFairPosition, error) {
	var p historicalFairPosition
	if len(cursor) > 4096 {
		return p, errInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil || base64.RawURLEncoding.EncodeToString(raw) != cursor || chainutil.DecodeStrict(raw, &p) != nil || p.Version != 2 || p.Position.Version != 1 || p.Position.Phase != "" || p.Position.Next != "" || !p.Position.Pinned {
		return p, errInvalid
	}
	if len(p.Streams) != len(expected) {
		return p, errInvalid
	}
	active := false
	for index, stream := range p.Streams {
		if stream.Phase != expected[index].Phase || !historyProviderCursor(stream.Next) || stream.Done && stream.Next != "" || !stream.Done && stream.Next == "" {
			return p, errInvalid
		}
		active = active || !stream.Done
	}
	if !active {
		return p, errInvalid
	}
	return p, nil
}

// HistoryPage fairly samples every address index before older transactions
// can hide a recent contract payout or token event. At most 25 candidates in
// total are decoded per call, against one frozen FINAL head. Existing v1
// continuations remain readable with their original single-index semantics.
func (a *Adapter) HistoryPage(ctx context.Context, ac model.Account, cursor string) (model.HistoryPage, error) {
	page := model.HistoryPage{Entries: []model.Receipt{}, Scope: a.HistoryScope()}
	if a.historyEndpoints[ac.Network] == "" {
		return a.historyIndexPage(ctx, ac, cursor, historicalCandidateLimit, nil, nil, nil)
	}
	if cursor != "" && len(cursor) <= 4096 {
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		var version struct {
			Version int `json:"version"`
		}
		if err == nil && json.Unmarshal(raw, &version) == nil && version.Version == 1 {
			return a.historyIndexPage(ctx, ac, cursor, historicalCandidateLimit, nil, nil, nil)
		}
	}
	p, err := a.historicalFairPosition(ctx, ac, cursor)
	if err != nil {
		return page, err
	}
	if chainutil.Endpoint(a.historyEndpoints[ac.Network]) != nil {
		return page, errInvalid
	}
	prepared, err := a.prepareHistoricalReader(ctx, ac, &p.Position)
	if err != nil {
		return page, err
	}
	active := 0
	for _, stream := range p.Streams {
		if !stream.Done {
			active++
		}
	}
	budget := historicalCandidateLimit
	page.Scope = prepared.scope
	type streamBatch struct {
		phase string
		batch historicalCandidateBatch
	}
	batches := []streamBatch{}
	maxCandidates := 0
	fallback := false
	for index := range p.Streams {
		stream := &p.Streams[index]
		if stream.Done {
			continue
		}
		limit := budget / active
		budget -= limit
		active--
		frozen := p.Position
		frozen.Phase, frozen.Next = stream.Phase, stream.Next
		batch, readErr := a.historicalCandidates(ctx, ac, frozen, limit)
		if readErr != nil {
			return page, readErr
		}
		if batch.Unavailable {
			p.Position.Partial = true
			page.Scope += fmt.Sprintf(" Address-indexed %s history is unavailable/incomplete; missing records remain unknown. Refresh to retry this index.", stream.Phase)
			fallback = fallback || cursor == "" && stream.Phase == "txns"
		}
		stream.Next, stream.Done = batch.Next, batch.Next == ""
		batches = append(batches, streamBatch{phase: stream.Phase, batch: batch})
		maxCandidates = max(maxCandidates, len(batch.Candidates))
	}
	cache := map[string]historicalObservation{}
	attempted := map[string]bool{}
	missing := false
	// Fetch all bounded index heads before expensive RPC graphs, then give
	// each stream one candidate per round. Old transactions must not consume
	// a provider quota before a recent contract payout can even be checked.
	for candidateIndex := 0; candidateIndex < maxCandidates; candidateIndex++ {
		for _, stream := range batches {
			if candidateIndex >= len(stream.batch.Candidates) {
				continue
			}
			position := p.Position
			position.Phase = stream.phase
			unavailable, readErr := a.historicalCandidateEvidence(ctx, prepared.reader, ac, stream.batch.Candidates[candidateIndex], position, cache, attempted)
			if readErr != nil {
				return page, readErr
			}
			missing = missing || unavailable
		}
	}
	if missing {
		p.Position.Partial = true
		page.Scope += " Some indexed transaction bindings or transaction/receipt payloads from the RPC/archive provider are unavailable; those records remain unknown. Checked rows are retained."
	}
	rows := map[string]model.Receipt{}
	for hash, observation := range cache {
		if len(observation.Row.Transfers) > 0 {
			rows[hash] = observation.Row
		}
	}
	// Preserve the existing one-time recent-block fallback after independent
	// indexed heads, never ahead of them or once per unavailable index.
	if fallback {
		recent, readErr := prepared.reader.recentHistory(ctx, ac, false, p.Position)
		if readErr != nil {
			var httpErr *chainutil.HTTPError
			var transportErr *chainutil.TransportError
			if ctx.Err() != nil || !(errors.As(readErr, &httpErr) || errors.As(readErr, &transportErr) || errors.Is(readErr, errHistoricalUnavailable)) {
				return page, readErr
			}
		} else {
			for _, row := range recent {
				if previous, exists := rows[row.Identity]; exists {
					left, leftErr := json.Marshal(previous)
					right, rightErr := json.Marshal(row)
					if leftErr != nil || rightErr != nil || !bytes.Equal(left, right) {
						return page, errors.New("NEAR address indexes contradicted an exact transaction observation")
					}
				}
				rows[row.Identity] = row
			}
		}
	}
	if p.Position.Partial {
		page.Scope += " This scan has unavailable address-index, transaction, receipt or token evidence; missing records remain unknown. Refresh to retry unavailable records."
	}
	for _, row := range rows {
		page.Entries = append(page.Entries, row)
	}
	sort.Slice(page.Entries, func(i, j int) bool {
		if page.Entries[i].Timestamp == page.Entries[j].Timestamp {
			return page.Entries[i].Identity < page.Entries[j].Identity
		}
		return page.Entries[i].Timestamp > page.Entries[j].Timestamp
	})
	for _, stream := range p.Streams {
		if !stream.Done {
			page.NextCursor, err = encodeHistoricalFairPosition(p)
			return page, err
		}
	}
	page.Scope += " All supplied address-index positions are exhausted; omissions and unsupported effects remain unknown."
	return page, nil
}

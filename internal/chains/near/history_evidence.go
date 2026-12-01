package near

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strconv"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

type historicalCandidateBatch struct {
	Candidates  []historicalCandidate
	Next        string
	Unavailable bool
}

func (a *Adapter) historicalCandidates(ctx context.Context, ac model.Account, p historicalPosition, limit int) (historicalCandidateBatch, error) {
	batch := historicalCandidateBatch{}
	if limit < 1 || limit > historicalCandidateLimit {
		return batch, errInvalid
	}
	query := url.Values{"limit": {strconv.Itoa(limit)}, "before_ts": {p.Before}}
	if p.Next != "" {
		query.Set("next", p.Next)
	}
	var candidates historicalCandidates
	if err := a.client.Do(ctx, "GET", a.historyEndpoints[ac.Network]+"/v3/accounts/"+url.PathEscape(ac.Address)+"/"+p.Phase+"?"+query.Encode(), "", nil, &candidates); err != nil {
		if errors.Is(err, chainutil.ErrInvalid) || ctx.Err() != nil {
			return batch, err
		}
		batch.Unavailable = true
		return batch, nil
	}
	if len(candidates.Meta.Next) > 0 && (string(candidates.Meta.Next) == "null" || json.Unmarshal(candidates.Meta.Next, &batch.Next) != nil) {
		return batch, errInvalid
	}
	if candidates.Data == nil || len(*candidates.Data) > limit || len(candidates.Errors) != 0 || !historyProviderCursor(batch.Next) || batch.Next != "" && batch.Next == p.Next || len(*candidates.Data) == 0 && batch.Next != "" {
		return batch, errInvalid
	}
	batch.Candidates = *candidates.Data
	return batch, nil
}

// Reuse only a complete immutable transaction observation, and independently
// validate every index candidate against it. An unavailable hash is attempted
// once in this page; another index cannot silently turn into a read retry.
func (a *Adapter) historicalCandidateEvidence(ctx context.Context, reader *Adapter, ac model.Account, candidate historicalCandidate, p historicalPosition, cache map[string]historicalObservation, attempted map[string]bool) (bool, error) {
	if err := reader.validateHistoricalCandidate(ac, p.Phase, candidate); err != nil {
		if errors.Is(err, errHistoricalUnavailable) {
			return true, nil
		}
		return false, err
	}
	if p.Phase == "ft-txns" {
		if _, ok := reader.token(ac.Network, ac.Network+":nep141:"+candidate.Contract); !ok {
			return false, nil
		}
	}
	if row, ok := cache[candidate.Hash]; ok {
		if candidate.Signer != "" && row.Signer != candidate.Signer {
			return false, errInvalid
		}
		return false, validateHistoricalObservation(candidate, p.Phase, row)
	}
	if attempted[candidate.Hash] {
		return true, nil
	}
	attempted[candidate.Hash] = true
	signer := candidate.Signer
	if signer == "" {
		var detail struct {
			Data *struct {
				Hash   string `json:"transaction_hash"`
				Signer string `json:"signer_account_id"`
			} `json:"data"`
		}
		if err := a.client.Do(ctx, "GET", a.historyEndpoints[ac.Network]+"/v3/txns/"+url.PathEscape(candidate.Hash), "", nil, &detail); err != nil {
			if errors.Is(err, chainutil.ErrInvalid) || ctx.Err() != nil {
				return false, err
			}
			return true, nil
		}
		if detail.Data == nil || detail.Data.Hash != candidate.Hash || a.ValidateAddress(ac.Network, detail.Data.Signer) != nil {
			return false, errInvalid
		}
		signer = detail.Data.Signer
	}
	row, err := reader.historicalTransaction(ctx, ac, candidate.Hash, signer, candidate, p)
	if err != nil {
		if errors.Is(err, errHistoricalUnavailable) && ctx.Err() == nil {
			return true, nil
		}
		return false, err
	}
	cache[candidate.Hash] = row
	return false, nil
}

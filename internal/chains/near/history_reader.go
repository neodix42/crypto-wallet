package near

import (
	"context"
	"errors"

	"localwallet/internal/model"
)

// This read-only view belongs to one HistoryPage call. It is never cached
// across calls or placed in a cursor, adapter, payment or signing capability.
type historicalPreparedReader struct {
	reader   *Adapter
	position historicalPosition
	scope    string
}

func historicalReaderPosition(p historicalPosition) historicalPosition {
	p.Phase, p.Next, p.Partial = "", "", false
	return p
}

func (a *Adapter) prepareHistoricalReader(ctx context.Context, ac model.Account, p *historicalPosition) (*historicalPreparedReader, error) {
	scope := a.HistoryScope()
	policies := a.networkTokens(ac.Network)
	reader, err := a.WithTokens(policies)
	if err != nil {
		return nil, err
	}
	if archive := historyArchiveEndpoint(ac.Network, a.endpoints[ac.Network]); archive != "" {
		reader.endpoints[ac.Network] = archive
		if err := reader.identity(ctx, ac.Network); err != nil {
			return nil, err
		}
		if _, err := reader.historicalBlock(ctx, ac.Network, p.Head, *p); err != nil {
			return nil, err
		}
		scope += " Historical RPC evidence uses the chain-checked FastNear archive at " + archive + "; current sending/signing settings are unchanged."
	}
	checked := make([]model.NEP141Token, 0, len(policies))
	mask := uint32(1<<uint(len(policies))) - 1
	if len(policies) == 32 {
		mask = ^uint32(0)
	}
	if p.Tokens & ^mask != 0 {
		return nil, errInvalid
	}
	for index, policy := range policies {
		bit := uint32(1) << uint(index)
		if p.Pinned && p.Tokens&bit == 0 {
			continue
		}
		if err := reader.verifyTokenAt(ctx, policy, tokenBlock{Hash: p.Head, Height: p.Height}); err != nil {
			if p.Pinned {
				return nil, errors.New("NEAR pinned history token evidence changed or is unavailable; refresh history")
			}
			p.Partial = true
			continue
		}
		p.Tokens |= bit
		checked = append(checked, policy)
	}
	p.Pinned = true
	if len(checked) != len(policies) {
		scope += " A tracked token's runtime or metadata was unavailable at the checked head; that token's history remains unknown for this scan."
	}
	reader, err = reader.WithTokens(checked)
	if err != nil {
		return nil, err
	}
	return &historicalPreparedReader{reader: reader, position: historicalReaderPosition(*p), scope: scope}, nil
}

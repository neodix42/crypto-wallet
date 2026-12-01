package bitcoin

import (
	"context"
	"strings"

	"localwallet/internal/model"
)

var _ model.IncomingVerifier = (*Adapter)(nil)

// VerifyIncoming checks one exact raw transaction and referenced prevouts,
// against the chain-checked current confirmation snapshot. Address-index
// windows, candidate amounts and wallet totals never establish an output.
func (a *Adapter) VerifyIncoming(ctx context.Context, account model.Account, received model.Asset, hash string) (model.Receipt, error) {
	if _, err := OwnedAddresses(account); err != nil {
		return model.Receipt{}, err
	}
	if received != (model.Asset{ID: asset(account.Network), Symbol: "BTC", Decimals: 8}) {
		return model.Receipt{}, errInvalid
	}
	hash = strings.ToLower(hash)
	if !validHash(hash) {
		return model.Receipt{}, errInvalid
	}
	view, err := a.chainView(ctx, account.Network)
	if err != nil {
		return model.Receipt{}, err
	}
	return a.historyReceipt(ctx, account, hash, view)
}

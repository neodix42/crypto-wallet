package aptos

import (
	"context"
	"encoding/hex"
	"errors"
	"strings"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

var _ model.IncomingVerifier = (*Adapter)(nil)

// VerifyIncoming bypasses address-index windows, not chain validation. Only the
// exact committed transaction at/below the checked ledger may supply native APT
// entry-function or framework-event effects. Pending/unknown payloads remain
// unresolved; no transaction or account operation is submitted.
func (a *Adapter) VerifyIncoming(ctx context.Context, account model.Account, received model.Asset, hash string) (model.Receipt, error) {
	r := model.Receipt{Identity: hash, State: "UNKNOWN"}
	if err := a.account(account); err != nil {
		return r, err
	}
	if received != (model.Asset{ID: asset(account.Network), Symbol: "APT", Decimals: 8}) || len(hash) != 66 || !strings.HasPrefix(hash, "0x") {
		return r, errInvalid
	}
	decoded, err := hex.DecodeString(hash[2:])
	if err != nil || len(decoded) != 32 {
		return r, errInvalid
	}
	hash, r.Identity = "0x"+hex.EncodeToString(decoded), "0x"+hex.EncodeToString(decoded)
	ledger, err := a.identity(ctx, account.Network)
	if err != nil {
		return r, err
	}
	if _, err := a.authority(ctx, account, ledger.Version); err != nil {
		return r, err
	}
	var tx historyTransaction
	path := "/transactions/by_hash/" + hash
	reader, head := a, ledger.Version
	err = reader.request(ctx, account.Network, "GET", path, nil, &tx)
	if err != nil {
		var rejected *chainutil.HTTPError
		if !errors.As(err, &rejected) || rejected.Status != 410 {
			return r, err
		}
		if account.Network != "aptos-mainnet" && account.Network != "aptos-testnet" {
			return r, err
		}
		endpoint := "https://archive.mainnet.aptoslabs.com/v1"
		if account.Network == "aptos-testnet" {
			endpoint = "https://archive.testnet.aptoslabs.com/v1"
		}
		reader = &Adapter{endpoints: map[string]string{account.Network: endpoint}, client: a.client}
		archive, archiveErr := reader.identity(ctx, account.Network)
		if archiveErr != nil {
			return r, archiveErr
		}
		head = archive.Version
		if err := reader.request(ctx, account.Network, "GET", path, nil, &tx); err != nil {
			return r, err
		}
	}
	version, versionErr := chainutil.Uint(tx.Version, 64)
	current, currentErr := chainutil.Uint(ledger.Version, 64)
	archived, archivedErr := chainutil.Uint(head, 64)
	if versionErr != nil || currentErr != nil || archivedErr != nil || version > current || version > archived || tx.Hash != hash || tx.Type != "user_transaction" || tx.Success == nil || tx.Timestamp == "" {
		return r, errInvalid
	}
	row, relevant, err := nativeHistoryTransaction(account, tx)
	if err != nil {
		return r, err
	}
	if !relevant {
		return r, nil
	}
	return row, nil
}

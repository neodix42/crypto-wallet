package walletcore

import (
	"context"
	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

func (c *core) checkIntentsStorage(ctx context.Context, account model.Account, asset model.Asset, adapter model.Adapter) error {
	if account.Family != "near" || asset.Contract == "" {
		return nil
	}
	reader, ok := adapter.(interface {
		TokenStorage(context.Context, model.Account, string) (near.TokenStorageState, error)
	})
	if !ok {
		return ipc.NewRequestError("INTENTS_STORAGE_REQUIRED")
	}
	state, err := reader.TokenStorage(ctx, account, asset.ID)
	if err != nil {
		return ipc.NewRequestError("PROVIDER_UNAVAILABLE")
	}
	if state.Network != account.Network || state.Asset != asset.ID || state.Contract != asset.Contract || state.AccountID != account.Address {
		return ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	if !state.Registered {
		return ipc.NewRequestError("INTENTS_STORAGE_REQUIRED")
	}
	return nil
}

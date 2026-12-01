package nativewallet

import (
	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
	"localwallet/internal/webui"
)

func (a *App) intentsStorageNodes(locked bool) []webui.Node {
	nodes := []webui.Node{}
	for _, role := range []string{"Source", "Target"} {
		account, owned := a.account(a.fields["intents"+role+"Account"])
		asset, known := a.intentsAsset(account.ID, a.fields["intents"+role+"Asset"])
		if !owned || !known || account.Family != "near" || asset.Contract == "" {
			continue
		}
		text := "Register paying NEAR token storage"
		if role == "Target" {
			text = "Register receiving NEAR token storage"
		}
		nodes = append(nodes, a.button("intentsRegister/"+role, text, locked), label("Token storage registration is a separate owned-wallet operation with its own fee and native approval. It does not fund a swap."))
	}
	return nodes
}

func (a *App) registerIntentsStorage(role string) {
	if role != "Source" && role != "Target" {
		return
	}
	account, owned := a.account(a.fields["intents"+role+"Account"])
	asset, known := a.intentsAsset(account.ID, a.fields["intents"+role+"Asset"])
	if !owned || !known || account.Family != "near" || asset.Contract == "" {
		return
	}
	message := ""
	a.workWithFeedback("Register selected NEAR token storage", func(g uint64) (func(), error) {
		var storage near.TokenStorageState
		if err := a.callAt(g, "nearTokenStorage", map[string]string{"accountId": account.ID, "asset": asset.ID}, &storage); err != nil {
			return nil, err
		}
		if !validNearTokenStorage(storage, account, asset) {
			return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		if storage.Registered {
			message = "This exact owned wallet is already registered for the selected NEAR token."
			return nil, nil
		}
		var plan model.Plan
		if err := a.callAt(g, "prepareNearTokenRegistration", map[string]string{"accountId": account.ID, "asset": asset.ID}, &plan); err != nil {
			return nil, err
		}
		var payload near.Payload
		if plan.ID == "" || plan.Account.ID != account.ID || plan.Account.Network != account.Network || plan.Account.Address != account.Address || plan.Asset != account.Network+":native" || plan.FeeAsset != plan.Asset || plan.Recipient != account.Address || !near.IsTokenRegistrationPlan(plan) || strictjson.Decode(plan.Payload, &payload) != nil || payload.Token == nil || payload.Token.Policy.Asset != asset || payload.Token.Policy.Network != account.Network || near.ValidateTokenPolicy(payload.Token.Policy) != nil || payload.Token.Deposit != plan.Amount {
			return nil, ipc.NewRequestError("CHAIN_DATA_INVALID")
		}
		var receipt model.Receipt
		if err := a.callAt(g, "send", map[string]string{"id": plan.ID}, &receipt); err != nil {
			return nil, err
		}
		if receipt.Identity == "" || !intentsSafeText(receipt.Identity, 256) {
			return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		switch receipt.State {
		case "CONFIRMED", "SUBMITTED", "UNKNOWN", "REORGED", "REPLACED":
		case "FAILED":
			return nil, ipc.NewRequestError("TRANSACTION_FAILED")
		default:
			return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
		}
		message = "Original token registration recorded: " + receipt.State + ". Check its original wallet payment before retrying; no swap deposit was sent."
		return nil, nil
	}, func(err error) {
		if err == nil {
			a.notice(message)
		}
	})
}

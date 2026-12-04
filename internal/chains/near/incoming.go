package near

import (
	"context"
	"errors"
	"net/url"

	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

var _ model.IncomingVerifier = (*Adapter)(nil)

// VerifyIncoming uses a provider's exact transaction hash as a lookup key only.
// The index supplies a signer candidate; FINAL chain execution, the complete
// receipt/action graph, checked blocks and exact tracked runtime establish the
// received effects. No NEAR account, registration, access key or spend is made.
func (a *Adapter) VerifyIncoming(ctx context.Context, ac model.Account, asset model.Asset, hash string) (model.Receipt, error) {
	r := model.Receipt{Identity: hash, State: "UNKNOWN", Detail: "Exact final incoming NEAR transaction and owned asset effects are not established; no payment or token registration was authorized"}
	if err := a.account(ac); err != nil {
		return r, err
	}
	if !blockHash(hash) {
		return r, errInvalid
	}
	var policies []model.NEP141Token
	if asset != (model.Asset{ID: ac.Network + ":native", Symbol: "NEAR", Decimals: 24}) {
		policy, ok := a.token(ac.Network, asset.ID)
		if !ok || policy.Asset != asset {
			return r, errors.New("NEAR incoming asset is not an exact tracked token policy")
		}
		policies = []model.NEP141Token{policy}
	}
	endpoint := a.historyEndpoints[ac.Network]
	if chainutil.Endpoint(endpoint) != nil {
		return r, errors.New("NEAR known incoming transaction requires an available transaction index for its original signer")
	}
	var detail struct {
		Data *struct {
			Hash   string `json:"transaction_hash"`
			Signer string `json:"signer_account_id"`
		} `json:"data"`
	}
	if err := a.client.Do(ctx, "GET", endpoint+"/v3/txns/"+url.PathEscape(hash), "", nil, &detail); err != nil {
		return r, err
	}
	if detail.Data == nil || detail.Data.Hash != hash || a.ValidateAddress(ac.Network, detail.Data.Signer) != nil {
		return r, errInvalid
	}
	position, err := a.historyPosition(ctx, ac, "")
	if err != nil {
		return r, err
	}
	position.Phase = "incoming"
	reader, err := a.withExactTokenPolicies(policies)
	if err != nil {
		return r, err
	}
	if archive := historyArchiveEndpoint(ac.Network, a.endpoints[ac.Network]); archive != "" {
		reader.endpoints[ac.Network] = archive
		if err := reader.identity(ctx, ac.Network); err != nil {
			return r, err
		}
		if _, err := reader.historicalBlock(ctx, ac.Network, position.Head, position); err != nil {
			return r, err
		}
	}
	for _, policy := range policies {
		if err := reader.verifyTokenAt(ctx, policy, tokenBlock{Hash: position.Head, Height: position.Height}); err != nil {
			return r, err
		}
	}
	observation, err := reader.historicalTransaction(ctx, ac, hash, detail.Data.Signer, historicalCandidate{Hash: hash, Signer: detail.Data.Signer}, position)
	if err != nil {
		return r, err
	}
	if !observation.VerifiedFinal {
		return r, nil
	}
	transfers := make([]model.HistoryTransfer, 0, len(observation.Row.Transfers))
	incoming := false
	for _, effect := range observation.Row.Transfers {
		if effect.Asset != asset {
			continue
		}
		if effect.Destination == ac.Address && effect.Source != ac.Address {
			incoming = true
		}
		transfers = append(transfers, effect)
	}
	if !incoming {
		return r, nil
	}
	r = observation.Row
	r.State, r.Transfers = "CONFIRMED", transfers
	r.Detail = "Exact incoming transaction, FINAL execution and complete native/approved NEP-141 receipt graph checked against the owned account and frozen verified token runtime (trusted RPC; no independent consensus proof)"
	return r, nil
}

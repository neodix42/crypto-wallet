// Package bitcoin implements fixed BIP84 native-SegWit accounts and bounded
// Esplora observations. Providers are trusted observations, not SPV proofs.
package bitcoin

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/btcsuite/btcd/chaincfg"
	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

type Adapter struct {
	endpoints map[string]string
	client    *chainutil.Client
}

func New() *Adapter {
	return &Adapter{endpoints: map[string]string{"bitcoin-mainnet": "https://blockstream.info/api", "bitcoin-testnet": "https://blockstream.info/testnet/api"}, client: chainutil.NewClient()}
}

func NewWithEndpoints(endpoints map[string]string) (*Adapter, error) {
	a := New()
	for network, endpoint := range endpoints {
		if err := a.SetEndpoint(network, endpoint); err != nil {
			return nil, err
		}
	}
	return a, nil
}

func networkParams(network string) (*chaincfg.Params, error) {
	switch network {
	case "bitcoin-mainnet":
		return &chaincfg.MainNetParams, nil
	case "bitcoin-testnet":
		return &chaincfg.TestNet3Params, nil
	default:
		return nil, errInvalid
	}
}

func (a *Adapter) SetEndpoint(network, endpoint string) error {
	if _, err := networkParams(network); err != nil {
		return err
	}
	if err := chainutil.Endpoint(endpoint); err != nil {
		return err
	}
	a.endpoints[network] = strings.TrimRight(endpoint, "/")
	return nil
}

func (a *Adapter) Networks() []model.Network {
	var out []model.Network
	for _, network := range []string{"bitcoin-mainnet", "bitcoin-testnet"} {
		params, _ := networkParams(network)
		name := "Bitcoin"
		if network == "bitcoin-testnet" {
			name = "Bitcoin Testnet3"
		}
		out = append(out, model.Network{ID: network, Family: "bitcoin", Name: name, Testnet: network != "bitcoin-mainnet", ChainID: params.GenesisHash.String(), RPC: a.endpoints[network], Trust: "Genesis-bound Esplora provider observations; no SPV or independent consensus verification", Assets: []model.Asset{{ID: asset(network), Symbol: "BTC", Decimals: 8}}})
	}
	return out
}

// Balance is the verified, confirmed and mature UTXO subtotal. Mempool credits
// and immature coinbase outputs are excluded; unavailable reads return errors.
func (a *Adapter) Balance(ctx context.Context, account model.Account) ([]model.Balance, error) {
	view, err := a.chainView(ctx, account.Network)
	if err != nil {
		return nil, err
	}
	inputs, err := a.spendable(ctx, account, view)
	if err != nil {
		return nil, err
	}
	var total int64
	for _, input := range inputs {
		total += input.Value
	}
	return []model.Balance{{Asset: asset(account.Network), Atomic: strconv.FormatInt(total, 10), State: "known", At: strconv.FormatUint(uint64(view.Height), 10)}}, nil
}

func (a *Adapter) SpendableBalance(ctx context.Context, account model.Account, assetID string) (string, error) {
	if assetID != asset(account.Network) {
		return "", errInvalid
	}
	balances, err := a.Balance(ctx, account)
	if err != nil {
		return "", err
	}
	return balances[0].Atomic, nil
}

type InsufficientFeeBalanceError struct{ MaxFee, FeeAsset string }

func (*InsufficientFeeBalanceError) Error() string {
	return "insufficient BTC for payment and network fee"
}

func (a *Adapter) feeRate(ctx context.Context, network string) (int64, error) {
	var estimates map[string]json.Number
	if err := a.getJSON(ctx, network, "/fee-estimates", &estimates); err != nil {
		return 0, err
	}
	value, ok := estimates["6"]
	if !ok || len(value.String()) > 32 {
		return 0, errInvalid
	}
	rate, ok := new(big.Rat).SetString(value.String())
	if !ok || rate.Sign() <= 0 || rate.Cmp(big.NewRat(MaxFeeRate, 1)) > 0 {
		return 0, errInvalid
	}
	q, r := new(big.Int), new(big.Int)
	q.QuoRem(rate.Num(), rate.Denom(), r)
	if r.Sign() != 0 {
		q.Add(q, big.NewInt(1))
	}
	if !q.IsInt64() || q.Int64() < 1 {
		return 0, errInvalid
	}
	return q.Int64(), nil
}

func (a *Adapter) Prepare(ctx context.Context, account model.Account, transfer model.Transfer) (model.Plan, error) {
	if ValidateAccount(account) != nil || transfer.AccountID != account.ID || transfer.Asset != asset(account.Network) || transfer.Memo != "" || a.ValidateAddress(account.Network, transfer.Recipient) != nil {
		return model.Plan{}, errInvalid
	}
	value, err := chainutil.Uint(transfer.Amount, 63)
	if err != nil || value < uint64(Dust) || value > uint64(MaxMoney) {
		return model.Plan{}, errInvalid
	}
	view, err := a.chainView(ctx, account.Network)
	if err != nil {
		return model.Plan{}, err
	}
	available, err := a.spendable(ctx, account, view)
	if err != nil {
		return model.Plan{}, err
	}
	rate, err := a.feeRate(ctx, account.Network)
	if err != nil {
		return model.Plan{}, err
	}
	sort.Slice(available, func(i, j int) bool {
		if available[i].Value != available[j].Value {
			return available[i].Value > available[j].Value
		}
		if available[i].TxID != available[j].TxID {
			return available[i].TxID < available[j].TxID
		}
		return available[i].Vout < available[j].Vout
	})
	var selected []Input
	var total, fee int64
	for _, input := range available {
		if len(selected) == MaxInputs {
			break
		}
		selected = append(selected, input)
		total += input.Value
		fee, err = EstimateFee(account, transfer.Recipient, selected, true, rate)
		if err != nil {
			return model.Plan{}, err
		}
		if total >= int64(value)+fee {
			break
		}
	}
	if len(selected) == 0 {
		return model.Plan{}, &InsufficientFeeBalanceError{MaxFee: "1", FeeAsset: asset(account.Network)}
	}
	if fee > MaxFee {
		return model.Plan{}, errors.New("Bitcoin fee exceeds the supported limit")
	}
	if total < int64(value)+fee {
		return model.Plan{}, &InsufficientFeeBalanceError{MaxFee: strconv.FormatInt(fee, 10), FeeAsset: asset(account.Network)}
	}
	change := total - int64(value) - fee
	if change < Dust {
		change = 0
	}
	parameters, err := validateAccount(account)
	if err != nil {
		return model.Plan{}, err
	}
	payload := Payload{Version: 1, Inputs: selected, FeeRate: rate, Change: change, ChangeAddress: parameters.ChangeAddress, Height: view.Height, Prepared: time.Now().Unix()}
	return NewPlan(account, transfer.Recipient, int64(value), payload)
}

func (a *Adapter) Submit(ctx context.Context, p model.Plan, s model.Signed) (model.Receipt, error) {
	unknown := model.Receipt{Identity: s.Identity, State: "UNKNOWN", Detail: "Bitcoin submission outcome is uncertain; retain the original signed transaction."}
	if err := ValidateSigned(p, s); err != nil {
		return unknown, err
	}
	view, err := a.chainView(ctx, p.Account.Network)
	if err != nil {
		return unknown, err
	}
	var payload Payload
	if chainutil.DecodeStrict(p.Payload, &payload) != nil || view.Height < payload.Height {
		return unknown, errInvalid
	}
	for _, input := range payload.Inputs {
		var state struct {
			Spent *bool `json:"spent"`
		}
		if err := a.getJSON(ctx, p.Account.Network, "/tx/"+input.TxID+"/outspend/"+strconv.FormatUint(uint64(input.Vout), 10), &state); err != nil {
			return unknown, err
		}
		if state.Spent == nil || *state.Spent {
			return unknown, errors.New("Bitcoin input is already spent or its state is unknown")
		}
		previous, raw, err := a.rawTransaction(ctx, p.Account.Network, input.TxID)
		if err != nil || raw != input.PreviousTx || int(input.Vout) >= len(previous.TxOut) || previous.TxOut[input.Vout].Value != input.Value {
			return unknown, errInvalid
		}
		status, err := a.transactionStatus(ctx, p.Account.Network, input.TxID, view)
		if err != nil || !*status.Confirmed || isCoinbase(previous) && view.Height-*status.BlockHeight+1 < 100 {
			return unknown, errInvalid
		}
	}
	ack, err := a.request(ctx, p.Account.Network, http.MethodPost, "/tx", []byte(hexTransaction(s.Bytes)))
	if err != nil {
		return unknown, err
	}
	if string(ack) != s.Identity {
		return unknown, errInvalid
	}
	return model.Receipt{Identity: s.Identity, State: "SUBMITTED", Detail: "Original Bitcoin transaction accepted by the selected provider; confirmation is pending."}, nil
}

func (a *Adapter) Reconcile(ctx context.Context, p model.Plan, s model.Signed) (model.Receipt, error) {
	unknown := model.Receipt{Identity: s.Identity, State: "UNKNOWN", Detail: "Original Bitcoin transaction has not been verified; no replacement is authorized."}
	if err := ValidateSigned(p, s); err != nil {
		return unknown, err
	}
	view, err := a.chainView(ctx, p.Account.Network)
	if err != nil {
		return unknown, err
	}
	_, raw, err := a.rawTransaction(ctx, p.Account.Network, s.Identity)
	if err != nil {
		return unknown, err
	}
	if raw != hexTransaction(s.Bytes) {
		return unknown, errInvalid
	}
	status, err := a.transactionStatus(ctx, p.Account.Network, s.Identity, view)
	if err != nil {
		return unknown, err
	}
	return receipt(s.Identity, status, view), nil
}

func receipt(identity string, status txStatus, view chainSnapshot) model.Receipt {
	r := model.Receipt{Identity: identity, State: "SUBMITTED", Detail: "Bitcoin transaction is pending or has fewer than six provider-observed confirmations."}
	if *status.Confirmed {
		r.Block = strconv.FormatUint(uint64(*status.BlockHeight), 10)
		if status.BlockTime != nil {
			r.Timestamp = *status.BlockTime
		}
		if view.Height-*status.BlockHeight+1 >= 6 {
			r.State = "CONFIRMED"
			r.Detail = "Bitcoin transaction has at least six provider-observed confirmations; no independent consensus proof is claimed."
		}
	}
	return r
}

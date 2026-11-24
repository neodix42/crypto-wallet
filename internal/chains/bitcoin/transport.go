package bitcoin

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

const maxUTXOs = 128

type chainSnapshot struct {
	Height uint32
	Hash   string
}
type txStatus struct {
	Confirmed   *bool   `json:"confirmed"`
	BlockHeight *uint32 `json:"block_height"`
	BlockHash   *string `json:"block_hash"`
	BlockTime   *int64  `json:"block_time"`
}

func validHash(hash string) bool {
	if len(hash) != 64 || strings.ToLower(hash) != hash {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}
func hexTransaction(raw []byte) string { return hex.EncodeToString(raw) }

func (a *Adapter) request(ctx context.Context, network, method, path string, body []byte) ([]byte, error) {
	base, ok := a.endpoints[network]
	if !ok || chainutil.Endpoint(base) != nil || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, "?#\r\n") {
		return nil, errInvalid
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
	if err != nil {
		return nil, errInvalid
	}
	req.Header.Set("Accept", "application/json, text/plain")
	if body != nil {
		req.Header.Set("Content-Type", "text/plain")
	}
	resp, err := a.client.HTTP.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errors.New("Bitcoin provider unavailable")
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, (2<<20)+1))
	if err != nil || len(data) > 2<<20 {
		return nil, errInvalid
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &chainutil.HTTPError{Status: resp.StatusCode}
	}
	return data, nil
}
func (a *Adapter) getJSON(ctx context.Context, network, path string, out any) error {
	data, err := a.request(ctx, network, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if chainutil.CheckJSON(data) != nil || json.Unmarshal(data, out) != nil {
		return errInvalid
	}
	return nil
}
func (a *Adapter) chainView(ctx context.Context, network string) (chainSnapshot, error) {
	var view chainSnapshot
	params, err := networkParams(network)
	if err != nil {
		return view, err
	}
	genesis, err := a.request(ctx, network, http.MethodGet, "/block-height/0", nil)
	if err != nil {
		return view, err
	}
	if string(genesis) != params.GenesisHash.String() {
		return view, errors.New("Bitcoin provider network identity mismatch")
	}
	height, err := a.request(ctx, network, http.MethodGet, "/blocks/tip/height", nil)
	if err != nil {
		return view, err
	}
	h, err := chainutil.Uint(string(height), 32)
	if err != nil || h == 0 {
		return view, errInvalid
	}
	hash, err := a.request(ctx, network, http.MethodGet, "/block-height/"+strconv.FormatUint(h, 10), nil)
	if err != nil {
		return view, err
	}
	if !validHash(string(hash)) {
		return view, errInvalid
	}
	view.Height, view.Hash = uint32(h), string(hash)
	return view, nil
}
func (a *Adapter) transactionStatus(ctx context.Context, network, txid string, view chainSnapshot) (txStatus, error) {
	var status txStatus
	if !validHash(txid) {
		return status, errInvalid
	}
	if err := a.getJSON(ctx, network, "/tx/"+txid+"/status", &status); err != nil {
		return status, err
	}
	if status.Confirmed == nil {
		return status, errInvalid
	}
	if !*status.Confirmed {
		if status.BlockHeight != nil || status.BlockHash != nil || status.BlockTime != nil {
			return status, errInvalid
		}
		return status, nil
	}
	if status.BlockHeight == nil || *status.BlockHeight > view.Height || *status.BlockHeight == 0 || status.BlockHash == nil || !validHash(*status.BlockHash) || status.BlockTime == nil || *status.BlockTime <= 0 || *status.BlockTime > time.Now().Unix()+300 {
		return status, errInvalid
	}
	hash, err := a.request(ctx, network, http.MethodGet, "/block-height/"+strconv.FormatUint(uint64(*status.BlockHeight), 10), nil)
	if err != nil {
		return status, err
	}
	if string(hash) != *status.BlockHash {
		return status, errors.New("Bitcoin transaction block is not on the selected provider chain")
	}
	return status, nil
}
func (a *Adapter) rawTransaction(ctx context.Context, network, txid string) (*wire.MsgTx, string, error) {
	if !validHash(txid) {
		return nil, "", errInvalid
	}
	data, err := a.request(ctx, network, http.MethodGet, "/tx/"+txid+"/hex", nil)
	if err != nil {
		return nil, "", err
	}
	if len(data) > MaxPreviousTxBytes*2 || len(data)%2 != 0 || strings.ToLower(string(data)) != string(data) {
		return nil, "", errInvalid
	}
	raw, err := hex.DecodeString(string(data))
	if err != nil {
		return nil, "", errInvalid
	}
	tx, err := DecodeTransaction(raw)
	if err != nil || tx.TxHash().String() != txid {
		return nil, "", errInvalid
	}
	return tx, string(data), nil
}
func isCoinbase(tx *wire.MsgTx) bool {
	return len(tx.TxIn) == 1 && tx.TxIn[0].PreviousOutPoint.Index == ^uint32(0) && tx.TxIn[0].PreviousOutPoint.Hash == ([32]byte{})
}
func (a *Adapter) spendable(ctx context.Context, account model.Account, view chainSnapshot) ([]Input, error) {
	addresses, err := OwnedAddresses(account)
	if err != nil {
		return nil, err
	}
	scripts, err := OwnedScripts(account)
	if err != nil {
		return nil, err
	}
	type output struct {
		TxID   string   `json:"txid"`
		Vout   *uint32  `json:"vout"`
		Value  *int64   `json:"value"`
		Status txStatus `json:"status"`
	}
	seen := map[string]bool{}
	var inputs []Input
	var total int64
	candidates := 0
	for branch, address := range addresses {
		var outputs []output
		if err := a.getJSON(ctx, account.Network, "/address/"+address+"/utxo", &outputs); err != nil {
			return nil, err
		}
		candidates += len(outputs)
		if outputs == nil || candidates > maxUTXOs {
			return nil, errInvalid
		}
		for _, out := range outputs {
			if !validHash(out.TxID) || out.Vout == nil || out.Value == nil || *out.Value < 0 || *out.Value > MaxMoney || out.Status.Confirmed == nil {
				return nil, errInvalid
			}
			key := out.TxID + ":" + strconv.FormatUint(uint64(*out.Vout), 10)
			if seen[key] {
				return nil, errInvalid
			}
			seen[key] = true
			if !*out.Status.Confirmed {
				continue
			}
			status, err := a.transactionStatus(ctx, account.Network, out.TxID, view)
			if err != nil || !*status.Confirmed || out.Status.BlockHeight == nil || out.Status.BlockHash == nil || *out.Status.BlockHeight != *status.BlockHeight || *out.Status.BlockHash != *status.BlockHash {
				return nil, errInvalid
			}
			tx, raw, err := a.rawTransaction(ctx, account.Network, out.TxID)
			if err != nil || uint64(*out.Vout) >= uint64(len(tx.TxOut)) {
				return nil, errInvalid
			}
			previous := tx.TxOut[*out.Vout]
			if previous.Value != *out.Value || !bytes.Equal(previous.PkScript, scripts[uint32(branch)]) {
				return nil, errInvalid
			}
			var spend struct {
				Spent *bool `json:"spent"`
			}
			if err := a.getJSON(ctx, account.Network, "/tx/"+out.TxID+"/outspend/"+strconv.FormatUint(uint64(*out.Vout), 10), &spend); err != nil {
				return nil, err
			}
			if spend.Spent == nil {
				return nil, errInvalid
			}
			if *spend.Spent {
				continue
			}
			if isCoinbase(tx) && view.Height-*status.BlockHeight+1 < 100 {
				continue
			}
			if previous.Value == 0 {
				continue
			}
			if total > MaxMoney-previous.Value {
				return nil, errInvalid
			}
			total += previous.Value
			inputs = append(inputs, Input{TxID: out.TxID, Vout: *out.Vout, Value: previous.Value, Branch: uint32(branch), PreviousTx: raw})
		}
	}
	return inputs, nil
}

package bitcoin

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

const historyPageSize = 25

type historyCursor struct {
	Version uint32    `json:"version"`
	Account string    `json:"account"`
	Height  uint32    `json:"height"`
	Hash    string    `json:"hash"`
	Last    [2]string `json:"last"`
	Done    [2]bool   `json:"done"`
}

func (*Adapter) HistoryScope() string {
	return "Bounded Esplora address-index history for this account's fixed BIP84 receive and change addresses. Candidate transactions and referenced input outputs are decoded and checked locally; provider inclusion and omissions are trusted, not SPV. Each older page reads up to 25 transactions per address; the first page also checks up to 50 mempool candidates per address. Transactions exceeding 64 inputs, 1000 outputs or the supported raw-byte bound are unavailable. Mixed owned/foreign input funding is left uninterpreted rather than assigning its outputs to this wallet. Comments remain empty. Other address indices, script types and missing indexer history are not discovered."
}

func (a *Adapter) History(ctx context.Context, account model.Account) ([]model.Receipt, error) {
	page, err := a.HistoryPage(ctx, account, "")
	return page.Entries, err
}

func (a *Adapter) HistoryPage(ctx context.Context, account model.Account, cursor string) (model.HistoryPage, error) {
	page := model.HistoryPage{Entries: []model.Receipt{}, Scope: a.HistoryScope()}
	addresses, err := OwnedAddresses(account)
	if err != nil {
		return page, err
	}
	view, err := a.chainView(ctx, account.Network)
	if err != nil {
		return page, err
	}
	state := historyCursor{Version: 1, Account: account.ID, Height: view.Height, Hash: view.Hash}
	first := cursor == ""
	if !first {
		if len(cursor) > 2048 {
			return page, errInvalid
		}
		raw, err := base64.RawURLEncoding.DecodeString(cursor)
		if err != nil || chainutil.DecodeStrict(raw, &state) != nil || state.Version != 1 || state.Account != account.ID || state.Height == 0 || state.Height > view.Height || !validHash(state.Hash) {
			return page, errInvalid
		}
		for i, last := range state.Last {
			if last != "" && !validHash(last) || !state.Done[i] && last == "" {
				return page, errInvalid
			}
		}
		hash, err := a.request(ctx, account.Network, "GET", "/block-height/"+strconv.FormatUint(uint64(state.Height), 10), nil)
		if err != nil || string(hash) != state.Hash {
			return page, errors.New("Bitcoin history checkpoint changed; refresh history")
		}
		view.Height, view.Hash = state.Height, state.Hash
	}
	seen := map[string]bool{}
	type candidate struct {
		TxID string `json:"txid"`
	}
	read := func(path string, limit int) ([]candidate, error) {
		var rows []candidate
		if err := a.getJSON(ctx, account.Network, path, &rows); err != nil {
			return nil, err
		}
		if rows == nil || len(rows) > limit {
			return nil, errInvalid
		}
		local := map[string]bool{}
		for _, row := range rows {
			if !validHash(row.TxID) || local[row.TxID] {
				return nil, errInvalid
			}
			local[row.TxID] = true
		}
		return rows, nil
	}
	add := func(rows []candidate) error {
		for _, row := range rows {
			if seen[row.TxID] {
				continue
			}
			seen[row.TxID] = true
			checked, err := a.historyReceipt(ctx, account, row.TxID, view)
			if err != nil {
				return err
			}
			page.Entries = append(page.Entries, checked)
		}
		return nil
	}
	for branch, address := range addresses {
		if first {
			rows, err := read("/address/"+address+"/txs/mempool", 50)
			if err != nil {
				return page, err
			}
			if err = add(rows); err != nil {
				return page, err
			}
		}
		if state.Done[branch] {
			continue
		}
		path := "/address/" + address + "/txs/chain"
		if state.Last[branch] != "" {
			path += "/" + state.Last[branch]
		}
		rows, err := read(path, historyPageSize)
		if err != nil {
			return page, err
		}
		if len(rows) > 0 {
			last := rows[len(rows)-1].TxID
			if last == state.Last[branch] {
				return page, errInvalid
			}
			state.Last[branch] = last
		}
		if len(rows) < historyPageSize {
			state.Done[branch] = true
		}
		if err = add(rows); err != nil {
			return page, err
		}
	}
	page.Complete = state.Done[0] && state.Done[1]
	if !page.Complete {
		raw, _ := json.Marshal(state)
		page.NextCursor = base64.RawURLEncoding.EncodeToString(raw)
	}
	return page, nil
}

func (a *Adapter) historyReceipt(ctx context.Context, account model.Account, id string, view chainSnapshot) (model.Receipt, error) {
	var empty model.Receipt
	tx, _, err := a.rawTransaction(ctx, account.Network, id)
	if err != nil {
		return empty, err
	}
	if len(tx.TxIn) == 0 || len(tx.TxIn) > 64 || len(tx.TxOut) == 0 || len(tx.TxOut) > 1000 {
		return empty, errInvalid
	}
	status, err := a.transactionStatus(ctx, account.Network, id, view)
	if err != nil {
		return empty, err
	}
	row := receipt(id, status, view)
	row.Explorer = chainutil.TransactionExplorer(account.Network, id)
	scripts, err := OwnedScripts(account)
	if err != nil {
		return empty, err
	}
	params, _ := networkParams(account.Network)
	owned := func(script []byte) bool { return bytes.Equal(script, scripts[0]) || bytes.Equal(script, scripts[1]) }
	addressOf := func(script []byte) string {
		_, addresses, _, err := txscript.ExtractPkScriptAddrs(script, params)
		if err != nil || len(addresses) != 1 {
			return ""
		}
		return addresses[0].EncodeAddress()
	}
	var sumInputs, sumOutputs int64
	ownedInputs, foreignInputs := 0, 0
	var source string
	sameSource := true
	previous := map[string]*wire.MsgTx{}
	seen := map[string]bool{}
	if !isCoinbase(tx) {
		for i, input := range tx.TxIn {
			key := input.PreviousOutPoint.String()
			if seen[key] {
				return empty, errInvalid
			}
			seen[key] = true
			prevID := input.PreviousOutPoint.Hash.String()
			prev := previous[prevID]
			if prev == nil {
				prev, _, err = a.rawTransaction(ctx, account.Network, prevID)
				if err != nil {
					return empty, err
				}
				previous[prevID] = prev
			}
			if uint64(input.PreviousOutPoint.Index) >= uint64(len(prev.TxOut)) {
				return empty, errInvalid
			}
			out := prev.TxOut[input.PreviousOutPoint.Index]
			if out.Value < 0 || out.Value > MaxMoney || sumInputs > MaxMoney-out.Value {
				return empty, errInvalid
			}
			sumInputs += out.Value
			if owned(out.PkScript) {
				ownedInputs++
			} else {
				foreignInputs++
			}
			peer := addressOf(out.PkScript)
			if i == 0 {
				source = peer
			} else if source != peer {
				sameSource = false
			}
		}
	}
	if !sameSource {
		source = ""
	}
	ownedOutputs := 0
	for _, out := range tx.TxOut {
		if out.Value < 0 || out.Value > MaxMoney || sumOutputs > MaxMoney-out.Value {
			return empty, errInvalid
		}
		sumOutputs += out.Value
		if owned(out.PkScript) {
			ownedOutputs++
		}
	}
	if !isCoinbase(tx) && sumOutputs > sumInputs {
		return empty, errInvalid
	}
	if ownedInputs == 0 && ownedOutputs == 0 {
		return empty, errors.New("Bitcoin history candidate does not involve this account")
	}
	if ownedInputs > 0 && foreignInputs > 0 {
		row.Detail = "Bitcoin transaction includes both owned and foreign inputs; output funding attribution is unresolved."
		return row, nil
	}
	for index, out := range tx.TxOut {
		isOwned := owned(out.PkScript)
		if ownedInputs == 0 && !isOwned || ownedInputs > 0 && isOwned {
			continue
		}
		if out.Value == 0 {
			continue
		}
		destination := addressOf(out.PkScript)
		if destination == "" {
			continue
		}
		row.Transfers = append(row.Transfers, model.HistoryTransfer{ID: fmt.Sprintf("output:%d", index), Source: source, Destination: destination, Asset: model.Asset{ID: asset(account.Network), Symbol: "BTC", Decimals: 8}, Atomic: strconv.FormatInt(out.Value, 10)})
	}
	if len(row.Transfers) == 0 {
		row.Detail = "Bitcoin transaction involves this account; no supported direct external payment output was interpreted."
	} else {
		row.Detail = "Locally decoded Bitcoin output effects; provider inclusion and completeness are not independent consensus proofs."
	}
	return row, nil
}

var _ model.HistoryPager = (*Adapter)(nil)

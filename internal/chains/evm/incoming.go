package evm

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"localwallet/internal/model"
)

const incomingTraceBytes = 256 << 10
const incomingTraceNodes = 512
const incomingTraceDepth = 12

var errIncomingUnverified = errors.New("EVM incoming effects remain unverified")

func (a *Adapter) VerifyIncoming(ctx context.Context, account model.Account, requested model.Asset, hash string) (model.Receipt, error) {
	unknown := model.Receipt{Identity: hash, State: "UNKNOWN", Detail: "Exact incoming transaction has not been verified."}
	n, err := a.validateAccount(account)
	if err != nil || !hashValid(hash) {
		return unknown, errIncomingUnverified
	}
	selected, err := asset(n, requested.ID)
	if err != nil || selected != requested {
		return unknown, errIncomingUnverified
	}
	id := "0x" + strings.ToLower(hash[2:])
	unknown.Identity = id
	head, err := a.current(ctx, n)
	if err != nil {
		return unknown, err
	}
	height, _ := hexInteger(head.Number)
	var final *block
	if a.rpc(ctx, n, "eth_getBlockByNumber", []any{"finalized", false}, &final) != nil || final == nil {
		unknown.Detail = "EVM finality is unavailable; incoming delivery remains unverified."
		return unknown, nil
	}
	finalHeight, err := hexInteger(final.Number)
	if err != nil || !finalHeight.IsUint64() || finalHeight.Cmp(height) > 0 || !hashValid(final.Hash) {
		return unknown, errIncomingUnverified
	}
	var canonical *block
	if err = a.rpc(ctx, n, "eth_getBlockByNumber", []any{final.Number, false}, &canonical); err != nil {
		return unknown, err
	}
	if canonical == nil || canonical.Number != final.Number || canonical.Hash != final.Hash {
		return unknown, errIncomingUnverified
	}
	policies := map[string]model.Asset{}
	if selected.Contract != "" {
		if err = a.tokenIdentity(ctx, n, selected, head.Number); err != nil {
			return unknown, err
		}
		policies[strings.ToLower(selected.Contract)] = selected
	}
	var envelope checkedIncomingEnvelope
	row, err := a.checkedIndexedReceiptEnvelope(ctx, n, account, id, height, finalHeight, policies, &envelope)
	if err != nil {
		return unknown, err
	}
	if row == nil {
		return unknown, errIncomingUnverified
	}
	awaitingFinality := row.State == "SUBMITTED" && envelope.Successful && selected.Contract == "" && positiveIncoming(row.Transfers, account.Address) && !strings.EqualFold(envelope.Transaction.From, account.Address)
	if row.State != "CONFIRMED" && !awaitingFinality {
		row.Transfers = nil
		return *row, nil
	}
	if selected.Contract != "" {
		if err = a.tokenIdentity(ctx, n, selected, envelope.BlockNumber); err != nil {
			return unknown, err
		}
		row.Transfers = incomingSelectedEffects(row.Transfers, selected)
		if !positiveIncoming(row.Transfers, account.Address) {
			return unknown, errIncomingUnverified
		}
	} else {
		// The reviewed wallet descriptor is an ordinary key-controlled EOA.
		// Unknown contract/delegated-wallet code cannot establish its spendable
		// native balance, and an owned sender's gas cannot masquerade as payout.
		var code string
		if err = a.rpc(ctx, n, "eth_getCode", []any{account.Address, envelope.BlockNumber}, &code); err != nil {
			return unknown, err
		}
		if code != "0x" || strings.EqualFold(envelope.Transaction.From, account.Address) {
			return unknown, errIncomingUnverified
		}
		row.Transfers = incomingSelectedEffects(row.Transfers, selected)
		if !positiveIncoming(row.Transfers, account.Address) {
			traceCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
			var raw json.RawMessage
			err = a.rpc(traceCtx, n, "debug_traceTransaction", []any{id, map[string]any{"tracer": "callTracer", "timeout": "5s", "tracerConfig": map[string]bool{"onlyTopCall": false}}}, &raw)
			cancel()
			if err != nil || len(raw) == 0 || len(raw) > incomingTraceBytes {
				return unknown, errIncomingUnverified
			}
			row.Transfers, err = a.incomingCallEffects(raw, envelope.Transaction, account, selected)
			if err != nil {
				return unknown, err
			}
		}
	}
	// Recheck the frozen head after traces/historical runtime reads. A changed
	// canonical anchor must not turn stale observations into final delivery.
	if err = a.rpc(ctx, n, "eth_getBlockByNumber", []any{head.Number, false}, &canonical); err != nil {
		return unknown, err
	}
	if canonical == nil || canonical.Number != head.Number || canonical.Hash != head.Hash {
		return unknown, errIncomingUnverified
	}
	if awaitingFinality {
		row.State = "AWAITING_FINALITY"
		row.Detail = "The successful canonical incoming transaction is included in a block above the observed finalized height."
		return *row, nil
	}
	row.Detail = "Exact finalized EVM transaction, canonical receipt and net owned incoming effects verified; read-only, no balance inference."
	return *row, nil
}

func incomingSelectedEffects(all []model.HistoryTransfer, asset model.Asset) []model.HistoryTransfer {
	result := []model.HistoryTransfer{}
	for _, effect := range all {
		if effect.Asset == asset {
			result = append(result, effect)
		}
	}
	return result
}
func positiveIncoming(effects []model.HistoryTransfer, owner string) bool {
	total := new(big.Int)
	seen := map[string]bool{}
	for _, effect := range effects {
		n, err := decimal(effect.Atomic)
		if err != nil || n.Sign() <= 0 || effect.ID == "" || seen[effect.ID] {
			return false
		}
		seen[effect.ID] = true
		if strings.EqualFold(effect.Destination, owner) {
			total.Add(total, n)
		}
		if strings.EqualFold(effect.Source, owner) {
			total.Sub(total, n)
		}
	}
	return total.Sign() > 0 && total.BitLen() <= 256
}

type incomingCall struct {
	Type         string         `json:"type"`
	From         string         `json:"from"`
	To           string         `json:"to"`
	Value        string         `json:"value"`
	Input        string         `json:"input"`
	Error        string         `json:"error"`
	RevertReason string         `json:"revertReason"`
	Calls        []incomingCall `json:"calls"`
}

func traceAddress(value string) bool {
	if len(value) != 42 || !strings.HasPrefix(value, "0x") {
		return false
	}
	_, err := hex.DecodeString(value[2:])
	return err == nil
}
func traceData(value string) ([]byte, error) {
	if len(value) > 128<<10 || len(value) < 2 || !strings.HasPrefix(value, "0x") {
		return nil, errIncomingUnverified
	}
	b, e := hex.DecodeString(value[2:])
	if e != nil {
		return nil, errIncomingUnverified
	}
	return b, nil
}

// callTracer includes the root call. Bind that root to the independently
// checked canonical transaction, then count each real value-moving frame once.
// https://geth.ethereum.org/docs/developers/evm-tracing/built-in-tracers#calltracer
func (a *Adapter) incomingCallEffects(raw []byte, transaction historyTx, account model.Account, asset model.Asset) ([]model.HistoryTransfer, error) {
	var root incomingCall
	if len(raw) > incomingTraceBytes || json.Unmarshal(raw, &root) != nil || root.Type != "CALL" || transaction.To == nil || !strings.EqualFold(root.From, transaction.From) || !strings.EqualFold(root.To, *transaction.To) || root.Error != "" || root.RevertReason != "" {
		return nil, errIncomingUnverified
	}
	rootValue, err := hexInteger(root.Value)
	txValue, other := hexInteger(transaction.Value)
	rootInput, ie := traceData(root.Input)
	txInput, te := traceData(transaction.Input)
	if err != nil || other != nil || rootValue.Cmp(txValue) != 0 || ie != nil || te != nil || !bytes.Equal(rootInput, txInput) {
		return nil, errIncomingUnverified
	}
	effects := []model.HistoryTransfer{}
	nodes := 0
	var walk func(incomingCall, string, string, int, bool, bool) error
	walk = func(call incomingCall, caller, path string, depth int, static, inheritedRevert bool) error {
		nodes++
		if nodes > incomingTraceNodes || depth > incomingTraceDepth || len(call.Calls) > incomingTraceNodes || len(call.Error) > 4096 || len(call.RevertReason) > 4096 {
			return errIncomingUnverified
		}
		reverted := inheritedRevert || call.Error != "" || call.RevertReason != ""
		if reverted {
			for i, child := range call.Calls {
				if err := walk(child, "", fmt.Sprintf("%s.%d", path, i), depth+1, static, true); err != nil {
					return err
				}
			}
			return nil
		}
		if !traceAddress(call.From) || !traceAddress(call.To) || !strings.EqualFold(call.From, caller) {
			return errIncomingUnverified
		}
		value := new(big.Int)
		if call.Value != "" {
			var e error
			value, e = hexInteger(call.Value)
			if e != nil {
				return e
			}
		}
		contextAddress := call.To
		moving := false
		switch call.Type {
		case "CALL", "CREATE", "CREATE2", "SELFDESTRUCT":
			moving = true
		case "STATICCALL":
			static = true
			if value.Sign() != 0 {
				return errIncomingUnverified
			}
		case "DELEGATECALL", "CALLCODE":
			contextAddress = call.From
		default:
			return errIncomingUnverified
		}
		if static && moving && value.Sign() != 0 {
			return errIncomingUnverified
		}
		if call.Type == "SELFDESTRUCT" && len(call.Calls) != 0 {
			return errIncomingUnverified
		}
		if (call.Type == "CALL" || call.Type == "STATICCALL") && strings.EqualFold(call.To, account.Address) && len(call.Calls) != 0 {
			return errIncomingUnverified
		}
		if moving && !static && value.Sign() > 0 && (strings.EqualFold(call.From, account.Address) || strings.EqualFold(call.To, account.Address)) {
			effects = append(effects, model.HistoryTransfer{ID: "evm-call:" + path, Source: call.From, Destination: call.To, Asset: asset, Atomic: value.String()})
		}
		for i, child := range call.Calls {
			if err := walk(child, contextAddress, fmt.Sprintf("%s.%d", path, i), depth+1, static, false); err != nil {
				return err
			}
		}
		return nil
	}
	if err = walk(root, transaction.From, "0", 0, false, false); err != nil {
		return nil, err
	}
	if !positiveIncoming(effects, account.Address) {
		return nil, errIncomingUnverified
	}
	return effects, nil
}

var _ model.IncomingVerifier = (*Adapter)(nil)

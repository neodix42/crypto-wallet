package ton

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"math/big"

	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
)

var _ model.IncomingVerifier = (*Adapter)(nil)

// VerifyIncoming checks an exact transaction and linked target credit using the same
// trusted archival RPC/locally decoded BOC policy as Reconcile. History remains
// OBSERVED: this separate read establishes message linkage and retained credit,
// without a wallet signature, submission, or independent consensus-proof claim.
func (a *Adapter) VerifyIncoming(ctx context.Context, ac model.Account, asset model.Asset, hash string) (model.Receipt, error) {
	if _, _, err := descriptor(ac); err != nil {
		return model.Receipt{}, err
	}
	want, err := incomingTransactionHash(hash)
	if err != nil {
		return model.Receipt{}, err
	}
	if _, err = a.verifyNetwork(ctx, ac.Network); err != nil {
		return model.Receipt{}, err
	}
	if asset == (model.Asset{ID: ac.Network + ":TON", Symbol: "GRAM", Decimals: 9}) {
		return a.verifyNativeIncoming(ctx, ac, asset, want)
	}
	if ac.Network == "ton-mainnet" && asset == usdtAsset() {
		return a.verifyUSDTIncoming(ctx, ac, want)
	}
	return model.Receipt{}, errors.New("TON incoming asset identity is not reviewed")
}

func incomingTransactionHash(value string) ([]byte, error) {
	if len(value) == 64 {
		if decoded, err := hex.DecodeString(value); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	if len(value) <= 44 {
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			decoded, err := encoding.Strict().DecodeString(value)
			if err == nil && len(decoded) == 32 && encoding.EncodeToString(decoded) == value {
				return decoded, nil
			}
		}
	}
	return nil, errors.New("TON incoming transaction hash is invalid")
}

func incomingUnknown(hash []byte) model.Receipt {
	return model.Receipt{Identity: hex.EncodeToString(hash), State: "UNKNOWN", Detail: "Exact incoming transaction and linked successful transfer are not established within bounded archival reads; no payment was authorized or retried"}
}

func (a *Adapter) incomingByHash(ctx context.Context, network, account string, hash []byte) (*tlb.Transaction, error) {
	tx, _, err := a.findArchivedTransaction(ctx, network, account, func(tx *tlb.Transaction) bool { return bytes.Equal(tx.Hash, hash) })
	return tx, err
}

// An internal message hash is an edge, never a transaction identity. Recover its
// producer only from that exact source account's checked archival BOCs.
func (a *Adapter) incomingProducer(ctx context.Context, network, account string, message *tlb.Message) (*tlb.Transaction, error) {
	want, err := message.ToCell()
	if err != nil {
		return nil, err
	}
	var decodeErr error
	tx, _, err := a.findArchivedTransaction(ctx, network, account, func(candidate *tlb.Transaction) bool {
		outputs, outputErr := internalOutputs(candidate)
		if outputErr != nil {
			decodeErr = outputErr
			return false
		}
		matches := 0
		for _, output := range outputs {
			got, cellErr := output.ToCell()
			if cellErr != nil {
				decodeErr = cellErr
				return false
			}
			if sameCell(want, got) {
				matches++
			}
		}
		return matches == 1
	})
	if err != nil {
		return nil, err
	}
	if decodeErr != nil {
		return nil, decodeErr
	}
	if tx != nil {
		description, ordinary := tx.Description.(tlb.TransactionDescriptionOrdinary)
		if ok, known := success(tx); !ordinary || !known || !ok || description.ActionPhase == nil {
			return nil, nil
		}
	}
	return tx, nil
}

func retainedNativeCredit(tx *tlb.Transaction, incoming *tlb.InternalMessage) bool {
	d, ordinary := tx.Description.(tlb.TransactionDescriptionOrdinary)
	if !ordinary || d.Destroyed || d.BouncePhase != nil || d.CreditPhase == nil || incoming.Bounced || incoming.Amount.Nano().Sign() <= 0 || incoming.ExtraCurrencies != nil && !incoming.ExtraCurrencies.IsEmpty() || d.CreditPhase.Credit.ExtraCurrencies != nil && !d.CreditPhase.Credit.ExtraCurrencies.IsEmpty() || d.CreditPhase.Credit.Coins.Nano().Cmp(incoming.Amount.Nano()) < 0 {
		return false
	}
	// A recipient that immediately forwards funds does not establish the full
	// quoted amount retained by the owned account. Unknown descriptions remain
	// unresolved instead of turning a history message into a balance assertion.
	outputs, err := internalOutputs(tx)
	if err != nil || len(outputs) != 0 {
		return false
	}
	if ok, known := success(tx); known && ok {
		return true
	}
	skipped, ok := d.ComputePhase.Phase.(tlb.ComputePhaseSkipped)
	return !incoming.Bounce && incoming.StateInit == nil && d.ActionPhase == nil && ok && (skipped.Reason.Type == tlb.ComputeSkipReasonNoState || skipped.Reason.Type == tlb.ComputeSkipReasonNoGas)
}

func (a *Adapter) verifyNativeIncoming(ctx context.Context, ac model.Account, asset model.Asset, hash []byte) (model.Receipt, error) {
	r := incomingUnknown(hash)
	tx, err := a.incomingByHash(ctx, ac.Network, ac.Address, hash)
	if err != nil {
		return r, err
	}
	if tx == nil {
		tx, err = a.incomingNativeFromSource(ctx, ac, hash)
		if err != nil || tx == nil {
			return r, err
		}
	}
	if tx.Now == 0 || tx.IO.In == nil || tx.IO.In.MsgType != tlb.MsgTypeInternal {
		return r, nil
	}
	owner, _ := parseAddress(ac.Network, ac.Address)
	message := tx.IO.In.AsInternal()
	if !historyPeer(message.SrcAddr) || message.SrcAddr.Equals(owner) || message.DstAddr == nil || !message.DstAddr.Equals(owner) || !retainedNativeCredit(tx, message) {
		return r, nil
	}
	// Unlike an inert History message observation, this is an economic receipt
	// used to check a swap minimum. Recipient storage/compute fees can consume
	// some of the incoming native credit, including when older holdings could
	// have paid them. Count only the conservative increase from this message.
	fees := tx.TotalFees.Coins.Nano()
	if fees.Sign() < 0 || tx.TotalFees.ExtraCurrencies != nil && !tx.TotalFees.ExtraCurrencies.IsEmpty() {
		return r, nil
	}
	net := new(big.Int).Sub(message.Amount.Nano(), fees)
	if net.Sign() <= 0 {
		return r, nil
	}
	producer, err := a.incomingProducer(ctx, ac.Network, message.SrcAddr.StringRaw(), tx.IO.In)
	if err != nil || producer == nil {
		return r, err
	}
	comment, err := historyComment(message)
	if err != nil {
		return r, err
	}
	r.State, r.Timestamp, r.Block = "CONFIRMED", int64(tx.Now), hex.EncodeToString(tx.Hash)
	r.Explorer = chainutil.TransactionExplorer(ac.Network, r.Identity)
	r.Detail = "Exact recipient transaction, net native credit after recorded recipient fees and successful source action linked by the complete internal-message BOC (trusted archival RPC; no independent consensus proof)"
	r.Transfers = []model.HistoryTransfer{{ID: "in", Source: message.SrcAddr.StringRaw(), Destination: owner.StringRaw(), Asset: asset, Atomic: net.String(), Comment: comment}}
	return r, nil
}

func (a *Adapter) verifyUSDTIncoming(ctx context.Context, ac model.Account, hash []byte) (model.Receipt, error) {
	r := incomingUnknown(hash)
	if err := a.verifyUSDT(ctx, ac.Network); err != nil {
		return r, err
	}
	state, err := a.jettonState(ctx, ac.Network, ac.Address)
	if err != nil || !state.Active {
		return r, err
	}
	owner, _ := parseAddress(ac.Network, ac.Address)
	wallet, _ := parseAddress(ac.Network, state.Address)
	tx, err := a.incomingByHash(ctx, ac.Network, state.Address, hash)
	if err != nil {
		return r, err
	}
	var notification *tlb.Transaction
	if tx == nil {
		// Some providers identify the owner's notification transaction. Admit
		// that identity only after recovering its exact canonical token producer.
		notification, err = a.incomingByHash(ctx, ac.Network, ac.Address, hash)
		if err != nil {
			return r, err
		}
		if notification == nil {
			tx, err = a.incomingUSDTFromSource(ctx, ac, state.Address, hash)
			if err != nil || tx == nil {
				return r, err
			}
		}
	}
	if notification != nil {
		if notification.IO.In == nil || notification.IO.In.MsgType != tlb.MsgTypeInternal || !jettonNotificationIdentity(notification) {
			return r, nil
		}
		in := notification.IO.In.AsInternal()
		if in.SrcAddr == nil || !in.SrcAddr.Equals(wallet) || in.DstAddr == nil || !in.DstAddr.Equals(owner) || in.Bounced || in.Amount.Nano().Sign() <= 0 {
			return r, nil
		}
		tx, err = a.incomingProducer(ctx, ac.Network, state.Address, notification.IO.In)
		if err != nil || tx == nil {
			return r, err
		}
	}
	if tx.Now == 0 || tx.IO.In == nil || tx.IO.In.MsgType != tlb.MsgTypeInternal {
		return r, nil
	}
	if ok, known := success(tx); !known || !ok {
		return r, nil
	}
	incoming := tx.IO.In.AsInternal()
	if incoming.DstAddr == nil || !incoming.DstAddr.Equals(wallet) || incoming.Bounced || incoming.ExtraCurrencies != nil && !incoming.ExtraCurrencies.IsEmpty() {
		return r, nil
	}
	credit, matched, err := parseJettonCredit(incoming.Body)
	if err != nil || !matched {
		return r, err
	}
	master, _ := parseAddress(ac.Network, USDTMaster)
	source, from := master, master.StringRaw()
	if incoming.SrcAddr == nil {
		return r, nil
	}
	if !incoming.SrcAddr.Equals(master) {
		if !historyPeer(credit.From) || credit.From.Equals(owner) {
			return r, nil
		}
		sourceState, stateErr := a.jettonState(ctx, ac.Network, credit.From.StringRaw())
		if stateErr != nil || !sourceState.Active {
			return r, stateErr
		}
		source, _ = parseAddress(ac.Network, sourceState.Address)
		from = credit.From.StringRaw()
	}
	if !incoming.SrcAddr.Equals(source) {
		return r, nil
	}
	producer, err := a.incomingProducer(ctx, ac.Network, source.StringRaw(), tx.IO.In)
	if err != nil || producer == nil {
		return r, err
	}
	if notification != nil {
		want, bodyErr := incomingNotificationBody(incoming.Body, credit)
		forward, valid := new(big.Int).SetString(credit.Forward, 10)
		in := notification.IO.In.AsInternal()
		if bodyErr != nil || !valid || forward.Sign() <= 0 || in.Amount.Nano().Cmp(forward) != 0 || !sameCell(in.Body, want) || notification.Now == 0 {
			return r, nil
		}
		// The notification is a later index identity, not a later token credit.
		// Keep the earliest checked destination leg so an old token receipt
		// cannot become fresh merely because its notification arrived later.
		r.Timestamp = int64(tx.Now)
		if notification.Now < tx.Now {
			r.Timestamp = int64(notification.Now)
		}
	} else {
		r.Timestamp = int64(tx.Now)
	}
	r.State, r.Block = "CONFIRMED", hex.EncodeToString(tx.Hash)
	r.Explorer = chainutil.TransactionExplorer(ac.Network, r.Identity)
	r.Detail = "Exact incoming transaction, pinned canonical USDT owner/master/wallet code and successful source/recipient execution linked by the complete internal-message BOC (trusted archival RPC; no independent consensus proof)"
	r.Transfers = []model.HistoryTransfer{{ID: "usdt-in", Source: from, Destination: owner.StringRaw(), Asset: usdtAsset(), Atomic: credit.Amount, Comment: credit.Comment}}
	return r, nil
}

func incomingNotificationBody(body *cell.Cell, credit jettonCredit) (*cell.Cell, error) {
	s, err := body.BeginParse()
	if err != nil {
		return nil, err
	}
	for _, bits := range []uint{32, 64} {
		if _, err = s.LoadUInt(bits); err != nil {
			return nil, err
		}
	}
	if _, err = s.LoadBigCoins(); err != nil {
		return nil, err
	}
	for i := 0; i < 2; i++ {
		if _, err = s.LoadAddr(); err != nil {
			return nil, err
		}
	}
	if _, err = s.LoadBigCoins(); err != nil {
		return nil, err
	}
	amount, ok := new(big.Int).SetString(credit.Amount, 10)
	if !ok {
		return nil, errors.New("invalid USDT notification amount")
	}
	return cell.BeginCell().MustStoreUInt(0x7362d09c, 32).MustStoreUInt(credit.Query, 64).MustStoreBigCoins(amount).MustStoreAddr(credit.From).MustStoreBuilder(s.MustToCell().ToBuilder()).EndCell(), nil
}

package ton

import (
	"bytes"
	"context"
	"errors"

	"github.com/xssnick/tonutils-go/address"
	"github.com/xssnick/tonutils-go/tlb"
	"github.com/xssnick/tonutils-go/tvm/cell"
	"localwallet/internal/model"
)

// Source-hash compatibility is an additional bounded search, never a guess that
// a provider's hash identifies a particular TON leg. Every successful result
// has an exact account transaction BOC and complete message links to own credit.
const incomingSourcePages = 8
const incomingSourceAccounts = 16
const incomingSourceReads = 96

var errIncomingSourceBudget = errors.New("TON incoming source graph exceeds its bounded archival read budget")

type incomingSourceSearch struct {
	a       *Adapter
	ctx     context.Context
	network string
	reads   int
	sources map[string]bool
	hashes  map[string]*tlb.Transaction
}

func newIncomingSourceSearch(ctx context.Context, a *Adapter, network string) *incomingSourceSearch {
	return &incomingSourceSearch{a: a, ctx: ctx, network: network, sources: map[string]bool{}, hashes: map[string]*tlb.Transaction{}}
}

func (s *incomingSourceSearch) find(account string, match func(*tlb.Transaction) (bool, error)) (*tlb.Transaction, error) {
	var position *transactionPosition
	for page := 0; page < incomingSourcePages; page++ {
		if s.reads >= incomingSourceReads {
			return nil, errIncomingSourceBudget
		}
		if err := s.ctx.Err(); err != nil {
			return nil, err
		}
		s.reads++
		txs, err := s.a.transactionsAt(s.ctx, s.network, account, position)
		if err != nil {
			return nil, err
		}
		next, _, err := linkedTransactions(txs, position)
		if err != nil {
			return nil, err
		}
		for _, tx := range txs {
			ok, err := match(tx)
			if err != nil {
				return nil, err
			}
			if ok {
				return tx, nil
			}
		}
		if next == nil {
			return nil, nil
		}
		position = next
	}
	return nil, nil
}

func (s *incomingSourceSearch) sourceAccount(account string) error {
	if s.sources[account] {
		return nil
	}
	if len(s.sources) >= incomingSourceAccounts {
		return errIncomingSourceBudget
	}
	s.sources[account] = true
	return nil
}

func (s *incomingSourceSearch) byHash(account string, hash []byte) (*tlb.Transaction, error) {
	if tx, known := s.hashes[account]; known {
		return tx, nil
	}
	if err := s.sourceAccount(account); err != nil {
		return nil, err
	}
	tx, err := s.find(account, func(tx *tlb.Transaction) (bool, error) { return bytes.Equal(tx.Hash, hash), nil })
	if err == nil {
		s.hashes[account] = tx
	}
	return tx, err
}

func incomingSuccessfulProducer(tx *tlb.Transaction) bool {
	if tx == nil {
		return false
	}
	d, ordinary := tx.Description.(tlb.TransactionDescriptionOrdinary)
	ok, known := success(tx)
	return ordinary && known && ok && d.ActionPhase != nil
}

func incomingExactOutput(tx *tlb.Transaction, message *tlb.Message) (bool, error) {
	want, err := message.ToCell()
	if err != nil {
		return false, err
	}
	outputs, err := internalOutputs(tx)
	if err != nil {
		return false, err
	}
	matches := 0
	for _, output := range outputs {
		got, err := output.ToCell()
		if err != nil {
			return false, err
		}
		if sameCell(want, got) {
			matches++
		}
	}
	return matches == 1, nil
}

func (s *incomingSourceSearch) messageReceiver(account string, message *tlb.Message) (*tlb.Transaction, error) {
	if err := s.sourceAccount(account); err != nil {
		return nil, err
	}
	want, err := message.ToCell()
	if err != nil {
		return nil, err
	}
	return s.find(account, func(tx *tlb.Transaction) (bool, error) {
		if tx.IO.In == nil || tx.IO.In.MsgType != tlb.MsgTypeInternal {
			return false, nil
		}
		got, err := tx.IO.In.ToCell()
		return err == nil && sameCell(want, got), err
	})
}

func (s *incomingSourceSearch) messageProducer(account string, message *tlb.Message) (*tlb.Transaction, error) {
	if err := s.sourceAccount(account); err != nil {
		return nil, err
	}
	return s.find(account, func(tx *tlb.Transaction) (bool, error) {
		if !incomingSuccessfulProducer(tx) {
			return false, nil
		}
		return incomingExactOutput(tx, message)
	})
}

func (a *Adapter) incomingNativeFromSource(ctx context.Context, ac model.Account, hash []byte) (*tlb.Transaction, error) {
	owner, _ := parseAddress(ac.Network, ac.Address)
	search := newIncomingSourceSearch(ctx, a, ac.Network)
	return search.find(ac.Address, func(tx *tlb.Transaction) (bool, error) {
		if tx.Now == 0 || tx.IO.In == nil || tx.IO.In.MsgType != tlb.MsgTypeInternal {
			return false, nil
		}
		in := tx.IO.In.AsInternal()
		if !historyPeer(in.SrcAddr) || in.SrcAddr.Equals(owner) || in.DstAddr == nil || !in.DstAddr.Equals(owner) || !retainedNativeCredit(tx, in) {
			return false, nil
		}
		producer, err := search.byHash(in.SrcAddr.StringRaw(), hash)
		if err != nil || !incomingSuccessfulProducer(producer) {
			return false, err
		}
		return incomingExactOutput(producer, tx.IO.In)
	})
}

func (a *Adapter) incomingUSDTFromSource(ctx context.Context, ac model.Account, recipientWallet string, hash []byte) (*tlb.Transaction, error) {
	owner, _ := parseAddress(ac.Network, ac.Address)
	wallet, _ := parseAddress(ac.Network, recipientWallet)
	search := newIncomingSourceSearch(ctx, a, ac.Network)
	return search.find(recipientWallet, func(tx *tlb.Transaction) (bool, error) {
		if tx.Now == 0 || tx.IO.In == nil || tx.IO.In.MsgType != tlb.MsgTypeInternal {
			return false, nil
		}
		in := tx.IO.In.AsInternal()
		if in.DstAddr == nil || !in.DstAddr.Equals(wallet) || in.Bounced {
			return false, nil
		}
		if ok, known := success(tx); !known || !ok {
			return false, nil
		}
		credit, matched, err := parseJettonCredit(in.Body)
		if err != nil || !matched {
			return false, err
		}
		if !historyPeer(credit.From) || credit.From.Equals(owner) {
			return false, nil
		}
		sourceWallet, err := jettonAddress(credit.From)
		if err != nil || in.SrcAddr == nil || !in.SrcAddr.Equals(sourceWallet) {
			return false, err
		}
		producer, err := search.byHash(credit.From.StringRaw(), hash)
		if err != nil {
			return false, err
		}
		if producer != nil {
			if !incomingSuccessfulProducer(producer) {
				return false, nil
			}
			outputs, err := internalOutputs(producer)
			if err != nil {
				return false, err
			}
			for _, command := range outputs {
				if !incomingJettonCommand(command, credit.From, owner, sourceWallet, in.Body) {
					continue
				}
				tokenTx, err := search.messageReceiver(sourceWallet.StringRaw(), command)
				if err != nil {
					return false, err
				}
				if !incomingSuccessfulProducer(tokenTx) {
					continue
				}
				if matched, err := incomingExactOutput(tokenTx, tx.IO.In); err != nil || matched {
					return matched, err
				}
			}
			return false, nil
		}
		// A provider may also identify the actual source token transaction.
		// Its exact input still needs the successful regular-owner producer.
		tokenTx, err := search.byHash(sourceWallet.StringRaw(), hash)
		if err != nil || !incomingSuccessfulProducer(tokenTx) || tokenTx.IO.In == nil || !incomingJettonCommand(tokenTx.IO.In, credit.From, owner, sourceWallet, in.Body) {
			return false, err
		}
		matched, err = incomingExactOutput(tokenTx, tx.IO.In)
		if err != nil || !matched {
			return false, err
		}
		producer, err = search.messageProducer(credit.From.StringRaw(), tokenTx.IO.In)
		return producer != nil, err
	})
}

// Reconstruct the canonical recipient internal_transfer body from the exact
// source owner's TEP-74 transfer command, retaining response and forward payload
// cells. A matching amount/ticker/query alone never links these executions.
func incomingJettonCommand(message *tlb.Message, sourceOwner, destinationOwner, sourceWallet *address.Address, creditBody *cell.Cell) bool {
	if message == nil || message.MsgType != tlb.MsgTypeInternal {
		return false
	}
	in := message.AsInternal()
	if in.SrcAddr == nil || !in.SrcAddr.Equals(sourceOwner) || in.DstAddr == nil || !in.DstAddr.Equals(sourceWallet) || in.Bounced || in.StateInit != nil || in.ExtraCurrencies != nil && !in.ExtraCurrencies.IsEmpty() || in.Body == nil {
		return false
	}
	s, err := in.Body.BeginParse()
	if err != nil {
		return false
	}
	op, err := s.LoadUInt(32)
	if err != nil || op != 0x0f8a7ea5 {
		return false
	}
	query, err := s.LoadUInt(64)
	if err != nil {
		return false
	}
	amount, err := s.LoadBigCoins()
	if err != nil || amount.Sign() <= 0 {
		return false
	}
	destination, err := s.LoadAddr()
	if err != nil || destination == nil || !destination.Equals(destinationOwner) {
		return false
	}
	response, err := s.LoadAddr()
	if err != nil || response == nil {
		return false
	}
	custom, err := s.LoadBoolBit()
	if err != nil {
		return false
	}
	if custom {
		if _, err := s.LoadRefCell(); err != nil {
			return false
		}
	}
	want := cell.BeginCell().MustStoreUInt(0x178d4519, 32).MustStoreUInt(query, 64).MustStoreBigCoins(amount).MustStoreAddr(sourceOwner).MustStoreAddr(response).MustStoreBuilder(s.MustToCell().ToBuilder()).EndCell()
	return sameCell(want, creditBody)
}

package model

import "context"

// IncomingVerifier is an optional read-only adapter capability for a known
// incoming transaction. The adapter must establish the exact account, asset,
// transaction and received ledger effects before returning CONFIRMED. Missing
// archival evidence remains unresolved; it never authorizes a payment/retry.
// AWAITING_FINALITY describes observed incoming effects without settlement.
// A source transaction may identify a payout only when the adapter proves its
// complete message-linked path to the owned credit. Identity retains that exact
// requested transaction; Timestamp retains destination credit time, not polling
// time, and source/message hashes are never generic aliases.
type IncomingVerifier interface {
	VerifyIncoming(context.Context, Account, Asset, string) (Receipt, error)
}

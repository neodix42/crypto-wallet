package bybit

import (
	"crypto/sha256"
	"strconv"
	"time"
)

// Proofs exist only in this process and are never decoded from IPC, serialized,
// persisted, or supplied by a public caller. A successful signed HTTP read is
// their only producer. The digest identifies the actual API key for that read;
// it contains neither a reusable signature nor an API secret.
type signedReadProof struct {
	endpoint       string
	keyFingerprint [32]byte
	at             time.Time
	valid          bool
}

type apiKeyReadProof struct {
	read   signedReadProof
	userID int64
}

type balanceReadProof struct {
	read                        signedReadProof
	accountType, coin, memberID string
	wallet, transfer, safe, ltv string
}

func newSignedReadProof(endpoint, key string) signedReadProof {
	return signedReadProof{endpoint: endpoint, keyFingerprint: sha256.Sum256([]byte(key)), at: time.Now(), valid: true}
}

func (p signedReadProof) fresh() bool {
	age := time.Since(p.at)
	return p.valid && age >= 0 && age < time.Minute
}

func (b Balance) withOwnQueryProof(proof signedReadProof) Balance {
	b.ownQuery = balanceReadProof{read: proof, accountType: b.AccountType, coin: b.Balance.Coin, memberID: b.MemberID, wallet: b.Balance.WalletBalance, transfer: b.Balance.TransferBalance, safe: b.Balance.TransferSafeAmount, ltv: b.Balance.LtvTransferSafeAmount}
	return b
}

// RequiresOwnQueryProof prevents a real signed observation from falling back to
// public UID equality after its fields, key scope or expiry have changed. Either
// marker is enough to require the complete pair, including when a UID is explicit.
func (b Balance) RequiresOwnQueryProof(info APIKeyInformation) bool {
	return b.ownQuery.read.valid || info.readProof.read.valid
}

// OwnQueryMatches verifies implicit own-account identity only for two recent
// successful reads authenticated by the same actual API key at the same endpoint.
// The request builder never adds memberId or toMemberId selectors. Callers must
// still reject any explicitly returned UID that differs from info.UserID.
func (b Balance) OwnQueryMatches(info APIKeyInformation, endpoint, kind, coin string) bool {
	p, key := b.ownQuery, info.readProof
	return p.read.fresh() && key.read.fresh() && info.UserID > 0 && key.userID == info.UserID &&
		p.read.endpoint == endpoint && key.read.endpoint == endpoint && p.read.keyFingerprint == key.read.keyFingerprint &&
		p.accountType == kind && b.AccountType == kind && p.coin == coin && b.Balance.Coin == coin && p.memberID == b.MemberID && (b.MemberID == "" || b.MemberID == strconv.FormatInt(info.UserID, 10)) &&
		p.wallet == b.Balance.WalletBalance && p.transfer == b.Balance.TransferBalance && p.safe == b.Balance.TransferSafeAmount && p.ltv == b.Balance.LtvTransferSafeAmount
}

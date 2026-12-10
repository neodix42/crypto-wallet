package intents

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"

	"github.com/decred/base58"
	"github.com/xssnick/tonutils-go/address"
	"localwallet/internal/model"
)

// ReceiptMatches accepts only a chain adapter's confirmed effects for the exact
// provider-reported transaction. Source/message/notification aliases describe
// different trace legs and cannot stand in for that transaction's identity.
// Neither a provider status nor a wallet balance increase is receipt evidence.
func ReceiptMatches(r model.Receipt, hash string, account model.Account, asset model.Asset, minimum string, since int64) bool {
	return r.State == "CONFIRMED" && matchesIncomingEffects(r, hash, account, asset, minimum, since)
}

// ReceiptAwaitsFinality is only a progress observation. Settlement still needs
// ReceiptMatches on a later finalized observation of the exact transaction.
func ReceiptAwaitsFinality(r model.Receipt, hash string, account model.Account, asset model.Asset, minimum string, since int64) bool {
	return r.State == "AWAITING_FINALITY" && matchesIncomingEffects(r, hash, account, asset, minimum, since)
}

func matchesIncomingEffects(r model.Receipt, hash string, account model.Account, asset model.Asset, minimum string, since int64) bool {
	wantHash, ok := receiptHash(account.Network, hash)
	gotHash, other := receiptHash(account.Network, r.Identity)
	minimumAtomic, validMinimum := receiptAtomic(minimum)
	if !ok || !other || !bytes.Equal(wantHash, gotHash) || !validMinimum || since <= 0 || r.Timestamp < since || !strings.HasPrefix(asset.ID, account.Network+":") || asset.Decimals > 36 || len(r.Transfers) == 0 || len(r.Transfers) > 1000 {
		return false
	}
	if !receiptSameAddress(account.Network, account.Address, account.Address) {
		return false
	}
	total := new(big.Int)
	seen := map[string]bool{}
	for _, transfer := range r.Transfers {
		if transfer.Asset != asset {
			continue
		}
		incoming := receiptSameAddress(account.Network, transfer.Destination, account.Address)
		outgoing := receiptSameAddress(account.Network, transfer.Source, account.Address)
		if !incoming && !outgoing {
			continue
		}
		amount, valid := receiptAtomic(transfer.Atomic)
		if transfer.ID == "" || len(transfer.ID) > 512 || seen[transfer.ID] || !valid {
			return false
		}
		seen[transfer.ID] = true
		if incoming {
			total.Add(total, amount)
		}
		if outgoing {
			total.Sub(total, amount)
		}
	}
	return total.Sign() > 0 && total.BitLen() <= 256 && total.Cmp(minimumAtomic) >= 0
}

func receiptAtomic(value string) (*big.Int, bool) {
	if len(value) == 0 || len(value) > 78 || value[0] == '0' {
		return nil, false
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return nil, false
		}
	}
	n, ok := new(big.Int).SetString(value, 10)
	return n, ok && n.Sign() > 0 && n.BitLen() <= 256
}

func receiptHash(network, value string) ([]byte, bool) {
	if len(value) > 128 {
		return nil, false
	}
	var decoded []byte
	var err error
	switch network {
	case "ethereum-mainnet", "arbitrum-mainnet", "base-mainnet", "hyperevm-mainnet", "aptos-mainnet":
		if len(value) != 66 || !strings.HasPrefix(value, "0x") {
			return nil, false
		}
		decoded, err = hex.DecodeString(value[2:])
	case "bitcoin-mainnet":
		if len(value) != 64 {
			return nil, false
		}
		decoded, err = hex.DecodeString(value)
	case "ton-mainnet":
		if len(value) == 64 {
			decoded, err = hex.DecodeString(value)
		} else {
			for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
				candidate, decodeErr := encoding.Strict().DecodeString(value)
				if decodeErr == nil && len(candidate) == 32 && encoding.EncodeToString(candidate) == value {
					return candidate, true
				}
			}
			return nil, false
		}
	case "near-mainnet":
		decoded = base58.Decode(value)
		if base58.Encode(decoded) != value {
			return nil, false
		}
	default:
		return nil, false
	}
	return decoded, err == nil && len(decoded) == 32
}

func receiptSameAddress(network, left, right string) bool {
	if left == "" || right == "" || len(left) > 128 || len(right) > 128 {
		return false
	}
	switch network {
	case "ethereum-mainnet", "arbitrum-mainnet", "base-mainnet", "hyperevm-mainnet":
		if len(left) != 42 || len(right) != 42 || !strings.HasPrefix(left, "0x") || !strings.HasPrefix(right, "0x") {
			return false
		}
		a, err := hex.DecodeString(left[2:])
		b, other := hex.DecodeString(right[2:])
		return err == nil && other == nil && bytes.Equal(a, b)
	case "aptos-mainnet":
		decode := func(value string) ([]byte, bool) {
			if !strings.HasPrefix(value, "0x") || len(value) < 3 || len(value) > 66 {
				return nil, false
			}
			value = value[2:]
			if len(value)%2 != 0 {
				value = "0" + value
			}
			decoded, err := hex.DecodeString(strings.Repeat("0", 64-len(value)) + value)
			return decoded, err == nil
		}
		a, ok := decode(left)
		b, other := decode(right)
		return ok && other && bytes.Equal(a, b)
	case "ton-mainnet":
		decode := func(value string) (*address.Address, error) {
			if strings.Contains(value, ":") {
				return address.ParseRawAddr(value)
			}
			return address.ParseAddr(value)
		}
		a, err := decode(left)
		b, other := decode(right)
		return err == nil && other == nil && a.Type() == address.StdAddress && b.Type() == address.StdAddress && !a.IsTestnetOnly() && !b.IsTestnetOnly() && a.Equals(b)
	case "bitcoin-mainnet", "near-mainnet":
		return left == right
	default:
		return false
	}
}

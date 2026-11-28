package exchange

import (
	"encoding/hex"
	"strings"

	"localwallet/internal/exchange/bybit"
	"localwallet/internal/strictjson"
)

// VenueLedger identifies custody funds, never an on-chain wallet/token. Its
// UID is private encrypted authorization evidence and is omitted from public
// coordinator views. An absent venue field preserves legacy wallet digests.
type VenueLedger struct {
	UID         string `json:"uid"`
	AccountType string `json:"accountType"`
	Coin        string `json:"coin,omitempty"`
	Symbol      string `json:"symbol,omitempty"`
	BaseCoin    string `json:"baseCoin,omitempty"`
	QuoteCoin   string `json:"quoteCoin,omitempty"`
}

func (v VenueLedger) Valid(kind string) bool {
	if v.UID == "" || len(v.UID) > 32 || v.UID[0] == '0' {
		return false
	}
	for _, ch := range v.UID {
		if ch < '0' || ch > '9' {
			return false
		}
	}
	switch kind {
	case "swap":
		return v.AccountType == "UNIFIED" && v.Coin == "" && bybit.VenueSpotIdentity(v.Symbol, v.BaseCoin, v.QuoteCoin)
	case "transfer":
		return (v.AccountType == "FUND" || v.AccountType == "UNIFIED") && bybit.ValidCoin(v.Coin) && v.Symbol == "" && v.BaseCoin == "" && v.QuoteCoin == ""
	}
	return false
}

func (v VenueLedger) ValidPayload(kind, id, payload string) bool {
	decoded, err := hex.DecodeString(id)
	if !v.Valid(kind) || err != nil || len(decoded) != 16 || strings.ToLower(id) != id {
		return false
	}
	switch kind {
	case "swap":
		var order bybit.SpotOrder
		return strictjson.Decode([]byte(payload), &order) == nil && order.OrderLinkID == id && order.Symbol == v.Symbol && bybit.ValidateVenueSpotOrder(order, v.BaseCoin, v.QuoteCoin) == nil
	case "transfer":
		var transfer bybit.TransferRequest
		return strictjson.Decode([]byte(payload), &transfer) == nil && bybit.ValidateTransfer(transfer) == nil &&
			transfer.TransferID == id[:8]+"-"+id[8:12]+"-"+id[12:16]+"-"+id[16:20]+"-"+id[20:] && transfer.Coin == v.Coin && transfer.FromAccountType == v.AccountType
	}
	return false
}

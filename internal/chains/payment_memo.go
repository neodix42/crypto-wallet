package chains

import (
	"strings"
	"unicode/utf8"

	"localwallet/internal/chains/near"
	"localwallet/internal/chains/ton"
	"localwallet/internal/model"
)

type MemoFormat uint8

const (
	NoMemo MemoFormat = iota
	TONComment
	NEP141Memo
)

// PaymentMemo reports the on-chain text format for an ordinary wallet send.
// An exchange tag is usable only if its venue also accepts that format.
func PaymentMemo(account model.Account, asset model.Asset) MemoFormat {
	switch account.Family {
	case "ton":
		if asset.ID == account.Network+":TON" && asset.Contract == "" || account.Network == "ton-mainnet" && asset.ID == "ton-mainnet:USDT" && asset.Contract == ton.USDTMaster {
			return TONComment
		}
	case "near":
		if asset.Contract != "" && asset.ID == account.Network+":nep141:"+asset.Contract {
			return NEP141Memo
		}
	}
	return NoMemo
}

func (format MemoFormat) Valid(text string) bool {
	switch format {
	case TONComment:
		return len(text) <= 120 && utf8.ValidString(text) && !strings.ContainsRune(text, 0)
	case NEP141Memo:
		return near.ValidTransferMemo(text)
	default:
		return text == ""
	}
}

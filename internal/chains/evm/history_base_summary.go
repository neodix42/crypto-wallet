package evm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"golang.org/x/net/html"
	"localwallet/internal/model"
)

// The ordinary Base address page exposes a recent normal-transaction table
// even when its all-time /txs endpoint or paid API is unavailable. Use only that
// explicitly named table, never internal-call, deposit, token or script links.
func (a *Adapter) historyBaseSummaryCandidates(ctx context.Context, account model.Account) ([]string, error) {
	if account.Network != "base-mainnet" || !common.IsHexAddress(account.Address) {
		return nil, errors.New("invalid Base summary owner")
	}
	raw, err := a.historyPublicHTML(ctx, "https://basescan.org/address/"+strings.ToLower(account.Address))
	if err != nil {
		return nil, err
	}
	return baseSummaryHistoryIdentities(raw, account.Address)
}

func baseSummaryHistoryIdentities(raw []byte, owner string) ([]string, error) {
	if len(raw) > 2<<20 {
		return nil, errors.New("Base summary response exceeded bound")
	}
	z := html.NewTokenizer(bytes.NewReader(raw))
	z.SetMaxBuf(2 << 20)
	var table bytes.Buffer
	var ids []string
	depth, tables, markers := 0, 0, 0
	selected, found := false, false
	for count := 0; ; count++ {
		if count > 131072 {
			return nil, errors.New("Base summary token count exceeded bound")
		}
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() != io.EOF || depth != 0 || markers != 1 || !found {
				return nil, errors.New("Base summary transaction table unavailable or changed")
			}
			return ids, nil
		}
		current := z.Token()
		if kind == html.StartTagToken && current.Data == "table" {
			if depth == 0 {
				table.Reset()
				selected = false
				tables++
			}
			depth++
			if depth > 8 || tables > 32 {
				return nil, errors.New("Base summary table count exceeded bound")
			}
		}
		if depth == 0 {
			continue
		}
		if kind == html.StartTagToken && current.Data == "thead" {
			for _, attribute := range current.Attr {
				if attribute.Key == "id" && attribute.Val == "ContentPlaceHolder1_theadTxnTable" {
					// Tokenization normalizes duplicate attributes. The reviewed
					// header uses one literal identifier; repeated or encoded
					// alternatives are not a second source of table authority.
					if bytes.Count(z.Raw(), []byte("ContentPlaceHolder1_theadTxnTable")) != 1 {
						return nil, errors.New("ambiguous Base summary transaction header")
					}
					markers++
					if markers > 1 {
						return nil, errors.New("ambiguous Base summary transaction table")
					}
					selected = true
				}
			}
		}
		table.Write(z.Raw())
		if kind == html.EndTagToken && current.Data == "table" {
			depth--
			if depth == 0 && selected {
				var err error
				ids, err = publicHistoryIdentities(table.Bytes(), owner)
				if err != nil {
					return nil, err
				}
				found = true
			}
		}
	}
}

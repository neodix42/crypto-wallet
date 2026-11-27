package evm

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"golang.org/x/net/html"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

// Public HTML supplies contract candidates only. It is never rendered, and no
// displayed amount, token symbol, artwork, script, cookie or link is trusted.
func (a *Adapter) publicBaseTokenCandidates(ctx context.Context, account model.Account) ([]string, error) {
	if account.Network != "base-mainnet" || a.HTTPClient == nil {
		return nil, ipc.NewRequestError("PROVIDER_UNAVAILABLE")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://basescan.org/address/"+strings.ToLower(account.Address), nil)
	if err != nil {
		return nil, ipc.NewRequestError("PROVIDER_UNAVAILABLE")
	}
	req.Header.Set("Accept", "text/html")
	req.Header.Set("User-Agent", "CryptoWallet")
	client := *a.HTTPClient
	client.Jar = nil
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return nil, tokenDiscoveryReadError(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, tokenDiscoveryHTTPError(response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, (2<<20)+1))
	if err != nil || len(raw) > 2<<20 {
		return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	contracts, err := publicBaseTokenContracts(raw, account.Address)
	if err != nil {
		return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	return contracts, nil
}

func publicBaseTokenContracts(raw []byte, owner string) ([]string, error) {
	invalid := errors.New("invalid or unbound public token holdings")
	if len(raw) > 2<<20 || len(owner) != 42 || !strings.HasPrefix(owner, "0x") || !common.IsHexAddress(owner) {
		return nil, invalid
	}
	z := html.NewTokenizer(bytes.NewReader(raw))
	z.SetMaxBuf(2 << 20)
	depth, rootDepth, roots := 0, 0, 0
	closed := false
	contracts := []string{}
	seen := map[string]bool{}
	for count := 0; ; count++ {
		if count > 131072 {
			return nil, invalid
		}
		typ := z.Next()
		if typ == html.ErrorToken {
			// A missing/empty holdings widget is not proof of no holdings. The
			// configured-RPC fallback may still find recent transfer candidates.
			if z.Err() != io.EOF || roots != 1 || !closed || len(contracts) == 0 {
				return nil, invalid
			}
			return contracts, nil
		}
		t := z.Token()
		if typ == html.StartTagToken || typ == html.SelfClosingTagToken {
			if t.Data == "div" {
				depth++
				if depth > 128 {
					return nil, invalid
				}
				for _, attribute := range t.Attr {
					if attribute.Key == "id" && attribute.Val == "ContentPlaceHolder1_tokenbalance" {
						roots++
						if roots != 1 || typ != html.StartTagToken {
							return nil, invalid
						}
						rootDepth = depth
					}
				}
			}
			if roots != 1 || closed || depth < rootDepth || t.Data != "a" {
				continue
			}
			for _, attribute := range t.Attr {
				if attribute.Key != "href" || !strings.HasPrefix(attribute.Val, "/token/") {
					continue
				}
				u, err := url.Parse(attribute.Val)
				if err != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" || u.RawPath != "" {
					return nil, invalid
				}
				contract := strings.TrimPrefix(u.Path, "/token/")
				query, err := url.ParseQuery(u.RawQuery)
				if err != nil || len(query) != 1 || len(query["a"]) != 1 || !strings.EqualFold(query.Get("a"), owner) || len(contract) != 42 || !strings.HasPrefix(contract, "0x") || !common.IsHexAddress(contract) {
					return nil, invalid
				}
				contract = common.HexToAddress(contract).Hex()
				if !seen[contract] {
					if len(contracts) >= 256 {
						return nil, invalid
					}
					seen[contract] = true
					contracts = append(contracts, contract)
				}
			}
		} else if typ == html.EndTagToken && t.Data == "div" {
			if roots == 1 && !closed && depth == rootDepth {
				closed = true
			}
			depth--
			if depth < 0 {
				return nil, invalid
			}
		}
	}
}

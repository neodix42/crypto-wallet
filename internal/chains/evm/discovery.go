package evm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

// Discovery is read-only and never installs a token policy or enables signing.
// The indexer supplies candidate addresses only. All displayed metadata and
// atomic balances come from the configured, chain-checked RPC at one block.
type DiscoveredToken struct {
	Token   model.ERC20Token `json:"token"`
	Balance model.Balance    `json:"balance"`
}
type TokenDiscovery struct {
	Items        []DiscoveredToken `json:"items"`
	Unavailable  int               `json:"unavailable"`
	Limited      bool              `json:"limited"`
	Provider     string            `json:"provider"`
	Source       string            `json:"source,omitempty"`
	IndexerError string            `json:"indexerError,omitempty"`
	RecentBlocks uint64            `json:"recentBlocks,omitempty"`
}

func discoveryEndpoint(network string) string {
	switch network {
	case "base-mainnet":
		return "https://base.blockscout.com"
	case "base-sepolia":
		return "https://base-sepolia.blockscout.com"
	}
	return ""
}

func (a *Adapter) DiscoverTokens(ctx context.Context, account model.Account) (TokenDiscovery, error) {
	result := TokenDiscovery{Items: []DiscoveredToken{}, Source: "blockscout", Provider: "Blockscout candidate index; balances checked through Base RPC. Inventory may be incomplete."}
	n, err := a.validateAccount(account)
	endpoint := discoveryEndpoint(account.Network)
	if err != nil || endpoint == "" || a.HTTPClient == nil {
		return result, errors.New("token discovery requires an owned Base wallet")
	}
	contracts, indexErr := a.blockscoutTokenCandidates(ctx, account, endpoint)
	var b block
	if indexErr != nil && account.Network == "base-mainnet" && ctx.Err() == nil {
		result.IndexerError = ipc.PublicErrorCode(indexErr)
		contracts, err = a.publicBaseTokenCandidates(ctx, account)
		if err == nil {
			result.Source, result.Limited = "basescan-holdings", true
			result.Provider = "Bounded public Basescan holdings candidates; balances checked through Base RPC. Not a complete token inventory."
		} else if ctx.Err() == nil {
			b, err = a.current(ctx, n)
			if err == nil {
				contracts, result.RecentBlocks, err = a.recentBaseTokenCandidates(ctx, n, account, b)
			}
			if err == nil {
				result.Source, result.Limited = "rpc-recent-transfers", true
				result.Provider = "Recent Transfer candidates from the configured Base RPC. Not a complete token inventory."
			}
		}
		if err != nil {
			return result, indexErr
		}
	} else if indexErr != nil {
		return result, indexErr
	}
	if b.Number == "" {
		b, err = a.current(ctx, n)
		if err != nil {
			return result, tokenDiscoveryReadError(err)
		}
	}
	seen := map[string]bool{}
	for _, asset := range n.Assets {
		if asset.Contract != "" {
			seen[strings.ToLower(asset.Contract)] = true
		}
	}
	inspected := 0
	for _, contract := range contracts {
		if a.ValidateAddress(n.ID, contract) != nil {
			result.Unavailable++
			continue
		}
		contract = common.HexToAddress(contract).Hex()
		key := strings.ToLower(contract)
		if seen[key] {
			continue
		}
		seen[key] = true
		if inspected >= MaxImportedTokens {
			result.Limited = true
			break
		}
		inspected++
		if ctx.Err() != nil {
			result.Limited = true
			break
		}
		token, err := a.inspectTokenAt(ctx, n, contract, b.Number)
		if err != nil {
			result.Unavailable++
			continue
		}
		// Discovery observes candidates; it never installs a spending policy.
		observed, err := a.WithTokens([]model.ERC20Token{token})
		if err != nil {
			result.Unavailable++
			continue
		}
		value, err := observed.balance(ctx, n, account, token.Asset, b.Number)
		if err != nil {
			result.Unavailable++
			continue
		}
		if value.Sign() == 0 {
			continue
		}
		result.Items = append(result.Items, DiscoveredToken{Token: token, Balance: model.Balance{Asset: token.Asset.ID, Atomic: value.String(), State: "provider-observed", At: b.Hash}})
	}
	return result, nil
}

func tokenDiscoveryReadError(err error) error {
	code := ipc.ClassifyErrorCode(err)
	switch code {
	case "REQUEST_CANCELLED", "NETWORK_TIMEOUT", "NETWORK_TLS_FAILED", "NETWORK_UNAVAILABLE":
	default:
		code = "PROVIDER_UNAVAILABLE"
	}
	return ipc.NewRequestError(code)
}

func tokenDiscoveryHTTPError(status int) error {
	code := ipc.HTTPStatusErrorCode(status)
	if code == "REQUEST_FAILED_STATE_UNKNOWN" {
		code = "PROVIDER_INVALID_RESPONSE"
	}
	return ipc.NewRequestError(code)
}

func (a *Adapter) blockscoutTokenCandidates(ctx context.Context, account model.Account, endpoint string) ([]string, error) {
	// No caller-supplied URL, cookies, credentials, remote artwork, redirects or
	// response error text can cross this boundary. Only the public address is sent.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint+"/api/v2/addresses/"+account.Address+"/token-balances", nil)
	if err != nil {
		return nil, ipc.NewRequestError("PROVIDER_UNAVAILABLE")
	}
	req.Header.Set("Accept", "application/json")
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
	raw, err := io.ReadAll(io.LimitReader(response.Body, (256<<10)+1))
	if err != nil || len(raw) > 256<<10 {
		return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	var checked any
	if StrictJSON(raw, &checked) != nil {
		return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	var entries []struct {
		Token struct {
			Address string `json:"address_hash"`
			Type    string `json:"type"`
		} `json:"token"`
	}
	if json.Unmarshal(raw, &entries) != nil || entries == nil || len(entries) > 256 {
		return nil, ipc.NewRequestError("PROVIDER_INVALID_RESPONSE")
	}
	contracts := []string{}
	for _, entry := range entries {
		if entry.Token.Type == "ERC-20" {
			contracts = append(contracts, entry.Token.Address)
		}
	}
	return contracts, nil
}

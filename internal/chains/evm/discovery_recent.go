package evm

import (
	"context"
	"errors"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"localwallet/internal/model"
)

const MaxTokenDiscoveryRecentBlocks = 2048

// A bounded recent log scan can find candidates when public indexes are
// unavailable. Older holdings are deliberately unknown; no inventory claim or
// amount is derived from these untrusted events. RPC balance checks follow.
func (a *Adapter) recentBaseTokenCandidates(ctx context.Context, n model.Network, account model.Account, head block) ([]string, uint64, error) {
	invalid := errors.New("recent token discovery unavailable or invalid")
	end, err := hexInteger(head.Number)
	if err != nil || !end.IsUint64() {
		return nil, 0, invalid
	}
	start := uint64(0)
	if end.Uint64() >= MaxTokenDiscoveryRecentBlocks {
		start = end.Uint64() - MaxTokenDiscoveryRecentBlocks + 1
	}
	event := crypto.Keccak256Hash([]byte("Transfer(address,address,uint256)")).Hex()
	owner := common.BytesToHash(common.HexToAddress(account.Address).Bytes()).Hex()
	contracts := []string{}
	seen := map[string]bool{}
	for _, topics := range [][]any{{event, owner}, {event, nil, owner}} {
		var logs []struct {
			Address         string   `json:"address"`
			Topics          []string `json:"topics"`
			Data            string   `json:"data"`
			BlockNumber     string   `json:"blockNumber"`
			BlockHash       string   `json:"blockHash"`
			TransactionHash string   `json:"transactionHash"`
			LogIndex        string   `json:"logIndex"`
			Removed         bool     `json:"removed"`
		}
		filter := map[string]any{"fromBlock": quantity(new(big.Int).SetUint64(start)), "toBlock": head.Number, "topics": topics}
		if err = a.rpc(ctx, n, "eth_getLogs", []any{filter}, &logs); err != nil || logs == nil || len(logs) > 256 {
			return nil, 0, invalid
		}
		for _, log := range logs {
			number, err := hexInteger(log.BlockNumber)
			index, indexErr := hexInteger(log.LogIndex)
			_, amountErr := abiInteger(log.Data)
			if err != nil || !number.IsUint64() || number.Uint64() < start || number.Cmp(end) > 0 || indexErr != nil || !index.IsUint64() || amountErr != nil || !hashValid(log.TransactionHash) || !hashValid(log.BlockHash) || a.ValidateAddress(n.ID, log.Address) != nil || len(log.Topics) != 3 || log.Topics[0] != event || !hashValid(log.Topics[1]) || !hashValid(log.Topics[2]) || !strings.HasPrefix(log.Topics[1], "0x"+strings.Repeat("0", 24)) || !strings.HasPrefix(log.Topics[2], "0x"+strings.Repeat("0", 24)) {
				return nil, 0, invalid
			}
			if topics[1] == owner && log.Topics[1] != owner || topics[1] == nil && log.Topics[2] != owner {
				return nil, 0, invalid
			}
			if log.Removed {
				continue
			}
			contract := common.HexToAddress(log.Address).Hex()
			if !seen[contract] {
				seen[contract] = true
				contracts = append(contracts, contract)
			}
		}
	}
	return contracts, end.Uint64() - start + 1, nil
}

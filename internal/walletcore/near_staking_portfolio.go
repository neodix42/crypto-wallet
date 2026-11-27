package walletcore

import (
	"errors"
	"time"

	"localwallet/internal/chains/near"
	"localwallet/internal/ipc"
	"localwallet/internal/strictjson"
)

func (c *core) nearStakingPortfolioAt(message ipc.Message, epoch uint64) (any, error) {
	var request struct {
		AccountID strictjson.Text `json:"accountId"`
		BlockHash strictjson.Text `json:"blockHash"`
		Pools     []string        `json:"pools"`
	}
	if strictjson.Decode(message.Body, &request) != nil || request.AccountID == "" || request.BlockHash == "" || len(request.Pools) == 0 || len(request.Pools) > near.StakingPortfolioPoolLimit {
		return nil, errors.New("invalid NEAR staking portfolio request")
	}
	account, err := c.account(string(request.AccountID))
	if err != nil {
		return nil, err
	}
	adapter, err := c.adapter(account.Network)
	if err != nil {
		return nil, err
	}
	nearAdapter, ok := adapter.(*near.Adapter)
	if !ok || account.Family != "near" {
		return nil, errors.New("staking portfolio requires an owned NEAR account")
	}
	ctx, cancel := c.historyContextAt(45*time.Second, epoch, message.Session)
	defer cancel()
	return nearAdapter.StakingPortfolio(ctx, account, request.Pools, string(request.BlockHash))
}

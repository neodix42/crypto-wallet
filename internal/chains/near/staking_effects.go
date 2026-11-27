package near

import (
	"localwallet/internal/chains/chainutil"
)

// StakingArgumentDetails presents only the exact allowlisted wire arguments.
// It does not construct or change Args, plan bytes, memos or signing authority.
func StakingArgumentDetails(call StakingCall) (string, bool) {
	switch call.Method {
	case "deposit_and_stake", "unstake_all", "withdraw_all":
		if call.Args != "{}" {
			return "", false
		}
		return "Arguments: none", true
	case "unstake":
		var args struct {
			Amount string `json:"amount"`
		}
		if chainutil.DecodeStrict([]byte(call.Args), &args) != nil || call.Args != `{"amount":"`+args.Amount+`"}` {
			return "", false
		}
		amount, err := chainutil.Big(args.Amount, 128)
		if err != nil || amount.Sign() == 0 {
			return "", false
		}
		return "Argument amount: " + args.Amount + " yoctoNEAR", true
	}
	return "", false
}

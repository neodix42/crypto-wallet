package vault

import "localwallet/internal/amount"

// Balance observations corroborate an original operation. They never prove
// deposit credit, a fill, or withdrawal completion and grant no spending rights.
type AutomaticBalanceCheck struct {
	Stage         int    `json:"stage"`
	OperationID   string `json:"operationId,omitempty"`
	Coin          string `json:"coin"`
	BeforeFunding string `json:"beforeFunding,omitempty"`
	BeforeUnified string `json:"beforeUnified,omitempty"`
	AfterFunding  string `json:"afterFunding,omitempty"`
	AfterUnified  string `json:"afterUnified,omitempty"`
	State         string `json:"state"`
	Message       string `json:"message,omitempty"`
	ObservedAt    int64  `json:"observedAt"`
}

func ValidAutomaticBalanceCheck(check AutomaticBalanceCheck) bool {
	if check.Stage != 1 && check.Stage != 2 && check.Stage != 4 && check.Stage != 5 || !exchangeText(check.Coin, 24, false) || !exchangeText(check.OperationID, 256, true) || !exchangeText(check.Message, 512, true) || check.ObservedAt <= 0 {
		return false
	}
	switch check.State {
	case "BEFORE", "AFTER", "MATCHED", "WAITING", "UNAVAILABLE", "MISMATCH":
	default:
		return false
	}
	if check.State == "BEFORE" && (check.BeforeFunding == "" || check.BeforeUnified == "" || check.AfterFunding != "" || check.AfterUnified != "") {
		return false
	}
	if check.State != "BEFORE" && check.State != "UNAVAILABLE" && (check.BeforeFunding == "" || check.BeforeUnified == "" || check.AfterFunding == "" || check.AfterUnified == "") {
		return false
	}
	for _, value := range []string{check.BeforeFunding, check.BeforeUnified, check.AfterFunding, check.AfterUnified} {
		if value == "" {
			continue
		}
		if _, err := amount.Parse(value, 36); err != nil || len(value) > 80 {
			return false
		}
	}
	return true
}

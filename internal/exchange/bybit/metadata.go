package bybit

import (
	"bytes"
	"encoding/json"
)

// CoinMetadataError contains a fixed field category, never response contents.
// It permits a useful diagnostic without exposing an authenticated API body.
type CoinMetadataError struct{ Field string }

func (e *CoinMetadataError) Error() string { return "invalid Bybit coin network metadata" }
func (e *CoinMetadataError) Unwrap() error { return ErrInvalidResponse }

func unidentifiedChain(chainType, contract json.RawMessage) UnidentifiedChain {
	text := func(raw json.RawMessage, max int, empty bool) (string, bool) {
		raw = bytes.TrimSpace(raw)
		var value string
		if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &value) != nil || !boundedText(value, max, empty) {
			return "", false
		}
		return value, true
	}
	var result UnidentifiedChain
	result.ChainType, result.ChainTypeKnown = text(chainType, 120, false)
	result.ContractAddress, result.ContractKnown = text(contract, 256, true)
	return result
}

// Deposit reads decode only deposit authority. A withdrawal field of an
// unexpected type must not invalidate separately verified deposit metadata,
// and unvalidated withdrawal values must not escape as withdrawal authority.
func depositChain(raw json.RawMessage) (Chain, error) {
	var fields struct {
		Chain             string `json:"chain"`
		ChainType         string `json:"chainType"`
		ContractAddress   string `json:"contractAddress"`
		ChainDeposit      string `json:"chainDeposit"`
		DepositMin        string `json:"depositMin"`
		MinAccuracy       string `json:"minAccuracy"`
		Confirmation      string `json:"confirmation"`
		SafeConfirmNumber string `json:"safeConfirmNumber"`
	}
	if err := json.Unmarshal(raw, &fields); err != nil {
		return Chain{}, err
	}
	return Chain{Chain: fields.Chain, ChainType: fields.ChainType, ContractAddress: fields.ContractAddress,
		ChainDeposit: fields.ChainDeposit, DepositMin: fields.DepositMin, MinAccuracy: fields.MinAccuracy,
		Confirmation: fields.Confirmation, SafeConfirmNumber: fields.SafeConfirmNumber}, nil
}

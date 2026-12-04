package near

import "localwallet/internal/model"

// Tether's issuer registry identifies this NEAR mainnet deployment:
// https://tether.to/en/supported-protocols/
// Runtime and NEP-148 metadata checked read-only at FastNear on 2026-12-04.
const (
	USDTContract = "usdt.tether-token.near"
	USDTAsset    = "near-mainnet:nep141:" + USDTContract
	USDTCodeHash = "51tHbmQkA8qAi8c6MoUor5mCx6CnL6tZyC2sqQifKPZC"
)

// DefaultTokenPolicies returns independently owned public policy values. These
// defaults are recovered with the wallet and consume no imported-policy slots.
func DefaultTokenPolicies(network string) []model.NEP141Token {
	if network != "near-mainnet" {
		return nil
	}
	return []model.NEP141Token{{Network: network, Asset: model.Asset{ID: USDTAsset, Contract: USDTContract, Symbol: "USDT", Decimals: 6}, CodeHash: USDTCodeHash}}
}

func IsPinnedAsset(network, assetID string) bool {
	for _, token := range DefaultTokenPolicies(network) {
		if token.Asset.ID == assetID {
			return true
		}
	}
	return false
}

// A historical import of this exact identity remains encrypted for recovery
// and original journal records. Its old metadata cannot replace the default.
func IsPromotedDefault(token model.NEP141Token) bool {
	return token.Network == "near-mainnet" && token.Asset.ID == USDTAsset && token.Asset.Contract == USDTContract
}

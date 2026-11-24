// Package bitcoin implements BIP84 native SegWit Bitcoin accounts. Secret key
// derivation and signing are called only in the signer process.
package bitcoin

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcutil"
	"github.com/btcsuite/btcd/btcutil/hdkeychain"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/btcsuite/btcd/txscript"
	"localwallet/internal/derivation"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
)

const Profile = "bitcoin-bip84-p2wpkh-v1"

var errInvalid = errors.New("invalid Bitcoin account, transaction or chain data")

func asset(network string) string { return network + ":BTC" }

// Parameters records the fixed branch-1 change address. Both receiving and
// change use address index zero; the account index remains the BIP84 account.
type Parameters struct {
	ChangeAddress   string `json:"changeAddress"`
	ChangePublicKey string `json:"changePublicKey"`
}

func deriveKey(seed []byte, index uint32, network string, branch uint32) (*btcec.PrivateKey, error) {
	params, err := networkParams(network)
	if err != nil || len(seed) != 64 || index >= derivation.MaxIndex || branch > 1 {
		return nil, errInvalid
	}
	coin := uint32(0)
	if network == "bitcoin-testnet" {
		coin = 1
	}
	key, err := hdkeychain.NewMaster(seed, params)
	if err != nil {
		return nil, errInvalid
	}
	defer func() { key.Zero() }()
	for _, child := range []uint32{84 + hdkeychain.HardenedKeyStart, coin + hdkeychain.HardenedKeyStart, index + hdkeychain.HardenedKeyStart, branch, 0} {
		next, err := key.Derive(child)
		if err != nil {
			return nil, errInvalid
		}
		key.Zero()
		key = next
	}
	private, err := key.ECPrivKey()
	if err != nil {
		return nil, errInvalid
	}
	return private, nil
}

func keyAddress(pub []byte, params *chaincfg.Params) (string, error) {
	address, err := btcutil.NewAddressWitnessPubKeyHash(btcutil.Hash160(pub), params)
	if err != nil {
		return "", errInvalid
	}
	return address.EncodeAddress(), nil
}

func (a *Adapter) Derive(seed []byte, index uint32, network string) (model.Account, error) {
	params, err := networkParams(network)
	if err != nil {
		return model.Account{}, err
	}
	receive, err := deriveKey(seed, index, network, 0)
	if err != nil {
		return model.Account{}, err
	}
	defer receive.Zero()
	change, err := deriveKey(seed, index, network, 1)
	if err != nil {
		return model.Account{}, err
	}
	defer change.Zero()
	pub := receive.PubKey().SerializeCompressed()
	changePub := change.PubKey().SerializeCompressed()
	address, err := keyAddress(pub, params)
	if err != nil {
		return model.Account{}, err
	}
	changeAddress, err := keyAddress(changePub, params)
	if err != nil {
		return model.Account{}, err
	}
	parameters, _ := json.Marshal(Parameters{ChangeAddress: changeAddress, ChangePublicKey: hex.EncodeToString(changePub)})
	return model.Account{ID: fmt.Sprintf("bitcoin:%d:%s", index, network), Family: "bitcoin", Profile: Profile, Index: index, Network: network, Address: address, PublicKey: hex.EncodeToString(pub), Parameters: parameters}, nil
}

func recipientScript(network, text string) ([]byte, error) {
	params, err := networkParams(network)
	if err != nil || len(text) < 14 || len(text) > 90 {
		return nil, errInvalid
	}
	address, err := btcutil.DecodeAddress(text, params)
	if err != nil || !address.IsForNet(params) || address.EncodeAddress() != text {
		return nil, errInvalid
	}
	switch address.(type) {
	case *btcutil.AddressPubKeyHash, *btcutil.AddressScriptHash, *btcutil.AddressWitnessPubKeyHash, *btcutil.AddressWitnessScriptHash, *btcutil.AddressTaproot:
	default:
		return nil, errInvalid
	}
	script, err := txscript.PayToAddrScript(address)
	if err != nil {
		return nil, errInvalid
	}
	return script, nil
}

func (a *Adapter) ValidateAddress(network, address string) error {
	_, err := recipientScript(network, address)
	return err
}

func validateAccount(account model.Account) (Parameters, error) {
	var parameters Parameters
	params, err := networkParams(account.Network)
	expected := model.WithImportedGroup(model.Account{ID: fmt.Sprintf("bitcoin:%d:%s", account.Index, account.Network)}, account.ImportedGroup)
	if err != nil || !model.ValidAccountSource(account) || account.Index >= derivation.MaxIndex || account.Family != "bitcoin" || account.Profile != Profile || account.ID != expected.ID || strictjson.Decode(account.Parameters, &parameters) != nil {
		return parameters, errInvalid
	}
	canonical, _ := json.Marshal(parameters)
	if !bytes.Equal(canonical, account.Parameters) {
		return parameters, errInvalid
	}
	for _, item := range []struct{ pub, address string }{{account.PublicKey, account.Address}, {parameters.ChangePublicKey, parameters.ChangeAddress}} {
		pub, err := hex.DecodeString(item.pub)
		if err != nil || len(pub) != 33 || hex.EncodeToString(pub) != item.pub {
			return parameters, errInvalid
		}
		key, err := btcec.ParsePubKey(pub)
		if err != nil || !bytes.Equal(key.SerializeCompressed(), pub) {
			return parameters, errInvalid
		}
		address, err := keyAddress(pub, params)
		if err != nil || item.address != address {
			return parameters, errInvalid
		}
	}
	if parameters.ChangeAddress == account.Address {
		return parameters, errInvalid
	}
	return parameters, nil
}

func ValidateAccount(account model.Account) error {
	_, err := validateAccount(account)
	return err
}

// ValidateRecovery binds the complete public descriptor to the selected seed.
// Hidden is presentation metadata and has no effect on a Bitcoin identity.
func ValidateRecovery(expected, stored model.Account) error {
	if expected.ImportedGroup == 0 {
		expected = model.WithImportedGroup(expected, stored.ImportedGroup)
	}
	if ValidateAccount(stored) != nil || expected.ID != stored.ID || expected.Family != stored.Family || expected.Profile != stored.Profile || expected.Index != stored.Index || expected.ImportedGroup != stored.ImportedGroup || expected.Network != stored.Network || expected.Address != stored.Address || expected.PublicKey != stored.PublicKey || !bytes.Equal(expected.Parameters, stored.Parameters) {
		return errInvalid
	}
	return nil
}

func OwnedAddresses(account model.Account) ([]string, error) {
	parameters, err := validateAccount(account)
	if err != nil {
		return nil, err
	}
	return []string{account.Address, parameters.ChangeAddress}, nil
}

func OwnedScripts(account model.Account) (map[uint32][]byte, error) {
	addresses, err := OwnedAddresses(account)
	if err != nil {
		return nil, err
	}
	scripts := make(map[uint32][]byte, 2)
	for branch, address := range addresses {
		script, err := recipientScript(account.Network, address)
		if err != nil {
			return nil, err
		}
		scripts[uint32(branch)] = script
	}
	return scripts, nil
}

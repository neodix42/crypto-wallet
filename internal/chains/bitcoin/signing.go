package bitcoin

import (
	"bytes"
	"encoding/hex"
	"time"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/txscript"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/model"
)

func planPrevOutputs(plan model.Plan, tx *wire.MsgTx, payload Payload) (*txscript.MultiPrevOutFetcher, error) {
	scripts, err := OwnedScripts(plan.Account)
	if err != nil {
		return nil, err
	}
	outputs := make(map[wire.OutPoint]*wire.TxOut, len(payload.Inputs))
	for index, input := range payload.Inputs {
		output, err := previousOutput(input, scripts)
		if err != nil {
			return nil, err
		}
		outputs[tx.TxIn[index].PreviousOutPoint] = output
	}
	return txscript.NewMultiPrevOutFetcher(outputs), nil
}

func verifyWitnesses(plan model.Plan, tx *wire.MsgTx, payload Payload) error {
	previous, err := planPrevOutputs(plan, tx, payload)
	if err != nil {
		return err
	}
	parameters, err := validateAccount(plan.Account)
	if err != nil {
		return err
	}
	sigHashes := txscript.NewTxSigHashes(tx, previous)
	for index, input := range payload.Inputs {
		witness := tx.TxIn[index].Witness
		if len(witness) != 2 || len(witness[0]) < 9 || len(witness[0]) > 73 || witness[0][len(witness[0])-1] != byte(txscript.SigHashAll) || len(witness[1]) != 33 {
			return errInvalid
		}
		public := plan.Account.PublicKey
		if input.Branch == 1 {
			public = parameters.ChangePublicKey
		}
		if hex.EncodeToString(witness[1]) != public {
			return errInvalid
		}
		output := previous.FetchPrevOutput(tx.TxIn[index].PreviousOutPoint)
		engine, err := txscript.NewEngine(output.PkScript, tx, index, txscript.StandardVerifyFlags, nil, sigHashes, output.Value, previous)
		if err != nil || engine.Execute() != nil {
			return errInvalid
		}
	}
	return nil
}

func (a *Adapter) Sign(seed []byte, plan model.Plan) (model.Signed, error) {
	tx, payload, err := unsignedTransaction(plan)
	if err != nil {
		return model.Signed{}, err
	}
	now := time.Now().Unix()
	if plan.Expires <= now || payload.Prepared > now+30 || plan.Expires > now+planLifetime+30 {
		return model.Signed{}, errInvalid
	}
	expected, err := a.Derive(seed, plan.Account.Index, plan.Account.Network)
	if err != nil || ValidateRecovery(expected, plan.Account) != nil {
		return model.Signed{}, errInvalid
	}
	previous, err := planPrevOutputs(plan, tx, payload)
	if err != nil {
		return model.Signed{}, err
	}
	keys := make(map[uint32]*btcec.PrivateKey, 2)
	defer func() {
		for _, key := range keys {
			key.Zero()
		}
	}()
	sigHashes := txscript.NewTxSigHashes(tx, previous)
	for index, input := range payload.Inputs {
		key := keys[input.Branch]
		if key == nil {
			key, err = deriveKey(seed, plan.Account.Index, plan.Account.Network, input.Branch)
			if err != nil {
				return model.Signed{}, err
			}
			keys[input.Branch] = key
		}
		output := previous.FetchPrevOutput(tx.TxIn[index].PreviousOutPoint)
		witness, err := txscript.WitnessSignature(tx, sigHashes, index, output.Value, output.PkScript, txscript.SigHashAll, key, true)
		if err != nil {
			return model.Signed{}, errInvalid
		}
		tx.TxIn[index].Witness = witness
	}
	if err := verifyWitnesses(plan, tx, payload); err != nil {
		return model.Signed{}, err
	}
	var encoded bytes.Buffer
	if tx.Serialize(&encoded) != nil {
		return model.Signed{}, errInvalid
	}
	return model.Signed{Identity: tx.TxHash().String(), Bytes: encoded.Bytes()}, nil
}

// ValidateSigned checks every input/output byte and executes every owned
// witness before the coordinator can submit or reconcile original bytes.
func ValidateSigned(plan model.Plan, signed model.Signed) error {
	unsigned, payload, err := unsignedTransaction(plan)
	if err != nil || len(signed.Auxiliary) != 0 {
		return errInvalid
	}
	tx, err := DecodeTransaction(signed.Bytes)
	if err != nil || signed.Identity != tx.TxHash().String() {
		return errInvalid
	}
	var expected, actual bytes.Buffer
	if unsigned.SerializeNoWitness(&expected) != nil || tx.SerializeNoWitness(&actual) != nil || !bytes.Equal(expected.Bytes(), actual.Bytes()) {
		return errInvalid
	}
	return verifyWitnesses(plan, tx, payload)
}

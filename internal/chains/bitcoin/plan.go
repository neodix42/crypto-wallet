package bitcoin

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/btcsuite/btcd/chaincfg/chainhash"
	"github.com/btcsuite/btcd/wire"
	"localwallet/internal/chains/chainutil"
	"localwallet/internal/model"
	"localwallet/internal/strictjson"
)

const (
	MaxMoney           int64 = 21_000_000 * 100_000_000
	MaxInputs                = 32
	Dust               int64 = 546
	MaxFee             int64 = 1_000_000
	MaxFeeRate         int64 = 1_000
	MaxPreviousTxBytes       = 100_000
	// Leave room for the complete plan and metadata in 256 KiB recovery pages
	// as well as the 1 MiB IPC envelope.
	MaxPayloadBytes        = 192 << 10
	planLifetime    int64  = 120
	inputSequence   uint32 = 0xfffffffe
)

// Input includes the complete funding transaction so the offline signer can
// independently check the previous txid, output value and owned locking script.
type Input struct {
	TxID       string `json:"txid"`
	Vout       uint32 `json:"vout"`
	Value      int64  `json:"value"`
	Branch     uint32 `json:"branch"`
	PreviousTx string `json:"previousTx"`
}

type Payload struct {
	Version       uint32  `json:"version"`
	Inputs        []Input `json:"inputs"`
	FeeRate       int64   `json:"feeRate"`
	Change        int64   `json:"change"`
	ChangeAddress string  `json:"changeAddress"`
	Height        uint32  `json:"height"`
	Prepared      int64   `json:"prepared"`
}

func PlanID(plan model.Plan) string {
	plan.ID = ""
	encoded, _ := json.Marshal(plan)
	digest := sha256.Sum256(encoded)
	return hex.EncodeToString(digest[:])
}

func InputNonce(inputs []Input) string {
	points := make([]string, 0, len(inputs))
	for _, input := range inputs {
		points = append(points, input.TxID+":"+strconv.FormatUint(uint64(input.Vout), 10))
	}
	sort.Strings(points)
	digest := sha256.Sum256([]byte(strings.Join(points, "\n")))
	return hex.EncodeToString(digest[:])
}

// EstimateFee uses the maximum strict-DER signature length plus sighash byte.
// Witness-size rounding therefore cannot make the signed fee exceed this plan.
func EstimateFee(account model.Account, recipient string, inputs []Input, withChange bool, rate int64) (int64, error) {
	if len(inputs) == 0 || len(inputs) > MaxInputs || rate < 1 || rate > MaxFeeRate {
		return 0, errInvalid
	}
	parameters, err := validateAccount(account)
	if err != nil {
		return 0, err
	}
	script, err := recipientScript(account.Network, recipient)
	if err != nil {
		return 0, err
	}
	tx := wire.NewMsgTx(2)
	for range inputs {
		input := wire.NewTxIn(&wire.OutPoint{}, nil, wire.TxWitness{make([]byte, 73), make([]byte, 33)})
		input.Sequence = inputSequence
		tx.AddTxIn(input)
	}
	tx.AddTxOut(wire.NewTxOut(1, script))
	if withChange {
		changeScript, err := recipientScript(account.Network, parameters.ChangeAddress)
		if err != nil {
			return 0, err
		}
		tx.AddTxOut(wire.NewTxOut(Dust, changeScript))
	}
	weight := int64(tx.SerializeSizeStripped()*3 + tx.SerializeSize())
	fee := ((weight + 3) / 4) * rate
	if fee <= 0 || fee > MaxFee {
		return 0, errInvalid
	}
	return fee, nil
}

func NewPlan(account model.Account, recipient string, value int64, payload Payload) (model.Plan, error) {
	if payload.Version == 0 {
		payload.Version = 1
	}
	var total int64
	for _, input := range payload.Inputs {
		if input.Value <= 0 || input.Value > MaxMoney || total > MaxMoney-input.Value {
			return model.Plan{}, errInvalid
		}
		total += input.Value
	}
	if value < Dust || value > MaxMoney || payload.Change < 0 || payload.Change > MaxMoney || value > total || payload.Change > total-value {
		return model.Plan{}, errInvalid
	}
	encoded, err := json.Marshal(payload)
	if err != nil {
		return model.Plan{}, errInvalid
	}
	plan := model.Plan{Account: account, Asset: asset(account.Network), Recipient: recipient, Amount: strconv.FormatInt(value, 10), MaxFee: strconv.FormatInt(total-value-payload.Change, 10), FeeAsset: asset(account.Network), Nonce: InputNonce(payload.Inputs), Expires: payload.Prepared + planLifetime, Payload: encoded}
	plan.ID = PlanID(plan)
	if _, _, err := unsignedTransaction(plan); err != nil {
		return model.Plan{}, err
	}
	return plan, nil
}

// DecodeTransaction rejects trailing bytes and noncanonical encodings before
// any parsed raw transaction contributes to amount or transaction identity.
func DecodeTransaction(raw []byte) (*wire.MsgTx, error) {
	if preflightRawTransaction(raw) != nil {
		return nil, errInvalid
	}
	reader := bytes.NewReader(raw)
	tx := wire.NewMsgTx(2)
	if tx.Deserialize(reader) != nil || reader.Len() != 0 || len(tx.TxIn) == 0 || len(tx.TxOut) == 0 {
		return nil, errInvalid
	}
	var total int64
	for _, output := range tx.TxOut {
		if output.Value < 0 || output.Value > MaxMoney || total > MaxMoney-output.Value {
			return nil, errInvalid
		}
		total += output.Value
	}
	seen := make(map[wire.OutPoint]bool, len(tx.TxIn))
	for _, input := range tx.TxIn {
		point := input.PreviousOutPoint
		if seen[point] || point.Hash == (chainhash.Hash{}) && point.Index == ^uint32(0) && len(tx.TxIn) != 1 {
			return nil, errInvalid
		}
		seen[point] = true
	}
	var canonical bytes.Buffer
	if tx.Serialize(&canonical) != nil || !bytes.Equal(canonical.Bytes(), raw) {
		return nil, errInvalid
	}
	return tx, nil
}

func canonicalHash(text string) bool {
	if len(text) != 64 || strings.ToLower(text) != text {
		return false
	}
	_, err := hex.DecodeString(text)
	return err == nil
}

func previousOutput(input Input, scripts map[uint32][]byte) (*wire.TxOut, error) {
	if !canonicalHash(input.TxID) || input.Branch > 1 || input.Value <= 0 || input.Value > MaxMoney || len(input.PreviousTx) == 0 || len(input.PreviousTx) > MaxPreviousTxBytes*2 || strings.ToLower(input.PreviousTx) != input.PreviousTx {
		return nil, errInvalid
	}
	raw, err := hex.DecodeString(input.PreviousTx)
	if err != nil {
		return nil, errInvalid
	}
	previous, err := DecodeTransaction(raw)
	if err != nil || previous.TxHash().String() != input.TxID || uint64(input.Vout) >= uint64(len(previous.TxOut)) {
		return nil, errInvalid
	}
	output := previous.TxOut[input.Vout]
	if output.Value != input.Value || !bytes.Equal(output.PkScript, scripts[input.Branch]) {
		return nil, errInvalid
	}
	return output, nil
}

func unsignedTransaction(plan model.Plan) (*wire.MsgTx, Payload, error) {
	var payload Payload
	if len(plan.Payload) == 0 || len(plan.Payload) > MaxPayloadBytes || strictjson.Decode(plan.Payload, &payload) != nil || payload.Version != 1 || len(payload.Inputs) == 0 || len(payload.Inputs) > MaxInputs || payload.FeeRate < 1 || payload.FeeRate > MaxFeeRate || payload.Change < 0 || payload.Change > MaxMoney || payload.Change != 0 && payload.Change < Dust || payload.Height == 0 || payload.Height >= 500_000_000 || payload.Prepared <= 0 || payload.Prepared > (1<<63-1)-planLifetime {
		return nil, payload, errInvalid
	}
	parameters, err := validateAccount(plan.Account)
	if err != nil || payload.ChangeAddress != parameters.ChangeAddress || plan.Asset != asset(plan.Account.Network) || plan.FeeAsset != plan.Asset || plan.Memo != "" || plan.Expires != payload.Prepared+planLifetime || plan.ID != PlanID(plan) || plan.Nonce != InputNonce(payload.Inputs) {
		return nil, payload, errInvalid
	}
	value, err := chainutil.Uint(plan.Amount, 63)
	if err != nil || value < uint64(Dust) || value > uint64(MaxMoney) {
		return nil, payload, errInvalid
	}
	fee, err := chainutil.Uint(plan.MaxFee, 63)
	if err != nil || fee == 0 || fee > uint64(MaxFee) {
		return nil, payload, errInvalid
	}
	recipient, err := recipientScript(plan.Account.Network, plan.Recipient)
	if err != nil {
		return nil, payload, err
	}
	scripts, err := OwnedScripts(plan.Account)
	if err != nil {
		return nil, payload, err
	}
	tx := wire.NewMsgTx(2)
	tx.LockTime = payload.Height
	seen := make(map[string]bool, len(payload.Inputs))
	var total int64
	for _, input := range payload.Inputs {
		point := input.TxID + ":" + strconv.FormatUint(uint64(input.Vout), 10)
		if seen[point] || total > MaxMoney-input.Value {
			return nil, payload, errInvalid
		}
		if _, err := previousOutput(input, scripts); err != nil {
			return nil, payload, err
		}
		seen[point] = true
		total += input.Value
		hash, _ := chainhash.NewHashFromStr(input.TxID)
		in := wire.NewTxIn(wire.NewOutPoint(hash, input.Vout), nil, nil)
		in.Sequence = inputSequence
		tx.AddTxIn(in)
	}
	if int64(value) > total || payload.Change > total-int64(value) || total-int64(value)-payload.Change != int64(fee) {
		return nil, payload, errInvalid
	}
	expectedFee, err := EstimateFee(plan.Account, plan.Recipient, payload.Inputs, payload.Change != 0, payload.FeeRate)
	if err != nil || int64(fee) < expectedFee || payload.Change != 0 && int64(fee) != expectedFee {
		return nil, payload, errInvalid
	}
	if payload.Change == 0 {
		withChangeFee, err := EstimateFee(plan.Account, plan.Recipient, payload.Inputs, true, payload.FeeRate)
		// Adding change itself costs an output's virtual bytes. At high fee
		// rates that cost can exceed dust, so this is the exact bounded
		// remainder window when a change output cannot be afforded.
		if err != nil || int64(fee) > withChangeFee+Dust-1 {
			return nil, payload, errInvalid
		}
	}
	tx.AddTxOut(wire.NewTxOut(int64(value), recipient))
	if payload.Change > 0 {
		tx.AddTxOut(wire.NewTxOut(payload.Change, scripts[1]))
	}
	return tx, payload, nil
}

func (a *Adapter) ValidatePlan(plan model.Plan) error {
	_, _, err := unsignedTransaction(plan)
	return err
}

// Effects is the exact approval text for this bounded payment. Bitcoin has no
// application memo and no arbitrary outputs or script execution request here.
func Effects(plan model.Plan) string {
	_, payload, err := unsignedTransaction(plan)
	if err != nil {
		return "Invalid Bitcoin effects — approval must be rejected"
	}
	var description strings.Builder
	change := "none"
	if payload.Change > 0 {
		change = fmt.Sprintf("%s; %d satoshis (owned BIP84 change branch, address index 0)", payload.ChangeAddress, payload.Change)
	}
	fmt.Fprintf(&description, "Bitcoin recipient output: %s\nAmount: %s satoshis\nNetwork fee: %s satoshis\nFee rate budget: %d satoshis/vbyte\nChange output: %s\nLocktime: block %d\nReplace-by-fee: disabled\n", plan.Recipient, plan.Amount, plan.MaxFee, payload.FeeRate, change, payload.Height)
	for _, input := range payload.Inputs {
		fmt.Fprintf(&description, "Owned input: %s:%d; %d satoshis; branch %d, address index 0\n", input.TxID, input.Vout, input.Value, input.Branch)
	}
	return description.String()
}

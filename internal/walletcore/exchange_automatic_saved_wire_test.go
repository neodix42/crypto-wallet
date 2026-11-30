package walletcore

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/chains/ton"
	"localwallet/internal/derivation"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/journal"
	"localwallet/internal/model"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

func TestAutomaticSavedStageThreeHistoricalWire(t *testing.T) {
	dir, record, _ := stageThreeEncryptedFixture(t)
	f, err := vault.NewFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := f.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Open(sealed, []byte(tonProfileTestPassword))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	data, err := vault.Decode(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Destroy()
	data.Exchange.AutomaticSwaps[0].BalanceChecks = []vault.AutomaticBalanceCheck{
		{Stage: 1, OperationID: record.Policy.DepositID, Coin: "USDT", BeforeFunding: "1535.606", BeforeUnified: "0", AfterFunding: "1635.606", AfterUnified: "0", State: "MATCHED", ObservedAt: time.Now().Unix()},
		{Stage: 2, OperationID: record.StageIDs[1], Coin: "USDT", BeforeFunding: "1635.606", BeforeUnified: "0", AfterFunding: "1535.606", AfterUnified: "100", State: "MATCHED", ObservedAt: time.Now().Unix()},
	}
	// This authenticated historical workflow keeps TON as its original
	// currency symbol while the current registry displays native GRAM. Its
	// native asset ID, owned descriptor and actual signed bytes are unchanged.
	historicalPlan := record.DepositPlan
	historicalPlan.ID, historicalPlan.Asset, historicalPlan.Amount, historicalPlan.MaxFee = "", "ton-mainnet:TON", "100000000000", "3000000"
	historicalPlan.Payload, _ = json.Marshal(ton.Payload{Deploy: true, Bounce: true, SourceBalance: "1000000000000", EstimatedFee: "1000000", StorageReserve: "10000000", MasterSeqno: 123})
	planJSON, _ := json.Marshal(historicalPlan)
	identity := sha256.Sum256(planJSON)
	historicalPlan.ID = hex.EncodeToString(identity[:])
	seed, err := derivation.Seed(data.Entropy, data.Passphrase)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(seed)
	historicalSigned, err := ton.New().Sign(seed, historicalPlan)
	if err != nil {
		t.Fatal("actual original historical TON signature", err)
	}
	transferID := strings.Repeat("e", 32)
	transferJSON, _ := json.Marshal(bybit.TransferRequest{TransferID: exchangeUUIDFixture(transferID), Coin: "TON", Amount: "100", FromAccountType: "FUND", ToAccountType: "UNIFIED"})
	transfer := data.Exchange.Operations[0]
	transfer.ID, transfer.AssetID, transfer.FeeCoin, transfer.Payload = transferID, historicalPlan.Asset, "TON", string(transferJSON)
	transfer.Digest = vault.ExchangeDigest(transfer)
	historical := record
	historical.ID, historical.DepositPlan, historical.DepositDigest = strings.Repeat("f", 32), historicalPlan, journal.Digest(historicalPlan)
	historical.SourceAsset = model.Asset{ID: historicalPlan.Asset, Symbol: "TON", Decimals: 9}
	historical.TargetAccount, historical.TargetAsset = record.SourceAccount, record.SourceAsset
	historical.Policy = vault.AutomaticSwapPolicy{DepositID: historicalPlan.ID, TargetAccountID: record.SourceAccount.ID, TargetAssetID: record.SourceAsset.ID, Symbol: "TONUSDT", Side: "Sell", Slippage: "0.50", MinimumReceive: "100", MaxWithdrawalFee: "0.1", WithdrawalChain: "TON", WithdrawalChainType: "TON", WithdrawalContract: ton.USDTMaster}
	historical.StageIDs = [5]string{historicalPlan.ID, transferID}
	historical.BalanceChecks = nil
	data.Operations = append(data.Operations, journal.Operation{Plan: historicalPlan, Digest: historical.DepositDigest, State: "CONFIRMED", Signed: &historicalSigned, CreatedAt: time.Now().Add(-time.Hour).Unix()})
	data.Exchange.Operations = append(data.Exchange.Operations, transfer)
	data.Exchange.AutomaticSwaps = append(data.Exchange.AutomaticSwaps, &historical)
	encoded, err := data.Encode()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(encoded)
	sealed, err = vault.Seal(encoded, []byte(tonProfileTestPassword), vault.Parameters{Memory: 64 * 1024, Passes: 3, Lanes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Write("vault.lwv", sealed, true); err != nil {
		t.Fatal(err)
	}
	f.Close()
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
	var chainIO atomic.Int32
	adapters := chains.All()
	for index, adapter := range adapters {
		adapters[index] = stageThreeOfflineAdapter{Adapter: adapter, calls: &chainIO}
	}
	c := &core{child: child, adapters: adapters, last: time.Now(), active: true}
	t.Cleanup(c.lock)
	child.OnPrompt = func(raw json.RawMessage) error {
		prompt, err := uiprompt.DecodePrompt(raw)
		if err != nil {
			return err
		}
		reply, _ := json.Marshal(uiprompt.Reply{PromptID: prompt.ID, Accepted: true, Values: []string{tonProfileTestPassword}})
		return child.ReplyPrompt(reply)
	}
	if _, err = c.handle(message("unlock", struct{}{})); err != nil {
		t.Fatal(err)
	}
	list, err := c.handle(message("exchangeAutomaticSwapList", struct{}{}))
	if err != nil {
		t.Fatal(err)
	}
	wire, err := publicJSON(list)
	if err != nil {
		t.Fatal(err)
	}
	var decoded automaticSwapList
	if err = json.Unmarshal(wire, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Swaps) != 2 || len(decoded.Swaps[0].BalanceChecks) != 2 || decoded.Swaps[0].Stage != 3 || decoded.Swaps[1].SourceCoin != "TON" {
		t.Fatal(decoded)
	}
	if !bytes.Contains(wire, []byte(`"sourceCoin":"TON"`)) || bytes.Contains(wire, []byte(`"depositPlan"`)) || bytes.Contains(wire, []byte(`"secret"`)) || bytes.Contains(wire, []byte(`"beneficiary"`)) {
		t.Fatal("public saved-list serialization changed historical identity or exposed private records")
	}
	var original journal.Operation
	if err = c.childCallAt(c.epoch, "operation", map[string]string{"id": record.Policy.DepositID}, &original); err != nil || original.Signed == nil || original.Digest != record.DepositDigest {
		t.Fatal("reading historical/current workflows changed the original payment", err)
	}
	var retained []vault.AutomaticSwapRecord
	if err = c.childCallAt(c.epoch, "exchangeAutomaticSaved", struct{}{}, &retained); err != nil || len(retained) != 2 || retained[1].ID != historical.ID || retained[1].SourceAsset.Symbol != "TON" || retained[1].DepositDigest != historical.DepositDigest {
		t.Fatal("historical metadata was discarded or rewritten", err)
	}
	if chainIO.Load() != 0 {
		t.Fatal("listing saved records attempted wallet network activity")
	}
}

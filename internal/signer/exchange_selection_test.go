package signer

import (
	"bytes"
	"testing"

	"localwallet/internal/chains/evm"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
)

func TestExchangeSelectionRefusalsExposeExactSafeStateWithoutMutatingStorage(t *testing.T) {
	for _, scenario := range []struct{ state, code string }{
		{"locked", "WALLET_LOCKED"}, {"recovery", "EXCHANGE_RECOVERY_REQUIRED"},
		{"testnet", "EXCHANGE_MAINNET_REQUIRED"}, {"invalid", "INVALID_ARGUMENT"},
		{"storage", "STORAGE_UNAVAILABLE"},
	} {
		t.Run(scenario.state, func(t *testing.T) {
			e, ui, _ := newEngine(t, []model.Adapter{evm.New()})
			environment := "mainnet"
			if scenario.state == "testnet" {
				environment = "testnet"
			}
			createImported(t, e, ui, environment)
			before, err := e.Files.Read("vault.lwv")
			if err != nil {
				t.Fatal(err)
			}
			provider := "binance"
			switch scenario.state {
			case "locked":
				e.Lock()
			case "recovery":
				e.data.RecoveryConfirmed = false
			case "invalid":
				provider = "unreviewed"
			case "storage":
				e.persistFailed = true
			}
			prompts := len(ui.summaries)
			err = e.SelectExchange(provider)
			if ipc.PublicErrorCode(err) != scenario.code || len(ui.summaries) != prompts {
				t.Fatal("selection lost its exact refusal reason or requested authorization", err)
			}
			after, err := e.Files.Read("vault.lwv")
			if err != nil || !bytes.Equal(before, after) || e.data != nil && e.data.Exchange != nil {
				t.Fatal("refused selection mutated encrypted state")
			}
		})
	}
}

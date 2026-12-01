package signer

import (
	"time"

	"localwallet/internal/intents/oneclick"
	"localwallet/internal/model"
	"localwallet/internal/vault"
)

// Services supplies trusted in-process dependencies, like the chain adapters.
// It is never decoded from wallet files, IPC, command-line flags or environment
// variables. An omitted verifier retains the pinned production manager key.
type Services struct {
	VerifyIntentsQuote func([]byte) (oneclick.QuoteResponse, error)
	Now                func() time.Time
}

func NewWithServices(f *vault.Files, ui UI, adapters []model.Adapter, services Services) *Engine {
	return &Engine{Files: f, UI: ui, Adapters: adapters, parameters: vault.Default,
		intentsVerify: services.VerifyIntentsQuote, intentsNow: services.Now}
}

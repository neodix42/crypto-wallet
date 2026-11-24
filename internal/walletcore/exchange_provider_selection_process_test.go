package walletcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/ipc"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

func TestDisconnectedExchangeSelectionThroughActualSigner(t *testing.T) {
	for _, stored := range []bool{false, true} {
		t.Run(fmt.Sprint("stored-unusable-credentials=", stored), func(t *testing.T) {
			testDisconnectedExchangeSelection(t, stored)
		})
	}
}

func testDisconnectedExchangeSelection(t *testing.T, stored bool) {
	t.Helper()
	dir, _, _ := tonProfileEncryptedFixture(t)
	if stored {
		seedUnusableProviderCredentials(t, dir)
	}
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
	c := &core{child: child, adapters: chains.All(), last: time.Now()}
	t.Cleanup(c.lock)
	var wire bytes.Buffer
	c.publicChannel = &ipc.Channel{W: &wire}
	inputs := 0
	child.OnPrompt = func(body json.RawMessage) error {
		if err := c.relayPrompt(body); err != nil {
			return err
		}
		frame, err := (&ipc.Channel{R: &wire}).Read()
		if err != nil || frame.Method != "prompt" {
			return fmt.Errorf("selection prompt framing: %v", err)
		}
		prompt, err := uiprompt.DecodePrompt(frame.Body)
		if err != nil || prompt.Kind != "input" || prompt.Title != "Unlock local wallet" {
			return fmt.Errorf("selection requested credentials or another prompt: %v", err)
		}
		inputs++
		reply, _ := json.Marshal(uiprompt.Reply{PromptID: prompt.ID, Accepted: true, Values: []string{tonProfileTestPassword}})
		return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: reply})
	}
	call := func(method string, body any) (any, error) {
		request := message(method, body)
		request.Session = "actual-disconnected-provider-selection"
		return c.handle(request)
	}
	if _, err := call("exchangeSettings", struct{}{}); ipc.PublicErrorCode(err) != "WALLET_LOCKED" {
		t.Fatal("local exchange settings bypassed the locked signer", err)
	}
	if _, err := call("unlock", struct{}{}); err != nil {
		t.Fatal(err)
	}
	for _, provider := range []string{"binance", "kucoin", "bybit"} {
		out, err := call("exchangeSelect", map[string]string{"provider": provider})
		if err != nil {
			t.Fatalf("disconnected %s selection failed: %v", provider, err)
		}
		status, ok := out.(exchangePublicStatus)
		configured := stored && provider != "bybit"
		if !ok || status.Provider != provider || status.Connected || status.Configured != configured || !configured && status.Endpoint != "" || configured && status.Endpoint != "https://api."+provider+".com" {
			t.Fatal("selection invented a connection or returned another provider", out)
		}
		out, err = call("exchangeSettings", struct{}{})
		if err != nil || out.(exchangePublicStatus).Provider != provider || out.(exchangePublicStatus).Connected {
			t.Fatal("local settings could not restore the actual selected provider", err)
		}
	}
	if inputs != 1 {
		t.Fatal("provider selection required exchange credentials")
	}
}

func seedUnusableProviderCredentials(t *testing.T, dir string) {
	t.Helper()
	files, err := vault.NewFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	ciphertext, err := files.Read("vault.lwv")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Open(ciphertext, []byte(tonProfileTestPassword))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plain)
	data, err := vault.Decode(plain)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Destroy()
	data.Exchange = &vault.ExchangeData{SelectedProvider: "bybit", Operations: []vault.ExchangeOperation{}}
	for _, provider := range []string{"binance", "kucoin"} {
		// Whitespace prevents constructing an outbound authentication header.
		// This exercises the same unavailable-credential status branch without
		// contacting a production exchange or weakening its endpoint policy.
		credential := &vault.ExchangeCredentials{Provider: provider, Endpoint: "https://api." + provider + ".com", APIKey: []byte("PUBLIC INVALID API KEY"), Secret: []byte("PUBLIC-SYNTHETIC-UNUSABLE-SECRET")}
		if provider == "kucoin" {
			credential.Passphrase, credential.KeyVersion = []byte("PUBLIC-UNUSABLE-PASSPHRASE"), 3
		}
		data.Exchange.SetCredential(provider, credential)
	}
	encoded, err := data.Encode()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(encoded)
	ciphertext, err = vault.Seal(encoded, []byte(tonProfileTestPassword), vault.Parameters{Memory: 64 * 1024, Passes: 3, Lanes: 4})
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Write("vault.lwv", ciphertext, true); err != nil {
		t.Fatal(err)
	}
}

func TestExchangeSelectionTestnetRefusalNeedsNoSignerOrNetwork(t *testing.T) {
	c := &core{child: &supervisor.Child{Environment: "testnet"}}
	_, err := c.handle(message("exchangeSelect", map[string]string{"provider": "binance"}))
	if ipc.PublicErrorCode(err) != "EXCHANGE_MAINNET_REQUIRED" {
		t.Fatal("testnet exchange selection lost its profile-specific reason", err)
	}
}

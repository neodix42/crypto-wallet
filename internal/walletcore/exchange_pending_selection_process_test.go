package walletcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"localwallet/internal/chains"
	"localwallet/internal/exchange/bybit"
	"localwallet/internal/ipc"
	"localwallet/internal/model"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
)

type pendingSelectionAPI struct {
	*fixtureExchangeAPI
	request       bybit.TransferRequest
	expectedKey   string
	reads         []bybit.AuthRequest
	foreignRecord bool
}

func (api *pendingSelectionAPI) TransferStatus(ctx context.Context, id string) (*bybit.TransferRecord, error) {
	if id != api.request.TransferID {
		return nil, fmt.Errorf("reconciliation changed its original transfer ID")
	}
	request := bybit.AuthRequest{Endpoint: api.Endpoint(), Method: "GET", Path: "/v5/asset/transfer/query-inter-transfer-list", Payload: url.Values{"limit": {"50"}, "transferId": {id}}.Encode(), TimestampMS: time.Now().UnixMilli(), ReceiveWindowMS: 5000}
	auth, err := api.authorize(ctx, request)
	if err != nil {
		return nil, err
	}
	if auth.APIKey != api.expectedKey || auth.Signature == "" {
		return nil, fmt.Errorf("reconciliation changed its original credential")
	}
	api.reads = append(api.reads, request)
	if api.foreignRecord {
		id = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	}
	return &bybit.TransferRecord{TransferID: id, Coin: api.request.Coin, Amount: api.request.Amount, FromAccountType: api.request.FromAccountType, ToAccountType: api.request.ToAccountType, Status: "SUCCESS"}, nil
}

func TestPendingBybitAllowsOtherProviderSettingsAndExactOriginalReconciliationThroughActualSigner(t *testing.T) {
	for _, state := range []string{"UNKNOWN", "PENDING"} {
		t.Run(state, func(t *testing.T) {
			dir, accounts, _ := tonProfileEncryptedFixture(t)
			original, credential, transfer := seedPendingBybitSelection(t, dir, accounts, state)
			child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-signer", Data: dir, Environment: "mainnet"}
			c := &core{child: child, adapters: chains.All(), last: time.Now()}
			t.Cleanup(c.lock)
			var wire bytes.Buffer
			c.publicChannel = &ipc.Channel{W: &wire}
			credentialReply := []string{string(credential.APIKey), string(credential.Secret)}
			inputs, confirmations, clients := 0, 0, 0
			child.OnPrompt = func(body json.RawMessage) error {
				if err := c.relayPrompt(body); err != nil {
					return err
				}
				frame, err := (&ipc.Channel{R: &wire}).Read()
				if err != nil {
					return err
				}
				prompt, err := uiprompt.DecodePrompt(frame.Body)
				if err != nil {
					return err
				}
				reply := uiprompt.Reply{PromptID: prompt.ID, Accepted: true}
				switch {
				case prompt.Kind == "input" && prompt.Title == "Unlock local wallet":
					inputs++
					reply.Values = []string{tonProfileTestPassword}
				case prompt.Kind == "input" && strings.HasPrefix(prompt.Title, "Connect Bybit") && len(prompt.Labels) == 2:
					inputs++
					reply.Values = credentialReply
				case prompt.Kind == "confirm" && prompt.Title == "Approve Bybit custody and API access":
					confirmations++
				default:
					return fmt.Errorf("unexpected prompt during provider selection or reconciliation")
				}
				raw, _ := json.Marshal(reply)
				return c.replyPrompt(ipc.Message{Version: 1, ID: frame.ID, Session: frame.Session, Method: "promptReply", Body: raw})
			}
			api := &pendingSelectionAPI{fixtureExchangeAPI: newFixtureExchangeAPI(), request: transfer, expectedKey: string(credential.APIKey)}
			c.newExchange = func(endpoint string, authorize bybit.Authorizer) (exchangeAPI, error) {
				clients++
				if endpoint != original.Endpoint {
					return nil, fmt.Errorf("fixture refuses requests to another endpoint")
				}
				api.authorize = authorize
				return api, nil
			}
			call := func(method string, body any) (any, error) {
				request := message(method, body)
				request.Session = "actual-pending-provider-selection"
				return c.handle(request)
			}
			readOriginal := func() vault.ExchangeOperation {
				t.Helper()
				var operation vault.ExchangeOperation
				if err := c.childCallAt(c.epoch, "exchangeOperation", map[string]string{"id": original.ID}, &operation); err != nil {
					t.Fatal(err)
				}
				return operation
			}
			if _, err := call("unlock", struct{}{}); err != nil {
				t.Fatal(err)
			}
			for _, provider := range []string{"bybit", "binance", "kucoin"} {
				for _, method := range []string{"exchangeSelect", "exchangeSettings"} {
					body := any(struct{}{})
					if method == "exchangeSelect" {
						body = map[string]string{"provider": provider}
					}
					out, err := call(method, body)
					status, ok := out.(exchangePublicStatus)
					if err != nil || !ok || status.Provider != provider || status.Connected || !status.Configured || len(status.Operations) != 1 || status.Operations[0].ID != original.ID || status.Operations[0].State != state || status.Operations[0].Provider != "bybit" {
						t.Fatal("pending Bybit operation blocked or changed another provider's local settings", provider, method, err)
					}
				}
				if !reflect.DeepEqual(readOriginal(), original) {
					t.Fatal("provider selection rewrote the original pending operation")
				}
			}
			if clients != 0 || inputs != 1 || confirmations != 0 || api.posts != 0 {
				t.Fatal("local settings constructed a network client or requested credentials")
			}
			for _, mismatch := range []string{"key", "endpoint"} {
				endpoint := original.Endpoint
				credentialReply = []string{string(credential.APIKey), string(credential.Secret)}
				if mismatch == "key" {
					credentialReply[0] = "PUBLIC_CHANGED_BYBIT_KEY_9182"
				} else {
					endpoint = "https://api.bybit.ae"
				}
				if _, err := call("exchangeConnect", map[string]string{"provider": "bybit", "endpoint": endpoint}); err == nil || confirmations != 0 || clients != 0 || !reflect.DeepEqual(readOriginal(), original) {
					t.Fatal("same-provider pending credential mismatch was accepted", mismatch, err)
				}
			}
			if _, err := call("exchangeSelect", map[string]string{"provider": "bybit"}); err != nil {
				t.Fatal("could not return to the original provider", err)
			}
			credentialReply = []string{string(credential.APIKey), string(credential.Secret)}
			out, err := call("exchangeConnect", map[string]string{"provider": "bybit", "endpoint": original.Endpoint})
			if err != nil || !out.(exchangePublicStatus).Connected || confirmations != 1 {
				t.Fatal("exact original connection could not be restored", err)
			}
			for _, foreign := range []bool{true, false} {
				api.foreignRecord = foreign
				out, err = call("exchangeReconcile", map[string]string{"provider": "bybit", "id": original.ID})
				result, ok := out.(exchangeResult)
				if err != nil || !ok || result.ID != original.ID || api.posts != 0 {
					t.Fatal("original read-only reconciliation failed or posted a replacement", err)
				}
				if foreign {
					if result.State != state || !reflect.DeepEqual(readOriginal(), original) {
						t.Fatal("foreign transfer record replaced the original request")
					}
				} else {
					want := original
					want.State, want.ExternalID = "CONFIRMED", transfer.TransferID
					if result.State != "CONFIRMED" || result.RemoteID != transfer.TransferID || !reflect.DeepEqual(readOriginal(), want) {
						t.Fatal("exact transfer read changed the original immutable request")
					}
				}
			}
			var status exchangePrivateStatus
			if err := c.childCallAt(c.epoch, "exchangeStatus", struct{}{}, &status); err != nil || status.OperationCount != 1 || len(api.reads) != 2 || api.posts != 0 {
				t.Fatal("selection/reconciliation created an operation or resent a request", err)
			}
		})
	}
}

func seedPendingBybitSelection(t *testing.T, dir string, accounts []model.Account, state string) (vault.ExchangeOperation, vault.ExchangeCredentials, bybit.TransferRequest) {
	t.Helper()
	credential := vault.ExchangeCredentials{Endpoint: "https://api.bybit.com", APIKey: []byte("PUBLIC_ORIGINAL_BYBIT_KEY_9182"), Secret: []byte("PUBLIC_ORIGINAL_BYBIT_SECRET_9182")}
	request := bybit.TransferRequest{TransferID: "00000000-0000-0000-0000-000000000001", Coin: "ETH", Amount: "0.1", FromAccountType: "FUND", ToAccountType: "UNIFIED"}
	payload, _ := json.Marshal(request)
	operation := vault.ExchangeOperation{ID: strings.Repeat("0", 31) + "1", Kind: "transfer", Endpoint: credential.Endpoint, CredentialID: vault.ExchangeCredentialID(&credential), AssetID: "ethereum-mainnet:native", Payload: string(payload), State: state, CreatedAt: time.Now().Add(-time.Hour).Unix(), ExpiresAt: time.Now().Add(-time.Hour + 5*time.Minute).Unix()}
	for _, account := range accounts {
		if account.Network == "ethereum-mainnet" {
			operation.AccountID = account.ID
		}
	}
	if state == "PENDING" {
		operation.ExternalID = request.TransferID
	}
	operation.Digest = vault.ExchangeDigest(operation)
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
	data.Exchange = &vault.ExchangeData{SelectedProvider: "bybit", Credentials: &credential, Operations: []vault.ExchangeOperation{operation}}
	for _, provider := range []string{"binance", "kucoin"} {
		other := &vault.ExchangeCredentials{Provider: provider, Endpoint: "https://api." + provider + ".com", APIKey: []byte("PUBLIC INVALID PROVIDER KEY"), Secret: []byte("PUBLIC_UNUSABLE_PROVIDER_SECRET")}
		if provider == "kucoin" {
			other.Passphrase, other.KeyVersion = []byte("PUBLIC_UNUSABLE_PASSPHRASE"), 3
		}
		data.Exchange.SetCredential(provider, other)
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
	// The decoded vault is destroyed above; return independent public test keys.
	publicCredential := vault.ExchangeCredentials{Endpoint: credential.Endpoint, APIKey: []byte("PUBLIC_ORIGINAL_BYBIT_KEY_9182"), Secret: []byte("PUBLIC_ORIGINAL_BYBIT_SECRET_9182")}
	return operation, publicCredential, request
}

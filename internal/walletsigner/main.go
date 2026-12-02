package walletsigner

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"localwallet/internal/buildinfo"
	"localwallet/internal/chains"
	"localwallet/internal/ipc"
	"localwallet/internal/isolation"
	"localwallet/internal/model"
	"localwallet/internal/signer"
	"localwallet/internal/strictjson"
	"localwallet/internal/uiprompt"
	"localwallet/internal/vault"
	"os"
	"syscall"
)

// Main preserves the legacy signer with its process-wide network filter.
func Main() { run(false, nil) }

// MainPortable serves the same signer engine through inherited private pipes.
// The portable application deliberately installs no syscall sandbox. It still
// disables core dumps and process dumpability before opening wallet storage.
// The caller removes its internal role argument before entering this method.
func MainPortable() { run(true, nil) }

// EngineFactory supplies trusted Go wiring before the private service starts.
// Released entry points use the default signer constructor. No request, profile
// setting, CLI flag or environment variable can select a different factory.
type EngineFactory func(*vault.Files, signer.UI, []model.Adapter) *signer.Engine

func MainPortableWithEngineFactory(factory EngineFactory) { run(true, factory) }

// Preserve the command-level test entry point inside the moved package.
func main() { Main() }

func run(portable bool, factory EngineFactory) {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println(buildinfo.Version)
		return
	}
	syscall.Umask(0077)
	dir := flag.String("data", "", "private profile directory")
	environment := flag.String("environment", "mainnet", "fixed profile environment")
	flag.Parse()
	if *environment != "testnet" && *environment != "mainnet" {
		os.Exit(2)
	}
	var protectionError error
	if portable {
		protectionError = isolation.ProtectMemory()
	} else {
		protectionError = isolation.Install()
	}
	if protectionError != nil {
		os.Exit(3)
	}
	files, e := vault.NewFiles(*dir)
	if e != nil {
		os.Exit(5)
	}
	defer files.Close()
	if factory == nil {
		factory = signer.New
	}
	engine := factory(files, &uiprompt.UI{}, chains.All())
	if engine == nil {
		return
	}
	engine.Environment = *environment
	defer engine.Lock()
	c := ipc.Channel{R: os.Stdin, W: os.Stdout}
	serve(&c, engine, *environment)
}

// serve serializes engine operations. During an operation the UI exchange owns
// the next input frame, which must be that prompt's exact one-use reply.
func serve(c *ipc.Channel, engine *signer.Engine, environment string) {
	for {
		m, err := c.Read()
		if err != nil || m.Error != "" || c.Accept(m) != nil {
			return
		}
		var promptError error
		if ui, ok := engine.UI.(*uiprompt.UI); ok {
			ui.Exchange = func(p uiprompt.Prompt) (uiprompt.Reply, error) {
				raw, err := json.Marshal(p)
				if err != nil {
					promptError = uiprompt.ErrProtocol
					return uiprompt.Reply{}, promptError
				}
				defer clear(raw)
				err = c.Write(ipc.Message{Version: 1, ID: m.ID, Session: m.Session, Method: "prompt", Body: raw})
				if err != nil {
					promptError = err
					return uiprompt.Reply{}, err
				}
				reply, err := c.Read()
				if err != nil || reply.ID != m.ID || reply.Session != m.Session || reply.Method != "promptReply" || reply.Error != "" {
					promptError = uiprompt.ErrProtocol
					return uiprompt.Reply{}, promptError
				}
				defer clear(reply.Body)
				decoded, err := uiprompt.DecodeReply(reply.Body, p)
				if err != nil {
					promptError = err
				}
				return decoded, err
			}
		}
		err = respond(c, m, func() (json.RawMessage, error) {
			body, err := handle(engine, m, environment)
			// The main UI renders the returned category as one complete error
			// dialog. A second signer Notice would delay this response and ask
			// the user to dismiss the same failure twice.
			if promptError != nil {
				return nil, promptError
			}
			return body, err
		})
		if ui, ok := engine.UI.(*uiprompt.UI); ok {
			ui.Exchange = nil
		}
		clear(m.Body)
		if err != nil || promptError != nil {
			return
		}
	}
}

func respond(c *ipc.Channel, m ipc.Message, run func() (json.RawMessage, error)) error {
	body, err := run()
	response := ipc.Message{Version: 1, ID: m.ID, Session: m.Session, Method: m.Method, Body: body}
	if err != nil {
		response.Body = []byte(`null`)
		response.Error = requestErrorCode(err)
	}
	return c.Write(response)
}
func handle(e *signer.Engine, m ipc.Message, environment string) (json.RawMessage, error) {
	// JSON null does not represent an argument object. The standard decoder
	// otherwise accepts it into a struct without changing its zero values.
	body := bytes.TrimSpace(m.Body)
	if len(body) == 0 || body[0] != '{' {
		if m.Method == "discoverAccounts" || m.Method == "discoverWalletAccounts" {
			return nil, signer.ErrAccountRecoveryInvalidRange
		}
		return nil, signer.ErrDenied
	}
	var out any
	var err error
	switch m.Method {
	case "unlock", "lock", "snapshot", "settings", "scanQR", "confirmRecovery", "backupPhrase", "importWallet", "password", "pending":
		if signer.DecodeBody(m.Body, &struct{}{}) != nil {
			return nil, signer.ErrDenied
		}
	}
	switch m.Method {
	case "intentsSaved", "intentsPrepare", "intentsObserve":
		return handleIntents(e, m.Method, m.Body)
	case "addressBook", "saveAddress", "removeAddress":
		return handleAddressBook(e, m.Method, m.Body)
	case "exchangeStatus", "exchangeConnect", "exchangeSelect", "exchangeDisconnect", "exchangePrepare", "exchangePrepareCurrentFunds", "exchangePrepareVenue", "exchangeAuthorize", "exchangeOperation", "exchangeCancel", "exchangeCancelConfirmed", "exchangeAuth", "exchangeUpdate", "exchangeReject", "exchangeWizardSave", "exchangeWizardCancel", "exchangeWizardDepositConfirmed", "exchangeAutomaticBegin", "exchangeAutomaticPrepare", "exchangeAutomaticAuthorize", "exchangeAutomaticAdvance", "exchangeAutomaticCancel", "exchangeAutomaticSaved", "exchangeAutomaticResume", "exchangeAutomaticDelete", "exchangeAutomaticRecover", "exchangeAutomaticBalanceCheck", "exchangeAutomaticCompleteWithdrawal":
		return handleExchange(e, m.Method, m.Body)
	case "create", "import":
		var b struct {
			Words int `json:"words"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.Create(environment, b.Words, m.Method == "import")
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "unlock":
		err = e.Unlock()
		if err == nil && e.Snapshot().Environment != environment {
			e.Lock()
			err = signer.ErrDenied
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "lock":
		e.Lock()
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "snapshot":
		out, err = e.SnapshotPage("")
	case "accountPage":
		var b struct {
			Cursor strictjson.Text `json:"cursor"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			out, err = e.SnapshotPage(string(b.Cursor))
		}
	case "account":
		var b struct {
			AccountID strictjson.Text `json:"accountId"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			out, err = e.PublicAccount(string(b.AccountID))
		}
	case "journalPage":
		var b struct {
			AccountID strictjson.Text `json:"accountId"`
			Asset     strictjson.Text `json:"asset"`
			Cursor    strictjson.Text `json:"cursor"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			out, err = e.JournalPage(string(b.AccountID), string(b.Asset), string(b.Cursor))
		}
	case "operation":
		var b struct {
			ID strictjson.Text `json:"id"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			out, err = e.Operation(string(b.ID))
		}
	case "addAccount":
		var b struct {
			Index uint32 `json:"index"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.AddAccount(b.Index)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}

	case "importWallet":
		err = e.ImportWallet()
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "backupImportedPhrase":
		var b struct {
			Index *uint32 `json:"index"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			if b.Index == nil {
				err = signer.ErrDenied
			} else {
				err = e.BackupImportedPhrase(*b.Index)
			}
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "addNextAccount":
		var b struct{}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.AddNextAccount()
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "addWalletAccount":
		var b struct {
			RootID *uint32 `json:"rootId"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			if b.RootID == nil {
				err = signer.ErrDenied
			} else {
				err = e.AddNextAccountForRoot(*b.RootID)
			}
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "renameWallet":
		var b struct {
			AccountID strictjson.Text `json:"accountId"`
			Name      strictjson.Text `json:"name"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.RenameWallet(string(b.AccountID), string(b.Name))
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "renameGroup":
		var b struct {
			Index *uint32         `json:"index"`
			Name  strictjson.Text `json:"name"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			if b.Index == nil {
				err = signer.ErrDenied
			} else {
				err = e.RenameGroup(*b.Index, string(b.Name))
			}
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "deleteWallet":
		var b struct {
			AccountID strictjson.Text `json:"accountId"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.DeleteWallet(string(b.AccountID))
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "deleteGroup":
		var b struct {
			Index *uint32 `json:"index"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			if b.Index == nil {
				err = signer.ErrDenied
			} else {
				err = e.DeleteGroup(*b.Index)
			}
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "cancelPrepared":
		var b struct {
			ID string `json:"id"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.CancelPrepared(b.ID)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "discoverAccounts":
		var b struct {
			Start *uint32 `json:"start"`
			End   *uint32 `json:"end"`
		}
		if signer.DecodeBody(m.Body, &b) != nil || b.Start == nil || b.End == nil {
			err = signer.ErrAccountRecoveryInvalidRange
		} else {
			err = e.DiscoverAccounts(*b.Start, *b.End)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "discoverWalletAccounts":
		var b struct {
			RootID *uint32 `json:"rootId"`
			Start  *uint32 `json:"start"`
			End    *uint32 `json:"end"`
		}
		if signer.DecodeBody(m.Body, &b) != nil || b.RootID == nil || b.Start == nil || b.End == nil {
			err = signer.ErrAccountRecoveryInvalidRange
		} else {
			err = e.DiscoverAccountsForRoot(*b.RootID, *b.Start, *b.End)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "hideAccount":
		var b struct {
			AccountID string `json:"accountId"`
			Hidden    bool   `json:"hidden"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.HideAccount(b.AccountID, b.Hidden)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "addTonAccount":
		var b struct {
			Index   *uint32 `json:"index"`
			Profile string  `json:"profile"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			if b.Index == nil {
				err = signer.ErrDenied
			} else {
				err = e.AddTONAccount(*b.Index, b.Profile)
			}
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "receive":
		var b struct {
			AccountID string `json:"accountId"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			var png []byte
			png, err = e.Receive(b.AccountID)
			var account model.Account
			for _, a := range e.Snapshot().Accounts {
				if a.ID == b.AccountID {
					account = a
				}
			}
			out = struct {
				PNG     []byte        `json:"png"`
				Account model.Account `json:"account"`
			}{png, account}
		}
	case "copyReceive", "saveQR":
		var b struct {
			AccountID string `json:"accountId"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			if m.Method == "copyReceive" {
				err = e.CopyReceive(b.AccountID)
			} else {
				err = e.SaveQR(b.AccountID)
			}
		}
	case "discovery":
		var b struct {
			AccountID   string `json:"accountId"`
			Birthday    uint32 `json:"birthday"`
			Gap         uint32 `json:"gap"`
			Limit       uint32 `json:"limit"`
			BlockBudget uint32 `json:"blockBudget"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.Discovery(b.AccountID, b.Birthday, b.Gap, b.Limit, b.BlockBudget)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "settings":
		out = e.Settings()
	case "tokenPolicies":
		if signer.DecodeBody(m.Body, &struct{}{}) != nil {
			return nil, signer.ErrDenied
		}
		out = e.TokenPolicies()
	case "importToken":
		var b struct {
			AccountID string           `json:"accountId"`
			Token     model.ERC20Token `json:"token"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.ImportToken(b.AccountID, b.Token)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "nearTokenPolicies":
		if signer.DecodeBody(m.Body, &struct{}{}) != nil {
			return nil, signer.ErrDenied
		}
		out = e.NEP141TokenPolicies()
	case "importNearToken":
		var b struct {
			AccountID string            `json:"accountId"`
			Token     model.NEP141Token `json:"token"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.ImportNEP141Token(b.AccountID, b.Token)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "associate":
		var a model.Account
		if err = signer.DecodeBody(m.Body, &a); err == nil {
			err = e.Associate(a)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "configure":
		var b struct {
			Network string `json:"network"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.Configure(b.Network)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "scanQR":
		out, err = e.ScanQR()
	case "confirmRecovery":
		err = e.ConfirmRecovery()
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "backupPhrase":
		err = e.BackupPhrase()
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "password":
		err = e.ChangePassword()
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "prepare", "prepareBybitDeposit":
		var p model.Plan
		if err = signer.DecodeBody(m.Body, &p); err == nil {
			if m.Method == "prepareBybitDeposit" {
				err = e.PrepareBybitDeposit(p)
			} else {
				err = e.Prepare(p)
			}
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "sign", "signBybitDeposit", "signAutomaticDeposit", "signIntents":
		var b struct {
			ID         string `json:"id"`
			WorkflowID string `json:"workflowId,omitempty"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			if m.Method != "signAutomaticDeposit" && b.WorkflowID != "" {
				err = signer.ErrDenied
			} else if m.Method == "signAutomaticDeposit" {
				out, err = e.SignAutomaticDeposit(b.WorkflowID, b.ID)
			} else if m.Method == "signBybitDeposit" {
				out, err = e.SignBybitDeposit(b.ID)
			} else if m.Method == "signIntents" {
				out, err = e.SignIntents(b.ID)
			} else {
				out, err = e.Sign(b.ID)
			}
		}
	case "update":
		var b struct {
			ID      string         `json:"id"`
			State   string         `json:"state"`
			Receipt *model.Receipt `json:"receipt"`
		}
		if err = signer.DecodeBody(m.Body, &b); err == nil {
			err = e.Update(b.ID, b.State, b.Receipt)
		}
		if err == nil {
			out, err = e.SnapshotPage("")
		}
	case "pending":
		out = e.Pending()
	default:
		err = signer.ErrDenied
	}
	if err != nil {
		return nil, err
	}
	b, err := json.Marshal(out)
	if err != nil || len(b) > 768<<10 {
		return nil, signer.ErrDenied
	}
	return b, nil
}

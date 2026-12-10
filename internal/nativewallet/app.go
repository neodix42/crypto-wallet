// Package nativewallet presents public state and routes private signer prompts.
// Its View/fields never contain passwords, phrases, API secrets or private keys.
package nativewallet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"localwallet/internal/amount"
	"localwallet/internal/buildinfo"
	"localwallet/internal/chains"
	"localwallet/internal/chains/decred"
	"localwallet/internal/chains/near"
	"localwallet/internal/chains/ton"
	"localwallet/internal/exchange"
	"localwallet/internal/ipc"
	"localwallet/internal/journal"
	"localwallet/internal/marketdata"
	"localwallet/internal/model"
	"localwallet/internal/profilepath"
	"localwallet/internal/sessionwatch"
	"localwallet/internal/strictjson"
	"localwallet/internal/supervisor"
	"localwallet/internal/uiprompt"
	"localwallet/internal/webui"
	"os"
	"os/signal"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

type frontend interface {
	Render(webui.View)
	Dispatch(func())
	DispatchControl(func())
	Prompt(uiprompt.Prompt) (uiprompt.Reply, error)
	CancelPrompt()
	Close()
}
type backend interface {
	Call(string, any, any) error
	Generation() uint64
	CallAt(uint64, string, any, any) error
	Kill()
	ReplyPrompt(json.RawMessage) error
	SendActivity() error
}
type snapshot struct {
	Locked             bool                      `json:"locked"`
	WalletExists       bool                      `json:"walletExists"`
	VaultState         string                    `json:"vaultState"`
	Environment        string                    `json:"environment"`
	RecoveryConfirmed  bool                      `json:"recoveryConfirmed"`
	Accounts           []model.Account           `json:"accounts"`
	Presentation       model.AccountPresentation `json:"presentation"`
	NextAccountIndex   *uint32                   `json:"nextAccountIndex,omitempty"`
	NextAccountIndices map[string]uint32         `json:"nextAccountIndices,omitempty"`
	AccountsCursor     string                    `json:"accountsCursor"`
	TotalAccounts      int                       `json:"totalAccounts"`
	Revision           string                    `json:"revision"`
}
type journalPage struct {
	Operations     []journal.Operation `json:"operations"`
	NextCursor     string              `json:"nextCursor"`
	Revision       string              `json:"revision"`
	Total          int                 `json:"total"`
	Complete       bool                `json:"complete"`
	ManagedIntents map[string]string   `json:"managedIntents,omitempty"`
}
type App struct {
	ui                                    frontend
	core                                  backend
	environment                           string
	state                                 snapshot
	wizard                                *exchangeWizardUI
	autoSwap                              *bybitAutomaticSwapUI
	intents                               *intentsUI
	networks                              []model.Network
	marketPrices                          marketdata.Snapshot
	marketPricesLoading                   bool
	marketPricesAttempt                   time.Time
	marketPricesRevision                  uint64
	balances                              map[string][]model.Balance
	balanceErrors                         map[string]bool
	tokenDiscovery                        map[string]tokenDiscoveryState
	tonStates                             map[string]tonObservation
	tonPending                            map[string]model.Plan
	tonRevision                           uint64
	nearTokenStorage                      map[string]nearTokenStorageObservation
	nearTokenPending                      map[string]model.Plan
	nearTokenRevision                     uint64
	fields                                map[string]string
	active                                string
	tabs                                  []string
	latestAccountIndex                    *uint32
	sendForms                             map[string]bool
	plan                                  *model.Plan
	planIsStaking                         bool
	planRevision                          uint64
	paymentQuote                          paymentQuoteState
	paymentQuoteCancel                    context.CancelFunc
	paymentQuoteSerial                    uint64
	staking                               map[string]near.StakingState
	stakingErrors                         map[string]bool
	stakingPending                        map[string]model.Plan
	stakingReading                        string
	stakingRevision                       uint64
	stakingPortfolio                      *stakingPortfolioCache
	chain                                 model.HistoryPage
	walletHistory                         map[string]walletHistoryState
	walletHistoryRevision                 uint64
	exchange                              json.RawMessage
	quote                                 json.RawMessage
	exchangeRevision                      uint64
	bookEntries                           []model.AddressBookEntry
	bookOwner, bookTarget                 string
	bookPartial                           bool
	bookEdit                              string
	bookRevision                          uint64
	bookDraftRevision                     uint64
	result                                string
	resultOwner, chainOwner               string
	busy, background, closed              bool
	epoch                                 uint64
	coreGeneration                        uint64
	privateRevision                       atomic.Uint64
	historyCancel                         context.CancelFunc
	status                                string
	statusRevision                        uint64
	monitorState                          string
	appearance                            webui.Appearance
	statusUntil, lastActivity, lastStatus time.Time
	swapIdleHolds                         map[string]bool
	swapIdlePaused                        bool
	balanceQueue                          []string
	balanceRefresh                        *balanceRefreshState
	balanceSerial                         uint64
	pendingInbox                          pendingInboxState
	errorQueue                            []webui.ErrorNotice
	errorSequence                         uint64
	statusIsError                         bool
}

func Run(environment string) error {
	if environment != "mainnet" && environment != "testnet" {
		return errors.New("invalid profile")
	}
	// Reject a headless launch before starting the coordinator or opening the
	// profile. Production Wails initializes GTK in Run and panics when neither
	// display is configured; its development build returns an error instead.
	if strings.TrimSpace(os.Getenv("DISPLAY")) == "" && strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return errors.New("wallet desktop unavailable: no X11 or Wayland display configured")
	}
	configuration, err := os.UserConfigDir()
	if err != nil {
		return profilepath.ErrStorage
	}
	if err := profilepath.Prepare(configuration); err != nil {
		return err
	}
	app := &App{environment: environment, state: snapshot{Locked: true, VaultState: "checking"}, fields: map[string]string{"region": "https://api.bybit.com", "side": "Sell", "slippage": "0.5", "index": "1", "from": "0", "count": "10", "gap": "20", "limit": "1000", "birthday": "0", "blockBudget": "1000"}, balances: map[string][]model.Balance{}, balanceErrors: map[string]bool{}, sendForms: map[string]bool{}, active: "group/0", lastActivity: time.Now()}
	child := &supervisor.Child{Path: "/proc/self/exe", SelfRole: "--internal-core", Environment: environment}
	app.core = child
	window, err := webui.New(app.event)
	if err != nil {
		return err
	}
	app.ui = window
	app.appearance, err = webui.LoadAppearance()
	if err != nil {
		app.queueError("Load appearance settings", ipc.ClassifyErrorCode(err), "Appearance settings could not be read. Using Light with 18px text.\n"+safeError(err))
	}
	monitorContext, stopMonitoring := context.WithCancel(context.Background())
	defer stopMonitoring()
	app.startSessionMonitor(monitorContext)
	child.OnPrompt = app.privatePrompt
	child.OnActivity = func() {}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(stop)
	done := make(chan struct{})
	defer close(done)
	go func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-stop:
				window.DispatchControl(func() { app.close() })
				return
			case <-ticker.C:
				window.DispatchControl(app.tick)
			}
		}
	}()
	app.render()
	app.refresh()
	err = window.Run()
	app.core.Kill()
	return err
}

const unavailableMonitoring = "OS screen-lock monitoring is unavailable. Lock the wallet manually before leaving this session."

func (a *App) startSessionMonitor(ctx context.Context) {
	a.monitorState = "Checking OS screen-lock monitoring…"
	go func() {
		var failed atomic.Bool
		watcher, err := sessionwatch.Start(ctx, sessionwatch.Callbacks{
			Lock: func() {
				// Terminate the secret-bearing roles before waiting for the desktop
				// event loop, including while the OS is preparing to suspend.
				a.core.Kill()
				a.ui.DispatchControl(func() {
					if !a.closed {
						a.lock()
						a.notice("Wallet locked by the OS session monitor.")
						a.render()
					}
				})
			},
			Fault: func() {
				failed.Store(true)
				a.ui.DispatchControl(func() {
					if !a.closed {
						a.monitorState = unavailableMonitoring
						a.render()
					}
				})
			},
		})
		a.ui.DispatchControl(func() {
			if a.closed {
				return
			}
			if err != nil || failed.Load() {
				a.monitorState = unavailableMonitoring
			} else {
				a.monitorState = "OS screen-lock, suspend and shutdown monitoring is active."
			}
			a.render()
		})
		if err == nil {
			defer watcher.Close()
			<-ctx.Done()
		}
	}()
}
func (a *App) privatePrompt(raw json.RawMessage) error {
	revision := a.privateRevision.Load()
	p, err := uiprompt.DecodePrompt(raw)
	if err != nil {
		return err
	}
	generation := a.core.Generation()
	// The serialized UI queue checks lifecycle identity immediately before opening the
	// modal. A goroutine-side check alone would race a lock before queuing it.
	// Prompt data never enters public View, fields, status, logs or storage.
	a.ui.Dispatch(func() {
		if a.closed || a.core.Generation() != generation || a.privateRevision.Load() != revision {
			p.Phrase, p.Summary = "", ""
			return
		}
		reply, err := a.ui.Prompt(p)
		if err != nil {
			reply = uiprompt.Reply{PromptID: p.ID, Accepted: false}
		}
		p.Phrase = ""
		p.PNG = nil
		encoded, err := json.Marshal(reply)
		for i := range reply.Values {
			reply.Values[i] = ""
		}
		reply.Path = ""
		if err == nil {
			go func() {
				defer clear(encoded)
				if a.core.Generation() == generation && a.privateRevision.Load() == revision {
					_ = a.core.ReplyPrompt(encoded)
				}
			}()
		}
	})
	return nil
}
func (a *App) close() {
	a.stopIntentsReads()
	a.stopFreeObservationReads()
	a.stopBalanceRefresh(false)
	a.clearStakingPortfolio()
	a.clearPendingInbox()
	a.stopPaymentQuote()
	if a.closed {
		return
	}
	a.closed = true
	a.clearMarketPrices()
	a.epoch++
	a.privateRevision.Add(1)
	a.ui.CancelPrompt()
	a.core.Kill()
	a.coreGeneration = a.core.Generation()
	a.ui.Close()
}
func (a *App) lock() {
	a.stopIntentsReads()
	a.stopFreeObservationReads()
	a.errorQueue = nil
	a.stopBalanceRefresh(false)
	a.clearStakingPortfolio()
	a.clearPendingInbox()
	a.stopPaymentQuote()
	a.paymentQuote = paymentQuoteState{}
	a.tonRevision++
	a.tonStates = nil
	a.tonPending = nil
	a.clearMarketPrices()
	a.epoch++
	a.privateRevision.Add(1)
	a.ui.CancelPrompt()
	a.core.Kill()
	a.coreGeneration = a.core.Generation()
	a.state.Locked = true
	a.state.Accounts = nil
	a.tabs = nil
	a.plan = nil
	a.planIsStaking = false
	a.planRevision++
	a.staking = nil
	a.stakingErrors = nil
	a.stakingPending = nil
	a.stakingReading = ""
	a.tokenDiscovery = nil
	a.clearNearTokenStorage(true)
	a.stakingRevision++
	a.balances = map[string][]model.Balance{}
	a.balanceQueue = nil
	a.exchange = nil
	a.wizard = nil
	a.autoSwap = nil
	a.swapIdleHolds = nil
	a.swapIdlePaused = false
	a.intents = nil
	a.clearAddressBook()
	a.quote = nil
	a.chain = model.HistoryPage{}
	a.clearWalletHistory()
	a.chainOwner, a.resultOwner = "", ""
	a.sendForms = map[string]bool{}
	a.result = ""
	a.busy = false
	a.background = false
	a.active = "group/0"
	for key := range a.fields {
		lower := strings.ToLower(key)
		if strings.Contains(lower, "recipient") || strings.Contains(lower, "amount") || strings.Contains(lower, "memo") || strings.HasPrefix(key, "wizard") || strings.HasPrefix(key, "free") || strings.HasPrefix(key, "autoSwap") || strings.HasPrefix(key, "intents") || key == "bybitScreen" || key == "exchangeMode" || strings.HasPrefix(key, "stakingAmount/") {
			delete(a.fields, key)
		}
	}
	a.notice("Wallet locked.")
	a.render()
}
func (a *App) tick() {
	if a.closed {
		return
	}
	// This priority tick runs inside private modal loops too. Invalidate their
	// display/copy actions promptly if their coordinator session has ended.
	if a.core.Generation() != a.coreGeneration {
		a.lock()
		return
	}
	if !a.pauseSwapIdle(time.Now()) && time.Since(a.lastActivity) >= 5*time.Minute && (!a.state.Locked || a.busy) {
		a.lock()
		return
	}
	if a.status != "" && time.Now().After(a.statusUntil) {
		a.status = ""
		a.render()
	}
	a.refreshMarketPrices()
	a.purgeIntentsReadMetadata()
	if a.busy || a.background || len(a.errorQueue) > 0 {
		return
	}
	if a.nextBybitAutomaticSwap() {
		return
	}
	if a.active == "intents" {
		a.nextIntentsRead()
		return
	}
	if a.bybitAutomaticScreen() && a.active == "exchange" {
		if !a.nextFreeAutomaticStatus() && !a.nextBybitAutomaticMarket() {
			a.nextBybitAutomaticWithdrawal()
		}
		return
	}
	if a.nextFreeExchangeCheck() {
		return
	}
	if a.nextFreeAutomaticRead() {
		return
	}
	if a.nextFreeCoinWithdrawalRead() {
		return
	}
	if a.nextFreeSpotRead() {
		return
	}
	if a.nextFreeRecentSwaps(false) {
		return
	}
	if a.nextFreeBalanceRefresh() {
		return
	}
	if a.nextFreeInventory() {
		return
	}
	if a.nextFreeWithdrawalRefresh(false) {
		return
	}
	if a.nextWizardDepositCheck() {
		return
	}
	if a.nextPendingPayments() {
		return
	}
	if a.nextPaymentQuote() {
		return
	}
	if a.nextWalletHistory() {
		return
	}
	a.pauseStakingPortfolioBalances()
	if len(a.balanceQueue) > 0 {
		a.nextBalance()
		return
	}
	if a.nextStakingPortfolio() {
		return
	}
	if time.Since(a.lastStatus) >= 5*time.Second {
		a.lastStatus = time.Now()
		a.pollStatus()
	}
}
func (a *App) notice(text string) {
	a.statusIsError = false
	a.status = text
	a.statusRevision++
	a.statusUntil = time.Now().Add(7 * time.Second)
}
func safeError(err error) string {
	code := ipc.ClassifyErrorCode(err)
	if cause, ok := ipc.IntentsSourcePrepareErrorCause(code); ok {
		message := safeError(ipc.NewRequestError(cause))
		const notPrepared = "No payment was prepared or sent."
		if strings.HasSuffix(message, notPrepared) {
			return message
		}
		return message + " " + notPrepared
	}
	if message, ok := detailedError(code); ok {
		return message
	}
	switch code {
	case "INTENTS_MAINNET_REQUIRED":
		return "Near intents requires the mainnet wallet profile. No swap payment was prepared."
	case "INTENTS_STORAGE_REQUIRED":
		return "The selected NEAR token wallet needs storage registration. Use the separate paying or receiving token registration button and approve its exact native operation, then request a fresh swap quote. No swap deposit was sent."
	case "INTENTS_ROUTE_UNAVAILABLE":
		return "The selected asset, network, receiving route or refund route is unavailable or does not match its reviewed identity. Choose a supported route and refresh the public assets list."
	case "INTENTS_SIGNATURE_INVALID":
		return "The 1Click quote signature could not be verified. Do not approve a replacement payment to work around this result. Existing original operations remain available for status checks."
	case "INTENTS_QUOTE_EXPIRED":
		return "This Near intents quote expired. Get a fresh dry quote before a new explicit review. Check any existing original payment before starting another."
	case "INTENTS_QUOTE_CHANGED":
		return "The fresh executable quote no longer meets the reviewed amount or minimum. Get a fresh dry quote and review its terms before approving a new payment."
	case "INTENTS_STATE_INVALID":
		return "The Near intents workflow could not be matched to its exact owned wallets, quote or original payment. Open its saved record and check the original state before another payment."
	case "PASSWORD_POLICY":
		return "Use an app password of 12–4096 UTF-8 bytes. The password protects this installation and is handled locally."
	case "PASSWORD_MISMATCH":
		return "The passwords did not match. Enter the same app password in both password fields."
	case "INVALID_MNEMONIC":
		return "Enter a valid English BIP39 recovery phrase with 12, 15, 18, 21 or 24 words and a valid checksum. Arbitrary text is not a recovery phrase."
	case "INPUT_TOO_LONG":
		return "An input exceeds 4,096 UTF-8 bytes."
	case "REQUEST_CANCELLED":
		return "Request cancelled."
	case "PAYMENT_QUOTE_INVALID_INPUT":
		return "Enter a valid recipient and a positive amount using the selected asset’s decimal precision."
	case "PAYMENT_QUOTE_BALANCE_UNAVAILABLE":
		return "Max needs a verified spendable balance. Refresh the wallet or check its RPC connection. No payment was prepared."
	case "PAYMENT_QUOTE_INSUFFICIENT_FUNDS":
		return "There is not enough spendable balance for this amount, estimated fees and required reserves."
	case "NEAR_NATIVE_FUNDS_INSUFFICIENT":
		return "Not enough NEAR for the entered amount plus network fees and required wallet storage. Reduce the amount or add NEAR."
	case "PAYMENT_QUOTE_TOKEN_INSUFFICIENT":
		return "The source wallet does not have enough spendable tokens for the selected amount. Native network fees are separate from the token balance."
	case "PAYMENT_QUOTE_NATIVE_FEE_INSUFFICIENT":
		return "There is not enough native network currency to pay the transaction fee. Add native currency for fees."
	case "PAYMENT_QUOTE_UNAVAILABLE":
		return "The transaction fee could not be estimated from the configured network provider. No payment was prepared or sent."
	case "EVM_PAYMENT_GAS_ESTIMATE_FAILED":
		return "The configured RPC could not estimate gas for this transfer. No payment was prepared or sent."
	case "EVM_PAYMENT_SIMULATION_FAILED":
		return "The configured RPC could not verify the transfer simulation. No payment was prepared or sent."
	case "EVM_PAYMENT_EXECUTION_REVERTED":
		return "The transfer reverted during simulation. Check the amount and recipient. No payment was prepared or sent."
	case "EVM_PAYMENT_MEMO_UNSUPPORTED":
		return evmPaymentMemoError + " No payment was prepared or sent."
	case "PAYMENT_MEMO_UNSUPPORTED":
		return unsupportedPaymentMemo + " No payment was prepared or sent."
	case "PAYMENT_MEMO_INVALID":
		return invalidPaymentMemo + " No payment was prepared or sent."
	case "EVM_PAYMENT_RECIPIENT_UNSUPPORTED":
		return "This recipient is a protected contract address. Enter the receiving wallet or deposit address. No payment was prepared or sent."
	case "PAYMENT_QUOTE_INVALID_PLAN":
		return "The fee estimate did not match this wallet, asset or recipient. No payment was prepared or sent."
	case "PAYMENT_QUOTE_UNSTABLE":
		return "The balance or fee changed during estimation. Request a fresh estimate before sending."
	case "NEAR_TOKEN_SENDER_UNREGISTERED":
		return "The sending address is not registered with this exact NEAR token contract. Register this wallet for the token, then request a fresh payment review. Native NEAR pays registration and gas."
	case "NEAR_TOKEN_RECIPIENT_UNREGISTERED":
		return "The recipient is not registered with this exact NEAR token contract. Its required storage deposit must be verified and explicitly included in the payment approval before tokens can be sent."
	case "NEAR_TOKEN_BALANCE_INSUFFICIENT":
		return "The wallet does not have enough spendable tokens for this amount. Native NEAR for gas and storage is checked separately from the token balance."
	case "NEAR_TOKEN_NATIVE_FUNDS_INSUFFICIENT":
		return "The wallet needs more spendable native NEAR for gas, the token-call deposit and required storage. Tokens cannot pay these native NEAR charges."
	case "NEAR_TOKEN_POLICY_CHANGED":
		return "The token contract's current code or metadata no longer matches this wallet's approved token policy. Refresh the wallet and verify its token support before a new payment approval."
	case "NEAR_TOKEN_STORAGE_UNSUPPORTED":
		return "The token contract returned an unsupported or invalid storage requirement. Its exact storage deposit must be verified before a payment can be approved."
	case "NEAR_TOKEN_REGISTRATION_CHANGED":
		return "Token registration or its required storage deposit changed since preparation. Request a fresh payment review; do not change an already submitted operation."
	case "NEAR_TOKEN_OBSERVATION_UNAVAILABLE":
		return "The configured NEAR provider could not verify the token's contract, balance or registration. Refresh the wallet or check its RPC connection. Existing signed operations keep their original state."
	case "PAYMENT_PENDING":
		return "An earlier payment needs to be resolved before a new payment can be prepared."
	case "PAYMENT_PENDING_UNAVAILABLE":
		return "The original pending payment could not be verified. No new payment was prepared or sent."
	case "TON_RPC_RATE_LIMITED":
		return "The TON provider has rate-limited this request. Wait briefly and refresh, or configure a trusted RPC/API key. Use Check pending payment in the Send form for any already submitted operation."
	case "TON_DEPLOYMENT_UNAVAILABLE":
		return "TON deployment could not be prepared from verified contract state and fees. Refresh contract status and check the configured TON provider. No deployment was sent."
	case "TON_DEPLOYMENT_RECORD_FAILED":
		return "The deployment could not be recorded for approval. Open Send and choose Check pending payment before trying again. No new deployment was sent."
	case "TON_DEPLOYMENT_PENDING":
		return "This wallet already has an unresolved operation. Open Send and choose Check pending payment. No replacement deployment was sent."
	case "TON_DEPLOYMENT_INVALID_PLAN":
		return "The deployment preview did not match this wallet's recorded contract. Refresh wallet state or use Check pending payment in the Send form. No deployment was sent."
	}
	return "The request failed without a classified public reason. Private provider or internal error text is withheld. Check the selected operation’s original state before retrying; an unavailable response does not establish whether a payment was sent."
}
func (a *App) work(title string, fn func(uint64) (func(), error)) {
	a.workWithFeedback(title, fn, nil)
}

// Feedback customizes public operation messages without changing success,
// failure, private-prompt revocation or the lifecycle guards.
func (a *App) workWithFeedback(title string, fn func(uint64) (func(), error), feedback func(error)) {
	if a.busy || a.closed {
		return
	}
	a.pausePendingPayments()
	a.stopIntentsReads()
	a.stopFreeObservationReads()
	a.stopStakingPortfolio(true)
	a.stopBalanceRefresh(true)
	a.stopPaymentQuote()
	if a.historyCancel != nil {
		a.historyCancel()
	}
	a.busy = true
	a.notice(title)
	a.render()
	epoch := a.epoch
	generation := a.core.Generation()
	go func() {
		apply, err := fn(generation)
		dispatch := a.ui.Dispatch
		if err != nil {
			// The signer can fail while its private modal is still open even
			// though the coordinator process survived. Revoke that modal through
			// the lifecycle queue; ordinary callbacks wait for modal dismissal.
			dispatch = a.ui.DispatchControl
		}
		dispatch(func() {
			if a.closed || a.epoch != epoch {
				return
			}
			if a.core.Generation() != generation {
				a.lock()
				a.reportError(title, ipc.NewRequestError("WALLET_LOCKED"))
				return
			}
			a.busy = false
			a.stakingReading = ""
			if err != nil {
				a.privateRevision.Add(1)
				a.ui.CancelPrompt()
				sequence := a.errorSequence
				if feedback != nil {
					feedback(err)
				}
				if a.errorSequence == sequence {
					a.reportError(title, err)
				}
			} else {
				sequence := a.errorSequence
				if apply != nil {
					apply()
				}
				if a.errorSequence == sequence {
					a.notice("Request completed. Check its returned state and any limitations.")
				}
				if feedback != nil {
					feedback(nil)
				}
			}
			a.render()
			// Tabs remain navigable during work. Initialize a first address-book
			// visit only after that request finishes, never invalidating it.
			if a.active == "addressbook" && a.fields["bookAccount"] == "" && !a.state.Locked && a.state.RecoveryConfirmed {
				a.openAddressBook("", false)
			}
		})
	}()
}
func (a *App) callAt(g uint64, method string, body any, out any) error {
	if err := a.core.CallAt(g, method, body, out); err != nil {
		return err
	}
	if err := normalizePublicPlans(out); err != nil {
		switch method {
		case "max", "quotePayment", "prepare":
			return ipc.NewRequestError("PAYMENT_QUOTE_INVALID_PLAN")
		case "pendingPayment":
			return ipc.NewRequestError("PAYMENT_PENDING_UNAVAILABLE")
		case "prepareTonDeployment":
			return ipc.NewRequestError("TON_DEPLOYMENT_INVALID_PLAN")
		}
		return err
	}
	return nil
}
func readAccounts(core backend, g uint64) (snapshot, error) {
	var first snapshot
	if err := core.CallAt(g, "accounts", struct{}{}, &first); err != nil {
		return first, err
	}
	if first.Locked {
		return first, nil
	}
	for key, next := range first.NextAccountIndices {
		root, err := strconv.ParseUint(key, 10, 32)
		if err != nil || rootKey(uint32(root)) != key || !model.ValidRootID(uint32(root)) || next >= model.AccountIndexLimit || len(first.NextAccountIndices) > int(model.MaxImportedRoots)+1 {
			return snapshot{}, errors.New("invalid account index metadata")
		}
	}
	all := append([]model.Account(nil), first.Accounts...)
	var presentation model.AccountPresentation
	presentationGroups := map[string]bool{}
	if err := mergePresentation(&presentation, first.Presentation, first.Accounts, presentationGroups); err != nil {
		return snapshot{}, err
	}
	seen := map[string]bool{}
	cursors := map[string]bool{}
	for _, account := range all {
		if account.ID == "" || seen[account.ID] {
			return snapshot{}, errors.New("invalid accounts")
		}
		seen[account.ID] = true
	}
	cursor := first.AccountsCursor
	for cursor != "" {
		if cursors[cursor] || len(cursors) >= 256 || len(all) >= 10000 {
			return snapshot{}, errors.New("invalid continuation")
		}
		cursors[cursor] = true
		var page snapshot
		if err := core.CallAt(g, "accounts", map[string]string{"cursor": cursor}, &page); err != nil {
			return snapshot{}, err
		}
		if page.Locked || page.Revision != first.Revision || page.TotalAccounts != first.TotalAccounts || !reflect.DeepEqual(page.NextAccountIndex, first.NextAccountIndex) || !reflect.DeepEqual(page.NextAccountIndices, first.NextAccountIndices) {
			return snapshot{}, errors.New("account generation changed")
		}
		if err := mergePresentation(&presentation, page.Presentation, page.Accounts, presentationGroups); err != nil {
			return snapshot{}, err
		}
		for _, account := range page.Accounts {
			if account.ID == "" || seen[account.ID] {
				return snapshot{}, errors.New("duplicate account")
			}
			seen[account.ID] = true
			all = append(all, account)
		}
		cursor = page.AccountsCursor
	}
	if len(all) != first.TotalAccounts || len(all) > 10000 {
		return snapshot{}, errors.New("incomplete account page")
	}
	first.Presentation = presentation
	first.Accounts = all
	first.AccountsCursor = ""
	return first, nil
}
func (a *App) applySnapshot(state snapshot, networks []model.Network) {
	if state.Locked {
		a.stopIntentsReads()
		a.intents = nil
		for key := range a.fields {
			if strings.HasPrefix(key, "intents") {
				delete(a.fields, key)
			}
		}
	}
	a.pausePendingPayments()
	if state.Locked {
		a.clearPendingInbox()
	}
	a.stopBalanceRefresh(false)
	a.clearStakingPortfolio()
	a.stopPaymentQuote()
	a.paymentQuote = paymentQuoteState{}
	a.latestAccountIndex = nil
	for _, account := range state.Accounts {
		if account.ImportedGroup == 0 && (a.latestAccountIndex == nil || account.Index > *a.latestAccountIndex) {
			index := account.Index
			a.latestAccountIndex = &index
		}
	}
	activeAccounts := make([]model.Account, 0, len(state.Accounts))
	for _, account := range state.Accounts {
		if !chains.IsRetiredNetwork(account.Network) {
			activeAccounts = append(activeAccounts, account)
		}
	}
	state.Accounts = activeAccounts
	activeNetworks := make([]model.Network, 0, len(networks))
	for _, network := range networks {
		if !chains.IsRetiredNetwork(network.ID) {
			activeNetworks = append(activeNetworks, network)
		}
	}
	networks = activeNetworks
	a.tonRevision++
	a.tonStates = nil
	if state.Locked {
		a.tonPending = nil
	}
	a.clearWalletHistory()
	a.clearAddressBook()
	a.tokenDiscovery = nil
	a.clearNearTokenStorage(state.Locked)
	a.state = state
	a.networks = networks
	a.plan = nil
	a.planIsStaking = false
	a.planRevision++
	a.staking = nil
	a.stakingErrors = nil
	a.stakingRevision++
	a.quote = nil
	a.balances = map[string][]model.Balance{}
	a.balanceErrors = map[string]bool{}
	a.balanceQueue = nil
	if state.Locked {
		a.clearMarketPrices()
		a.stakingPending = nil
		a.tabs = nil
		a.exchange = nil
		a.active = "group/0"
		return
	}
	for id, plan := range a.stakingPending {
		account, ok := a.account(id)
		if !ok || account.Address != plan.Account.Address || account.PublicKey != plan.Account.PublicKey || account.Network != plan.Account.Network || account.Profile != plan.Account.Profile {
			delete(a.stakingPending, id)
		}
	}
	for id, plan := range a.nearTokenPending {
		account, ok := a.account(id)
		if !ok || account.Address != plan.Account.Address || account.PublicKey != plan.Account.PublicKey || account.Network != plan.Account.Network || account.Profile != plan.Account.Profile {
			delete(a.nearTokenPending, id)
		}
	}
	for _, account := range state.Accounts {
		if !account.Hidden {
			a.balanceQueue = append(a.balanceQueue, account.ID)
		}
	}
	a.ensureExchangeSelection()
	if state.RecoveryConfirmed {
		a.queuePendingPayments("")
	}
	a.refreshMarketPrices()
	a.refreshActiveTONState()
	if strings.HasPrefix(a.active, "wallet/") {
		a.queueWalletHistory(strings.TrimPrefix(a.active, "wallet/"), "initial")
	}
}
func (a *App) refresh() {
	a.work("Reading local wallet…", func(g uint64) (func(), error) {
		state, err := readAccounts(a.core, g)
		if err != nil {
			return nil, err
		}
		var networks []model.Network
		if !state.Locked {
			err = a.callAt(g, "networks", struct{}{}, &networks)
		}
		return func() { a.applySnapshot(state, networks) }, err
	})
}
func (a *App) mutation(method string, body any) {
	title := "Waiting for wallet confirmation…"
	switch method {
	case "discoverAccounts", "discoverWalletAccounts":
		title = "Recover deterministic accounts"
	case "addNextAccount", "addWalletAccount":
		title = "Add deterministic account"
	case "importWallet":
		title = "Import wallet by seed phrase"
	case "renameWallet":
		title = "Rename wallet"
	case "renameGroup":
		title = "Rename account group"
	case "deleteWallet":
		title = "Delete wallet from visible account"
	case "deleteGroup":
		title = "Delete account group from visible list"
	}
	if method == "unlock" {
		title = "Unlocking wallet…"
	} else if method == "importToken" {
		// The first step reads contract metadata; it is not a signing prompt.
		// The signer still requests exact policy consent/password when ready.
		title = "Checking token contract…"
	}
	var feedback func(error)
	var receiveBefore, receiveAfter *model.Account
	var receiveSyncFailed bool
	if method == "receive" || method == "saveQR" {
		if request, ok := body.(map[string]string); ok {
			if account, owned := a.account(request["accountId"]); owned && account.Family == "decred" {
				receiveBefore = &account
				feedback = func(error) {
					if !receiveSyncFailed && receiveAfter != nil {
						for index, current := range a.state.Accounts {
							if sameDecredReceiveAccount(current, *receiveBefore) {
								a.state.Accounts[index] = *receiveAfter
								return
							}
						}
					}
					// Receive commits its Decred index before opening the dialog,
					// including when the user subsequently cancels it. Never leave
					// the old displayed address enabled after an uncertain refresh.
					a.lock()
					a.errorText("Refresh receive address", "The current receive address could not be refreshed. The wallet is locked; unlock it before copying or receiving.")
				}
			}
		}
	}
	if method == "copyReceive" {
		feedback = func(err error) {
			if err == nil {
				a.notice("Address copied.")
			}
		}
	}
	a.workWithFeedback(title, func(g uint64) (func(), error) {
		var raw json.RawMessage
		err := a.callAt(g, method, body, &raw)
		clear(raw)
		if receiveBefore != nil {
			updated, syncErr := refreshedDecredReceiveAccount(a.core, g, a.environment, *receiveBefore)
			if syncErr != nil {
				receiveSyncFailed = true
				return nil, syncErr
			}
			receiveAfter = &updated
		}
		if err != nil {
			return nil, err
		}
		switch method {
		case "receive", "copyReceive", "saveQR", "backupPhrase", "backupImportedPhrase":
			// These authenticated presentation actions leave wallet state intact.
			// In particular, copying an address must not discard a prepared plan.
			return nil, nil
		}
		state, err := readAccounts(a.core, g)
		if err != nil {
			return nil, err
		}
		var networks []model.Network
		if !state.Locked {
			err = a.callAt(g, "networks", struct{}{}, &networks)
		}
		return func() {
			if (method == "deleteWallet" || method == "deleteGroup") && strings.HasPrefix(a.active, "wallet/") {
				id := strings.TrimPrefix(a.active, "wallet/")
				for _, account := range state.Accounts {
					if account.ID == id && account.Hidden {
						a.active = "group/" + strconv.FormatUint(uint64(account.GroupIndex()), 10)
						break
					}
				}
			}
			if method == "importToken" || method == "importNearToken" {
				a.clearMarketPrices()
			}
			a.applySnapshot(state, networks)
			if method == "importToken" {
				a.discoverVisibleBaseTokens()
			}
			if method == "addNextAccount" || method == "addWalletAccount" || method == "importWallet" {
				root := uint32(0)
				if method == "addWalletAccount" {
					if request, ok := body.(map[string]uint32); ok {
						root = request["rootId"]
					}
				}
				if method == "importWallet" {
					for _, account := range a.state.Accounts {
						if account.ImportedGroup > root {
							root = account.ImportedGroup
						}
					}
				}
				latest := uint32(0)
				if method != "importWallet" {
					for _, account := range a.state.Accounts {
						if account.ImportedGroup == root && account.Index > latest {
							latest = account.Index
						}
					}
				}
				a.selectAccountGroup(model.AccountGroupIndex(root, latest))
			}
			if method == "deleteWallet" || method == "deleteGroup" {
				remaining := a.tabs[:0]
				for _, id := range a.tabs {
					account, ok := a.account(id)
					if ok && !account.Hidden {
						remaining = append(remaining, id)
					} else {
						delete(a.sendForms, id)
					}
				}
				a.tabs = remaining
				a.active = a.view().Active
			}
		}, err
	}, feedback)
}

// Only the receive descriptor of the selected owned Decred account may change.
// Advancing once and reading the unchanged descriptor are both valid: a dialog
// may be cancelled before or after its durable receive-index update.
func refreshedDecredReceiveAccount(core backend, generation uint64, environment string, before model.Account) (model.Account, error) {
	state, err := readAccounts(core, generation)
	if err != nil || state.Locked || !state.RecoveryConfirmed || state.Environment != environment {
		return model.Account{}, errors.New("current receive address unavailable")
	}
	var parameters decred.Parameters
	if strictjson.Decode(before.Parameters, &parameters) != nil {
		return model.Account{}, errors.New("invalid receive descriptor")
	}
	if address, err := decred.AddressAt(before, 0, parameters.ReceiveIndex); err != nil || address != before.Address {
		return model.Account{}, errors.New("invalid receive descriptor")
	}
	for _, account := range state.Accounts {
		if account.ID == before.ID {
			if sameDecredReceiveAccount(account, before) {
				return account, nil
			}
			if next, err := decred.AdvanceReceive(before); err == nil && sameDecredReceiveAccount(account, next) {
				return account, nil
			}
			break
		}
	}
	return model.Account{}, errors.New("receive descriptor changed unexpectedly")
}

func sameDecredReceiveAccount(left, right model.Account) bool {
	var leftParameters, rightParameters decred.Parameters
	return left.Family == "decred" && right.Family == "decred" &&
		left.ID == right.ID && left.Network == right.Network && left.Profile == right.Profile && left.Index == right.Index && left.ImportedGroup == right.ImportedGroup &&
		left.Address == right.Address && left.PublicKey == right.PublicKey && left.Hidden == right.Hidden &&
		strictjson.Decode(left.Parameters, &leftParameters) == nil && strictjson.Decode(right.Parameters, &rightParameters) == nil && leftParameters == rightParameters
}
func (a *App) pollStatus() {
	a.background = true
	epoch := a.epoch
	g := a.core.Generation()
	go func() {
		var state snapshot
		err := a.callAt(g, "status", struct{}{}, &state)
		a.ui.Dispatch(func() {
			if epoch != a.epoch || a.closed {
				return
			}
			if a.core.Generation() != g {
				a.lock()
				return
			}
			a.background = false
			if err != nil {
				return
			}
			if state.Locked && !a.state.Locked {
				a.lock()
			} else if state.Locked {
				a.state = state
				a.render()
			}
		})
	}()
}
func (a *App) nextLegacyBalance() {
	id := a.balanceQueue[0]
	a.balanceQueue = a.balanceQueue[1:]
	a.background = true
	epoch := a.epoch
	g := a.core.Generation()
	go func() {
		var values []model.Balance
		err := a.callAt(g, "balances", map[string]string{"accountId": id}, &values)
		a.ui.Dispatch(func() {
			if epoch != a.epoch || a.closed {
				return
			}
			if a.core.Generation() != g {
				a.lock()
				return
			}
			a.background = false
			if err != nil {
				a.balanceErrors[id] = true
				delete(a.balances, id)
			} else {
				delete(a.balanceErrors, id)
				a.balances[id] = values
			}
			if account, owned := a.account(id); owned {
				a.queueStakingPortfolio(account)
			}
			a.render()
		})
	}()
}
func (a *App) account(id string) (model.Account, bool) {
	for _, v := range a.state.Accounts {
		if v.ID == id && !chains.IsRetiredNetwork(v.Network) {
			return v, true
		}
	}
	return model.Account{}, false
}
func (a *App) network(id string) model.Network {
	for _, v := range a.networks {
		if v.ID == id {
			return v
		}
	}
	return model.Network{ID: id, Name: id}
}
func (a *App) asset(account model.Account) model.Asset {
	n := a.network(account.Network)
	selected := a.fields["asset/"+account.ID]
	for _, asset := range n.Assets {
		if asset.ID == selected {
			return asset
		}
	}
	if len(n.Assets) > 0 {
		return n.Assets[0]
	}
	return model.Asset{Symbol: "?"}
}
func (a *App) balance(account model.Account, asset model.Asset) (string, string) {
	matches := 0
	var observed model.Balance
	for _, b := range a.balances[account.ID] {
		if b.Asset == asset.ID {
			matches++
			observed = b
		}
	}
	if matches == 1 && !a.balanceErrors[account.ID] && completeObservation(observed) {
		value, err := amount.Format(observed.Atomic, asset.Decimals)
		if err == nil {
			return trimDecimal(value), "Provider observed · " + observed.State + " · " + observed.At
		}
	}
	if account.Family == "decred" && a.network(account.Network).RPC == "" {
		return "Connection required", "Configure authenticated TLS dcrd RPC before reading a verified balance."
	}
	return "Unknown", "Balance unavailable; no balance has been verified."
}

func completeObservation(b model.Balance) bool {
	if b.State == "" || b.At == "" || b.Atomic == "" || len(b.Atomic) > 256 || len(b.Atomic) > 1 && b.Atomic[0] == '0' {
		return false
	}
	for _, digit := range b.Atomic {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	state := strings.ToLower(b.State)
	for _, invalid := range []string{"unknown", "unavailable", "synchroniz", "stale", "pending", "error", "failed", "incomplete"} {
		if strings.Contains(state, invalid) {
			return false
		}
	}
	return true
}
func (a *App) event(e webui.Event) {
	if a.closed {
		return
	}
	if e.ID == "ackError" {
		if len(a.errorQueue) > 0 && a.errorQueue[0].ID == e.Value {
			a.errorQueue = a.errorQueue[1:]
			a.render()
		}
		return
	}
	if e.ID == "activity" {
		a.lastActivity = time.Now()
		pulse := !a.busy && !a.background && !a.state.Locked
		generation := a.core.Generation()
		go func() {
			_ = a.core.SendActivity()
			if pulse {
				_ = a.core.CallAt(generation, "activity", struct{}{}, nil)
			}
		}()
		return
	}
	a.lastActivity = time.Now()
	if e.ID == "close" {
		a.close()
		return
	}
	if e.ID == "lock" {
		a.lock()
		return
	}
	if e.ID == "tab" {
		a.stopIntentsReads()
		a.stopFreeObservationReads()
		a.invalidatePaymentQuote()
		if e.Value == "settings" && strings.HasPrefix(a.active, "wallet/") {
			if account, ok := a.account(strings.TrimPrefix(a.active, "wallet/")); ok {
				a.fields["rpcNetwork"] = account.Network
			}
		}
		a.active = e.Value
		if strings.HasPrefix(e.Value, "wallet/") {
			id := strings.TrimPrefix(e.Value, "wallet/")
			a.queuePendingPayments(id)
			a.queueWalletHistory(id, "initial")
		}
		a.render()
		if strings.HasPrefix(e.Value, "wallet/") {
			a.discoverVisibleBaseTokens()
		}
		if e.Value == "exchange" && !a.state.Locked {
			a.exchangeAction("exchangeSettings", map[string]string{})
		}
		if e.Value == "addressbook" && !a.state.Locked {
			a.openAddressBook("", false)
		}
		return
	}
	if e.ID == "closeTab" {
		a.invalidatePaymentQuote()
		if strings.HasPrefix(e.Value, "wallet/") {
			id := strings.TrimPrefix(e.Value, "wallet/")
			for i, v := range a.tabs {
				if v == id {
					a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
					break
				}
			}
			if a.active == e.Value {
				if account, ok := a.account(id); ok {
					a.active = "group/" + strconv.FormatUint(uint64(account.GroupIndex()), 10)
					a.fields["group"] = strconv.FormatUint(uint64(account.GroupIndex()), 10)
				}
			}
			a.render()
		}
		return
	}
	if strings.HasPrefix(e.ID, "field/") {
		key := strings.TrimPrefix(e.ID, "field/")
		if a.intentsField(key, e.Value) {
			return
		}
		if strings.HasPrefix(key, "stakingPoolPreset/") {
			account, ok := a.account(strings.TrimPrefix(key, "stakingPoolPreset/"))
			if !ok || account.Family != "near" || account.Network != "near-mainnet" || e.Value != "" && e.Value != astroStakersMainnet && e.Value != atomicNodesMainnet {
				return
			}
			key = "stakingPool/" + account.ID
		}
		if key == "exchangeProvider" {
			a.selectExchangeProvider(e.Value)
			return
		}
		if a.bybitAutomaticSwapField(key, e.Value) {
			return
		}
		if key == "appearanceTheme" || key == "appearanceFontSize" {
			a.changeAppearance(key, e.Value)
			return
		}
		if key == "bookAccount" {
			if !a.busy && e.Value != a.fields[key] {
				if _, ok := a.account(e.Value); ok {
					a.selectBookAccount(e.Value)
					a.loadAddressBook()
				}
			}
			return
		}
		for _, prefix := range []string{"stakingPool/", "stakingAmount/"} {
			if strings.HasPrefix(key, prefix) {
				if _, pending := a.pendingStaking(strings.TrimPrefix(key, prefix)); pending {
					a.errorText("Edit NEAR staking operation", "Cancel the original prepared staking operation before changing its contract or amount.")
					a.render()
					return
				}
			}
		}
		if len(e.Value) <= 4096 {
			a.fields[key] = e.Value
		}
		if a.wizardField(key) {
			return
		}
		if strings.HasPrefix(key, "recipient/") || strings.HasPrefix(key, "amount/") || strings.HasPrefix(key, "memo/") {
			a.plan = nil
			a.planRevision++
			a.invalidatePaymentQuote()
			a.render()
		}
		if strings.HasPrefix(key, "stakingPool/") || strings.HasPrefix(key, "stakingAmount/") {
			a.stakingRevision++
			if a.planIsStaking {
				a.plan = nil
				a.planIsStaking = false
				a.planRevision++
			}
			if strings.HasPrefix(key, "stakingPool/") {
				id := strings.TrimPrefix(key, "stakingPool/")
				delete(a.staking, id)
				delete(a.stakingErrors, id)
			}
			a.render()
		}
		if key == "group" {
			a.active = "group/" + e.Value
			a.render()
		}
		if key == "showHidden" {
			a.render()
		}
		if key == "exchangeAccount" {
			a.exchangeRevision++
			a.fields["exchangeAsset"] = ""
			a.quote = nil
			if a.wizard != nil {
				a.wizard.preview = nil
			}
			a.ensureExchangeSelection()
			a.render()
		}
		if key == "exchangeAmount" {
			a.render()
		}
		if key == "exchangeAsset" || key == "side" || key == "slippage" {
			a.exchangeRevision++
			a.quote = nil
			if key == "exchangeAsset" && a.wizard != nil {
				a.wizard.preview = nil
			}
			a.render()
		}
		return
	}
	if a.bybitScreenAction(e.ID) || a.freeNavigateStep(e.ID) {
		return
	}
	if a.busy {
		return
	}
	if a.swapPendingAction(e.ID, e.Value) {
		return
	}
	if a.intentsAction(e.ID, e.Value) {
		return
	}
	if a.bybitAutomaticSwapAction(e.ID) {
		return
	}
	if a.wizardAction(e.ID) {
		return
	}
	switch e.ID {
	case "saveBookAddress":
		a.saveBookAddress()
	case "refreshAddressBook":
		a.loadAddressBook()
	case "cancelBookEdit":
		a.clearBookDraft()
		a.render()
	case "refresh":
		a.refresh()
	case "create12", "create24", "restore":
		method, words := "create", 12
		if e.ID == "create24" {
			words = 24
		}
		if e.ID == "restore" {
			method = "import"
		}
		a.mutation(method, map[string]int{"words": words})
	case "unlock", "confirmRecovery", "backupPhrase", "password":
		a.mutation(e.ID, struct{}{})
	case "addTonAccount":
		index, err := strconv.ParseUint(a.fields["tonIndex"], 10, 32)
		if err != nil {
			a.errorText("Recover TON profile", "Enter a valid TON account index.")
			a.render()
			return
		}
		profile := a.fields["tonProfile"]
		if profile == "" {
			profile = ton.ProfileSubwallet42
		}
		a.recoverTONProfile(uint32(index), profile)
	case "addNextAccount", "importWallet":
		a.mutation(e.ID, struct{}{})
	case "addAccount":
		index, err := strconv.ParseUint(a.fields["index"], 10, 32)
		if err != nil {
			a.errorText("Add deterministic account", "Enter a valid account index.")
			a.render()
			return
		}
		a.mutation("addAccount", map[string]uint32{"index": uint32(index)})
	case "discoverAccounts":
		start, end, valid := recoveryRange(a.fields["from"], a.fields["count"])
		if !valid {
			a.reportError("Recover deterministic accounts", ipc.NewRequestError("ACCOUNT_RECOVERY_INVALID_RANGE"))
			return
		}
		a.mutation("discoverAccounts", map[string]uint32{"start": start, "end": end})
	case "showHidden":
		a.fields["showHidden"] = e.Value
		a.render()
	case "configureRPC":
		a.configureSelectedRPC()
	case "settingsWallet", "settingsExchange", "settingsAppearance", "settingsNetworks":
		a.fields["settings"] = strings.TrimPrefix(e.ID, "settings")
		if e.ID == "settingsExchange" {
			a.exchangeAction("exchangeSettings", struct{}{})
		} else {
			a.render()
		}
	case "exchangeStatus":
		a.exchangeAction("exchangeStatus", struct{}{})
	case "exchangeConnect":
		a.exchangeAction("exchangeConnect", map[string]string{"provider": a.selectedExchangeProvider().ID, "endpoint": a.exchangeEndpoint()})
	case "exchangeDisconnect":
		a.exchangeAction("exchangeDisconnect", struct{}{})
	case "exchangeQuote", "exchangeDeposit", "exchangeWithdraw", "exchangeSwap":
		// Bybit economic/read controls belong to the five explicit pages.
		// Ignore stale legacy events rather than reverting their funding policy.
		if a.selectedExchangeProvider().ID == "bybit" {
			return
		}
		body := map[string]string{"provider": a.selectedExchangeProvider().ID, "accountId": a.fields["exchangeAccount"], "assetId": a.fields["exchangeAsset"]}
		if e.ID == "exchangeQuote" || e.ID == "exchangeSwap" {
			side, quote, ok := spotDirection(a.fields["side"])
			if !ok {
				return
			}
			body["side"], body["quoteCoin"] = side, quote
		}
		if e.ID != "exchangeQuote" {
			body["amount"] = a.fields["exchangeAmount"]
		}
		if e.ID == "exchangeSwap" {
			body["slippage"] = a.fields["slippage"]
		}
		a.exchangeAction(e.ID, body)
	default:
		a.walletEvent(e.ID)
	}
}
func (a *App) walletEvent(action string) {
	parts := strings.SplitN(action, "/", 2)
	if len(parts) != 2 {
		return
	}
	kind, id := parts[0], parts[1]
	if a.walletRootEvent(kind, id) {
		return
	}
	if kind == "backupImportedPhrase" || kind == "recoverImportedTON" {
		index, err := strconv.ParseUint(id, 10, 32)
		if err != nil || strconv.FormatUint(index, 10) != id || index < uint64(importedGroupBase) || a.state.Locked || !a.state.RecoveryConfirmed {
			return
		}
		for _, account := range a.state.Accounts {
			if kind == "backupImportedPhrase" && account.ImportedGroup == uint32(index) || kind == "recoverImportedTON" && account.GroupIndex() == uint32(index) {
				if kind == "recoverImportedTON" {
					a.recoverTONProfile(uint32(index), ton.Profile)
				} else {
					a.mutation("backupImportedPhrase", map[string]uint32{"index": uint32(index)})
				}
				return
			}
		}
		return
	}
	if a.addressBookEvent(kind, id) {
		return
	}
	if a.tokenEvent(kind, id) {
		return
	}
	if a.nearTokenEvent(kind, id) {
		return
	}
	if a.tonEvent(kind, id) {
		return
	}
	if a.stakingEvent(kind, id) {
		return
	}
	if a.accountPresentationEvent(kind, id) {
		return
	}
	if kind == "open" {
		a.invalidatePaymentQuote()
		if _, ok := a.account(id); !ok {
			return
		}
		found := false
		for _, v := range a.tabs {
			found = found || v == id
		}
		if !found {
			if len(a.tabs) >= 64 {
				a.errorText("Open wallet tab", "Close a wallet tab before opening another.")
				a.render()
				return
			}
			a.tabs = append(a.tabs, id)
		}
		a.active = "wallet/" + id
		a.queuePendingPayments(id)
		if account, ok := a.account(id); ok && account.Family == "ton" {
			a.readTONState(account)
		}
		a.queueWalletHistory(id, "initial")
		a.render()
		return
	}
	if kind == "prevGroupPage" || kind == "nextGroupPage" {

		for _, account := range a.state.Accounts {
			if strconv.FormatUint(uint64(account.GroupIndex()), 10) == id {
				a.active = "group/" + id
				a.fields["group"] = id
				a.invalidatePaymentQuote()
				a.render()
				return
			}
		}
		return
	}
	if kind == "nextRows" || kind == "prevRows" {
		offset, _ := strconv.Atoi(a.fields[id])
		if kind == "nextRows" {
			offset += 100
		} else {
			offset = max(0, offset-100)
		}
		a.fields[id] = strconv.Itoa(offset)
		a.render()
		return
	}
	if removedHistoryAction(kind) {
		return
	}
	if a.pendingPaymentEvent(kind, id) {
		return
	}
	if kind == "asset" {
		a.selectWalletAsset(id)
		return
	}
	if kind == "cancelPrepared" {
		a.cancelPreparedAction(id)
		return
	}
	if kind == "exchangeReconcile" {
		a.exchangeAction(kind, map[string]string{"provider": a.selectedExchangeProvider().ID, "id": id})
		return
	}
	account, ok := a.account(id)
	if !ok {
		return
	}
	switch kind {
	case "sendForm":
		a.sendForms[id] = !a.sendForms[id]
		a.invalidatePaymentQuote()
		a.render()
	case "receive", "copyReceive", "saveQR":
		a.mutation(kind, map[string]string{"accountId": id})
	case "hideAccount":
		a.mutation(kind, map[string]any{"accountId": id, "hidden": !account.Hidden})
	case "configure":
		a.mutation(kind, map[string]string{"network": account.Network})
	case "associate":
		a.mutation(kind, map[string]string{"accountId": id, "address": a.fields["associate/"+id]})
	case "chainHistory", "chainMore":
		a.loadChain(id, kind == "chainMore")
	case "walletHistory", "walletHistoryMore", "walletHistoryLocalMore":
		request := map[string]string{"walletHistory": "refresh", "walletHistoryMore": "chainMore", "walletHistoryLocalMore": "localMore"}[kind]
		a.queueWalletHistory(id, request)
		a.render()
	case "walletHistoryPreviousRows", "walletHistoryNextRows":
		key := "historyRows/" + id
		offset, _ := strconv.Atoi(a.fields[key])
		if kind == "walletHistoryNextRows" {
			offset += 128
		} else {
			offset = max(0, offset-128)
		}
		a.fields[key] = strconv.Itoa(offset)
		a.render()
	case "discovery":
		birthday, e1 := strconv.ParseUint(a.fields["birthday"], 10, 32)
		gap, e2 := strconv.ParseUint(a.fields["gap"], 10, 32)
		limit, e3 := strconv.ParseUint(a.fields["limit"], 10, 32)
		budget, e4 := strconv.ParseUint(a.fields["blockBudget"], 10, 32)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
			a.errorText("Discover wallet activity", "Enter valid discovery limits.")
			a.render()
			return
		}
		a.mutation(kind, map[string]any{"accountId": id, "birthday": birthday, "gap": gap, "limit": limit, "blockBudget": budget})
	case "prepare":
		a.preparePayment(account)
	case "max":
		a.maximumPayment(account)
	case "send":
		if a.plan != nil && !a.planIsStaking && a.plan.Account.ID == id {
			a.paymentAction("send", a.plan.ID)
		}
	}
}
func (a *App) paymentAction(method, id string) {
	owner := strings.TrimPrefix(a.active, "wallet/")
	for accountID, pending := range a.stakingPending {
		if pending.ID == id {
			owner = accountID
			break
		}
	}
	for accountID, pending := range a.tonPending {
		if pending.ID == id {
			owner = accountID
			break
		}
	}
	for accountID, pending := range a.nearTokenPending {
		if pending.ID == id {
			owner = accountID
			break
		}
	}
	for _, history := range a.walletHistory {
		for _, operation := range history.Local.Operations {
			if operation.Plan.ID == id {
				owner = operation.Plan.Account.ID
				break
			}
		}
	}
	title := "Waiting for exact payment review…"
	switch method {
	case "retry":
		title = "Broadcasting original signed operation…"
	case "reconcile":
		title = "Checking original operation status…"
	case "cancelPrepared":
		title = "Cancelling unsigned prepared operation…"
	}
	a.workWithFeedback(title, func(g uint64) (func(), error) {
		var result json.RawMessage
		err := a.callAt(g, method, map[string]string{"id": id}, &result)
		if err == nil {
			var receipt model.Receipt
			if json.Unmarshal(result, &receipt) == nil && (receipt.State == "FAILED" || receipt.State == "REJECTED") {
				err = ipc.NewRequestError("TRANSACTION_FAILED")
			}
		}
		value := publicText(result)
		return func() {
			a.result = value
			a.resultOwner = owner
			a.plan = nil
			a.planIsStaking = false
			for accountID, pending := range a.stakingPending {
				if pending.ID == id {
					delete(a.stakingPending, accountID)
				}
			}
			for accountID, pending := range a.nearTokenPending {
				if pending.ID == id {
					delete(a.nearTokenPending, accountID)
				}
			}
			a.clearNearTokenStorage(false)
			for accountID, pending := range a.tonPending {
				if pending.ID == id {
					delete(a.tonPending, accountID)
				}
			}
			delete(a.tonStates, owner)
			a.refreshActiveTONState()
			delete(a.staking, owner)
			delete(a.stakingErrors, owner)
			a.stakingRevision++
			if account, ok := a.account(strings.TrimPrefix(a.active, "wallet/")); ok {
				a.balanceQueue = append(a.balanceQueue, account.ID)
			}
		}, err
	}, func(error) {
		a.refreshWalletLocalHistory(owner)
		a.queuePendingPayments(owner)
	})
}
func publicText(raw json.RawMessage) string {
	if len(raw) > 131072 {
		return "Result exceeds the display limit; inspect this wallet’s transaction history."
	}
	var receipt model.Receipt
	if json.Unmarshal(raw, &receipt) != nil {
		return "Result unavailable."
	}
	switch receipt.State {
	case "SUBMITTED":
		return "Status: SUBMITTED. The original operation was submitted; chain confirmation is still pending."
	case "SUBMITTING":
		return "Status: SUBMITTING. Submission is in progress; its outcome is not yet verified."
	case "PENDING", "ACCEPTED":
		return "Status: " + receipt.State + ". Waiting for confirmation of the original operation."
	case "CONFIRMED", "FINAL", "FINALIZED":
		return "Status: " + receipt.State + ". The original operation was verified on-chain."
	case "INCLUDED":
		return "Status: INCLUDED. The original operation is on-chain; final confirmation may still be pending."
	case "UNKNOWN":
		return "Status: UNKNOWN. The outcome is not yet verified. Check the original operation in transaction history before retrying."
	case "FAILED", "REJECTED":
		return "Status: " + receipt.State + ". The original operation failed. Review its details in transaction history."
	case "CANCELLED":
		return "Status: CANCELLED. The unsigned operation was cancelled."
	case "":
		return "Operation updated. Review transaction history for its current state."
	default:
		return "Operation status is unavailable. Refresh transaction history to check the original operation."
	}
}

func trimDecimal(value string) string {
	if strings.Contains(value, ".") {
		value = strings.TrimRight(strings.TrimRight(value, "0"), ".")
	}
	if value == "" {
		return "0"
	}
	return value
}
func (a *App) loadChain(id string, more bool) {
	if more && a.chainOwner != id {
		a.errorText("Load transaction history", "Refresh this wallet's history before requesting its next page.")
		a.render()
		return
	}
	previous := append([]model.Receipt(nil), a.chain.Entries...)
	cursor := ""
	if more {
		cursor = a.chain.NextCursor
	}
	a.work("Reading provider-observed chain history…", func(g uint64) (func(), error) {
		var page model.HistoryPage
		err := a.callAt(g, "chainHistory", map[string]string{"accountId": id, "cursor": cursor}, &page)
		if err != nil {
			return nil, err
		}
		if more && len(previous)+len(page.Entries) > 2048 {
			return nil, errors.New("history display budget")
		}
		return func() {
			if more {
				page.Entries = append(previous, page.Entries...)
			}
			a.chain = page
			a.chainOwner = id
		}, nil
	})
}
func (a *App) ensureExchangeSelection() {
	if _, ok := a.account(a.fields["exchangeAccount"]); !ok {
		for _, account := range a.state.Accounts {
			if !account.Hidden {
				a.fields["exchangeAccount"] = account.ID
				break
			}
		}
	}
	if account, ok := a.account(a.fields["exchangeAccount"]); ok {
		n := a.network(account.Network)
		provider := a.selectedExchangeProvider().ID
		for _, asset := range n.Assets {
			if asset.ID == a.fields["exchangeAsset"] && exchangeAssetAllowed(account, asset) && exchange.SupportsWalletAsset(provider, asset.ID) {
				return
			}
		}
		a.fields["exchangeAsset"] = ""
		for _, asset := range n.Assets {
			if exchangeAssetAllowed(account, asset) && exchange.SupportsWalletAsset(provider, asset.ID) {
				a.fields["exchangeAsset"] = asset.ID
				break
			}
		}
	}
}
func (a *App) exchangeAction(method string, body any) {
	if method == "exchangeSwap" || method == "exchangeDeposit" || method == "exchangeWithdraw" {
		request, ok := body.(map[string]string)
		if !ok {
			a.errorText("Prepare exchange operation", "The exchange request no longer matches the selected inputs.")
			a.render()
			return
		}
		if !a.validateExchangeAmountAction(method, request) {
			return
		}
	}
	revision := a.exchangeRevision
	selected := a.selectedExchangeProvider().ID
	if request, ok := body.(map[string]string); ok && method == "exchangeSelect" {
		selected = request["provider"]
	}
	title := "Reading " + a.selectedExchangeProvider().Name + "…"
	switch method {
	case "exchangeSettings":
		title = "Loading exchange settings…"
	case "exchangeDeposit":
		title = "Preparing deposit to " + a.selectedExchangeProvider().Name
	case "exchangeQuote":
		title = "Reading " + a.selectedExchangeProvider().Name + " market and network"
	case "exchangeWithdraw":
		title = "Preparing withdrawal from " + a.selectedExchangeProvider().Name
	case "exchangeSwap":
		title = "Preparing " + a.selectedExchangeProvider().Name + " spot trade"
	}
	if method == "exchangeSelect" {
		title = "Selecting exchange…"
	}
	depositAccount := ""
	if request, ok := body.(map[string]string); ok && method == "exchangeDeposit" {
		depositAccount = request["accountId"]
	}
	var savedSettings json.RawMessage
	a.workWithFeedback(title, func(g uint64) (func(), error) {
		var result json.RawMessage
		err := a.callAt(g, method, body, &result)
		if err != nil {
			// Connect commits the encrypted credentials before checking the
			// service. A rejected verification must still show those saved
			// settings, including when there was no previous UI snapshot.
			if method == "exchangeConnect" && strings.HasPrefix(ipc.ClassifyErrorCode(err), "EXCHANGE_READ_") {
				var local json.RawMessage
				if a.callAt(g, "exchangeSettings", struct{}{}, &local) == nil {
					var status struct {
						Provider              string `json:"provider"`
						Configured, Connected bool
					}
					if json.Unmarshal(local, &status) == nil && status.Provider == selected && status.Configured && !status.Connected {
						savedSettings = local
					}
				}
			}
			return nil, err
		}
		if method == "exchangeSelect" || method == "exchangeStatus" || method == "exchangeSettings" || method == "exchangeConnect" || method == "exchangeDisconnect" {
			var status struct {
				Provider string `json:"provider"`
			}
			if json.Unmarshal(result, &status) != nil {
				return nil, errors.New("invalid exchange status")
			}
			if status.Provider == "" {
				status.Provider = "bybit"
			}
			if _, valid := exchange.ProviderByID(status.Provider); !valid || method != "exchangeStatus" && method != "exchangeSettings" && status.Provider != selected {
				return nil, errors.New("exchange selection mismatch")
			}
			selected = status.Provider
		}
		return func() {
			switch method {
			case "exchangeStatus", "exchangeSettings", "exchangeConnect", "exchangeDisconnect", "exchangeSelect":
				a.fields["exchangeProvider"] = selected
				a.exchange = append(a.exchange[:0], result...)
				if method == "exchangeConnect" || method == "exchangeDisconnect" {
					a.wizard = nil
				}
				a.adoptExchangeWizard(result)
				a.quote = nil
				if method == "exchangeSelect" {
					a.result = ""
					a.resultOwner = ""
				}
			case "exchangeQuote":
				if a.exchangeRevision == revision {
					a.quote = append(a.quote[:0], result...)
				}
			default:
				a.result = exchangeResultSummary(result)
				a.resultOwner = "exchange"
				a.quote = nil
			}
		}, nil
	}, func(err error) {
		if err != nil && method == "exchangeConnect" && strings.HasPrefix(ipc.ClassifyErrorCode(err), "EXCHANGE_READ_") && a.exchangeRevision == revision && a.selectedExchangeProvider().ID == selected {
			if savedSettings != nil {
				a.exchange = savedSettings
			}
			a.revokeExchangeVerification(selected, err)
			a.wizard, a.quote = nil, nil
		}
		if err != nil && (method == "exchangeStatus" || method == "exchangeSettings") && a.exchangeRevision == revision && a.selectedExchangeProvider().ID == selected {
			if method == "exchangeStatus" {
				a.revokeExchangeVerification(selected, err)
			} else {
				a.exchange = nil
			}
			a.quote = nil
		}
		if depositAccount != "" {
			a.refreshWalletLocalHistory(depositAccount)
		}
	})
}
func node(kind, id, text, value string) webui.Node {
	return webui.Node{Kind: kind, ID: id, Text: text, Value: value}
}
func label(text string) webui.Node   { return node("label", "", text, "") }
func heading(text string) webui.Node { return node("heading", "", text, "") }
func row(children ...webui.Node) webui.Node {
	return webui.Node{Kind: "row", Children: children}
}
func (a *App) button(id, text string, disabled bool) webui.Node {
	n := node("button", id, text, "")
	n.Disabled = disabled || a.busy
	return n
}

// The trusted UI copies this already displayed public value directly through
// the native clipboard runtime. It does not need wallet work or its busy gate.
func (a *App) addressCopyButton(account model.Account, text string) webui.Node {
	n := node("button", "copyReceive/"+account.ID, text, account.Address)
	n.Disabled = a.state.Locked || !a.state.RecoveryConfirmed || account.Address == ""
	return n
}
func (a *App) addressQRButton(account model.Account) webui.Node {
	return a.button("receive/"+account.ID, "Show address QR", a.state.Locked || !a.state.RecoveryConfirmed || account.Address == "")
}
func (a *App) entry(key, title string) webui.Node {
	n := node("entry", "field/"+key, title, a.fields[key])
	n.Disabled = a.busy
	return n
}
func (a *App) combo(key, title string, options []webui.Option) webui.Node {
	n := node("combo", "field/"+key, title, a.fields[key])
	n.Options = options
	n.Disabled = a.busy
	return n
}
func (a *App) check(key, title string) webui.Node {
	n := node("check", "field/"+key, title, a.fields[key])
	n.Disabled = a.busy
	return n
}

const importedGroupBase uint32 = model.ImportedGroupStart

func groupName(index uint32) string {
	_, accountIndex, ok := model.ParseAccountGroup(index)
	if !ok {
		accountIndex = index
	}
	return fmt.Sprintf("Account %d", accountIndex)
}
func (a *App) render() {
	if a.closed {
		return
	}
	v := a.view()
	a.ui.Render(v)
}
func (a *App) view() webui.View {
	view := webui.View{Title: "CryptoWallet · " + buildinfo.Version + " · " + a.environment, Status: a.status, StatusRevision: a.statusRevision, Active: a.active, Appearance: a.appearance.Normalized()}
	if a.statusIsError {
		view.Status = ""
	}
	if len(a.errorQueue) > 0 {
		copy := a.errorQueue[0]
		view.ErrorNotice = &copy
	}
	if a.state.Locked {
		title := "Unlock local wallet"
		nodes := []webui.Node{heading(title)}
		switch a.state.VaultState {
		case "missing":
			nodes = []webui.Node{heading("Create your app password"), label("Choose your app password in the private wallet dialog. Go generates one recovery phrase for all supported wallets. Record the words offline, then confirm them. Restore an existing phrase instead to recover the same wallets."), row(a.button("create12", "Create wallet · 12 words", false), a.button("create24", "Create wallet · 24 words", false), a.button("restore", "Restore from recovery phrase", false))}
		case "present":
			nodes = append(nodes, label("Your encrypted wallet is on this device. Unlock through its private password dialog."), a.button("unlock", "Unlock", false))
		case "checking":
			nodes = append(nodes, label("Checking encrypted wallet state…"))
		default:
			nodes = append(nodes, label("Wallet storage is unavailable. Creation and restoration are blocked until its state can be read safely."))
		}
		view.AccountGroupID = "group/0"
		view.Pages = []webui.Page{{ID: "group/0", Title: "Wallet", Nodes: nodes}, {ID: "addressbook", Title: "Address book", Nodes: a.addressBookPage()}, {ID: "settings", Title: "Settings", Nodes: a.settingsPage()}}
		if view.Active != "settings" && view.Active != "addressbook" {
			view.Active = "group/0"
		}
		return view
	}
	a.appendRootPages(&view)
	for _, id := range a.tabs {
		if account, ok := a.account(id); ok && (!account.Hidden || a.fields["showHidden"] == "true") {
			view.Pages = append(view.Pages, a.walletPage(account))
		}
	}
	view.Pages = append(view.Pages, webui.Page{ID: "intents", Title: "Near intents", Nodes: a.intentsPage()}, webui.Page{ID: "exchange", Title: "Exchange", Nodes: a.exchangePage()}, webui.Page{ID: "addressbook", Title: "Address book", Nodes: a.addressBookPage()}, webui.Page{ID: "settings", Title: "Settings", Nodes: a.settingsPage()})
	found := false
	for _, page := range view.Pages {
		found = found || page.ID == view.Active
	}
	if !found && len(view.Pages) > 0 {
		view.Active = view.AccountGroupID
	}
	return view
}
func (a *App) groupPage(index uint32) webui.Page {
	root, _, valid := model.ParseAccountGroup(index)
	if !valid {
		root = 0
	}
	page := webui.Page{ID: "group/" + strconv.FormatUint(uint64(index), 10), Title: a.groupTitle(index), ParentID: rootPageID(root), Nodes: []webui.Node{a.button("refresh", "Refresh wallet state", false), a.button("lock", "Lock wallet", false)}}
	page.Nodes = append(page.Nodes, a.accountMenuNodes(index)...)
	if root != 0 {
		for _, account := range a.state.Accounts {
			if account.GroupIndex() == index && account.Family == "ton" {
				page.Nodes = append(page.Nodes, a.button("recoverImportedTON/"+strconv.FormatUint(uint64(index), 10), "Recover TON wallet ID 0", !a.state.RecoveryConfirmed))
				break
			}
		}
	}
	if !a.state.RecoveryConfirmed {
		page.Nodes = append(page.Nodes, label("Record and confirm the recovery phrase to enable receiving and spending."), a.button("confirmRecovery", "Record and confirm recovery phrase", false))
	}
	now := time.Now()
	valuation := a.portfolioValuation(index, now)
	value := node("label", "portfolioValuation", "", "")
	value.Value, value.Tooltip = valuation.State, valuation.Detail
	switch valuation.State {
	case "loading":
		value.Text = "Balance:"
	case "ready":
		value.Text = "Balance: " + valuation.USD + "$"
	case "partial":
		value.Text = "Balance: " + valuation.USD + "$ (partial)"
	case "testnet":
		value.Text = "Balance: unavailable (testnet)"
	default:
		value.Text = "Balance: unavailable"
	}
	page.Nodes = append(page.Nodes, value)
	page.Nodes = append(page.Nodes, row(heading("Network"), heading("Native balance"), heading("In USD"), heading("Receive address")))
	count := 0
	networks := map[string]bool{}
	for _, account := range a.state.Accounts {
		if account.GroupIndex() == index && (!account.Hidden || a.fields["showHidden"] == "true") {
			count++
			networks[account.Network] = true
		}
	}
	page.Nodes = append(page.Nodes, node("label", "networkCount", fmt.Sprintf("%d networks", len(networks)), ""))
	key := "rows/" + strconv.FormatUint(uint64(index), 10)
	offset, _ := strconv.Atoi(a.fields[key])
	if offset < 0 || offset >= count {
		offset = 0
	}
	cursor := 0
	for _, account := range a.state.Accounts {
		if account.GroupIndex() != index || account.Hidden && a.fields["showHidden"] != "true" {
			continue
		}
		cursor++
		if cursor <= offset || cursor > offset+100 {
			continue
		}
		network := a.network(account.Network)
		native := model.Asset{Symbol: "?"}
		if len(network.Assets) > 0 {
			// The registry lists the native asset first. HyperCore also pins
			// its native asset identity in Contract, unlike EVM native assets.
			native = network.Assets[0]
		}
		for _, asset := range network.Assets {
			if asset.Contract == "" {
				native = asset
				break
			}
		}
		balance := a.overviewBalanceNode(account, native)
		address := node("address", "", "", account.Address)
		fiat := a.walletValuation(account, now)
		usd := node("label", "usdBalance/"+account.ID, "Unavailable", fiat.State)
		usd.Tooltip = fiat.Detail
		switch fiat.State {
		case "ready":
			usd.Text = "$" + fiat.USD
		case "partial":
			usd.Text = "$" + fiat.USD + " (partial)"
		case "loading":
			usd.Text = ""
		case "testnet":
			usd.Text = "Unavailable (testnet)"
		}
		r := row(a.button("open/"+account.ID, network.Name, false), balance, usd, address, row(a.addressCopyButton(account, "⧉"), a.addressQRButton(account)))
		r.ID = "open/" + account.ID
		page.Nodes = append(page.Nodes, r)
	}
	if count > 100 {
		page.Nodes = append(page.Nodes, label(fmt.Sprintf("Showing %d–%d of %d wallets; use the page controls to access the rest.", offset+1, min(offset+100, count), count)), row(a.button("prevRows/"+key, "Previous wallets", offset == 0), a.button("nextRows/"+key, "Next wallets", offset+100 >= count)))
	}
	return page
}
func (a *App) walletPage(account model.Account) webui.Page {
	asset := a.asset(account)
	network := a.network(account.Network)
	if account.Family == "near" && a.fields["walletSection/"+account.ID] == "Staking" && len(network.Assets) > 0 {
		asset = network.Assets[0]
	}
	value, _ := a.balance(account, asset)
	page := webui.Page{ID: "wallet/" + account.ID, Title: a.walletTitle(account), ParentID: "group/" + strconv.FormatUint(uint64(account.GroupIndex()), 10)}
	page.Nodes = []webui.Node{a.button("renameWallet/"+account.ID, "Rename", !a.state.RecoveryConfirmed), a.button("deleteWallet/"+account.ID, "Delete", account.Hidden || !a.state.RecoveryConfirmed), heading(network.Name + " · " + asset.Symbol), row(node("address", "", "Receive address", account.Address), a.addressCopyButton(account, "⧉"), a.addressQRButton(account)), heading(value + " " + asset.Symbol)}
	if account.Family == "bitcoin" {
		page.Nodes = append(page.Nodes, label("Balance includes confirmed spendable outputs. Unconfirmed payments and immature coinbase outputs are excluded."))
	}
	if account.Family != "near" || a.fields["walletSection/"+account.ID] != "Staking" {
		actions := row(a.button("sendForm/"+account.ID, "Send", false), a.button("refresh", "Refresh", false), a.button("hideAccount/"+account.ID, map[bool]string{true: "Show wallet", false: "Hide wallet"}[account.Hidden], false))
		actions.ID = "walletActions/" + account.ID
		page.Nodes = append(page.Nodes, actions)
	}
	if account.Family == "ton" {
		page.Nodes = append(page.Nodes, a.tonNodes(account)...)
	}
	if account.Family == "near" {
		section := a.fields["walletSection/"+account.ID]
		if section != "Staking" {
			section = "Wallet"
		}
		tabs := row(a.button("walletSection/"+account.ID+"/Wallet", "Wallet", section == "Wallet"), a.button("walletSection/"+account.ID+"/Staking", "Staking", section == "Staking"))
		tabs.ID, tabs.Text, tabs.Value = "walletSections/"+account.ID, "NEAR wallet sections", section
		page.Nodes = append(page.Nodes, tabs)
		if section == "Staking" {
			page.Nodes = append(page.Nodes, a.stakingNodes(account)...)
			page.Nodes = append(page.Nodes, a.walletHistoryNodes(account)...)
			page.Nodes = collectWalletActions(page.Nodes, account.ID)
			return page
		}
	}
	if !a.state.RecoveryConfirmed {
		page.Nodes = append(page.Nodes, label("Receiving and spending require recorded-word confirmation."), a.button("confirmRecovery", "Record and confirm recovery phrase", false))
	}
	page.Nodes = append(page.Nodes, a.intentsPendingNodes(account)...)

	if a.sendForms[account.ID] {
		validation := a.paymentValidation(account, a.paymentDraft(account))
		recipientEntry := a.entry("recipient/"+account.ID, "Recipient address")
		recipientEntry.Error = validation.RecipientError
		recipient := row(recipientEntry, a.button("addressBookLoad/"+account.ID, "Load from address book", !a.state.RecoveryConfirmed), a.button("addressBookSave/"+account.ID, "Save address to address book", !a.state.RecoveryConfirmed))
		recipient.ID = "recipientField/" + account.ID
		maximum := a.button("max/"+account.ID, "Max", !a.state.RecoveryConfirmed || !validation.RecipientValid || validation.MemoError != "")
		maximum.Tooltip = "Use the full spendable balance after estimated fees and required storage reserves. Token fees use the network's native gas balance. Fee changes or refunds can leave a remainder. Enter the recipient first."
		amountEntry := a.entry("amount/"+account.ID, "Amount (1 means 1 "+asset.Symbol+")")
		amountEntry.Error, amountEntry.InputMode = validation.AmountError, "decimal"
		amountRow := row(amountEntry, maximum)
		amountRow.ID = "sendAmount/" + account.ID
		page.Nodes = append(page.Nodes, heading("Send "+asset.Symbol), recipient, amountRow)
		if validation.MemoFormat != chains.NoMemo || validation.MemoError != "" {
			title := "Memo (optional, public)"
			if validation.MemoFormat == chains.TONComment {
				title = "Comment (optional, public)"
			}
			if validation.MemoFormat == chains.NoMemo {
				title = "Unsupported memo or tag"
			}
			memo := a.entry("memo/"+account.ID, title)
			memo.Error = validation.MemoError
			page.Nodes = append(page.Nodes, memo)
		}
		page.Nodes = append(page.Nodes, a.paymentFeeNodes(account)...)
		page.Nodes = append(page.Nodes, a.button("prepare/"+account.ID, "Send payment", !a.state.RecoveryConfirmed || !validation.RecipientValid || !validation.AmountValid || validation.MemoError != ""))
		// A reservation may be older than the displayed history page.
		page.Nodes = append(page.Nodes, a.button("pendingPayment/"+account.ID, "Check pending payment", !a.state.RecoveryConfirmed))
	}
	if account.Family == "evm" || account.Family == "near" || len(network.Assets) > 1 {
		page.Nodes = append(page.Nodes, a.walletAssets(account, asset)...)
	}
	if account.Family == "near" {
		page.Nodes = append(page.Nodes, a.nearTokenNodes(account, asset)...)
	}
	if account.Family == "near" || account.Family == "aptos" {
		page.Nodes = append(page.Nodes, a.entry("associate/"+account.ID, "Named / rotated on-chain account address"), a.button("associate/"+account.ID, "Verify and associate on-chain account", false))
	}
	if account.Family == "decred" {
		page.Nodes = append(page.Nodes, label("Decred requires an authenticated TLS dcrd connection and bounded recovery scan."), row(a.entry("birthday", "Birthday height"), a.entry("gap", "Gap"), a.entry("limit", "Address limit"), a.entry("blockBudget", "Block budget")), a.button("discovery/"+account.ID, "Configure Decred discovery", false))
	}
	if account.Family != "near" && a.result != "" && a.resultOwner == account.ID {
		page.Nodes = append(page.Nodes, label(a.result))
	}
	page.Nodes = append(page.Nodes, a.walletHistoryNodes(account)...)
	page.Nodes = collectWalletActions(page.Nodes, account.ID)
	return page
}
func (a *App) settingsPage() []webui.Node {
	selected := a.fields["settings"]
	if selected == "" {
		selected = "Wallet"
	}
	sections := row(a.button("settingsWallet", "Wallet", false), a.button("settingsNetworks", "Networks", a.state.Locked), a.button("settingsExchange", "Exchange", a.state.Locked), a.button("settingsAppearance", "Appearance", false))
	sections.ID, sections.Text, sections.Value = "settingsSections", "Settings sections", selected
	nodes := []webui.Node{sections}
	if selected == "Appearance" {
		return append(nodes, a.appearancePage()...)
	}
	if selected == "Wallet" {
		nodes = append(nodes, heading("Wallet settings"), a.storageLocation())
	}
	if a.state.Locked {
		return append(nodes, label("Unlock the local wallet to configure wallet and exchange settings."))
	}
	switch a.fields["settings"] {
	case "Networks":
		return append(nodes, a.rpcSettingsPage()...)
	case "Exchange":
		provider := a.selectedExchangeProvider()
		options := []webui.Option{}
		for _, endpoint := range provider.Endpoints {
			options = append(options, webui.Option{ID: endpoint, Text: endpoint})
		}
		a.fields["region"] = a.exchangeEndpoint()
		credentialText := "Enter the exchange API key and API secret in the masked wallet dialog. Credentials are encrypted locally and are not recovered from the wallet phrase. Connecting confirms the selected service; each payment or trade keeps its own approval."
		if provider.RequiresPassphrase {
			credentialText += " KuCoin also requires the API passphrase you created for that key."
		}
		nodes = append(nodes, a.exchangeProviderSelector(), heading(provider.Name+" connection"), a.combo("region", "Official API region", options), label(credentialText), row(a.button("exchangeConnect", "Connect "+provider.Name, false), a.button("exchangeDisconnect", "Disconnect "+provider.Name, false), a.button("exchangeStatus", "Refresh connection", false)), label(exchangeConnectionSummary(a.exchange)))
	default:
		nodes = append(nodes, row(a.button("password", "Change app password", false), a.button("backupPhrase", "Back up recovery phrase", !a.state.RecoveryConfirmed)), a.check("showHidden", "Show hidden wallets"), label("The phrase restores canonical wallets, with any original optional BIP39 passphrase. It does not restore RPC credentials, named/rotated associations, labels, the address book or local payment and exchange history."))
		if a.fields["tonProfile"] == "" {
			a.fields["tonProfile"] = ton.ProfileSubwallet42
		}
		if a.fields["tonIndex"] == "" {
			a.fields["tonIndex"] = "0"
		}
		nodes = append(nodes, heading("TON recovery profiles"), row(a.entry("tonIndex", "TON account index"), a.combo("tonProfile", "Wallet V5R1 profile", []webui.Option{{ID: ton.ProfileSubwallet42, Text: "Subwallet 42 (separate receiving address)"}, {ID: ton.Profile, Text: "Original subwallet 0 (legacy address)"}}), a.button("addTonAccount", "Add / recover TON profile", !a.state.RecoveryConfirmed)), label("A different TON subwallet creates a different receive address. Existing funded addresses keep their recorded wallet ID. Record the profile and account index with your recovery words."))
	}
	return nodes
}
func (a *App) exchangePage() []webui.Node {
	if a.selectedExchangeProvider().ID == "bybit" {
		navigation := a.bybitScreenNodes()
		if a.bybitAutomaticScreen() {
			return append(navigation, a.bybitAutomaticSwapPage()...)
		}
		return append(navigation, a.exchangeWizardPage()...)
	}
	return a.legacyExchangePage()
}

func (a *App) legacyExchangePage() []webui.Node {
	var connection struct {
		Connected bool   `json:"connected"`
		Provider  string `json:"provider"`
	}
	_ = json.Unmarshal(a.exchange, &connection)
	if connection.Provider == "" {
		connection.Provider = "bybit"
	}
	provider := a.selectedExchangeProvider()
	disabled := !a.state.RecoveryConfirmed || !connection.Connected || connection.Provider != provider.ID
	var accounts []webui.Option
	for _, account := range a.state.Accounts {
		if !account.Hidden {
			accounts = append(accounts, webui.Option{ID: account.ID, Text: a.network(account.Network).Name + " · " + a.accountScopeTitle(account)})
		}
	}
	var assets []webui.Option
	var address, contract string
	validSelection := false
	if account, ok := a.account(a.fields["exchangeAccount"]); ok {
		address = account.Address
		for _, asset := range a.network(account.Network).Assets {
			if !exchangeAssetAllowed(account, asset) || !exchange.SupportsWalletAsset(provider.ID, asset.ID) {
				continue
			}
			assets = append(assets, webui.Option{ID: asset.ID, Text: asset.Symbol})
			if asset.ID == a.fields["exchangeAsset"] {
				contract = asset.Contract
				validSelection = true
			}
		}
	}
	disabled = disabled || !validSelection
	nodes := []webui.Node{a.exchangeProviderSelector(), heading(provider.Name + " Exchange"), label("Assets deposited to " + provider.Name + " are held by " + provider.Name + ". Each deposit, spot trade, internal transfer and withdrawal requires its own exact confirmation in your wallet dialog."), label("Imported tokens remain available in Wallet. This Exchange offers only the wallet's reviewed asset routes."), row(a.combo("exchangeAccount", "Wallet / network", accounts), a.combo("exchangeAsset", "Wallet asset", assets)), node("address", "", "Owned wallet receive address", address)}
	if contract != "" {
		nodes = append(nodes, node("address", "", "Token contract (not your receive address)", contract))
	}
	validation := a.exchangeAmountValidation()
	spend := a.entry("exchangeAmount", validation.InputLabel)
	spend.Error, spend.InputMode = validation.InputError, "decimal"
	slippage := a.entry("slippage", "Slippage limit (%)")
	slippage.Error, slippage.InputMode = validation.SlippageError, "decimal"
	nodes = append(nodes, row(a.combo("side", "Spot direction", []webui.Option{{ID: "Sell", Text: "Sell asset for USDT"}, {ID: "Buy", Text: "Buy asset with USDT"}, {ID: "SellUSDC", Text: "Sell asset for USDC"}, {ID: "BuyUSDC", Text: "Buy asset with USDC"}}), spend, slippage), a.button("exchangeQuote", "Refresh market / withdrawal network", disabled))
	nodes = append(nodes, exchangeQuoteNodes(a.quote)...)
	var market struct {
		Symbol string `json:"symbol"`
	}
	marketUnavailable := json.Unmarshal(a.quote, &market) != nil || market.Symbol == ""
	deposit := a.button("exchangeDeposit", "Deposit", disabled || !validation.DepositValid)
	deposit.Tooltip = validation.DepositError
	swap := a.button("exchangeSwap", "Swap", disabled || marketUnavailable || !validation.SwapValid)
	swap.Tooltip = validation.SwapError
	withdraw := a.button("exchangeWithdraw", "Withdraw to owned wallet", disabled || !validation.WithdrawValid)
	withdraw.Tooltip = validation.WithdrawError
	nodes = append(nodes, row(deposit, swap, withdraw), a.button("exchangeStatus", "Refresh "+provider.Name+" status", false))
	if !connection.Connected {
		nodes = append(nodes, label("Connect your "+provider.Name+" account in Settings → Exchange to enable these actions."))
	}
	var state struct {
		Operations []struct {
			ID    string `json:"id"`
			State string `json:"state"`
			Kind  string `json:"kind"`
		} `json:"operations"`
	}
	if json.Unmarshal(a.exchange, &state) == nil {
		for _, operation := range state.Operations {
			switch operation.State {
			case "UNKNOWN", "SUBMITTED", "SUBMITTING", "PENDING", "PARTIALLY_FILLED", "ACCEPTED":
				nodes = append(nodes, a.button("exchangeReconcile/"+operation.ID, "Reconcile original "+operation.Kind+" · "+operation.ID, false))
			}
		}
	}
	if a.result != "" && a.resultOwner == "exchange" {
		nodes = append(nodes, label(a.result))
	}
	return nodes
}

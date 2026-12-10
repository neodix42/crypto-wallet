# CryptoWallet

Owner transaction-comment update (2026-10-31): the history Comment column contains only actual memo/comment data decoded from checked blockchain transactions, messages or token events. Do not substitute local draft memos, staking approval summaries, generated action labels, event explanations or planned effects; unknown or local-only comments remain empty. Preserve actual on-chain text exactly, including content resembling UI labels. Staking contract/method/deposit/gas and detailed effects remain in exact approval dialogs; summaries are never added to NEAR FunctionCall arguments or serialized memo data. Preserve immutable plans, encrypted records, signing, reconciliation and every supported network; never inspect real user secrets or automatically send mainnet funds.

> Owner fee-preview and dialog-only approval update (2026-10-31): transaction-history tables are fully inert and contain no review, confirm, cancel or broadcast controls. Send and deployment open exact approval/password dialogs directly. Existing pending operations are checked and resolved through dialogs from Send; explicit confirmation is required before unsigned cancellation or original-byte rebroadcast, never automatic replacement. Max and automatic debounced fee estimates are read-only: no PREPARED operation, reservation, signature, cancellation or broadcast is created. Explicit Send obtains fresh fees/state before durable preparation and consent. Cancel stale read-only estimates cooperatively without ending the unlocked signer session or affecting writes. Align Max with Amount, show native fee budgets and required reserves, and display one standard TON wallet ID (0 or 42), preserving its original network-encoded contract ID, immutable profile/address and signed bytes. No user secrets or automated mainnet spending. See docs/MAX_AND_PAYMENT_DIALOGS.md.

> Owner deployment-confirmation update (2026-10-31): remove the visible Settings Journal page. Wallet transaction history provides original-operation review, unsigned cancellation and status checks. Deploy opens the existing exact confirmation/password dialog directly, reusing an unexpired unsigned prepared deployment after UI state is lost; fresh signer unlock retains its existing unsigned-cancellation recovery policy; an explicit Deploy click may cancel only its expired unsigned deployment before preparing a new preview. Never replace, cancel or re-sign a possibly submitted operation automatically. Keep encrypted operation records, reservations, original signed bytes and reconciliation internally; read-only chain history cannot replace this duplicate-send protection. Preserve the funded TON subwallet/profile/address and all existing security and network requirements. See docs/TON_DEPLOYMENT_CONFIRMATION.md.

Portable Go multichain desktop wallet for Ubuntu amd64, with a Wails/React interface rendered by system WebKitGTK 4.1. The downloaded wallet is **one executable**, `cryptowallet`. It contains the UI, coordinator and signer roles and embedded third-party notices. There is no bundled Electron, Chromium or SUID sandbox helper. This uses the main UI approach from the sibling charting project; its separate Chromium-based Screener is not included. Implemented domains include Bitcoin BTC (native SegWit), Ethereum ETH/USDT/USDC/QNT, native NEAR and tracked NEP-141 tokens, HyperEVM and HyperCore HYPE, Aptos, canonical ZEN and approved standard ERC-20 tokens on Base (plus ETH gas), Arbitrum One ETH/ARB and approved ERC-20 tokens, and GRAM/USDT on TON Wallet V5R1. Default stablecoins also include Arbitrum USDT0/USDC, bridged Base USDT/native USDC, native HyperEVM USDC and HyperCore mainnet spot USDC. [Exact token identities, Max behavior and evidence](docs/DEFAULT_STABLECOINS.md). The optional **Exchange** tab selects Bybit, Binance or KuCoin. Bybit and Binance provide Deposit, Swap and Withdraw; KuCoin provides supported Classic-account deposits and owned-wallet withdrawals, with spot trading explicitly blocked by its unverifiable additional KCS fee policy. [Repository implementation instructions](START_HERE.txt).

Passwords, recovery phrases, Receive and payment confirmations now use dialogs **inside the main window**. There are no separate prompt executables or temporary WebKit windows. Copy buttons, text selection, Ctrl+C / Ctrl+Shift+C / Ctrl+Insert, paste and the native context menu work in the trusted UI. The UI can see entered passwords and displayed phrases; keep the installed application trusted. [Current UI trust and clipboard behavior](docs/TRUSTED_UI.md).

**Mainnet is the default profile.** Public funded testnets, the full supported X11/Wayland OS matrix, the 24-hour soak and independent security review remain production gates. Current Wails acceptance is recorded separately; historical handwritten GTK and Electron results do not certify it. See [WAILS_UI.md](docs/WAILS_UI.md), [PORTABLE_GO.md](docs/PORTABLE_GO.md) and the [evidence checklist](docs/STATUS.md). Never fund public test fixtures.

NEAR mainnet wallets include USDT at `usdt.tether-token.near` with **6 decimals**, including after phrase recovery. Select USDT to receive, send or use Max; native NEAR pays gas and any separately approved token storage registration. [NEAR token behavior and tests](docs/NEAR_TOKENS.md).

Sending a NEAR token to a new recipient includes its required token-storage
registration in the same reviewed transaction. The exact recipient deposit is
shown separately from network gas and is paid in native NEAR. For USDT the
currently observed minimum is 0.00125 NEAR; it is checked again before sending.
Fee previews explain insufficient funds, changed token policy or unavailable
provider observations separately; a new recipient is not treated as a provider
fee-estimation failure.

NEAR uses FastNear RPC and Base uses PublicNode by default; custom saved endpoints are preserved. Shared RPCs can still rate limit, censor or misreport data. Arbitrum One uses ETH for gas, supports approved ERC-20 tokens and pins the canonical ARB contract. Retired Decred data remains encrypted for recovery and historical inspection, with no active Decred network or spending route.

The account total and values in each network row’s **In USD** column include native currency, every tracked token with an available verified price, and supported NEAR pool positions (staked plus unstaked funds, including compounded rewards). Prices use exact token contracts or reviewed spot identities and an observed USDT/USD conversion; USDT is not assumed to equal one dollar. Missing balances, prices or pool observations remain explicitly partial/unavailable. Hidden wallets and exchange custody are excluded. Price requests carry public token identities, never wallet addresses, holdings or credentials. [USD valuation, staking scope and price sources](docs/PORTFOLIO_USD.md). TON pages show contract state and allow an explicit fee-paying V5R1 deployment after funding an uninitialized address; existing contract IDs/addresses never change. New TON wallets use standard V5 subwallet 42; original subwallet-0 addresses remain available for explicit recovery in Settings → Wallet. [Details, provider sources and verification checklist](docs/RPC_TON_ARBITRUM_VALUATION.md).

Bybit USDT deposits validate each network independently, so incomplete metadata
for an unrelated network does not block valid Ethereum or TON routes. The selected
route still needs its exact full token contract, current deposit availability,
checked destination and exact TON memo. [Deposit metadata validation](docs/BYBIT_DEPOSIT_METADATA.md).

**Near intents** in the top-right header opens a separate wallet-to-wallet 1Click
swap page beside Import. It uses existing owned paying/receiving/refund wallets,
signed executable quotes, native approval, original-payment recovery and checked
destination/refund receipts; Exchange credentials and a NEAR account for swaps
between other networks are unnecessary. Exact route availability and source gas
are checked before funding. Five progress steps distinguish the source payment,
network finality, provider processing and verified delivery/refund. Reopen a saved
swap to check its original transaction; returning to its paying wallet does not
open another transaction dialog. One exact native swap review uses the unlocked
session without another app-password prompt. Some listed Hyperliquid rails deliver to perps and
remain blocked for this wallet's spot/EVM balances; observed invalid BTC quote
signatures are rejected. [Coverage, recovery and test evidence](docs/NEAR_INTENTS.md).

If the NEAR amount plus gas and required wallet storage exceeds the spendable
balance, Review reports **Not enough NEAR**. Reduce the amount and get a fresh
quote. This is a balance check, with no one-NEAR minimum; a rejected source
preparation does not create a payment or an uncertain pending-swap warning.

Verified Intents delivery refreshes the receiving wallet's transaction history;
verified refunds refresh the source wallet. Saved-swap rows follow the checked
original state. NEAR reads recent ordinary transactions and contract-generated
native receipts together, so incoming payouts appear on the first history load.
[History discovery and limits](docs/HISTORY_PAGINATION.md).

Automatic Swap loads Bybit's full public Spot market list even when API credentials
are missing or their verification fails. Opening the selector shows every market;
enter text to filter it. Estimates and execution still verify the selected account
and exact supported routes. Timestamp rejection `10002` triggers a bounded Bybit
server-time check and one new read, without replaying any trade or withdrawal.
Saved credentials remain encrypted across updates and failed connection checks;
Settings distinguishes saved credentials from a verified connection.
[Connection and timestamp handling](docs/EXCHANGE.md#connect-a-bybit-account).

Stopped Automatic Swaps can be opened from **Saved automatic swaps** and resumed
after fresh approval, including after an update. For an older swap stopped while
waiting for deposit credit, select its original payment under **Deposit to use**,
choose the intended market and withdrawal wallet, then Estimate and Execute.
The original deposit is checked and never sent again. Credit checks recognize
Bybit's Funding-pool success statuses and equivalent TON transaction-hash formats.
[Resume and deposit-credit checks](docs/BYBIT_AUTOMATIC_RESUME.md).

USDT-on-TON credit matching includes the verified sender token-wallet transaction
as well as the owner and recipient transaction legs. Automatic Swap also saves
Funding and Unified balances before and after the deposit, both internal moves
and withdrawal, and displays their comparisons beneath progress. Existing
holdings stay outside the original credited/fill budget; matching balance changes
remain an additional check alongside the original operation's confirmed result.

Returning to Automatic Swap from Main wallet refreshes Bybit connection status
and withdrawal routes while preserving the selected market, network and wallet.
Navigation cancels stale observation reads and releases their loading states;
active swaps retain their approved destination and original operation records.

Automatic Swap keeps the original minimum received amount while waiting for a
deposit. Before trading, it can tighten the execution slippage within the
approved maximum to accommodate a price movement that still meets that minimum.
An unavailable price limit stops before a new order and leaves completed stages
available for Resume. Zero-value TON deployments remain in history and are
excluded from the list of deposits available for recovery.

Automatic Swap also applies the current market's trading lots when estimating
received assets and selecting execution slippage. A net credited amount is
rounded down to the allowed order increment; any unspent source funds stay in
Unified. Existing approved minimums and original operation IDs remain unchanged.
An unavailable historical wallet/asset definition is shown as retained but
unavailable, and no longer prevents compatible saved swaps from loading. Stage
failures identify expired approval, permissions, market/amount limits or an
original fill below its approved minimum instead of one generic state error.

Opening a saved swap or checking its status shows its recorded stop inline;
it does not reopen the same failure dialog or restart progression. A fresh Resume
reports any new failure and keeps its classified authorization, connection or
network cause. An unacknowledged order remains attached to its original request
ID until its exact result is verified. Funding and Unified balance checks are
collapsed by default and expand into a compact comparison table.

Bybit's exact order-status response may include a pagination cursor even for
one matching order. Automatic Swap accepts bounded cursor metadata while still
checking the original order and execution identities; Resume never submits a
second order. The original ask (Buy) or bid (Sell) quote price appears above
Estimated received. New approvals retain that reference and check the fresh
execution-side price plus its remaining slippage against the approved maximum,
including markets whose trading lots can conceal price changes in rounded
output estimates. Older saved approvals retain their existing minimums.

**Delete pending swap** removes a workflow from the saved list after confirmation
and stops future automatic stages. Its encrypted record and original payments,
transfers, orders and withdrawals remain preserved; submitted requests can still
complete. Deleting a workflow does not cancel an exchange order or refund funds.

TON wallet IDs have separate receive addresses and histories. An older wallet may use the original subwallet-0 profile; open it if listed, or recover it under **Settings → Wallet → TON recovery profiles** using the original account index. The app never moves history between these accounts. [History checks and troubleshooting](docs/TON_HISTORY_REFRESH.md).

Wallet balances refresh concurrently across up to four independent RPC authorities, with each result displayed as it arrives. Shared-provider rate limits still apply. TON recovery opens the selected profile and can restore an already stored hidden profile. Saved unresolved operations appear in a dialog after unlock or wallet selection; **Later** leaves their original records unchanged. [Behavior and verification checklist](docs/PARALLEL_REFRESH_AND_RECOVERY.md).

**Main wallet** and each **Imported N** main tab offer **Recover deterministic accounts** for that wallet’s own seed. Repeating an existing range succeeds; hidden wallets and archived groups return with their stored names and original identities, and only missing wallets are derived. Choose 1–20 indices per request. Operational failures open a persistent dialog with the operation, safe error code and complete public reason. The seven-second status bar carries informational messages only. Error details exclude passwords, phrases, credential-bearing URLs and raw provider responses. [Recovery and error-handling checklist](docs/DETERMINISTIC_RECOVERY_AND_ERRORS.md).

## Download and run on Ubuntu 24.04 / 26.04

Use an **amd64/x86_64 Ubuntu desktop** with an X11 or Wayland session. Install runtime prerequisites on Ubuntu **24.04 LTS** or **26.04 LTS**:

```sh
sudo apt update
sudo apt install -y ca-certificates libgtk-3-0t64 libwebkit2gtk-4.1-0
```

GTK3/WebKitGTK's dependent libraries are installed by apt. The executable needs no Go, Node.js, npm, Python, `.tools/`, compiler, bundled application directory or blockchain node. System GTK/WebKitGTK/libc libraries remain runtime prerequisites: portable means one application file, not a static copy of an operating system.

1. Open [CryptoWallet Releases](https://github.com/neodix42/crypto-wallet/releases/latest) and sign in with repository access if required.
2. Download **`cryptowallet-<version>-linux-amd64.tar.gz`**, the sole uploaded asset. GitHub's automatic source archives are for building. Existing releases retain their previous Electron payloads; use a release whose notes explicitly identify the **one-file Wails Go** build.
3. Authenticate the archive using [publisher verification](docs/BUILD.md#authenticate-a-downloaded-release-before-running-it). Detached verification records remain in that run's `wallet-release-verification-<version>` Actions artifact for 90 days, subject to earlier cleanup; retain them for later/offline verification.
4. Extract and run as your ordinary user:

```sh
# Set the exact version of a release identified as the one-file Wails Go build.
release_version='X.Y.Z'
release_dir="$HOME/Downloads/cryptowallet-$release_version"
mkdir -p "$release_dir"
gh release download "$release_version" --repo neodix42/crypto-wallet \
  --pattern "cryptowallet-$release_version-linux-amd64.tar.gz" --dir "$release_dir"
# Complete publisher verification before continuing.
cd "$release_dir"
tar -xzf "cryptowallet-$release_version-linux-amd64.tar.gz"
./cryptowallet
```

The archive contains **`cryptowallet`**, **`install-user.sh`**, **`cryptowallet.png`** and **`cryptowallet.svg`**, directly at its root. Only the Go executable is needed to run the wallet. `./cryptowallet --version` prints the app version; `./cryptowallet --licenses` prints embedded redistribution notices. There is no `cryptowallet-ui`, `chrome-sandbox` or helper installation. Do not change root ownership, setuid modes, AppArmor or user-namespace settings. The Go application roles deliberately apply **no syscall sandbox**, as requested. It keeps coordinator and signer in separate child processes using private inherited pipes; memory protection, encrypted storage, exact approvals, authenticated sessions and storage/recovery password checks remain required. Without syscall confinement, the OS does not block signer network access; see [the trust boundary](docs/WAILS_UI.md). This build also explicitly disables WebKitGTK's renderer sandbox in its pinned Wails implementation, without an environment bypass or Chrome helper; local-asset, browser-storage and network restrictions remain enforced by application policy.

## Optional application-menu and desktop installation

After authenticating and extracting the release, register it for your current user:

```sh
sudo apt install -y python3       # optional installer only; not needed to run ./cryptowallet
./install-user.sh --dry-run       # inspect destination paths first
./install-user.sh --desktop       # application menu plus a desktop shortcut
```

The installer copies the executable and icons into **`~/.local/share/cryptowallet-app`**, registers **`~/.local/share/applications/cryptowallet.desktop`**, and installs PNG/SVG icons in your user's hicolor icon directories. `XDG_DATA_HOME` overrides `~/.local/share`. The installed app works after the download directory is moved or removed. Run the script as your ordinary user; it never launches the wallet. Your desktop may ask you to **Allow Launching** the new shortcut.

With no options, `./install-user.sh` creates the menu entry and adds a shortcut only when a desktop directory already exists. `--desktop` also creates a missing desktop directory; `--no-desktop` installs only the menu entry on a fresh installation. Re-running a newer release's installer upgrades only unchanged managed files. Unrelated or modified files are preserved and reported.

Remove the registered app, menu entry and icons while keeping encrypted wallet data:

```sh
"${XDG_DATA_HOME:-$HOME/.local/share}/cryptowallet-app/install-user.sh" --uninstall
```

## Build, install and find the binary

```sh
sudo apt update
sudo apt install -y build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev golang-go python3 ca-certificates
make                     # same as make build / make build-go
bin/cryptowallet --version
make install             # atomically install ./cryptowallet in the repository root
./cryptowallet
# Or build, install and launch:
make dev
# Create the sole portable release payload:
make package-go          # alias: make package-portable
```

The compiler is pinned to Go **1.27.4**, bootstrapped from Go 1.21+; first-time toolchain/module downloads require internet access. CGO requires GTK3/WebKitGTK 4.1 development headers and pkg-config. Pinned Node 24.19.0/npm 11.17.0 compile the locked React/TypeScript frontend before Go embeds it; only builders need Node/npm. Electron is not used. A project-local SDK alternative is documented in [WAILS_UI.md](docs/WAILS_UI.md). The built executable is **`bin/cryptowallet`**; the package is **`dist/cryptowallet-<version>-linux-amd64.tar.gz`**. Build records stay under `bin/` and `dist/` and are not required at runtime. Upstream Go/Wails/React dependency notices are generated from checksum-verified sources and embedded before compilation; independent license review remains outstanding.

`make install` uses no sudo. It copies the verified binary to **`./cryptowallet`** and records ownership in `.cryptowallet-install.json` for safe later upgrades. A prior managed Electron launcher symlink can be replaced atomically; old `wallet-runtime/` generations are left intact. An unrelated regular file or symlink is rejected rather than overwritten. Profile data is never part of installation. Downloaded wallets can run directly after extraction. The optional `install-user.sh` registers the application menu and desktop shortcut without changing wallet storage.

`.tools/` is an ignored developer/test cache: **do not commit it**. Neither local nor downloaded executables need it. Legacy Electron code and its isolated regressions remain available through explicitly named `make build-desktop`, `make package-desktop`, `make install-desktop` and `make test-packaged-desktop`; they are not part of the default build/install/release. `make build-components` and `make package-components` retain the earlier backend-only development layout. No target creates a Debian package.

The Wails adapter, React sources and npm lockfile under `internal/webui/`, the checksum-pinned `third_party/wails/` fork and build helpers under `scripts/` **are required committed build inputs**. Keep them in source control; generated `frontend/dist/` and `node_modules/` remain ignored. CI checks these inputs immediately after checkout, before setting up the npm cache. Run `python3 scripts/check-build-inputs.py` to detect missing or untracked inputs locally.

## Data and network connections

Wallet data is stored in **`~/.config/cryptowallet/mainnet`**, or **`$XDG_CONFIG_HOME/cryptowallet/mainnet`**. The default network is mainnet; `./cryptowallet --profile=testnet` uses the separate **`cryptowallet/testnet`** profile. Open **Settings → Wallet** to see the configured storage directory.

**Existing installations:** close all older wallet processes before starting this version. On startup, the app atomically renames the existing `localwallet` storage directory to `cryptowallet`, preserving both profiles, encrypted files, journals and appearance settings without decrypting or regenerating keys. Busy writers, unsafe paths or simultaneous `localwallet` and `cryptowallet` directories stop migration; neither tree is merged or overwritten. Keep both directories intact if a conflict is reported. Installation itself never opens or migrates wallet data. See [storage migration and recovery](docs/STORAGE_DIRECTORY.md).

App passwords protect the encrypted local vault; BIP39 recovery phrases deterministically reconstruct keys, while any original optional BIP39 passphrase must also be retained. Local payment/exchange journals, account associations, RPC credentials and exchange credentials/beneficiary metadata are separate recovery concerns. See [vault format](docs/VAULT_FORMAT.md) and [recovery instructions](docs/RECOVERY.md).

To add another wallet, unlock the app and click **Import** in the top-right menu. Choose **12 words** or **24 words** and fill the numbered word fields, or use **Paste from clipboard** to fill them from a copied phrase. Enter your existing app password and the phrase's original optional BIP39 passphrase, then confirm. The new wallet appears as **Imported 1**, **Imported 2**, and so on, with **Account 0** as its first deterministic-account subtab. Imported wallets offer the same nine networks and wallet controls as **Main wallet**. Their phrases are stored locally inside the same encrypted vault, protected by the same app password, including after password changes. Each imported wallet has its own main tab with **Recover deterministic accounts** and an authenticated **Back up imported recovery phrase** action. Keep each imported phrase separately: the Main account phrase cannot restore imported wallets. Up to 20 distinct phrases can be imported; repeated imports of the same root are rejected. [Import and recovery details](docs/RECOVERY.md).

Public mainnet providers are configured for Bitcoin, Ethereum, HyperEVM, HyperCore, Base, NEAR, Aptos and TON. Decred has no active RPC or spending route; historical encrypted records are retained. Unknown/failed balances never become verified zero. A NEAR implicit address needs funding to exist on-chain; a verified missing account shows zero with activation guidance. See [mainnet configuration](docs/MAINNET.md) and [balance troubleshooting](docs/BALANCE_CONNECTIVITY.md).

## Bitcoin

Bitcoin wallets appear under **Main wallet** and each **Imported N** wallet’s
deterministic-account subtabs. Existing vaults gain Bitcoin wallets on unlock using their original
phrases and app password. The address QR icon uses native SegWit (`bc1q` on mainnet);
**Send**, **Max**, balances, address-book contacts and transaction history use
BTC with eight decimal places. Every payment retains the existing exact review,
password confirmation and encrypted operation journal.

Bitcoin uses BIP84 account paths and separate fixed receiving/change addresses.
The public Esplora provider observes these addresses; it does not receive the
phrase or signing keys. Spendable balances exclude unconfirmed and immature
coinbase outputs. Fees use a fresh satoshi-per-vbyte estimate; the confirmation
shows the selected inputs, recipient, owned change and exact transaction fee.
Mainnet and Bitcoin testnet3 are separate networks. [Bitcoin paths, provider
configuration, limits and verification](docs/BITCOIN.md).

## Ethereum and Base tokens

Ethereum and Base wallets list ETH and every configured ERC-20 token with its balance,
full contract and decimal precision. The mainnet defaults include Ethereum ETH/USDT/USDC, Arbitrum ETH/ARB/USDT0/USDC, Base ETH/ZEN/bridged-USDT/USDC and HyperEVM HYPE/native-USDC. These defaults are restored with the same owned addresses after phrase recovery. Additional contracts still need explicit tracking. To track another token, use **Track new token → Verify and add
token**, enter its contract on the selected Ethereum or Base network and review the
private password-authenticated confirmation. Select the token before **Send**;
`1` means one token. The address QR icon shows your owned address, shared by
all tokens on that network. The token contract is not your receive address, and
The native gas currency pays sending fees (ETH on Ethereum/Base/Arbitrum and HYPE on HyperEVM). **Max** beside Amount uses the full selected token balance or the native spendable balance after estimated fees and required storage reserves. Enter the recipient first. Fee caps, actual fees/refunds and protocol reserves can leave a remainder; exact zero is not guaranteed.

Base also queries a bounded Blockscout candidate inventory when opened. Go verifies
candidate metadata and balances through Base RPC; a discovered token needs explicit
contract approval before sending. Indexers can omit tokens, deny access or fail;
use exact-contract import when discovery is unavailable. Ethereum uses explicit
contract tracking. Unsupported metadata and failed token queries remain unknown, while
other verified balances stay visible. Approved tracking metadata is encrypted
locally and must be imported again after phrase-only recovery on another
installation; the phrase still restores the same addresses and token ownership.
See [supported ERC-20 behavior, limits and test evidence](docs/ERC20.md).

## NEAR tokens

Open a NEAR wallet and use **Track new token → Verify and add token** with the
exact token contract account. Review its network, symbol, decimals and code hash,
then confirm with the app password. Tracked NEP-141 tokens appear alongside NEAR
in the **Token / Balance / Decimals** table; select a token before **Send**. `1`
means one token at its approved precision. Keep native NEAR for fees.

The QR icon uses the owned NEAR account address, shared by its tokens. After
selecting a token, **Check token registration** reads its contract's registration
state. If needed, **Register to receive token** prepares the exact storage deposit;
**Review and register** separately asks for confirmation and the app password.
Fund the wallet with native NEAR first. A sender can also register your address.
Registration is an on-chain transaction; tracking a token alone sends no funds.

NEAR uses explicit contract tracking, with no claim to discover every held token.
Failed balances or registration reads stay unknown. Policies are encrypted locally;
phrase-only recovery restores the same account and token ownership, but requires
adding tracked contracts again. Imported tokens do not gain Bybit routes.
See [supported NEAR token behavior and evidence](docs/NEAR_TOKENS.md).

## Transaction history and exchange selection

Each wallet has a **Transaction history** table at the bottom, covering its native currency and tracked tokens. Columns show UTC date/time, source, destination, whole-asset amount, an explorer link, comment and status. It loads account-wide local payments and bounded chain observations in the background; use **Refresh history**, **Load older** and table paging for available continuations. Unknown dates/peers remain `—`, and provider failures or incomplete windows are stated explicitly. History observations do not settle an unresolved local payment. [Exact per-network scope](docs/WALLET_TRANSACTIONS.md).

Ethereum, Base, Aptos and NEAR query paginated address indexes for historical activity, including incoming transfers. Candidate transactions are checked separately through the chain RPC; token history covers pinned or explicitly tracked contracts. These services receive the public wallet address and can be unavailable or incomplete. Ethereum uses Routescan/Blockscout; Base uses Blockscout, with an Alchemy-compatible configured RPC as a fallback. Aptos uses the official account index and fixed official archives for pruned transactions; NEAR uses NearBlocks and final RPC execution receipts. Local nodes keep explicitly bounded scans without contacting public indexes. A provider failure shows unavailable history, and a filtered page with a continuation offers older activity instead of claiming no transactions exist.

**Settings** is the rightmost tab. Wallet, Settings, Address book and Exchange panels use the available window width. In **Settings → Exchange**, choose Bybit, Binance or KuCoin and connect its API credentials through the masked dialog. KuCoin also requires the API passphrase/key version. Each provider keeps separate encrypted credentials. Select the provider again on the **Exchange** page; its connection, balances, trading pair and pending operations belong to that provider. Failed connections and pending history do not block selecting or configuring another provider. The Exchange page hides wallet account and network subtabs; returning to a wallet restores its tabs. KuCoin Classic spot trading is blocked because additional KCS fee debits cannot be verified safely; move withdrawal funds into its Funding account through KuCoin first. Native account modes, network availability and fee restrictions may gate other actions. [Exchange setup and supported behavior](docs/EXCHANGE.md).

## Tests

Use public synthetic fixtures only. No test automatically spends mainnet funds. The default tests run offline after dependencies/toolchains have been installed; optional node integrations explicitly report a skip when their prerequisites are absent.

CI-only signing regressions require `./scripts/with-toolchain.sh npm --prefix .github/provenance ci --ignore-scripts` once before `make test` or `make test-release-auth`. Those dependencies are not shipped with or needed by the wallet.

GitHub Actions runs current Go/Wails/React tests through `make test-ci`, `make test-security-ci`, `make test-race-ci` and `make check-deps-ci`, alongside interoperability, integration, fuzz, recovery and actual Wails GUI checks. These targets exclude legacy Electron tests and do not measure or enforce Go/frontend coverage. `make test`, the other full local targets below, and `make coverage` remain available locally with their existing thresholds. Removing a hosted check does not record it as passing.

[CI diagnostics and evidence](docs/CI_DESKTOP.md) records source-specific failures and fixes. A timed-out mutation is INVALID; a skipped integration or incomplete GUI workflow is not a pass.

The retained local public-pixel OCR regression in `make test` requires `python3-pil` and `tesseract-ocr` (`sudo apt-get install python3-pil tesseract-ocr`). It uses a committed public tooltip fixture and does not open a wallet or display.

```sh
python3 scripts/check-build-inputs-test.py # missing/untracked source and lockfile regressions
make test-go              # compile embedded frontend, then Go unit/corpus tests
make frontend             # prepare embedded assets before direct go test ./...
make test-exchange        # provider authentication/signing/IPC guards and controlled exchange integration
make test-wallet-history # history, journal, explorer, controller and readonly frontend guards
make test-wallet-history-gui # actual offline tables/layout/provider selection on a private display
make test-erc20           # Ethereum/Base token guards and real two-token local EVM transfers
make test-default-tokens  # canonical stablecoins, Core USDC, TON jettons, Max and real execution
make test-near-tokens     # NEAR token policy/signing/race and security mutation checks
make test-near-tokens-local # real NEAR token registration, transfers and reconciliation
make test-near-tokens-gui # actual offline NEAR token interface on a private display
make test                 # Go plus current React and retained desktop tests
make test-ci              # current Go/React/helper tests; excludes legacy Electron
make test-security        # vault/prompt/IPC/lifecycle, mutations, API surface checks
make test-security-ci     # current security/mutations/API checks; no coverage collection
make test-race            # Go race detector
make test-race-ci         # current Go packages under the race detector
make test-interop         # independent derivation/serialization/signing fixtures
make test-recovery        # independent fresh app copies; phrase-only restore of all wallets
make test-crash           # owned-process termination, restart and synthetic secret canaries
make test-release-auth    # real offline publisher-provenance and tamper rejection
make test-release-evidence # exact candidate/source/coverage evidence checks
make test-license-notices # redistribution-text provenance and path/byte checks
make coverage             # current Go/Wails/frontend floors; run on unchanged sources
make check-deps           # checksums, vet, reachable Go vulnerabilities, npm audit
make check-deps-ci        # current product/provenance dependency checks
make test-stress          # bounded malformed input, concurrent scheduling, production KDF lifecycle
```

The fresh-install Go protocol recovery test is headless. Wails and legacy graphical acceptance uses owned private test displays, never your real profile. The retained Electron drill requires isolated Xvfb/XTest, Pillow and Tesseract:

```sh
sudo apt-get install xvfb libxtst6 python3-pil tesseract-ocr util-linux mount dbus libseccomp-dev
make test-dialogs        # isolated Electron prompt, bridge and portfolio tests
make test-native         # retained GTK prompt regressions
make test-recovery       # headless real Go protocol recovery across fresh app copies
make test-recovery-portable # phrase restore across three independent single-binary app copies
make test-wails-wallet    # actual Wails GUI acceptance on disposable profiles
make test-wails-security  # pinned fork + actual ephemeral WebKit/network/storage restrictions
./scripts/with-go.sh go test -race ./internal/webui # single-window dialog and lifecycle checks
make test-portable       # ELF/version/licenses/dependencies and exact executable/installer/icon archive
make test-install-portable # actual executable installation in disposable directories
make test-packaged       # Wails packaged GUI acceptance (isolated synthetic profile)
make test-send-portable   # actual isolated-geth execution through the Go signer protocol
make test-packaged-desktop # explicitly retained Electron packaged regression
make test-packaged-send-desktop # retained Electron Send on an isolated actual geth chain
```

Graphical acceptance uses disposable profiles and private X11, user, mount and network namespaces. Its owned hosts fixture makes public RPC endpoints unreachable promptly; no RPC server or successful balance is mocked. It cannot reach mainnet and changes no host configuration. `make test-send-portable` requires the exact cached geth image pinned in [the local-node fixture](tests/e2e/local_geth.py); its receipt, balances, fees and nonce are checked independently. These test namespaces are separate from the application, which installs no sandbox.

Real local node/emulator integration also requires Docker and explicitly provisioned test dependencies:

```sh
./scripts/with-toolchain.sh python3 scripts/provision-tests.py
make test-integration
make test-e2e             # package recovery on private X11, then disposable Ubuntu portable-runtime probes
```

`make test-e2e` does not certify real Wayland/OS-lock acceptance; its container probes can remain blocked by container sandbox policy. No sandbox bypass is applied. `make test-soak` runs the actual 24-hour workload; a short smoke is reported separately. `make test-testnet` records the missing independently verified funded public testnet evidence and fails until that external gate is supplied. `make verify-release` deliberately fails on incomplete mandatory evidence. Reports go to `reports/`, with retained chain fixtures/results in `tests/oracles/` and readable interpretation in `docs/`. Passing unit tests do not imply that skipped integration scenarios ran.

`make verify-release` still targets the retained Electron candidate and cannot certify a native Go release. Wails production-verifier migration and an actual Wails-GUI-approved local-node Send drill remain unfinished. The headless Go Send test proves real signing/execution; The actual Wails GUI drill passes setup, Receive, Send-form, backup, fresh recovery and locked-restart workflows on the recorded candidate. Neither is presented as the missing combined GUI payment acceptance. Development publication verifies the native archive and publisher identity separately.

The scheduled GitHub Actions soak workflow has been removed. Soak tests remain available manually; removing the workflow does not record a passing soak result.

The current owner excludes Decred implementation work and public testnet campaigns. Longer local fuzz and soak runs have explicit narrower commands:

```sh
make test-fuzz-long FUZZ_SECONDS=60  # discover current targets; Decred explicitly deferred
make test-soak-non-decred           # fixed test binary, 24 hours, local fake ledger only
# Short runner check, which never passes the 24-hour gate:
make test-soak-non-decred SOAK_SECONDS=1
```

The longer fuzz workflow uses 300 seconds per target on its schedule. Excluded targets remain NOT_RUN in the aggregate report. The non-Decred soak writes live progress to `reports/soak.json` and its pinned source/binary identity to `reports/nondecred-soak-run.json`; RUNNING is not PASS. Its EVM fake-ledger workload does not certify other-chain consensus, desktop or all-chain soak acceptance. `make test-packaged-send-desktop` needs Xvfb/XTest, Tesseract, user/network namespaces and the exact cached geth image documented by its test helper; it never reaches public networks or uses an existing wallet profile.

## First run

The main interface and credential dialogs use Wails/React with the system WebKitGTK engine. Password fields are masked and recovery words are presented through the private prompt path. Historical Electron layout measurements do not certify the new interface.

A verified empty profile offers **Create wallet · 12 words**, **Create wallet · 24 words** and **Restore from recovery phrase**. Choose and repeat an app password of **12–4096 UTF-8 bytes** in the dialog inside the main window. Go then generates one random English BIP39 recovery phrase and derives every supported network wallet. The main-window dialog shows the phrase for you to record or copy. Confirm the requested words before receiving or sending. Cancelling leaves the same encrypted wallet pending; **Record and confirm recovery phrase** resumes it after password reauthentication in a main-window dialog. There is no encrypted backup file to create or verify.

On a fresh installation, choose **Restore from recovery phrase**, specify the app password and enter the recorded phrase only in the dialog inside the main window. Include the original optional BIP39 passphrase if one was used. The app password protects local storage and does not change your wallet addresses: either the same or a new app password restores the same canonical wallets. Phrase restoration reconstructs account index0; the Settings recovery-range control reconstructs additional indices. Named/rotated associations, Decred discovery history, RPC settings and the local payment journal are separate metadata and need explicit recovery/reconciliation.

Wallets appear as top-level tabs: **Main wallet**, then **Imported 1**, **Imported 2**, and so on. Each wallet has its own deterministic-account subtabs, beginning with **Account 0**, followed by **Account 1** and later stored indices. Network wallet pages open beneath their owning account. Previous/Next accounts retain access beyond eight account subtabs. The main tab for each wallet contains **Add deterministic account** and **Recover deterministic accounts**, using only that wallet’s seed; hidden or archived indices are never reused. Right-click an account or wallet tab (or use Shift+F10) to **Rename** or **Delete** it. Names are encrypted local metadata; Delete archives the visible entry after confirmation and keeps keys, balances and pending-operation records recoverable through **Settings → Wallet → Show hidden wallets**. Phrase-only recovery restores identities but not these local names. Each group's table contains nine mainnet network wallets and twenty default asset identities, with native-currency and **In USD** columns in every row (ETH on Base and separate HYPE balances on HyperEVM/Core). USD balances include all tracked assets and supported staking positions on that network. Ethereum also supports six-decimal USDT at its pinned Ethereum contract; USDT payments require Ethereum ETH for gas. TON also includes canonical six-decimal USDT; HyperCore spot USDC uses eight decimals, independently of ERC-20 USDC. The refresh icon at the right of the wallet table header reloads the encrypted account list and queues configured-provider balance observations for nonhidden wallets. Verified overview balances are rounded to four decimal places. Hover shows the full unrounded amount together with observation state, block and provider details. Network wallet pages and their asset tables retain full precision. Failed or incomplete queries stay unknown/unavailable. Click a row to open its wallet subtab within the same account group. Keys follow each chain's pinned derivation profile; EVM networks can share an address while their balances remain separate. Network names, including HyperCore Mainnet spot, retain their full label beside the avatar. Long receive addresses and balances scroll within their own cells; Copy and QR stay in a separate visible action column. Narrow windows can also scroll the table. The copy icon immediately copies the displayed address through the native clipboard runtime, without a wallet confirmation or core/signer request.

Each wallet tab shows **Receive address: `<address>`** with adjacent Copy and QR icons. The QR opens a Go-verified address dialog with one **Close** button; Close and Escape dismiss it normally. Send and wallet-management actions share one nonwrapping row; narrow windows scroll that action row. Recipient fields use the selected network’s address validator. Amounts must be positive plain decimals within the selected asset’s precision; invalid fields show errors and cannot prepare a payment, and Max requires a compatible recipient. Compatible syntax does not prove ownership or funding, and EVM networks share the same address format. [Account layout and validation evidence](docs/ACCOUNT_LAYOUT_AND_VALIDATION.md). **Track new token** opens a plain-text contract-entry dialog on supported ERC-20 and NEP-141 networks, followed by the existing verified metadata, exact policy confirmation and current-password approval. Its selected asset appears in the title and tab name. Multi-asset EVM, NEAR, TON and HyperCore wallets show a **Token / Balance / Decimals** table, preserving ETH/USDT and ETH/ZEN choices plus explicitly tracked tokens; new views start with their native asset. Hover or keyboard-focus a token button to inspect its exact network and full token contract. Wallet tabs show the amount and currency. Observation metadata appears only on the account table’s balance hover. **Send** reveals the otherwise hidden payment form, without a QR-image scan control. Field feedback stays below each input/action row without lowering its neighboring buttons. **Amount** uses whole asset units: entering `1` means one ETH, GRAM or selected token, with exact decimal conversion in Go. The **QR icon** opens the Go-authored address dialog with QR code, full address and network guidance. It has only **Close**; copying remains available beside the address on the wallet page. These actions are enabled after recording and confirming the phrase; pending setup offers **Record and confirm recovery phrase** on the account and wallet pages. Middle-click a wallet tab to close it. Closing a tab or form preserves durable reservations. Go-validated approval and password checks use the existing real transaction pipeline.

The **Address book** tab next to **Settings** stores named recipients separately for each wallet account and network. Select a wallet to assign its network automatically, enter a name/address and choose **Save address**. The recipient field's book icon loads a saved address; its save icon opens a prefilled contact form. **Use address** fills that wallet's Send form without preparing or sending a payment. TON contacts can include a comment. Edit/Delete manage contacts; all contacts are encrypted in the local vault and cleared from the unlocked UI on lock. A recovery phrase restores keys, not this local address book. See [address-book behavior and tests](docs/ADDRESS_BOOK.md).

The top-right header shows the current account’s network count, followed by **Import**, **Exchange**, **Address book**, **Lock wallet** and **Settings** controls. Wallet tabs, deterministic-account subtabs and open network wallet subtabs occupy separate rows below; version and environment appear beside the name on the left. Settings opens in the main window and contains **Wallet**, **Networks**, **Exchange** and **Appearance** tabs. **Networks** selects an owned wallet network and opens the existing encrypted trusted-RPC configuration and approval dialog. The endpoint applies to all accounts on that network; RPC credentials are never displayed in the settings page. Wallet settings show the configured encrypted storage directory and `vault.lwv` filename, including the selected mainnet/testnet profile. They also contain phrase restoration for an empty profile, pending phrase-setup completion, **Back up recovery phrase**, and password change. Deterministic-account creation and recovery ranges are on the main tab of the selected wallet. To back up an existing phrase, confirm the request and enter the current app password, then write down the numbered words in the main-window dialog or use **Copy phrase**, and choose **Done**. Copying places the words on the system clipboard; other apps/history may retain them, so clear the clipboard after use. Every view requires authentication; an optional original BIP39 passphrase must be retained separately. Wallet transaction history is read-only. **Send payment** and **Deploy** open their confirmation dialogs directly. **Check pending payment** in the Send form opens dialogs to resolve an original saved operation. Max and automatic fee estimates do not prepare or reserve payments; Send verifies a fresh fee/state plan before approval. The encrypted operation ledger remains internal to prevent duplicate sends; there is no separate Journal page. Information stays in a compact fixed-height bottom status bar. Raw JSON responses and serialized transaction payloads are not displayed. Successful and pending operations use readable status text; failed operations appear in persistent dialogs with operation, code and safe reason; field validation remains inline. Messages clear automatically after seven seconds with no Dismiss button; new messages start a fresh interval, while idle lock polling cannot revive expired notices. Long messages scroll inside the bar without moving the page. Tab navigation focuses its tab, without outlining the page heading. Password, recovery, payment approval and Receive QR use dialogs in the same main window and trusted UI. Phrase backup is a read-only display, with numbered words, an explicit Copy phrase button and normal text-selection copying. Setup also supports Copy phrase. Normal copy/paste and the native context menu are available throughout the UI; no separate prompt process or one-use UI channel is involved. Existing profiles keep their keys and encrypted data; older vaults require phrase recording once in a main-window dialog under the new policy. See [the current interface and evidence](docs/WALLET_STATUS.md), [phrase recovery](docs/PHRASE_RECOVERY.md) and [recovery instructions](docs/RECOVERY.md).

[Authenticated phrase-backup behavior and evidence](docs/PHRASE_BACKUP.md) documents the Settings action and first-run import checks. The historical Electron sandbox prerequisite applies only to retained legacy tests; see [CI_DESKTOP.md](docs/CI_DESKTOP.md). Current Wails evidence is separate in [PORTABLE_GO.md](docs/PORTABLE_GO.md).

[Historical Electron interface evidence](docs/ELECTRON_INTERFACE.md) applies only to the retained legacy runtime. [The Wails Go migration](docs/PORTABLE_GO.md) describes the new trust boundary and its separate acceptance evidence.

The implemented hardening and its exact test scopes are tracked in the [hardening evidence checklist](docs/PRODUCTION_HARDENING.md). Outstanding implementation, public-network, installed-OS, soak and independent-review work remains in the [production-readiness checklist](docs/PRODUCTION_READINESS.md) and [release evidence](docs/STATUS.md).

Accounts and the local payment journal now use bounded pages, including large encrypted archives. Wallet tabs expose **Load older chain transactions** and **Load older local payments**. Their continuations expire on lock or context/generation change. TON traverses exact hash-linked archival transactions and Core traverses inclusive timestamp pages within their documented budgets. Incomplete or saturated queries remain explicit. See [history limits and tests](docs/HISTORY_PAGINATION.md).

Arbitrum incoming ETH, USDT0 and USDC history uses checked RPC transactions/receipts, with a bounded public Arbiscan candidate fallback when Blockscout and RPC address indexes are unavailable. Indexer amounts and token labels never supply wallet effects. Each wallet’s **Transaction history** heading has Refresh and Info icons; provider scopes and archival limitations are shown through Info. See [the history correction, navigation and test checklist](docs/ARBITRUM_HISTORY_AND_NAVIGATION.md).

## NEAR staking

Open a NEAR wallet, then its **Staking** tab. Select **AstroStakers**, `astro-stakers.poolv1.near` (the mainnet default), or **Atomic Nodes**, `atomic-nodes.poolv1.near`, from **Staking pool**. The selection applies to staking, unstaking and withdrawal; refresh staking state after switching pools. **Custom pool** keeps exact-contract entry available. Enter a whole-NEAR amount (`1` means 1 NEAR), choose **Stake**, review the prepared operation, then use **Review and confirm staking transaction**. The private Go-authored confirmation shows the exact pool, method, attached NEAR, 100 Tgas, effects and estimated fee reserve; your app password is required.

**Unstake amount** and **Unstake all** move stake into the pool's unstaked balance. **Withdraw all** returns available unstaked NEAR after the pool permits it, normally after four epochs. A precise number of hours is not guaranteed. Unstake and withdrawal attach zero NEAR but still require wallet NEAR for gas. Staked funds leave the available wallet balance; **Refresh staking state** queries this wallet's `get_account` state. Compounded rewards are included in staked balance; this method cannot identify a separate earnings amount. Failed reads remain unknown, and missing/failed downstream execution remains unresolved in the journal.

Supported pools are direct children of `poolv1.near` / `pool.near` on mainnet and `pool.f863973.m0` on testnet. Testnet requires an explicit pool; the mainnet address is never substituted. Namespace membership is not a contract audit or validator-performance guarantee. No external wallet or recovery-phrase import is needed. See [implementation, trust limits and evidence](docs/NEAR_STAKING.md).

```sh
make test-near-staking       # offline-after-dependency-setup security/race/UI/mutation checks
make test-near-staking-local # actual pinned sandbox + official staking-pool contract
make test-near-staking-gui   # uninstrumented Wails page on an isolated display/network
# Separate explicit public-testnet acceptance; fresh disposable root, capped funds:
make test-near-staking-testnet
```

Local-node tests require `npm ci --ignore-scripts --prefix tests/oracles/near` and `tests/oracles/near/install-sandbox.sh` first. The local fixture pauses validator proposals through the contract owner's official method: it proves real contract accounting, approvals, transfers and epoch-gated recovery, not validator election or reward performance. The public-testnet campaign is separate from ordinary tests and CI: it stakes exactly 0.01 testnet NEAR, caps cumulative fee reserves below 1 testnet NEAR, and resumes its encrypted disposable fixture under `.tools/near-staking-testnet/`. The command returns nonzero while funding or the real epoch wait leaves the full cycle incomplete; rerun it later to reconcile the original operations and withdraw. Never use real user secrets or fund committed public seed fixtures.

## Exchange accounts

Choose the provider in **Settings → Exchange** to configure separate Bybit, Binance or KuCoin credentials. The same selector in the main **Exchange** tab switches the active service. **Amount to spend** accepts positive plain decimals. Sell/deposit/withdraw use the selected asset’s precision; buy budgets use the selected market's actual quote-asset precision and current lot/minimum/maximum rules. Invalid values cannot start an economic API operation. Refreshing market metadata remains available; the backend still fetches fresh rules and requires exact confirmation for each operation. Binance uses explicitly limited IOC spot orders; unfilled quantity is canceled. KuCoin Classic spot trading and automatic internal transfers are explicitly unavailable; deposits and withdrawals from a sufficiently funded Funding account remain separate supported actions. Supported account modes, fee-payment settings and exact wallet/network routes are checked before each action. [Provider-specific requirements and limits](docs/EXCHANGE.md).

### Bybit

Open the main **Settings** tab, choose its **Exchange** tab, select your Bybit API region and use **Connect Bybit**. Enter the **API key** and matching **API secret** from a Bybit system-generated key only in the masked fields of the app dialog. The API key identifies the connection; the secret signs authenticated requests using HMAC. A key alone cannot authorize trading or withdrawals. “System-generated” refers to the key type created in Bybit, not a new wallet-generated credential; self-generated RSA keys are not supported. Credentials are stored in the encrypted local vault; the ordinary portfolio receives connection status and a key suffix. Configure only the required spot, account-transfer and withdrawal permissions, restrict the key to an appropriate IP, and whitelist the exact owned withdrawal addresses in Bybit. Withdrawals require a master-account key. Connecting or refreshing performs no trade or transfer. Deposit, Swap and Withdraw stay in the main **Exchange** tab.

Use a **Bybit Unified Trading Account**. This flow uses Funding and Unified balances; legacy Classic-only spot accounts are not supported.

Bybit deposits, spot swaps and withdrawals require their exact Confirm dialog in the unlocked, recovery-confirmed session, without repeating the app password. **Move to Unified** and **Move to Funding** submit the selected own-account transfer directly after fresh UID, permission and safe-balance checks; they show a result dialog rather than a confirmation dialog. Completed transfers, acknowledged pending requests and unknown outcomes retain their distinct states and original IDs. Connecting uses the current session and exact service/custody consent; Disconnect retains its authentication. Blockchain deposit confirmations are separate and accumulate as blocks are produced. Bybit account, whitelist and compliance restrictions still apply.

Bybit offers **Step-by-Step** and **Automatic Swap** subscreens. Step-by-Step opens five freely selectable steps. Click any step to use funds already held in the corresponding account, or return to Deposit to make another separately approved payment. Navigation alone never sends a request that moves funds:

1. **Deposit to Funding:** select the wallet network/account and asset. The authenticated Bybit destination, memo (or explicit absence), minimum and observed wallet balance load automatically when the selection changes. Enter the amount and use the compact **Deposit** button beside it to open the usual payment confirmation. Deposit rechecks fees and the destination before preparing the wallet payment. A changed address or memo stops preparation. Review the exact amount, native fee and destination, then press Confirm. The wallet sends that approved transaction and checks its original identity automatically, without another app-password prompt or repeated pending-confirmation dialogs. On-chain confirmation opens step 2 and shows an informational message.
2. **Funding → Unified:** select an asset row in **Bybit Funding and Unified balances**. Selecting or reselecting fills its full displayed Funding balance. The amount stays in the field during background refreshes; edit it if needed, then click **Move to Unified** beside it. A positive observed source balance enables the action without a separate availability-read prerequisite. Clicking Move checks fresh transferable funds, permissions and both account pools under the same Bybit UID before submission. The result appears in a Close-only dialog; failures appear in an error dialog. The selection includes venue-held assets independently of wallet support or the deposit asset. Older UNKNOWN transfers retain their original records; every new click creates its own distinct operation.
3. **Swap:** search Bybit's complete spot market list by asset, pair or symbol and choose **Buy** or **Sell**. Listings do not depend on assets held in your wallets or supported deposit networks. The app checks the exact base/quote pair, current price, precision, trading limits and Unified spend funds before enabling an order. Buy spends the market's actual quote asset; Sell spends its base asset. Approve the exact amount and slippage. Funding is not moved implicitly. Actual executions and fees must be verified before completion is reported. [Spot market identity, authorization and tests](docs/BYBIT_SPOT_CATALOGUE.md).
4. **Unified → Funding:** select an asset row in the balances table to fill its full displayed Unified balance. Edit the amount if needed and click **Move to Funding** beside it. It uses the same selection, fresh own-account checks and result-dialog behavior as step 2. This selection is independent of the deposit asset or last trade.
5. **Withdraw:** select any positive **Funding** asset row to fill the amount, including tokens such as SLP that are not yet tracked in your wallets. Select one of Bybit's actual offered networks with an owned destination in the same account group. An untracked supported ERC-20 contract offers **Enable token in wallet**, with the existing token verification and password dialog; reading routes or selecting a network never imports it automatically. Unsupported networks remain explicitly unavailable. Approve the inclusive debit and current fee. Withdrawal checks fresh safe Funding funds and never moves Unified funds automatically. Bybit completion does not independently establish destination-chain credit; refresh wallet history and balance.

Deposit, Funding → Unified and Unified → Funding show an **Asset / Funding balance / Unified balance** table listing every explicitly reported asset. Swap shows **Bybit Unified balances** with only **Asset / Unified balance**; Withdraw shows **Bybit Funding balances** with only **Asset / Funding balance**. The separate **Bybit assets and networks** catalogue stays hidden and performs no network-metadata reads until **Load Bybit assets and networks** is clicked on Deposit or Withdraw; compact balances still load automatically. Verified zero rows are hidden by default; **Show zero balances** reveals them. Unknown, unreported and debt observations remain distinct and visible. Unified's enumeration API reports nonzero holdings, so omitted assets stay unreported. Use **More assets** / **Previous assets** to page through large accounts. Wallet balances and transferable amounts are separate observations; unavailable values stay unknown. Observation gear controls are removed. Background reads preserve the form layout; explicit operation failures use the normal error dialog. Withdrawal actions still require an exact supported owned-wallet destination and fresh Funding availability. Bitcoin selection stays on Bitcoin. Background refreshes preserve selected networks, typed amounts, focus and scroll; changing pages or subtabs opens the destination at the top. All screens keep oversized content below the visible beginning, with vertical scrolling inside the workspace. ZEN on Base can match Bybit's **Base Mainnet** label only with the canonical full ZEN contract; a missing USDT/Base route stays unavailable. [Asset inventory, route matching and verification](docs/BYBIT_ASSET_INVENTORY.md).

Swap ends with **Recent swaps**, showing up to ten executed, unleveraged spot orders from Bybit's recent seven-day history, including partial fills and orders placed outside this app. The table shows pair, Buy/Sell direction, average execution price, gross executed amounts and UTC update time. Amounts and fee observations remain exact; reading history never retries or reconciles a payment.

**Automatic Swap** selects an owned deposit account/asset and an exact amount, then uses the same searchable **Spot market** catalogue as the manual Swap step, with an explicit **Buy / Sell** selector. Buy spends the market's quote asset and receives its base asset; Sell spends its base asset and receives its quote asset. The deposit asset must match that spending currency. Select the received asset's **Withdrawal network** and **Withdrawal wallet**, using the same owned-route choices as Step 5. The destination may be on a different network in the same account group—for example, deposit USDT on TON and withdraw purchased APT to the Aptos wallet. Bybit availability, exact asset/network identity, fees, limits and address-book eligibility are checked for the selected destination before Execute; unavailable or restricted routes remain blocked. All reported markets remain searchable; incompatible automatic routes are explained before Estimate is enabled. Changing the market, direction or withdrawal destination invalidates the old estimate without changing the manual Swap draft. Preview calculates the market estimate and applicable fees before Execute. Supported automatic routes use one live base/USDT or base/USDC spot market, including USDC/USDT; unsupported routes are refused before depositing. One exact workflow confirmation authorizes the five stages: deposit, Funding → Unified, spot swap, Unified → Funding and withdrawal to the explicitly selected owned address and network. The progress display advances only on verified success, including Bybit credit for the exact original deposit. Later amounts use that deposit's actual credited budget and the swap's verified proceeds after trading fees, without spending unrelated holdings. An error, ambiguous submission, expired approval or cancellation stops future stages; pending requests are checked by their original IDs and never resent. Automation runs only in the current unlocked session; lock, restart or close stops it while preserving every original operation. Inactivity locking pauses while the workflow is active and resumes with a fresh five-minute interval after completion or Stop; manual Lock and closing the app remain available. Unsupported routes, changed prices beyond the approved bounds and changed fees stop the workflow. The resulting executed swap appears in Recent swaps.

Deposit's **Refresh balances** sits immediately above its balances table. It starts a fresh exchange read even when wallet balance refreshes are running, and an explicit retry supersedes a pending inventory read. Progress and refresh failures appear in the status bar. Failed reads retain the last reported rows with a tooltip identifying the older observation; a successful retry replaces them with fresh balances. Selecting an asset remains available through the table without extra selection-instruction paragraphs.

Action balance reads use their exact purpose: internal transfers name the destination account, Unified → Funding requests its institutional-loan exit limit, and spot spending or Funding withdrawal do not name an unrelated destination account. The response's business-account identifier is diagnostic. Own-account responses remain bound to the exact authenticated API key, endpoint, account type and coin, even if the balance response does not echo a UID. A returned positive owner UID must still match the fresh API-key UID. Missing or invalid required balance fields produce specific safe `BALANCE_*` reasons; missing, malformed and mismatched owner information have separate codes. TON withdrawal selection compares the decoded USDT master address, accepting equivalent raw and friendly address formats. A failed withdrawal-balance read keeps valid networks visible and explains why the action is unavailable. [Request purposes, checks and HTTP-to-core regressions](docs/BYBIT_INTERNAL_TRANSFER_AVAILABILITY.md).

Encrypted records retain every original payment and exchange operation through lock/restart; changing the visible step sends no economic request. Fresh safe balances, current venue rules and authorization bound to each exact operation govern new requests. Earlier records remain stored without blocking current-funds actions or being resent automatically. No real secrets or mainnet payments are used by tests. [Earlier current-funds behavior and evidence](docs/BYBIT_CURRENT_FUNDS.md); [five-step background](docs/BYBIT_FREE_STEPS.md); [earlier wizard and address diagnostics](docs/EXCHANGE_WIZARD.md).

Connection status refreshes automatically; use the common **Refresh balances** control when needed. Step 5 shows up to ten recent withdrawal requests with their status, fixed refusal reason, original IDs and available transaction ID. Local rejected/UNKNOWN attempts remain visible, and records created directly in Bybit are included. The destination's Bybit address-book state shows listed, verified, new-address lock, not listed or unavailable. A newly saved address can be restricted for 24 hours when Bybit's New Address Withdrawal Lock applies. Adding an address alone does not prove it is currently eligible, and the API does not expose the global whitelist switch. [Withdrawal status, address checks and evidence](docs/BYBIT_WITHDRAWAL_STATUS.md).

An acknowledged Bybit request stays **pending** if its immediate status or fill record is not yet verifiable; that follow-up read does not mean the operation failed. The app checks the original ID without resending. Exact verified records establish completion; balance changes alone do not. Genuine refusals remain visible, and a lost acknowledgement produces an explicit uncertainty dialog. Recent-withdrawal statuses use one word with the full safe details under Info. Wallet transaction tables show an Explorer icon, abbreviated peer addresses with full-address hover, and single-line comments with full-text hover. [Cause, behavior and verification](docs/BYBIT_ACKNOWLEDGEMENTS_HISTORY.md).

Successful Funding↔Unified transfer records accept Bybit's documented pagination cursor, so valid status responses confirm the transfer without a false invalid-response warning. Exact request ID, asset, amount and direction checks still apply, including APT transfers.

**Move to Unified** initially fills the selected row's exact Funding balance and preserves the draft until another explicit selection or edit. Clicking Move checks current transfer availability; a reduced balance refuses the request rather than silently changing the amount. Older deposit or transfer status is not displayed as a wizard prerequisite. The app does not change Bybit compliance restrictions or treat an unknown original outcome as confirmed. [Independent steps, review handling and evidence](docs/BYBIT_FREE_STEPS.md); [earlier field-specific diagnostics](docs/BYBIT_CREDIT_RECORD_DIAGNOSTICS.md).

UAE withdrawals collect eight documented beneficiary fields through masked wallet dialogs and transmit them only to the selected UAE API endpoint. Türkiye, Kazakhstan, EU and Indonesia withdrawals remain gated before any funding transfer because their required questionnaires are not implemented. Unsupported or ambiguous asset/network routes stay unavailable; the existing wallets remain available. A lost withdrawal acknowledgment stays UNKNOWN because Bybit's record API cannot look up its request ID; the app never resends or replaces it automatically. A new explicitly approved current-funds withdrawal remains a distinct operation and does not cancel any earlier request.

The Exchange asset selector names the asset. Its **Token contract** identifies the token, while the separately labeled wallet address identifies your account. Ethereum USDT uses Tether's contract `0xdAC17F958D2ee523a2206206994597C13D831ec7`; that contract is not your receive address. ETH and supported USDT in the same Ethereum account use the same owned receive address, on the Ethereum network. Never use the token contract as a deposit destination.

The recovery phrase reconstructs wallet keys, including the Ethereum address used for USDT. It cannot restore Bybit API credentials, beneficiary data, exchange account access or the local exchange journal. See the [Exchange guide and evidence checklist](docs/EXCHANGE.md), [Settings layout and evidence scope](docs/EXCHANGE_SETTINGS.md) and [API contract](docs/BYBIT_API.md). Local unit, race, fuzz and mutation evidence passes in the documented scopes; private Bybit acceptance and funded deposit/trade/withdrawal roundtrips are **NOT_RUN**. No real credentials or mainnet funds were used during development.

## Automatic versioned releases

[The release workflow](.github/workflows/release.yml) runs on default-branch pushes or manual dispatch. The **build** job compiles/packages the one-file Go desktop once and checks its ELF architecture, version, embedded notices, dynamic dependencies and exact archive contents. The **release** job downloads that exact immutable artifact, verifies integrity and publisher provenance, and publishes one asset: **`cryptowallet-<version>-linux-amd64.tar.gz`**. Separate Go executables, launchers, JSON files, evidence archives and notices are not uploaded as release assets. The archive has four allowlisted root files: `cryptowallet`, `install-user.sh`, `cryptowallet.png` and `cryptowallet.svg`. Required redistribution notices remain embedded and printable with `--licenses`. GTK3 and WebKitGTK 4.1 are supplied by the operating system.

Publications are regular GitHub Releases without the **Pre-release** flag. Release name, tag, archive version and displayed app version always match. The workflow fetches all tags and increments above the greatest numeric version across both `X.Y.Z` and legacy `vX.Y.Z` tags, with [VERSION](VERSION) as a floor. A numeric version is consumed regardless of its old prefix; changing archive/UI implementation never resets numbering. New tags have no `v` prefix. Existing releases are left intact; failed builds create no release/tag and publication does not overwrite one.

[Wallet tests](.github/workflows/ci.yml) run independently and do not block development releases. Hosted jobs exclude legacy Electron tests and Go/frontend coverage collection/enforcement; the full local commands remain available. Release notes mark tests **NOT_RUN in the build workflow** and link the exact commit's checks. No scheduled soak workflow is enabled; `make test-soak` remains available manually. See [the build/publication pipeline](docs/RELEASE_PIPELINE.md).

The workflow authenticates the archive and release identity with GitHub OIDC/Sigstore before publication. The detached verification records are retained in an Actions artifact linked from the release notes, rather than extra release assets. Private repositories use the official toolkit's `skipWrite: true` mode and private Sigstore service, avoiding unsupported attestation storage and public transparency uploads. Signing or verification failure blocks publication. Local builds remain unsigned and need no publishing credentials. See [verification instructions](docs/BUILD.md) and [private-repository signing](docs/PRIVATE_RELEASES.md). The production acceptance gates remain separate.

## Security and recovery

The Go executable contains the UI, coordinator and signer roles, launched in separate processes with bounded inherited-pipe IPC. The wallet does not start Electron/Chromium. Its Go roles apply no syscall sandbox; its pinned Wails implementation also explicitly disables WebKitGTK's renderer sandbox, as requested. The trusted Wails UI/prompt and coordinator join the secret trust boundary because they handle entered credentials and displayed recovery words; generation in Go does not defend against a compromised trusted UI, operating system or display server. The unconfined signer must be trusted not to make unauthorized network calls. The previous seccomp-enforced network isolation property is deliberately absent in this owner-requested mode.

Go generates the root, verifies passwords/recovery words, validates exact plans and signs. Binary seeds, entropy and private/extended keys remain in the signer. Secret memory protections, Argon2id (256 MiB/3/4 default), XChaCha20-Poly1305 encrypted storage, authenticated sessions, exact approvals and recovery remain required. No secret logs, plaintext files, QR export or network requests are allowed. Clipboard export is limited to the explicitly authenticated backup **Copy phrase** action; clipboard history and other applications may retain it. See [native build security and evidence](docs/PORTABLE_GO.md), [vault format](docs/VAULT_FORMAT.md) and the [evidence checklist](docs/STATUS.md).

The original normative specifications remain [TASK.md](TASK.md), [ARCHITECTURE.md](ARCHITECTURE.md), [SECURITY.md](SECURITY.md), [BLOCKCHAIN_COMPATIBILITY.md](BLOCKCHAIN_COMPATIBILITY.md), [TEST_PLAN.md](TEST_PLAN.md) and [IMPLEMENTATION_PLAN.md](IMPLEMENTATION_PLAN.md). Their requirements are not an audit attestation.

Appearance defaults to **Light** with an **18 px** global font. Use **Settings → Appearance** to switch Light/Dark or choose 14–24 px; both the main window and private dialogs follow these settings. Only these public preferences are stored in `$XDG_CONFIG_HOME/cryptowallet/ui/appearance.json` (normally `~/.config/cryptowallet/ui/appearance.json`); no wallet secrets or browser storage are used. The selected Settings tab has a distinct color. On the locked screen, press **Enter** to open Unlock; Enter in its password field submits it. The storage-retry link has been removed. See [appearance behavior and checks](docs/APPEARANCE.md).

Horizen mainnet/testnet no longer appear as wallets or connection options. ZEN remains on Base at its [official ERC-20 deployment](https://horizen-2-docs.horizen.io/horizen-chain/tokens-and-gas/zen-token/). Existing encrypted Horizen descriptors, endpoints and payment history are retained and authenticated when opening older vaults; no funds or keys are moved.

# Bybit assets, networks and refresh continuity

Deposit, Funding → Unified and Unified → Funding show a compact **Asset / Funding balance / Unified balance** table containing the union of every explicitly returned Funding and Unified ledger asset, including debt/borrow observations. Swap shows only **Asset / Unified balance**, under **Bybit Unified balances**. Withdraw shows **Asset / Funding balance**, under **Bybit Funding balances**, with selectable positive Funding rows. Both-known-zero rows are hidden initially on the three-column pages; Swap hides verified Unified zeros and Withdraw hides verified Funding zeros. **Show zero balances** reveals them; unknown or unreported values are never treated as zero. Unified's omitted-coin API enumerates nonzero holdings; an omitted coin is not synthesized as zero. These tables are independent of the deposit asset and include assets without an executable wallet route. The separate **Bybit assets and networks** table is hidden by default. On Deposit and Withdraw, **Load Bybit assets and networks** explicitly fetches and displays it. Automatic balance refreshes request only the ledger until this opt-in; they do not enumerate coin/network metadata. The loaded table can refresh within that connection, and a changed connection clears the opt-in. Its rows list authenticated network metadata, deposit status and withdrawal status; a tooltip retains the full contract. Venue holdings do not establish a blockchain origin.

Funding enumeration uses `GET /v5/asset/transfer/query-account-coins-balance?accountType=FUND`. Unified enumeration uses `GET /v5/account/wallet-balance?accountType=UNIFIED`, followed by exact sorted batches of at most ten coins for transferable observations. Only these narrowly validated read schemas were added to HMAC authorization. There are no new POST endpoints, member routing parameters or free-form URLs. Wallet, transferable and safe withdrawal availability are different observations. Missing amounts are never synthesized as zero; execution continues to use the existing fresh safe-balance and exact consent checks.

Each ledger snapshot is bounded to 4096 entries per account pool and cached for ten minutes. A foreground economic action invalidates the snapshot so its follow-up refresh obtains new ledger observations. Opaque pagination cursors bind one superseding snapshot, connection, endpoint, UID, credential and session epoch. Pages contain at most 32 assets and 512 network records. Previous/More replaces the displayed page; it does not create an unbounded public view. Ledger and network observation times are separate. Pool failures, unknown metadata and incomplete owned-wallet links are explicit, and authenticating a different connection invalidates the old inventory. Refreshing never prepares, approves or submits an operation.

Deposit parsing ignores withdrawal-only fields. Malformed unrelated named networks no longer invalidate a safe selected route. An unnamed/malformed identity can be ignored only when independently valid network/contract evidence proves it foreign; ambiguity affecting the selected route still refuses. Duplicate IDs, wrong contracts, absent selected identities and unknown destinations remain blocked. Canonical ZEN on Base accepts Bybit's reviewed `BASE` / `Base Mainnet` naming with full contract `0xf43eB8De897Fbc7F2502483B2Bef7Bb9EA179229`. A six-character deposit-response suffix cannot replace that full-contract check. USDT on Base stays unavailable when Bybit reports no exact route; holding it in a wallet does not establish venue support. Native Bitcoin accepts only its exact BTC mainnet route, excluding Lightning and wrapped/testnet alternatives.

Read-only deposit, inventory, balance and withdrawal-route requests can be canceled when navigation or foreground work supersedes them, without ending the signer session or canceling economic operations. Connection, deposit, inventory and spot reads have no observation gear controls. Their asynchronous state never inserts a long inline status paragraph or shifts editable controls. Inventory refresh failures appear in the status bar; other explicit read/action failures retain their safe error dialogs. Stable public node identities, immutable snapshot comparison and stable event callbacks update changed observations while preserving drafts, input/select DOM, focus, caret and scroll. Page changes and Exchange/Settings/wallet subtab changes reset the workspace's horizontal and vertical offsets before painting the destination; observation refreshes on the same subtab preserve them. The document and root stay within the viewport, with vertical scrolling in the workspace. Tall welcome cards grow downward instead of being centered above the reachable scroll area. Fresh option, disabled, error and backend-value changes still render.

Deposit places **Refresh balances** directly above **Bybit Funding and Unified balances**. Clicking it preempts an unrelated streaming wallet balance read, or queues the refresh until another noninterruptible background read finishes. An explicit retry cancels and supersedes the previous inventory observation. A current exchange response can publish while unrelated wallet observations run. Transport failures and incomplete Funding/Unified enumeration retain the previously reported table rather than replacing known holdings with an empty result. Retained balance tooltips identify the older observation, and obsolete pagination stays disabled until a fresh snapshot succeeds. The status bar reports progress, a safe failure code/reason, or successful completion; raw provider responses never appear. Fresh successful empty observations can clear the table. Table selection does not require extra instruction labels in transfer or withdrawal pages.

Own Bybit Funding↔Unified transfer buttons submit the selected amount directly. Both fresh account observations must match the API key's UID, exact coin and account types, permission and safe source availability. The signer retains exact session, digest, expiry, durable preparation and one-use POST authorization, with no confirmation dialog for these internal transfers. A returned result opens a Close-only notice; failures and lost acknowledgements use the existing safe error/uncertainty dialogs. Deposit, spot-trade and withdrawal approvals retain their existing behavior. Result dismissal cannot retry a transfer.

In steps 2 and 4, users select a radio-marked asset row directly in the balances table. The separate asset dropdown is removed. Selecting or reselecting fills the exact balance from the corresponding Funding or Unified column. The amount field is compact with its Move button on the right. Background refresh preserves the selected coin and the amount, including user edits or a cleared field. A current positive source ledger observation enables Move without a separate paged availability read. Unrelated pages, read failures and legacy options callbacks cannot erase or replace that draft. Known zero or unknown source observations disable Move without deleting the input. A changed connection, session or economic operation invalidates the selection. Transfer execution checks fresh transferable funds, permissions and same-UID account identities before any POST; the displayed ledger balance never grants transfer authority.

Deposit has a compact amount field and Deposit button, with no maximum action or background maximum quote. Explicit Deposit obtains fresh fees and exact confirmation. Ordinary wallet Send retains its existing Max and read-only fee preview.

In Withdraw, any positive Funding row can be selected, including an untracked token such as SLP. Selection fills the exact table balance and reads the selected coin's actual exchange networks and safe Funding amount. The network must be selected explicitly. A supported untracked ERC-20 route offers **Enable token in wallet** using the existing exact-contract verification and password approval; route reads and network selection cannot import a policy or submit a withdrawal. After tracking, a fresh read must resolve the actual registered asset and owned destination. Withdrawal-only lookup does not widen deposit or swap asset policies. Ethereum is offered only if Bybit reports its exact supported route; Ronin-only SLP remains unsupported. Before POST, fresh UID, permission, contract, fee and safe Funding checks can refuse a changed route without sending the prepared withdrawal.

## Automatic Swap and recent executions — 2026-11-29

Bybit alone has **Step-by-Step** and **Automatic Swap**. Automatic Swap searches
the same complete live Spot market catalogue as manual Swap, with an independent
Buy/Sell choice. Buy binds quote-asset spending to base-asset receipts; Sell binds
base-asset spending to quote-asset receipts. The selected deposit asset must match
the spending currency. Automatic execution still quotes a single supported live
base/USDT or base/USDC market between assets in the same owned account group,
including both directions of USDC/USDT. Unsupported routes remain visible in the
search results with an explanation before an estimate can execute. Market and
direction changes invalidate the quote; active workflow selections cannot change.
The selected symbol and side pass through the quote, approval and original order.
**Withdrawal network** and **Withdrawal wallet** select the received asset's
destination independently of the deposit network, using Step 5's exact owned
route choices. For example, USDT deposited from TON can buy APT withdrawn to an
owned Aptos wallet. Selection reads Bybit's actual route and exact address-book
eligibility; unavailable, unverified or newly locked addresses cannot enable an
estimate. The selected address is shown only after a matching wallet is chosen.
Route identity, withdrawal availability, precision, fees, limits, master-key
permissions, account mode, region and verified address-book eligibility are
checked again before preparation and withdrawal. Existing received-asset Funding
holdings are not required before the swap and never expand its budget.
The estimate includes network/trading/withdrawal fees and a minimum received
amount; it creates no durable operation or reservation.

Execute prepares one exact deposit and requests one workflow confirmation.
The private signer capability expires after thirty minutes and binds the
deposit digest, credential/session, distinct source/target addresses and networks,
the selected Bybit withdrawal chain and asset contract, slippage, output and fee
bounds, and five ordered original operations. Required UAE beneficiary fields
are collected before that approval and reused only inside private workflow
preparation. Each stage keeps its existing signing, fresh availability and
durable one-use request checks. Original chain confirmation plus exact Bybit
credit establish the deposit budget; verified fills minus received-asset fees
establish the return budget. Existing unrelated holdings never supply a budget.

Pending stages only check their original IDs. Refusal, read error, ambiguous
submission, expiry, Stop or lock prevents later requests. Concurrent Execute,
Tick and Stop cannot create replacement operations. Declining initial approval
releases only this workflow's known unsigned deposit reservation, retaining the
cancelled record; signed/submitted originals remain untouched. A changed
credential is checked again after preflight and approval, before signing.
Automatic progress survives ordinary screen navigation in the current session,
but never resumes after lock/restart. The existing inactivity lock is unchanged.

Swap's bottom table lists up to ten actual unleveraged executed spot orders,
including partial fills and orders from outside the app. Four bounded pages of
fifty records cover Bybit's default seven-day history. Price is the reported
average execution price, amounts are gross base/quote fills, and time is the
order's last update in UTC. Unknown quote units remain explicit. History reads
do not change local operations or authorize requests. Automatic swaps appear
through this same provider history.

## Requirement and verification checklist

| Requirement | Regression evidence |
| --- | --- |
| All held assets, exact amounts, unknown versus zero | `bybit/inventory_test.go`, `walletcore/exchange_inventory_test.go`, `nativewallet/exchange_inventory_test.go` |
| More than 256 assets, bounded pages, superseded and foreign cursors | Core inventory pagination/scope fixtures |
| Narrow authenticated reads, no extra routing or POST authority | `bybit/inventory_authorization_test.go` |
| USDT metadata isolation, canonical ZEN/Base and BTC, unsupported Base USDT | Bybit projection/identity fixtures, exchange route tests, `walletcore/exchange_route_metadata_test.go` |
| Bitcoin source selection and late response continuity | `nativewallet/exchange_refresh_continuity_test.go` |
| Exact read cancellation without write cancellation | Supervisor/core exchange read fixtures and core inventory cancellation fixture |
| Explicit refresh during wallet reads, retry supersession, retained rows and status-bar failures | Native `exchange_inventory_refresh_test.go`; core inventory refresh/cancellation fixtures |
| Accessible full asset/network table and preserved live drafts | Frontend `exchange_inventory.test.tsx` and `exchange_refresh.test.tsx` |
| All five steps, returned zero assets and missing amounts | Core inventory fixtures and `nativewallet/exchange_stablecoin_steps_test.go` |
| Unified-only Swap balances; three columns on other steps; network catalogue only 1 and 5 | Native inventory and frontend balance fixtures |
| No observation gear controls; compact amount/action rows and stable form geometry | Frontend `observation_status.test.tsx`, `exchange_deposit_layout.test.tsx`, `exchange_transfer_selection.test.tsx`; native refresh-continuity fixtures |
| Positive ledger selection, retained draft and fresh execution checks | Native `exchange_transfer_lifecycle_test.go`; core/native `exchange_transfer_options_test.go` |
| No deposit maximum action or background maximum read | Native deposit-action and frontend deposit-layout fixtures |
| Row selection, reselect maximum and default zero filtering | Native `exchange_row_selection_test.go`; frontend transfer-selection fixtures |
| Arbitrary Funding token selection, explicit tracking, real owned routes and stale callback rejection | Native `exchange_withdraw_coin_test.go`; core `exchange_coin_withdraw_test.go`; signer receiving-asset fixtures |
| Direct own-account transfers, UID checks and result/error dialogs | Signer/core `exchange_transfer_test.go`, native `exchange_transfer_feedback_test.go` |
| Optional full network inventory, automatic ledger-only reads and connection reset | Native `exchange_inventory_lazy_test.go`; core inventory metadata-call and strict flag fixtures |
| Five ordered automatic stages, one consent, actual net proceeds, replay/stop/credential guards | Signer/walletsigner/core/native `exchange_automatic*_test.go`; frontend `exchange_automatic.test.tsx` |
| Independent owned withdrawal network/wallet, live eligibility, immutable source/target and cross-network execution | Native/core/signer `exchange_automatic_destination_test.go`; disconnected Wails Automatic Swap campaign |
| Ten recent executions, partial fills, exact units, bounded pages and credential scope | Bybit `spot_history_test.go`; core `exchange_spot_history_test.go`; native/frontend recent-swap fixtures |
| All screens retain reachable top/bottom at small sizes and large fonts | Frontend `workspace_scroll.test.tsx` and subtab navigation fixtures; standalone WebKitGTK geometry probe |
| Main account remains visible after scrolling Exchange | Frontend navigation roundtrips; strict three-trip Wails Exchange campaign without corrective scrolling |

The fixtures use synthetic private API responses and owned descriptors. Real account acceptance and funded roundtrips remain **NOT RUN**; no real credentials, local user vaults or mainnet payments are used.

Primary contracts: [Funding/all-coins balances](https://bybit-exchange.github.io/docs/v5/asset/balance/all-balance), [Unified ledger balances](https://bybit-exchange.github.io/docs/v5/account/wallet-balance), [safe single-coin balances](https://bybit-exchange.github.io/docs/v5/asset/balance/account-coin-balance), [coin metadata](https://bybit-exchange.github.io/docs/v5/asset/coin-info), [deposit addresses](https://bybit-exchange.github.io/docs/v5/asset/deposit/master-deposit-addr), [Horizen token addresses](https://docs.horizen.io/vela/reference/token-addresses/).

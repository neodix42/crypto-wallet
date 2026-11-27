# Bybit assets, networks and refresh continuity

All five Exchange steps show the union of every explicitly returned Funding and Unified ledger asset, including zero balances and debt/borrow observations. Unified's omitted-coin API enumerates nonzero holdings; an omitted coin is not synthesized as zero. This is independent of the deposit asset and includes assets without an executable wallet route. Every row lists the authenticated coin catalogue's network, deposit status and withdrawal status; a tooltip retains the full contract. Venue holdings do not establish a blockchain origin. This table replaces the earlier USDT/USDC-only summary and appears below action controls.

Funding enumeration uses `GET /v5/asset/transfer/query-account-coins-balance?accountType=FUND`. Unified enumeration uses `GET /v5/account/wallet-balance?accountType=UNIFIED`, followed by exact sorted batches of at most ten coins for transferable observations. Only these narrowly validated read schemas were added to HMAC authorization. There are no new POST endpoints, member routing parameters or free-form URLs. Wallet, transferable and safe withdrawal availability are different observations. Missing amounts are never synthesized as zero; execution continues to use the existing fresh safe-balance and exact consent checks.

Each ledger snapshot is bounded to 4096 entries per account pool and cached for ten minutes. Opaque pagination cursors bind one superseding snapshot, connection, endpoint, UID, credential and session epoch. Pages contain at most 32 assets and 512 network records. Previous/More replaces the displayed page; it does not create an unbounded public view. Ledger and network observation times are separate. Pool failures, unknown metadata and incomplete owned-wallet links are explicit, and authenticating a different connection invalidates the old inventory. Refreshing never prepares, approves or submits an operation.

Deposit parsing ignores withdrawal-only fields. Malformed unrelated named networks no longer invalidate a safe selected route. An unnamed/malformed identity can be ignored only when independently valid network/contract evidence proves it foreign; ambiguity affecting the selected route still refuses. Duplicate IDs, wrong contracts, absent selected identities and unknown destinations remain blocked. Canonical ZEN on Base accepts Bybit's reviewed `BASE` / `Base Mainnet` naming with full contract `0xf43eB8De897Fbc7F2502483B2Bef7Bb9EA179229`. A six-character deposit-response suffix cannot replace that full-contract check. USDT on Base stays unavailable when Bybit reports no exact route; holding it in a wallet does not establish venue support. Native Bitcoin accepts only its exact BTC mainnet route, excluding Lightning and wrapped/testnet alternatives.

Read-only deposit, inventory, balance and withdrawal-route requests can be canceled when navigation or foreground work supersedes them, without ending the signer session or canceling economic operations. Stable public node identities, immutable snapshot comparison and stable event callbacks update changed observations while preserving drafts, input/select DOM, focus, caret and scroll. Actual page changes reset the workspace's horizontal and vertical offsets before painting the destination; same-page refreshes preserve them. Fresh option, disabled, error and backend-value changes still render.

Own Bybit Funding↔Unified transfer buttons submit the selected amount directly. Both fresh account observations must match the API key's UID, exact coin and account types, permission and safe source availability. The signer retains exact session, digest, expiry, durable preparation and one-use POST authorization, with no confirmation dialog for these internal transfers. A returned result opens a Close-only notice; failures and lost acknowledgements use the existing safe error/uncertainty dialogs. Deposit, spot-trade and withdrawal approvals retain their existing behavior. Result dismissal cannot retry a transfer.

## Requirement and verification checklist

| Requirement | Regression evidence |
| --- | --- |
| All held assets, exact amounts, unknown versus zero | `bybit/inventory_test.go`, `walletcore/exchange_inventory_test.go`, `nativewallet/exchange_inventory_test.go` |
| More than 256 assets, bounded pages, superseded and foreign cursors | Core inventory pagination/scope fixtures |
| Narrow authenticated reads, no extra routing or POST authority | `bybit/inventory_authorization_test.go` |
| USDT metadata isolation, canonical ZEN/Base and BTC, unsupported Base USDT | Bybit projection/identity fixtures, exchange route tests, `walletcore/exchange_route_metadata_test.go` |
| Bitcoin source selection and late response continuity | `nativewallet/exchange_refresh_continuity_test.go` |
| Exact read cancellation without write cancellation | Supervisor/core exchange read fixtures and core inventory cancellation fixture |
| Accessible full asset/network table and preserved live drafts | Frontend `exchange_inventory.test.tsx` and `exchange_refresh.test.tsx` |
| All five steps, returned zero assets and missing amounts | Core inventory fixtures and `nativewallet/exchange_stablecoin_steps_test.go` |
| Direct own-account transfers, UID checks and result/error dialogs | Signer/core `exchange_transfer_test.go`, native `exchange_transfer_feedback_test.go` |
| Main account remains visible after scrolling Exchange | Frontend navigation roundtrips; strict three-trip Wails Exchange campaign without corrective scrolling |

The fixtures use synthetic private API responses and owned descriptors. Real account acceptance and funded roundtrips remain **NOT RUN**; no real credentials, local user vaults or mainnet payments are used.

Primary contracts: [Funding/all-coins balances](https://bybit-exchange.github.io/docs/v5/asset/balance/all-balance), [Unified ledger balances](https://bybit-exchange.github.io/docs/v5/account/wallet-balance), [safe single-coin balances](https://bybit-exchange.github.io/docs/v5/asset/balance/account-coin-balance), [coin metadata](https://bybit-exchange.github.io/docs/v5/asset/coin-info), [deposit addresses](https://bybit-exchange.github.io/docs/v5/asset/deposit/master-deposit-addr), [Horizen token addresses](https://docs.horizen.io/vela/reference/token-addresses/).

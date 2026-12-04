# Implementation and release evidence

## NEAR Intents insufficient source balance — 2026-12-04

The native NEAR provider returned valid fee data, but a requested one-NEAR
payment exceeded the source wallet's available balance. The adapter's raw
insufficient-balance error had been reduced to `PAYMENT_QUOTE_UNAVAILABLE`, and
the Intents UI incorrectly treated that prepayment rejection as uncertain.

Checked native amount/fee/storage shortages now produce
`NEAR_NATIVE_FUNDS_INSUFFICIENT`: “Not enough NEAR for the entered amount plus
network fees and required wallet storage. Reduce the amount or add NEAR.”
Sub-one-NEAR payments remain supported; no one-NEAR minimum is introduced.
Only an authored `INTENTS_SOURCE_PREPARE__...` failure before durable preparation
establishes that no payment was prepared or sent. The consumed quote is dropped
and the user can obtain fresh terms after editing the amount. Unknown, unstaged
or later failures retain their original payment and status/replay protection.

PASS: full NEAR race suite; coordinator integration using actual native NEAR
preparation and verified USDT storage, including affordable sub-one-NEAR sends,
one NEAR plus fees/storage, insufficient amount/fee/storage boundaries, malformed
provider data, zero payment records on failure and fresh-quote recovery.
PASS: Intents/payment-quote/IPC/private-dispatch/controller race checks,
including spoofed error text and uncertain original-payment preservation;
all Go packages compile; focused vet; 327 frontend tests; portable build and
atomic installation of repository `./cryptowallet`.
Evidence: `reports/intents-near-funds-{near-race,race,coordinator,errors,compile,vet,frontend,install}.log`.
Live diagnosis used public read-only state and preparation only; no mainnet
transaction was signed or broadcast. These changes add no automatic retry.

## NEAR USDT sends to new recipients — 2026-12-04

Reproduced the unregistered-recipient failure: the exact USDT contract returns
`null` for an address without token storage, and the old adapter rejected it
with an unclassified error. Fee previews converted that prerequisite into a
generic provider-estimation failure. The live issuer code/metadata remain the
reviewed USDT deployment; its observed storage minimum is 0.00125 NEAR.

Send now includes `storage_deposit` for the exact payment recipient before
`ft_transfer` in one transaction at the approved token contract. Each action has
fixed 30 Tgas; the aggregate native budget includes registration, the one-yocto
transfer attachment, fees and the sender's required account storage. Review and
fee preview display the recipient deposit separately in NEAR. Preflight checks
the current minimum and funds; registration-only refunds remain safe if another
sender registers the address first. Approval, original signed bytes and one-use
journal/reservation rules remain in force. Old single-action bytes are unchanged.

Typed public reasons now distinguish token/native funds, registration, storage
requirements, policy changes and unavailable observations. Actual malformed RPC
responses, HTTP rate limits and cancelled reads are tested without forwarding
provider bodies. The fee preview no longer adds a universal “Fee estimate
unavailable” prefix; genuine fee-provider failures keep their explanation.

PASS: full NEAR and native-controller suites; focused token/payment-quote races
across adapter, IPC, coordinator, signer, private dispatch and controller; all Go
packages compile; focused vet; 327 frontend tests; 14 coverage-harness tests;
portable build and atomic installation of repository `./cryptowallet`.
PASS: nine actual local operations, including a fresh recipient's two-action
registration/transfer and return, exact storage/balance/history checks, original
lost-ack recovery and independent official SDK byte/signature reconstruction.
PASS: 13 existing security mutants plus three recipient-registration mutants
(current minimum, native debit and exact receipt actions), with passing controls
and current stable source fingerprints.

Commands: `make test-near-tokens-local`; `./scripts/with-go.sh go test -race ./internal/chains/near ./internal/ipc ./internal/walletcore ./internal/walletsigner ./internal/nativewallet ./internal/signer -run 'NEP141|NEP145|NearToken|NEARToken|NEARUSDT|Sponsored|PaymentQuote' -count=1`;
`./scripts/with-go.sh python3 scripts/near-token-mutation.py`; `make install`.
Evidence: `reports/near-send-*.log`, `reports/near-tokens-local.json`,
`reports/near-token-mutation.json` and `reports/near-recipient-mutation.json`.
Funded mainnet acceptance and actual issuer-runtime execution remain separate
NOT_RUN gates; development used public disposable local fixtures only.

## NEAR mainnet default USDT — 2026-12-04

NEAR mainnet now lists USDT at `usdt.tether-token.near` with six decimals,
without importing a token. Its reviewed code hash is
`51tHbmQkA8qAi8c6MoUor5mCx6CnL6tZyC2sqQifKPZC`; only its exact raw `USDt`
metadata is normalized to the displayed `USDT`. Changed code, symbol or precision
remains unavailable. Existing imported policies and original UNKNOWN signed
operations remain encrypted and unchanged; phrase recovery restores the default
and the original wallet address. New sends use the current policy. History
supports the default plus all 32 imported policies and excludes unverified
tokens. Pricing uses exact identity and an observed USDT/USD conversion.
Signer, coordinator and UI continue to reject unreviewed NEAR token Exchange
routes. Existing Intents routes still require matching provider metadata.

PASS: read-only mainnet/testnet provider checks and the USDT deployment check at
mainnet block `227527852` (`HCtcrviu3opW2ntWs7vxixadBBxQZeXpV2VFzUzfc9sv`).
PASS: 327 frontend tests, TypeScript/Vite build, focused vet and portable build.
PASS: full NEAR race suite, focused signer/coordinator/controller token race
checks, and market-data/Intents route race checks. They cover exact default
transfers and registration, six-decimal Max with separate native charges,
changed metadata, password/consent rejection and retained historical policies.
The repository-wide `go test -timeout=20m ./...` passed the signer and all other
packages except two obsolete walletcore asset-count assertions. Those fixtures
now count 21 defaults and add only nondefault NEAR USDC; the complete Intents and
public-profile subset passes after correction, including all 240 reviewed pairs
(`./scripts/with-go.sh go test ./internal/walletcore -run 'Intents|PublicNetworkRegistry' -count=1`).
PASS: both NEP-141 policy/plan fuzz targets (5 seconds each); 13 compiling token
security mutants killed after passing their exact unmodified controls.
The additional default-USDT Exchange-guard overlay also fails its exact signer
regression when removed, with its unchanged control passing.
PASS: seven actual sandbox operations through the real signer and encrypted
journal, independently reconstructed by the official NEAR SDK: self registration,
two-way token transfers, final balances/history and original-only lost-ack recovery.
The sandbox and mutation reports both confirm stable source fingerprints.
Evidence: `reports/near-usdt-{public,local,build,mutation,vet,signer-race,fuzz-policy,fuzz-plan}.log`,
`reports/near-usdt-exchange-mutation.json`, `reports/near-tokens-local.json` and
`reports/near-token-mutation.json`. The full repository run and corrected subset
remain separately recorded in `reports/near-usdt-go.log` and
`reports/near-usdt-core-final.log`.

Reproduce the focused checks with `make test-near-tokens`; actual official FT
WASM execution with `make test-near-tokens-local`; public read-only checks with
`CRYPTOWALLET_PUBLIC_PROVIDERS=1 ./scripts/with-go.sh go test ./internal/chains/near -run 'TestDefaultNearProviderReadOnlyAcceptance|TestNEARUSDTDefaultReadOnlyAcceptance' -count=1 -v`.
Local execution uses the existing official six/eighteen-decimal FT fixtures,
not the mainnet Tether runtime. Funded public USDT transfer acceptance, a graphical
funded USDT workflow and issuer audit remain NOT_RUN. No real user secrets or
mainnet funds were used.

## Automatic Swap withdrawal destination — 2026-11-29

Automatic Swap now selects **Withdrawal network** and **Withdrawal wallet**
independently of the deposit wallet. It reuses Step 5's authenticated route
discovery within the same owned account group and checks the exact address's
Bybit eligibility before enabling Estimate. The selected target network,
address, asset and Bybit chain remain bound through the quote, approval and
five-stage execution. Fresh eligibility checks before deposit and withdrawal
stop changed or unavailable routes. Empty or unavailable pre-swap target
Funding does not block route selection or expand the actual proceeds budget.
An active swap keeps its immutable destination visible after observation expiry.
This replaces the earlier same-source-address restriction.

PASS: complete core and native suites; automatic-flow signer/private-dispatch
tests; focused core, native and signer race checks; vet; 312 frontend tests;
TypeScript; 43 GUI-harness tests; build-input checks and the portable build.
Synthetic regressions execute TON-USDT → APT and reverse Sell across distinct
owned networks, plus independent real signer/encrypted-journal flows. They
exercise wrong/hidden/foreign wallets, changed contracts/chains/addresses,
Bybit restrictions, stale callbacks, fee bounds and one-use stage authority.
Evidence: `reports/bybit-auto-destination-{core,native,signer,signer-race,vet,frontend,typecheck,harness,build}.log`.
PASS: actual focused offline Wails campaign, including visible withdrawal
network/wallet controls, precision validation, inert disconnected Estimate,
recent swaps, lazy inventory and all five manual navigation targets. The final
executable SHA256 is
`1551f69ef62acbcc4fea3192d8833d84144db6d5a57a1c1bddc722de35b67d05`,
with stable source fingerprint
`b1c86bdd3f520b5292a72e657f1bd59d94dd067ee543c9b4e327ff8a4f0809f9`.
Evidence: `reports/bybit-auto-destination-gui.json`.
Live authenticated acceptance and funded swaps remain NOT_RUN; no real user
credentials or funds were used.

## Searchable Automatic Swap market and direction — 2026-11-29

Automatic Swap now uses the complete searchable Bybit Spot market catalogue
and explicit Buy/Sell controls. Its catalogue and selection drafts are
independent of manual Swap. Exact base/quote identities determine spending and
receipts, and incompatible deposit/return routes disable Estimate with an
explanation. Market/direction edits or removed catalogue entries invalidate
quoted selections; active originals cannot be edited. Selected symbol and side
remain bound through the quote, approval and original order.

PASS: 312 frontend tests, TypeScript, complete core/native tests, focused races,
signer/private-dispatch automatic-flow regressions, vet, 43 targeted GUI-harness
tests, build-input checks and portable build. Three actual focused offline GUI
checks verify searchable empty-market handling, local BTC search, both direction
choices, precision guards, inert disconnected Estimate and manual navigation.
The final executable SHA256 is
`0229f331a2e8b8a076fc37a6bd7262bc0de5f51316f81bea1e9f0e2926a50b80`,
with stable GUI source fingerprint
`297814768569d243991eec66f49cd8ca487ce9f4b7f47facb2dc98b82f87e9c5`.
Evidence: `reports/bybit-auto-market-{go,race,signer,vet,build}.log` and
`reports/bybit-auto-market-gui.json`. Live authenticated quotes/trades and funded
Bybit acceptance remain NOT_RUN; no user secrets or real funds were used.

## Bybit Automatic Swap, execution history and scroll containment — 2026-11-29

Bybit has Step-by-Step and Automatic Swap. The latter previews one supported
same-address market route, obtains one bounded workflow approval and advances
five stages only after exact original confirmation/credit. Actual credited and
net executed amounts bound later requests. Errors, uncertainty, Stop, expiry or
lock halt further writes without replacement. Declining approval cancels only
the exact unsigned deposit reservation. Credential changes are checked again
before preparation, approval and signing. Recent swaps show ten executed spot
orders; the full network inventory waits for Load. Shared screen/subtab layout
keeps oversized content reachable through vertical scrolling.
[Behavior and regression mapping](BYBIT_ASSET_INVENTORY.md).

PASS: all ten affected Go packages, focused races across six packages, vet,
310 frontend tests, TypeScript, five existing Bybit client mutation checks,
build-input verification and the portable build. Signer fixtures perform real
Go signing/encrypted journaling for global/UAE five-stage flows with one consent;
core tests cover replay, cancellation, partial/net fills, credentials, bounds and
the resulting history row. `reports/bybit-automatic-verification.json` maps the
package evidence. The initial aggregate normal/race runs overlapped a frontend
rebuild and referenced removed generated asset filenames; final native/core
checks passed after the bundle was complete. Those initial overall exits are
retained as failures, not reported as whole-command passes.

PASS: thirty actual WebKitGTK geometry cases across five page types, three font
sizes and two window sizes. The earlier stylesheet reproduces six unreachable
welcome-page beginnings. `reports/workspace-scroll-webkit.json` and
`reports/workspace-scroll-before.json`; reproduce with
`/usr/bin/python3 scripts/workspace-scroll-test.py`.

PASS: three actual offline GUI checks of the final executable, SHA256
`729cc132d9c945b9f849253753858404d158fc44a5f940d46687ab412557c14f`,
with stable source fingerprint
`d7c2de2734627fe2196519912096ede54c94d1ff46e90158a55738bea6225cc8`.
The focused mode verifies five manual targets, default-hidden catalogue and
explicit Load, disconnected recent swaps, Automatic Swap fields/precision/inert
Estimate and return navigation. `reports/bybit-automatic-accepted-gui.json`;
reproduce with `scripts/with-toolchain.sh python3 scripts/wails-wallet-test.py
--automatic-swap-only --report-name bybit-automatic-check`.

Earlier GUI attempts retain their failures: punctuation/disabled-text OCR,
an offscreen quote-observation wait, and prose mistaken for an Execute control.
Harness fixes keep the original deadlines and assertions; 41 targeted harness
tests pass. The broader legacy Exchange GUI matrix/three wallet roundtrips was
not rerun to completion on the final harness and is not claimed as PASS.
Authenticated funded Bybit acceptance, installed OS/Wayland matrix and
independent review remain NOT_RUN; no user secrets or mainnet funds were used.

## Bybit internal-transfer status cursors — 2026-11-29

Funding↔Unified status reads now accept the documented nonempty pagination
cursor without weakening exact transfer validation. HTTP-through-coordinator
regressions cover APT/USDT in both directions and original-ID recovery without
resubmission. PASS: full affected exchange/core/native/IPC suites, focused races,
vet, five Bybit client mutation checks and portable build. Logs and scope are in
[the acknowledgement checklist](BYBIT_ACKNOWLEDGEMENTS_HISTORY.md).
Live authenticated account verification is NOT_RUN; no user secrets or funds
were used. Earlier release/GUI evidence below is historical.

## Bybit acknowledgements and compact transaction tables — 2026-11-04

Acknowledged Bybit requests remain pending through unverifiable asynchronous
follow-up reads instead of showing false failure dialogs. Genuine refusals and
lost acknowledgements remain explicit; exact identity/execution checks and
original encrypted records are preserved. Withdrawal status is one word with
Info details; wallet history uses Explorer icons, abbreviated peers and
single-line exact comments with full-text hover.
[Behavior and evidence checklist](BYBIT_ACKNOWLEDGEMENTS_HISTORY.md).
PASS: complete local aggregate/security suites and affected races/vet, 185
frontend checks, TypeScript, portable build and current-package CI routing/failure
checks. All 81 mutants in ten stable-source campaigns are killed; 7,703 hash
comparisons match 1,688 source files. Six initial actual offline GUI checks and
three final named-address follow-up checks have stable sources and match their
respective built executables. The final frontend also abbreviates valid NEAR
names beginning with words such as unknown/pending. Reload-feedback regressions retain
accepted results while preserving action/lock/lost-ack/stale-session failures.
Both jobs and every step in exact-source
[tests 41788836704](https://github.com/neodix42/crypto-wallet/actions/runs/41788836704)
pass for `85484b24fc442487948852bcee5433aec8f9ab8a`.
Authenticated funded Bybit acceptance is NOT_RUN.
Final Wails job 126437663043 in [tests 41788836704](https://github.com/neodix42/crypto-wallet/actions/runs/41788836704)
passes all 23 steps. Artifact 13304105425 independently verifies nine
source/binary-bound reports: 38 full GUI, five TON, seven recovery and nine
actual private-geth checks. All 2,468 Git blobs and the rebuilt UI fingerprint
match. The unchanged five-second native display probe is READY in 2.329 seconds,
with the same three probe hashes as the earlier failed candidate.
`reports/bybit-ack-final-hosted-gui/summary.json`.
Backend job 126437662830 passes all 25 steps. Artifact 13304038541 independently
verifies all 30 required gates, 81 semantic mutants/ten campaigns, 26 measured
fuzz targets, 13 actual local integrations and 24 recovered descriptors/eight
networks. All 9,095 recorded hash comparisons match 1,723 unique files from the
2,468 exact Git blobs, with zero mismatches.
`reports/bybit-ack-final-hosted-checks/verification.json`.
Final [build/release 41788836716](https://github.com/neodix42/crypto-wallet/actions/runs/41788836716)
and regular [release 0.1.56](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.56)
pass publisher/repository/source/tag/version/archive verification for
`85484b24fc442487948852bcee5433aec8f9ab8a`. The authenticated downloaded executable
passes three actual offline GUI checks with the final stable source fingerprint.
`reports/named-near-release/summary.json`, `published-summary.json`.
Initial `73b23db` release 0.1.55 passes publisher/source/archive and downloaded
GUI verification. Its Wails attempt fails before Xvfb readiness at the unchanged
five-second deadline; runtime security assertions and later GUI gates are
NOT_RUN. The same source/probes pass locally; no specific hosted stall cause is
established. Backend unit/security stages pass before the named-address follow-up;
incomplete/cancelled later gates are not PASS evidence.

## Bybit session approval, automatic reads and withdrawal status — 2026-11-04

The current owner update removes repeated Bybit operation passwords while
retaining exact per-operation approval in the unlocked session. Deposit addresses
load automatically after selection changes; redundant wizard refresh controls
are removed. Step 5 displays ten recent local/provider withdrawal requests and
exact owned-address book/verification/new-address-lock status. Explicit refusals
and UNKNOWN outcomes remain visible without automatic replay or fuzzy matching.
[Behavior and evidence checklist](BYBIT_WITHDRAWAL_STATUS.md).
PASS: complete local aggregate/security suites, 166 frontend checks, full affected
races, vet and portable build. All 81 compiling mutants in ten stable-source
campaigns are killed; 7,680 source-hash comparisons match 1,684 current files.
Six final actual GUI checks have matching current-source/executable fingerprints,
including automatic guidance, removed controls and recent-request presentation.
[Build/release 41780885403](https://github.com/neodix42/crypto-wallet/actions/runs/41780885403)
and [release 0.1.54](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.54)
pass publisher/repository/source/tag/version/archive verification for
`a6760cd480ed6bef6f58f092af6b19970bc26dbc`. The authenticated downloaded binary
passes three actual offline GUI checks with stable source, including automatic
guidance, removed refresh controls and recent-withdrawals presentation.
Wails job 126411912195 in [tests 41780885454](https://github.com/neodix42/crypto-wallet/actions/runs/41780885454)
passes all steps, with its nine exact-Git/binary-bound reports independently
verified. Backend job 126411912433 FAILS at Go's ten-minute cumulative signer
race timeout during production Argon2 work; no data race/assertion failure was
reported. Its partial artifact independently verifies 81 semantic mutants and
1,717 source bindings, but downstream interop/integration/fuzz/dependency/recovery/
crash gates were NOT_RUN. It is not complete CI PASS evidence.
The reported account's private rejection/cooldown cause and funded Bybit
acceptance remain NOT_RUN.

## Stablecoin balances and independent Exchange assets — 2026-11-04

The current owner update adds an always-visible USDT/USDC Funding/Unified
available-balance table and independent transfer/withdrawal asset selections.
A GRAM deposit must not prevent moving or withdrawing existing stablecoins.
Exact owned routes, safe available funds, fees and separate approvals remain.
[Behavior and evidence checklist](BYBIT_STABLECOIN_FUNDS.md).
PASS: full local aggregate/security, 163 frontend tests, 229 developer GUI-driver
checks, complete affected-package races, vet and portable build; all 81 mutants
in ten stable-source campaigns killed. Actual stable-source GUI campaigns pass
three dedicated and six appearance checks, including both stablecoin selections
in steps 2/4/5 and all five available-balance tables. The earlier failed viewport
assumption is retained separately.
[Build/release 41712718781](https://github.com/neodix42/crypto-wallet/actions/runs/41712718781)
and [release 0.1.53](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.53)
pass publisher/source/tag/version/archive verification for
`616e87183d19eb5ae932f4884b5c7d9157c28a42`. The authenticated downloaded binary
passes three actual stable-source X11 checks, including all five stablecoin
tables and six independent selections.
Wails job 126184658919 in [tests 41712718680](https://github.com/neodix42/crypto-wallet/actions/runs/41712718680)
passes all steps. Independently verified artifact 13271180032 contains nine
source/binary-bound reports: 38 full GUI, five TON, seven recovery and nine
actual private-geth checks. All five stablecoin tables and six USDT/USDC
selections are explicitly recorded. Both jobs and every step in that exact-source
test run succeeded. Backend artifact 13270987195 independently verifies all
30 report gates, 81 mutants/ten campaigns, 26 measured fuzz targets, 13 local
integrations and 24 recovered descriptors/eight networks. All 8,952 reported
source-hash comparisons match 1,704 unique exact-Git files, with zero mismatches.
`reports/exchange-stablecoin-hosted-checks/verification.json`,
`reports/exchange-stablecoin-hosted-checks/summary.json`.
Live authenticated funded Bybit acceptance remains NOT_RUN.

## Available-funds Exchange actions without old-operation waits — 2026-11-03

Latest owner policy: steps 2–5 use fresh safe available funds for each new
independently approved request. Older UNKNOWN/PENDING records remain intact
internally and do not block these actions. Removed original-deposit/pending-status
panels and manual checks; restored read-only tracking and amount suggestions
are corrected. [Behavior and evidence](BYBIT_CURRENT_FUNDS.md).
PASS: reported GRAM forms, draft/balance refresh and private current-funds
signer/backend/dispatch/vault tests, complete local regression/security suites,
full affected-package races, vet, build and six actual stable-source X11 checks.
All 81 semantic mutants pass in ten stable-source campaigns.
Both jobs/all steps in [tests 41706173377](https://github.com/neodix42/crypto-wallet/actions/runs/41706173377)
pass for `823477d4a729571e2d8094121bc16c8d26c0c6d8`. Independently verified
GUI artifact 13267682261 contains nine source/binary-bound reports, including
38 full GUI, five TON, seven recovery and nine actual private-geth checks.
Backend artifact 13266274349 verifies all 30 gates, 81 mutants, 26 measured fuzz
targets, 13 local integrations and 24 recovered descriptors/eight networks;
8,937 source-hash comparisons match 1,701 exact-Git files without mismatch.
[Build/release 41706173409](https://github.com/neodix42/crypto-wallet/actions/runs/41706173409)
and [release 0.1.52](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.52)
pass publisher/source/tag/version/archive verification and six actual checks on
the authenticated downloaded binary. These results precede the stablecoin
selection amendment. Live authenticated funded Bybit acceptance remains NOT_RUN.


## Five-step Exchange and route-independent spot candidates — 2026-11-03

The current amendment adds an explicit Unified → Funding step 4 and a
Funding-only Withdraw step 5. Reviewed pair candidates offer Buy/Sell only after
live spot listing/rule checks; spot reads/orders no longer require unrelated
network metadata. Withdrawal route identity remains strict. Old economic step
numbers are preserved and mapped separately to visible navigation.
[Behavior and acceptance checklist](BYBIT_FREE_STEPS.md).

PASS: 160 frontend checks, complete local aggregate/security suites, affected
full races including signer, vet and portable build. Current driver tests total
227; exact clipboard checks and directional step navigation retain strict
owned-window bounds. Actual public instrument reads confirmed GRAMUSDT,
ETHUSDT, ETHUSDC and USDCUSDT. Real signer tests verify exact independent
Unified → Funding approval, password failures, encrypted UNKNOWN recovery and
refusal to reuse transfer approval for withdrawal.

The final Wails job in [tests 41634158286](https://github.com/neodix42/crypto-wallet/actions/runs/41634158286)
passes for `17d2a32a7e86becca0e2d53d8097e2f9d1e12657`.
Artifact 13230848136 verifies all nine source/binary-bound reports: 38 full GUI,
five TON, seven recovery and nine actual private-geth checks. All five Exchange
steps are selected by directional labels, without requiring OCR of digits.
`reports/exchange-navigation-hosted-gui/summary.json`.
Both jobs and all steps in this exact-source test run succeeded. Backend
artifact 13231532327 SHA256
`495b32956566a168f3dd6b235e92ee8875fbe36247c50d7b9e32d20d641f92d0`
independently verifies all 30 report gates, 81 mutants in ten campaigns,
26 measured fuzz targets, 13 local integrations and recovery of 24 descriptors
across eight networks. All 8,870 source-hash comparisons matched 1,692 unique
files with zero mismatches. `reports/exchange-navigation-hosted-checks/verification.json`,
`reports/exchange-navigation-hosted-checks/summary.json`.
The preceding `61ee558` backend independently passed all 30 gates, but its
workflow remains FAIL from the later GUI number locator; the earlier `3d9f5e8`
workflow remains failed/cancelled. Neither is substituted for a full latest-run
PASS.

[Build/release 41634158316](https://github.com/neodix42/crypto-wallet/actions/runs/41634158316)
and normal [release 0.1.50](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.50)
pass publisher/source/tag/version/archive verification. Six actual checks on the
authenticated downloaded binary also pass with stable source and no financial
request. `reports/exchange-navigation-release/summary.json`,
`reports/exchange-navigation-published.json`.
Authenticated funded Bybit acceptance, full installed OS matrix and independent
external review remain NOT_RUN. No real secrets or automatic mainnet funds used.

## Free Exchange steps and review-state compatibility — 2026-11-03

Deposit, Funding → Unified, Swap and Withdraw are independently selectable
pages; navigation makes no economic request. Each action uses fresh verified
source balances with its own exact approval and durable original ID. Swap
spends Unified only; additional deposits keep old records and cannot replace
unresolved account payments. Numeric-string review states preserve all integer
0–3 meanings; unknown/null/empty states are not approved. Old original-deposit
status remains separate from an explicitly selected existing-funds action.
[Behavior, scope and evidence checklist](BYBIT_FREE_STEPS.md).

PASS: backend/signing/persistence/recovery/UNKNOWN protection, all 16 independent
controller cases and 160 frontend checks; complete aggregate/security, affected
full races including signer, vet and portable build. All 81 semantic mutants
in ten stable-source campaigns pass. Six actual stable-source X11 checks include
Swap → Funding → Withdraw → Deposit navigation with no financial request.
`reports/exchange-free-ci.log`, `reports/exchange-free-security.log`,
`reports/exchange-free-race.log`, `reports/exchange-free-appearance.json`.
Exact-source hosted acceptance and publication are NOT_RUN until recorded.
Live private Bybit acceptance remains NOT_RUN; no real profile or secrets used.

## Bybit credit-record diagnostics and Funding defaults — 2026-11-03

The wizard distinguishes a readable Funding balance from a verified original
deposit record. Suggested Funding debits now also respect safe availability
and wallet precision. Deposit IDs follow the documented opaque-string contract;
fixed field/matching diagnostics replace the generic invalid-response reason.
Identity/status/memo/fee and duplicate-send guards remain intact.
[Behavior, exact private-response limitation and checklist](BYBIT_CREDIT_RECORD_DIAGNOSTICS.md).

PASS: focused native/IPC/client checks, client and core races, all ten core
matching failures and 17 parser categories with fixed reasons and no debit.
Final portable build, affected aggregate races/vet, five client semantic
mutants and six actual stable-source X11 checks also pass.
Both jobs in [tests 41601762568](https://github.com/neodix42/crypto-wallet/actions/runs/41601762568)
pass for `fc85271195b5f52fdfca818e6f719998fef8cccb`. Desktop artifact
13214804818 verifies 38 full GUI, five TON, seven recovery and nine private-geth
checks with all nine report/source/binary bindings. Backend artifact
13216162374 verifies all 30 JSON gates, 81 mutants, full races/stress, 26 measured
fuzz targets, 13 local integrations and 24-descriptor recovery; 1,681 source
hashes match with zero mismatches.
`reports/bybit-credit-diagnostics-hosted-gui/summary.json`,
`reports/bybit-credit-diagnostics-hosted-checks/verification.json`.

[Build/release 41601762413](https://github.com/neodix42/crypto-wallet/actions/runs/41601762413)
and normal [release 0.1.46](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.46)
pass publisher/source/tag/version/archive verification. Six actual stable-source
checks on the authenticated downloaded executable also pass.
`reports/bybit-credit-diagnostics-release/summary.json`,
`reports/bybit-credit-diagnostics-published.json`.
The actual private record's rejected field remains BLOCKED pending the
non-secret record or updated reason; no credential/profile access is performed.

## Original Bybit deposit confirmation — 2026-11-03

The reported 6 GRAM transfer is linked and confirmed by public TON BOCs. The
wizard quietly reconciles its original operation and advances on chain delivery
to deposited-asset and Funding/Unified balances. Exact exchange credit remains
required before a Funding debit. TON sender/recipient transaction hashes are
separate from its external-message ID; documented optional Bybit review fields
and deposit-only metadata no longer block valid responses. Reported amount/fee
and a conservative transfer budget remain distinct. No replacement deposit or
automatic exchange debit is authorized.
[Diagnosis, behavior and evidence checklist](EXCHANGE_DEPOSIT_CONFIRMATION.md).

PASS: complete final CI, affected races, vet, portable build, all 81 security
mutants in ten stable-source campaigns and six actual stable-source X11 checks.

Both jobs in [tests 41518447785](https://github.com/neodix42/crypto-wallet/actions/runs/41518447785)
pass for `63577f77aadc5e2862be42fa01b7a416e4d3852a`. Digest-verified desktop
artifact 13177273441 passes 38 full GUI, five TON, seven recovery and nine actual
private-geth checks with all nine report/source/binary bindings verified.
Backend artifact 13179575218 passes all 30 JSON gates, 81 mutants, full
races/stress, 26 measured fuzz targets, 13 actual local integrations and
24-descriptor recovery; 1,678 exact-source hashes match with zero mismatches.
`reports/deposit-confirmation-hosted-gui/summary.json`,
`reports/deposit-confirmation-hosted-checks/verification.json`.

[Build/release 41518447774](https://github.com/neodix42/crypto-wallet/actions/runs/41518447774)
and normal [release 0.1.45](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.45)
pass publisher/source/tag/version/archive verification. Six actual checks on
the authenticated downloaded executable also pass source-stable.
`reports/deposit-confirmation-release/summary.json`,
`reports/deposit-confirmation-published.json`.
The earlier full local GUI attempt is FAIL on source stability despite its
38 passing steps; it is distinct from the final hosted acceptance. The user's
private Bybit credit and funded acceptance, physical OS/Wayland matrix and
independent review remain NOT_RUN.

## Bybit wizard and network/address metadata — 2026-11-02

Bybit now defaults to Deposit → Funding/Unified → Spot swap → owned-wallet
withdrawal. Refresh displays the authenticated deposit address/memo and wallet
balance; preparation rechecks that exact destination. Incomplete unrelated coin
network rows no longer block a valid selected route, deposit reads do not require
withdrawal-only limits, and exact HyperEVM display aliases remain distinct from
HyperCore. Per-step operation IDs resume from encrypted storage without replay.
[Behavior, failure diagnosis and evidence checklist](EXCHANGE_WIZARD.md).

| State | Evidence |
|---|---|
| PASS, final local aggregate/build | Final aggregate, 158 React checks, portable build and fixed-field diagnostic/canary tests. `reports/exchange-wizard-ci-complete.log`, `reports/exchange-wizard-final-build.log`. |
| PASS, authorization/recovery | Real encrypted wizard persistence/restart, one-use password/HMAC authority, exact budgets/owned routes and UNKNOWN retention; all four coordinator steps and hostile credit/address fixtures pass. Backend/client/vault races and final native/Wails races pass. `reports/exchange-wizard-policy-tests-v2.log`, `reports/exchange-wizard-final-focused.log`, `reports/exchange-wizard-race.log`, `reports/exchange-wizard-final-ui-race.log`. |
| PASS, final security | Complete stable-source security campaign and all 81 existing semantic mutants. `reports/exchange-wizard-security-complete.log`. |
| PASS, final scoped graphical | Six actual X11 Appearance/Bybit-cancellation/navigation/wizard checks on binary `19cd18aa…`, source-stable. `reports/exchange-wizard-final-appearance.json`. |
| PASS, final local graphical | All 38 full graphical workflows and six checks on the authenticated downloaded 0.1.44 executable pass source-stable. `reports/exchange-wizard-ocr-full.json`, `reports/exchange-wizard-published-v2.json`. |
| PASS, final portable recovery/execution | Final binary restores 24 descriptors independently and passes nine private-geth checks. `reports/exchange-wizard-recovery-final.log`, `reports/exchange-wizard-geth-final.log`. |
| PASS, first publication | Normal release 0.1.43/build 41496791072, authenticated archive/source/version and six actual published-executable checks. The first hosted Wails job in run 41496791295 is FAIL on an overlapping public OCR locator; the separately documented driver fix retains all exact clipboard assertions. |
| PASS, exact-source hosted desktop | Both jobs in [tests 41499890553](https://github.com/neodix42/crypto-wallet/actions/runs/41499890553) succeed for source `f8945c6a4f06a664abea70b88eda05fa72162420`. Desktop: 38 full GUI (including the wizard), five TON, seven recovery and nine private-geth checks. Digest-verified artifact 13170271527 and all nine source/binary report bindings verify. `reports/exchange-wizard-hosted-gui-v2/summary.json`. |
| PASS, exact-source hosted backend | Job 125464881202 passes all checks, including 81 semantic mutants, full races/stress, 13 actual local integrations, 26 executed fuzz targets and 24-descriptor recovery. Artifact 13169872925: all 30 JSON gates PASS, 1,671 source hashes matched, zero mismatches. `reports/exchange-wizard-hosted-checks-v2/verification.json`. |
| PASS, final publication | [Build 41499890530](https://github.com/neodix42/crypto-wallet/actions/runs/41499890530), normal [release 0.1.44](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.44), publisher/source/tag/version/inventory and downloaded archive bytes verify. `reports/exchange-wizard-release-v2/summary.json`. |
| NOT_RUN, external gates | Real Bybit account/region/IP/whitelist and funded acceptance. Physical OS/Wayland matrix and independent review remain external. No real user secrets or automatic mainnet funds were used. |

## Exchange tab and independent deposit preflight — 2026-11-02

The header icon opens a closable Exchange tab beside account names. Deposit
no longer runs spot balance/market/fee queries before obtaining its exact
network/address. Read failures preserve the stage and numeric Bybit reason;
wallet fee/reserve failures are classified before durable preparation. Existing
wallet consent, current password, signing and original-operation records remain.
[Behavior and evidence checklist](EXCHANGE_DEPOSIT_DIAGNOSTICS.md).

| State | Evidence |
|---|---|
| PASS, final aggregate/races/build | Complete aggregate, 156 frontend checks, affected full races, vet and portable Go build pass, including native fee/reserve diagnostics. `reports/exchange-deposit-tabs-test-ci-final.log`, `reports/exchange-deposit-tabs-race-final.log`, `reports/exchange-deposit-tabs-vet.log`, `reports/exchange-deposit-tabs-build-final.log`. |
| PASS, scoped graphical/security | Five actual X11 navigation/Appearance/Bybit-cancellation checks and the complete stable-source security campaign pass before the later fee-diagnostic follow-up. These remain scoped evidence; final-source reruns are separate below. |
| PASS | Final updated-source local security and five graphical checks pass. `reports/exchange-deposit-tabs-security-complete.log`, `reports/exchange-deposit-tabs-appearance-final.json`. |
| PASS, hosted predecessor | Both jobs in [tests 41473582648](https://github.com/neodix42/crypto-wallet/actions/runs/41473582648) and build/release jobs in [41473582647](https://github.com/neodix42/crypto-wallet/actions/runs/41473582647) succeed for source `567b275e87ae19cfcc9d43c6605bb76c49ffa1e1`, released as normal 0.1.42. This predates the wizard and does not certify private funded acceptance. |

## Deterministic-account recovery and error dialogs — 2026-11-02

Recovering an existing range succeeds without rewriting ciphertext; hidden
wallets and archived groups return, and missing network/index slots are staged
before persistence. Stored profiles, labels and original signed operations are
preserved. Foreground failures now use persistent operation/code/reason dialogs;
the status bar carries informational messages. [Behavior and checklist](DETERMINISTIC_RECOVERY_AND_ERRORS.md).

| State | Evidence |
|---|---|
| PASS, backend and process protocols | Full signer/walletsigner/core/native/prompt/bridge races, actual coordinator/signer recovery and restart, typed error transport, secret/body canaries and exact stale acknowledgement checks. `reports/account-recovery-backend-checklist.json`, `reports/account-recovery-actual-process-race.log`, `reports/account-recovery-error-native-final-race.log`. |
| PASS, local aggregate and build | Final `make test-ci`, portable build/managed installation, 153 frontend checks, TypeScript and 214 graphical-helper tests pass. The first aggregate's old supervisor assertion expected the newly preserved denial category to collapse to unknown; its corrected expectation retains all unknown-string canary checks. `reports/account-recovery-final-unit-v5.log`, `reports/account-recovery-cancel-build.log`, `reports/account-recovery-cancel-helpers.log`. |
| PASS, scoped actual recovery | Six uninstrumented recovery checks pass with stable sources on binary `b0bd995677c29cb0a4ca460397e648da98444025852fbd6afaf5d0d411187eb9`: existing recovery, persistent detailed invalid-range error, archived named-group recovery, exact native-copied address, cancellation and encrypted restart. `reports/account-recovery-dialogs-final.json`. The later 35-step full workflow below also executes the wrong-password case. |
| PASS, complete local graphical | All 35 full generated-root/fresh-copy/recovery workflows pass source-stable on binary `6aa6ee8d…`, including strict completed Bybit cancellation. `reports/account-recovery-full-v3.json`. Five TON checks and eleven account-menu/layout checks pass on earlier binary `b0bd9956…`; these remain scoped evidence, separate from final exact-source hosted TON acceptance. `reports/account-recovery-ton-final.json`, `reports/account-recovery-layout-v2.json`. |
| PASS, exact-source hosted desktop | Source `aea16d899ee233a5dc3d56570c0cecc7e5d4e198` passes desktop job 125208821140 in [run 41424837883](https://github.com/neodix42/crypto-wallet/actions/runs/41424837883): 35 full graphical, five TON, seven independent recovery and nine actual private-geth checks. All nine artifact reports, source/binary bindings and archive digest verify; unrecorded quotes are rejected with `REQUEST_DENIED`, no prompt and unchanged nonce/ciphertext. `reports/account-recovery-hosted-gui-v5/summary.json`. |
| PASS, publication and downloaded app | Normal [release 0.1.41](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.41) and [build 41424837829](https://github.com/neodix42/crypto-wallet/actions/runs/41424837829) match that exact source. Publisher/source/tag/version/inventory and published bytes verify. Seven additional actual recovery/error checks pass on its authenticated downloaded executable with stable sources. `reports/account-recovery-release-final-v5/summary.json`, `reports/account-recovery-published-v5.json`. |
| PASS, complete exact-source hosted checks | Both jobs in [run 41424837883](https://github.com/neodix42/crypto-wallet/actions/runs/41424837883) succeed on attempt 1. Backend job 125208821059 passes units/frontend/helpers, security, 81 semantic mutants in ten campaigns, full races/stress, independent interoperability, 13 actual local integration gates, 26 executed fuzz targets, signed USDT execution, dependencies, 24-descriptor recovery and crash/secret canaries. Artifact 13132907444 SHA256 `11079adacd22b8f370946d9b5da6a00a3f6950c04784345fed2118077bd0e981` verifies: all 30 JSON reports, all 17 declared stable snapshots, 1,651 source paths and producer references match exact source with zero mismatches. `reports/account-recovery-hosted-checks-v5/verification.json`. Failed/superseded runs remain distinct in the behavior checklist. |
| NOT_RUN, external gates | Real user profiles/secrets and automatic public-chain spending are never used. Funded public transactions, live exchange custody, full physical OS/Wayland matrix and independent review remain separate gates. |

## Account layout and Send validation — 2026-11-02

Account groups own a separate wallet subtab row; utilities retain parent context. Header icons/count, table refresh, one-row actions and concise balance formatting replace the prior layout. The account-row `+` chooses the next stored index; encrypted parent/wallet names and reversible archive actions use tab context menus. Exchange inputs use exact token/venue amount rules. Local exact-network and asset-precision validation gates quotes/preparation without changing signing authority. [Behavior and checklist](ACCOUNT_LAYOUT_AND_VALIDATION.md).

| State | Evidence |
|---|---|
| PASS, local controllers/frontend | Full affected races, eight-network/nineteen-default validation, four compiling semantic controls, 153 frontend checks and shared actual Go JSON contract pass. Source-specific logs and retained failed attempts are linked in the checklist. |
| PASS, aggregate/build/helpers | Complete final local aggregate, portable build/installation and 214 desktop helpers pass. |
| HISTORICAL CHECKPOINT, earlier targeted layout | Seven source-stable checks pass on an earlier binary: header/table, two-group nesting and addresses, ETH/Base/TON action rows, validation/Max alignment and Lock/Enter unlock. Earlier locator failures remain separate. |
| PASS, extended account/menu graphical | Eleven source-stable actual checks on `b0bd9956…` cover `+`, pointer/keyboard rename/archive, encrypted restart, hidden restoration, nonreuse of archived indices, Send/Exchange validation and field/action alignment. Later typed Bybit cancellation and current full workflows have separate final evidence above. `reports/account-recovery-layout-v2.json`. |
| PASS, encrypted backend and controls | Full affected backend races/vet, signed UNKNOWN preservation/restart, scoped/paged metadata and four compiling input-validation controls pass. Source-bound logs are linked in the checklist. |
| PASS, hosted CI/publication | Both jobs in [run 41424837883](https://github.com/neodix42/crypto-wallet/actions/runs/41424837883), authenticated normal release 0.1.41 and seven checks on its exact downloaded executable pass as recorded above. Dedicated account-menu/layout acceptance remains local evidence. |
| NOT_RUN, external gates | Funded public operations, full physical OS/Wayland matrix and independent review. |

## Arbitrum history and header controls — 2026-11-01

The reported Arbitrum index failure is reproduced as HTTP 403. A fixed-host, bounded Arbiscan candidate fallback now loads native ETH, USDT0 and USDC through the existing configured-chain transaction/receipt/effect checks. Index coverage stays explicitly incomplete. Utility navigation moves to header icons, wallets keep a separate tab row, token tracking uses a popup, trusted RPC configuration moves to Settings → Networks, and history scope uses Info beside icon-only Refresh. [Behavior and evidence checklist](ARBITRUM_HISTORY_AND_NAVIGATION.md).

| State | Evidence |
|---|---|
| PASS, local implementation | Final full local aggregate, portable build and managed installation pass. Full EVM/native/prompt/bridge races, 121 frontend checks, project TypeScript, 189 desktop helpers, protocol/parser fuzz and two compiling parser negative controls pass. The production-Go read-only public probe loads three checked transactions without user storage, signatures or payments. Source-specific logs and retained development failures are linked in the checklist. |
| PASS, actual graphical workflows | All 29 full generated-root/recovery app checks, seven actual clipboard workflows and focused token-popup (10), main-row-copy (3) and header/history/settings (11) checks pass on the final binary with stable sources. All five final TON-only recovery checks also pass with stable sources. Earlier failed/stale-source attempts are not acceptance. |
| PASS, exact-source hosted desktop | Source `89ad1e7c9aaa7f5d5d5fdd3ed55d73c8d61f1da6` passes the desktop job in [run 41299122249](https://github.com/neodix42/crypto-wallet/actions/runs/41299122249): 29 full graphical, 5 TON, 7 independent recovery and 9 actual private-geth checks. Artifact 13081395108 digest, all 9 JSON reports, exact source fingerprints/binary bindings and 1,521 source-file hashes verify. `reports/arbitrum-history-hosted-gui/summary.json`. Dedicated new layout/popup campaigns remain separately evidenced locally. |
| PASS, publication | Normal [release 0.1.36](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.36) and [build 41299122207](https://github.com/neodix42/crypto-wallet/actions/runs/41299122207) match exact source/tag/app version. Publisher/provenance, four-file portable inventory and published bytes verify; archive SHA256 `e6f62d0a874c99380295a1412c5f6f92937f31b69693bb928e2168ab039244a2`. `reports/arbitrum-history-release-final/summary.json`. |
| PASS, complete exact-source hosted checks | Both jobs in [run 41299122249](https://github.com/neodix42/crypto-wallet/actions/runs/41299122249) succeed on attempt 1: units/frontend/helpers, 81 semantic mutants across 10 campaigns, full races/stress, interoperability, 13 actual local integrations, 26 executed fuzz targets including the new public-index parser, and USDT/dependency/recovery/crash gates. All 30 JSON gates and 17 declared stable snapshots pass; 1,613 unique source paths and all producer hashes match exact commit objects. Artifact 13081870220 SHA256 `b40a68c4271cee7a6624a450b40fe769d18e6dbb8ceb8a05ce639cc2c6fa7c47`. `reports/arbitrum-history-hosted-checks/41299122249/verification.json`. |
| NOT_RUN, external gates | Funded public graphical workflows, independent index completeness authentication, the full installed physical OS/Wayland matrix and independent security review. |

## Parallel balances, TON profile recovery and pending dialogs — 2026-11-01

The main wallet now streams independent provider results from a bounded four-worker balance request. Shared authorities retain their rate controls; writes/prompts remain serialized and foreground work safely preempts reads. Exact TON profile recovery reuses/unhides stored identities and opens the requested wallet instead of leaving wallet ID 42 selected. Pending wallet operations appear in bounded dialogs with explicit original-operation actions and Later; encrypted records and duplicate-send reservations remain. [Behavior and checklist](PARALLEL_REFRESH_AND_RECOVERY.md).

| State | Evidence |
|---|---|
| PASS, focused implementation | Full model/core/supervisor races/vet, blocked actual HTTP sockets, four-worker/shared-host bounds, exact owned streamed results, partial-token observations, safe preemption and lifecycle tests pass. Real encrypted TON signer/core recovery and restart preserve original signed UNKNOWN bytes; exact native profile selection and full native races pass. Two compiling semantic controls independently kill removed progress ownership and worker limits. |
| PASS, complete local aggregate/build | Current units/frontend/helpers/stress, portable build and managed installation pass. Final helper suite: 168 tests. Pending dialogs pass complete native/prompt/bridge races, 114 frontend checks and bounded protocol fuzz. Original signed payments survive visibility changes with immutable bindings intact. |
| PASS, actual TON recovery | Five uninstrumented offline graphical checks pass with stable sources: fresh and existing original0 recovery, exact native-copied confirmation metadata and independent SDK address, automatic wallet selection and no duplicate tabs. The first failed OCR-prefix observation is retained separately; the final harness checks exact native text without glyph repair. `reports/wails-ton-recovery-final-candidate.json`. |
| PASS, lost prepare acknowledgements | All four preparation paths queue the local pending dialog even after lost replies, invalid previews or stale forms. Twenty-four focused race cases and the full native race suite pass; no signature, cancellation or retry is inferred from an error. |
| PASS, exact-source hosted desktop | Final source `7acef4b7e1e3217c704cafea018384c7a128ce30` passes [run 41286603695](https://github.com/neodix42/crypto-wallet/actions/runs/41286603695): 29 full graphical, 5 TON, 7 independent recovery and 9 actual private-geth checks. Artifact 13075932096 digest, source fingerprints and binary bindings are independently verified; both native-copied TON confirmations and SDK-oracle recovery/reopen pass with stable sources. `reports/parallel-refresh-hosted-gui/summary.json`. |
| PASS, complete hosted checks | Both jobs in the same run succeed on attempt 1: units/frontend/helpers, 81 semantic mutants/10 campaigns, races/stress, interoperability, 13 actual local integrations, 25 executed fuzz targets, USDT execution, dependencies/recovery/crash gates. All 30 JSON reports, all 17 declared stable snapshots and all 1607 unique reported source hashes verify; artifact 13076227474 SHA256 `bbb75e95ec5f0997d9a4a4f4539aedc42115ace4effaa08c466f02536d3b646c`. `reports/parallel-refresh-hosted-checks/41286603695/verification.json`. |
| PASS, publication | Normal [release 0.1.35](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.35) and [build 41286603694](https://github.com/neodix42/crypto-wallet/actions/runs/41286603694) match exact final source, tag and executable version. Publisher/source/provenance, four-file inventory and published bytes verify; archive SHA256 `4181119e8456dd14c548f42cc79c067e4c59c84bcccc55a748634db57abb3c20`. `reports/parallel-refresh-release-final/summary.json`. Earlier source `0d1c983`/release 0.1.34 are historical; the superseded CI cancellation is not final acceptance. |
| NOT_RUN, external gates | Actual graphical pending-operation selection, real user storage/secrets and funded public sends are not used. Full physical OS/Wayland matrix and independent review remain separate gates. |

## TON empty history and distinct wallet IDs — 2026-10-31

Public read-only checks reproduce the reported empty TON result. The supplied address is the same public key's separate subwallet-42 account, currently reported uninitialized with no transaction head; the earlier funded account uses subwallet 0. Their histories must remain separate. The empty page now points to original-profile recovery, and an empty native RPC page is checked against fresh account information, with exact-head retrieval when a head exists. [Diagnosis, behavior and checklist](TON_HISTORY_REFRESH.md).

| State | Evidence |
|---|---|
| PASS, diagnosis | Default TON Center identity/state/archival queries, independent TonAPI observations and production-Go public-key/profile comparison. Supplied identifiers stay in ignored reports. `reports/ton-history-refresh/`, `reports/ton-history-refresh-independent/`. |
| BLOCKED, additional index | TON Center v3 HTTP 403; not counted as an empty result. |
| PASS, final local implementation | Full TON/core races/vet, checked BOC-to-core pagination, typed GRAM/USDT refresh, same-key profile separation, scoped recovery guidance and actual local native/USDT TVM execution pass. Corrected complete `make test-ci`, portable build and managed installation pass. The first aggregate's diagnostic-source package-discovery failure is preserved separately; the probe now uses a non-package suffix. Detailed logs are linked in the checklist. |
| PASS, hosted desktop | Exact source `2431aa75259e521c2b48b45931293a49a78bf798` passes [run 41227873277](https://github.com/neodix42/crypto-wallet/actions/runs/41227873277): 29 full graphical checks, 4 TON checks, 7 recovery steps and 9 actual private-geth steps. Artifact 13052294039 digest, runtime binary binding and all 1453 private-geth source hashes are independently verified. Sources are stable. The successful-empty RPC/hint branch is a typed-controller test; actual TON GUI acceptance is offline. `reports/ton-history-hosted-gui/summary.json`. |
| PASS, complete hosted checks | Both jobs in the same run, attempt 1, succeed for the exact source: all current units/frontend/helpers, 81 semantic mutants/10 campaigns, races/stress, interoperability, 13 actual local integration gates, 25 executed fuzz targets, dependency/recovery/crash gates. Artifact 13053585961 matches SHA256 `3dd612d17357743c7d611718be8ba50cf07242ab328ddd125ca0954ec64d8182`; all 30 JSON reports pass and all 1587 reported source fingerprints match. Two additional local compiling semantic negative controls kill removal of exact-head/state bindings. `reports/ton-history-hosted-checks/41227873277/verification.json`, `reports/ton-history-negative-controls.json`. |
| PASS, publication | Normal [release 0.1.33](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.33) and [build 41227873335](https://github.com/neodix42/crypto-wallet/actions/runs/41227873335) match exact source, tag and executable version. Publisher/provenance, four-file portable inventory and published bytes are independently verified; archive SHA256 `7b65efb499924518a6afa5791edf678a2708b62656d5c350831382922568c267`. `reports/ton-history-release/summary.json`. |
| NOT_RUN, external gates | Funded public transfers, independent archival consensus proofs, full physical OS/Wayland matrix and independent security review. No user storage, secrets or public-chain spending are used. |

## Actual blockchain comments only — 2026-10-31

The reported NEAR staking paragraph was a locally generated description placed in the history Comment cell. Independent signed-Borsh tests prove it is absent from staking transaction data: `deposit_and_stake` uses `{}`, exact deposit/gas and an empty memo. History now uses only decoded chain comments, with no local memo fallback or generated action labels across adapters. Real NEP-141 and TON text remains exact; approval dialogs keep detailed intent. [Behavior and evidence checklist](TRANSACTION_COMMENTS.md).

| State | Evidence |
|---|---|
| PASS, focused | Native/model/webui and full adapter races/vet, all four staking action encodings and twelve SDK vectors, all nineteen asset comment-provenance checks, NEP-141 memo/bounds regressions and actual TON native/USDT execution pass. Source-specific logs are linked in the checklist. |
| PASS, complete local aggregate/build | Complete current units/frontend/helpers/stress, portable build and managed installation pass. `reports/history-comments-test-ci.log`, `reports/history-comments-build.log`. |
| PASS, publication | Normal [release 0.1.32](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.32), [build 41223417497](https://github.com/neodix42/crypto-wallet/actions/runs/41223417497), tag and binary version all match exact source `4138473c15d6c4aa989154c5eeabac424a1efa23`. Independent publisher/source/authenticated-payload and published-byte verification passes; one archive has exactly four required regular files and SHA256 `cfaa69dbc59855284991280badffcd746bcb815e5cf4163dba54458cb4b6da10`. `reports/history-comments-release/summary.json`. |
| PASS, exact-source hosted desktop | [Run 41223417608](https://github.com/neodix42/crypto-wallet/actions/runs/41223417608) succeeds for the Wails job at source `4138473c15d6c4aa989154c5eeabac424a1efa23`: 29 full graphical checks, 4 TON checks, 7 recovery steps and 9 actual private-geth steps all pass. Full/TON/geth snapshots are stable; runtime reports bind binary SHA256 `586dfc2032b10328687676aa8fa123ac67275cbd9a5a6c5a74d509ec1d8e923f`. Artifact 13052040298 matches SHA256 `ce78772334c80e1b0738456b9f99c2f3698b045a7bc1410f5c4a2034eaea8c1d`; producer/source fingerprints and all 1449 private-geth files match checkout. `reports/history-comments-hosted-gui/summary.json`. |
| PASS, complete exact-source hosted checks | Both jobs in [run 41223417608](https://github.com/neodix42/crypto-wallet/actions/runs/41223417608), attempt 1, succeed for `4138473c15d6c4aa989154c5eeabac424a1efa23`: current units/frontend/helpers, 81 mutants across 10 source-stable campaigns, full races/stress, interoperability, 13 actual local integration gates, 25 source-stable fuzz targets, USDT execution, dependency checks, 7 fresh-copy recovery checks and crash canaries pass. Downloaded artifact 13051368714 matches SHA256 `0bdc9b62755bbc5d55d8b973dc9c93d30bd4d66452164795890aa4f5cf75fe22`; all 30 JSON reports pass and all 1583 reported source files match checkout. `reports/history-comments-hosted-checks/41223417608/verification.json`. |
| PASS, public read-only | The matching reported 1.5 NEAR stake is independently observed through mainnet RPC with exact `{}` arguments, no memo, FINAL success and a complete successful receipt graph. Identifying details remain in the ignored local report; no signing or broadcast was performed. |
| NOT_RUN | A complete funded public stake/unstake/withdraw acceptance cycle, funded graphical workflows and independent external review. |

## Read-only Max, planned fees and dialog-only approvals — 2026-10-31

Max used final preparation and therefore recorded a PREPARED reservation; a second Max/preparation could fail on that same reservation. It now uses read-only planning. EVM quotes also respect the smaller confirmed/pending spendable balance. Exact ordered public-envelope serialization fixes quoted/reordered transaction payloads that broke TON validation and native plan digests. History has no action controls, and Send/Deploy open approval directly. Pending originals are resolved in dialogs, preserving exact identities and signed bytes. Fee estimates are debounced/cancellable and Max aligns with Amount. One displayed TON wallet ID replaces duplicate standard/encoded numbers without changing the account. [Behavior and evidence](MAX_AND_PAYMENT_DIALOGS.md).

| State | Evidence |
|---|---|
| PASS, focused | Backend/core/IPC and supervisor cancellation races/vet, exact ETH/TON RPC adapter quotes, controller all 19 asset/read-only/stale/hostile guards, dialog identity/cancellation and inert table/frontend checks pass. Public TON read-only Max succeeds; no user storage or signing is used. |
| PASS, final local aggregates | Complete current Go/frontend/helper/stress aggregate, dependency gates and 81 compiling semantic mutants pass with stable security snapshots. Nine real private-geth steps prove repeated Max/fee quotes create no record or signature and cannot authorize a send, then execute/reconcile one separately approved payment. `reports/max-dialog-test-ci-final-v2.log`, `reports/max-dialog-security-final.log`, `reports/max-dialog-deps-final.log`, `reports/portable-send.json`. The 81-mutant/private-node runs preceded the final native signed/unsubmitted dialog guard; complete units and focused native/coordinator/quote-mutant checks pass again after that fix. Existing dependency findings below remain disclosed. |
| FAIL, retained intermediate attempts | The first aggregate encountered intermediate public-envelope fixture errors, corrected before the complete frozen aggregate passed. The first full desktop run passed 13 steps and stopped at the new Amount/Max locator because public labels were not unique; alignment is not claimed by that failed run. `reports/max-dialog-test-ci-final.log`, `reports/max-dialog-wails-wallet-final.log`. |
| PASS, final actual token/Max desktop | Five final-binary X11 checks pass with sourceStable=true on `e4d2069e625fe0feec8088f4b4bd6f0c1289078107cb80f24c30fa9898a65cec`. Amount and Max bottom edges match exactly (0 pixels); blank-recipient Max has no authority or payment. Asset precision/hover, owned Receive, address-book validation and actual restart pass. `reports/wails-max-tokens-final.json`. |
| PASS, final actual TON desktop | Four final-binary X11 checks pass with sourceStable=true, preserving offline/unknown status, denied unfunded deployment, exact recovery profile and no invented approval/prepared operation on status failure. `reports/wails-max-ton-final.json`. |
| PASS, complete local protocols | All thirteen actual local chain gates pass, including NEAR native/token/staking and expiry, Aptos, TON deployment/USDT execution, EVM ERC-20/default-token runtimes and private geth. `reports/max-dialog-integration-final.log`, `reports/integration.json`. |
| PASS, publication | [Release 0.1.30](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.30) and [build 41206942700](https://github.com/neodix42/crypto-wallet/actions/runs/41206942700) pass independent publisher, exact source/version and archive verification for implementation `98ce4597581937e962b9c85d02a9e67f4c1f1c6f`. One four-file portable archive has SHA256 `8495c7aa9d98da2f073757815fb218441479e4b4ed221b6c868b8a77886f7108`; published binary version is 0.1.30. `reports/max-dialog-release-final/summary.json`. |
| PASS, complete local race/stress | Every current Go package passes race detection, followed by the separate fresh race-instrumented stress workload (47.211 seconds). `reports/max-dialog-race-final.log`. |
| FAIL, first hosted desktop | Exact `98ce459` graphical setup stops at private generated-phrase OCR before any completed GUI step: twelve ordinals and three grid rows are visible, but not every word is recognized. This is retained as a failure; build/publication and local targeted checks do not certify the full hosted workflow. [Run 41206942716](https://github.com/neodix42/crypto-wallet/actions/runs/41206942716). |
| PASS, corrected phrase test controls | A public narrow-glyph fixture reproduces the old full-width OCR error. The test now explicitly copies the disposable phrase to RAM after a fresh clipboard sentinel, validates its word count/checksum, and cross-checks each displayed word in its own cell. Tight padded multi-mode OCR uses only the complete pinned public dictionary, never the expected phrase; competing valid words, insufficient matches, wrong cells and invalid checksum fail. Fresh-copy eight-wallet recovery remains required. No secret words/pixels/hashes are retained. |
| PASS, corrected complete local desktop | All 29 actual X11 workflow checks pass with sourceStable=true on final runtime binary `e4d2069e625fe0feec8088f4b4bd6f0c1289078107cb80f24c30fa9898a65cec`: generated phrase display/copy/recorded-word verification, independent fresh-profile restore, authenticated numbered backup, normal clipboard, native/token views, exact Amount/Max alignment, address-book/restart and remaining settings/Exchange workflows. Producer SHA256 `52687ca3fd443a218af2e1a60df9777c3662babac8411f1d1a91195c6b04dc50`. The earlier failures remain failures. `reports/wails-phrase-corrected-full.json`. |
| PASS, final publication | Normal [release 0.1.31](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.31) passes independent publisher/source/version and exact four-file archive checks for final source `61c2267792f4ff77a6a25dcf3db64bb987430850` in [build 41208064210](https://github.com/neodix42/crypto-wallet/actions/runs/41208064210). Archive SHA256 `3b3928f94382887ea2389f525bf4370da992d2689b614628fadbde8474067ccd`. `reports/max-dialog-release-final-v2/summary.json`. |
| PASS, exact-source hosted desktop | [Run 41208064187](https://github.com/neodix42/crypto-wallet/actions/runs/41208064187), job 124557221369, succeeds for final implementation `61c2267792f4ff77a6a25dcf3db64bb987430850`: 29 full graphical checks, 4 TON checks, 7 independent-copy recovery steps and 9 actual private-geth send/quote steps all pass. Full/TON/geth source stability is true; runtime reports bind binary SHA256 `a7bfa3bc9d0c8aa0657012ccb6f9660f14acd920eb2d1f915280efe9c47532c6`. Downloaded artifact 13045083190 matches GitHub SHA256 `5c7cbcd0e0527360fab0046fa9f02555ca5cb3cd942305c987267448b273e2fb`; producer/source fingerprints and all 1447 private-geth source hashes match this checkout. `reports/max-dialog-hosted-gui/summary.json`. |
| PASS, complete exact-source hosted checks | Both jobs in [run 41208064187](https://github.com/neodix42/crypto-wallet/actions/runs/41208064187) succeed for `61c2267792f4ff77a6a25dcf3db64bb987430850`, attempt 1: current units/frontend/helpers, 81 security mutants over 10 source-stable campaigns, races/stress, interoperability, 13 actual local integration gates, 25 source-stable fuzz targets, USDT execution, dependencies, 7 fresh-copy recovery checks (24 descriptors/eight active networks) and crash canaries pass. Checks artifact 13046480432 has verified SHA256 `37a7bbfd751dab877085ee32a7cd320d7b0d51431037a2bcd1c218f9af656802`; all 30 JSON reports pass and 1581 reported source files match, with no mismatches. `reports/max-dialog-hosted-checks-61c2267-verification.json`. |
| NOT_RUN | Public funded/user-wallet spending, funded graphical history/pending/send workflow, complete physical OS/Wayland matrix, soak and independent review. |

## Direct deployment confirmation and removal of the Journal page — 2026-10-31

The reported deployment was an existing unsigned `PREPARED` operation. A second Deploy click attempted a new plan and correctly hit the internal duplicate-send reservation. The fix resumes the exact unsigned original and opens its ordinary confirmation dialog directly. Expired unsigned deployment previews can be cancelled/refreshed only by an explicit Deploy click. Signed/pending records keep their original identities. The later owner update above removes the original history controls and uses dialogs; this section records the earlier candidate. Settings no longer has a Journal page. [Behavior and verification checklist](TON_DEPLOYMENT_CONFIRMATION.md).

| State | Evidence |
|---|---|
| PASS, core/signing and presentation | Exact unsigned deployment reuse, expired-only unsigned refresh, immutable profiles, signed/pending refusal, fresh encrypted signer recovery and original-byte preservation pass. Full affected Go race suites and 112 React tests pass. Three additional isolated semantic mutants compile and are killed with passing controls. `reports/ton-deployment-resume-core-race.log`, `reports/ton-deployment-resume-signer-race.log`, `reports/ton-direct-confirmation-native.log`, `reports/history-dialog-controls.json`, `reports/ton-dialog-scoped-mutations.json`. |
| PASS, local aggregates | Current unit/helper/stress aggregate, 78 semantic security mutants, unchanged frontend coverage floors and dependency gates pass. Four actual TVM deployments succeed with 0.2 GRAM across both profiles and network contexts; two canonical-USDT executions pass. `reports/ton-dialog-test-ci-final.log`, `reports/ton-dialog-security-final.log`, `reports/ton-dialog-frontend-coverage.log`, `reports/ton-dialog-deps-final.log`, `reports/ton-dialog-ton-integration-final.log`. Existing dependency findings below remain disclosed. |
| PASS, actual desktop with scope | All 29 uninstrumented X11 checks pass with sourceStable=true on binary SHA256 `fefe84c1344f16f199340ec1453f71c834be8c34e93b2fd4071d9eb18737ffe6`, including the absent Journal tab and independent eight-wallet phrase restore under a different local password. A following literal-only correction labels existing signed-byte rebroadcast and read-only status progress truthfully; no retry/signing authority changes. Final focused/TON-graphical and exact-source hosted results follow separately. `reports/ton-dialog-wails-wallet-final.log`, `reports/ton-dialog-wails-wallet-summary.json`. |
| PASS, final wording and TON desktop | The truthful progress/rebroadcast correction passes the complete unit/helper/stress aggregate, full affected Go race suites and all three targeted semantic mutants again. Four actual TON checks pass on final binary SHA256 `eb6ce4ff7173eea9b2b2a257ae0662ca92093b49a89ab0b99e28a9794686e584`, sourceStable=true. `reports/ton-dialog-final-wording-test-ci.log`, `reports/ton-dialog-final-wording-race.log`, `reports/ton-dialog-scoped-mutations-final.log`, `reports/wails-ton-dialog-final.json`. |
| PASS, hosted desktop and publication | Exact implementation `aad1c2861d92d098115a48b8bdd4cddef70df9bb` passes all desktop-job steps in [run 41197985691](https://github.com/neodix42/crypto-wallet/actions/runs/41197985691): 29 full-app checks, four TON checks, seven independent-copy recovery steps, eight private-geth send steps, installer, fork security and archive verification. Downloaded artifact `13041568266` is bound to this commit/repository/run and has SHA256 `ef25142bff0e445bf5d12cec44191ef4f43c0a9adb95a838fdf7d9b45a9aa2f3`; source stability is true wherever reported. [Build/publication 41197985636](https://github.com/neodix42/crypto-wallet/actions/runs/41197985636) succeeds. Normal [release 0.1.29](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.29) passes independent publisher/source/version verification; its one four-file archive has SHA256 `270bd1e1792f9e1523c89c5a2c1c204c27ce0dbe899f34e9982241bc78c71d02`. `reports/ton-dialog-release-final/summary.json`. |
| PASS, complete exact-source hosted CI | Both jobs in [run 41197985691](https://github.com/neodix42/crypto-wallet/actions/runs/41197985691) finish successfully for `aad1c2861d92d098115a48b8bdd4cddef70df9bb`, without retries. Full units/frontend/helpers, semantic security, races/stress, interoperability, thirteen actual local-chain gates, all 25 executed fuzz targets, isolated USDT execution, dependency gates, recovery and crash canaries pass. Downloaded checks artifact `13041728399` is bound to that source/repository/run; its SHA256 is `64bf91b7ac27db4d38228c4f155414a91ac3c172d0ecfce25c5850a3e9294061`. Mutation/fuzz records report sourceStable=true. `reports/hosted-aad1c28/checks/`. |
| NOT_RUN | Actual funded history-action GUI, funded deployment of the supplied user account or any automated public/mainnet spending; full physical OS/Wayland matrix and independent review. |

## Default stablecoins, Max and TON provider correction — 2026-10-31

The current owner update adds eight exact mainnet token identities (nineteen assets across the unchanged eight networks), canonical TON USDT transfers, and Max in every Send form. Existing descriptors, ciphertext, promoted watch metadata and original signed operations remain intact. [Identities, behavior, limits and commands](DEFAULT_STABLECOINS.md).

| State | Evidence |
|---|---|
| PASS, EVM defaults | Current production-Go read-only checks validate all six added contracts; actual pinned runtimes execute twelve Go-signed out/back transfers on four owned EVMs with independent receipts/balances/history. Seven compiling new security mutants are killed with passing controls. `reports/stablecoin-production-go-readonly.log`, `reports/stablecoin-execution.json`, `reports/stablecoin-mutation.json`. |
| PASS, TON jetton scope | Actual TVM and official SDK match canonical USDT bytes/signatures, exact token effects, both immutable V5R1 profiles, first deployment, replay/expiry rejection and missing-trace UNKNOWN behavior. `reports/ton-usdt-tests-final.log`; final merged TON race/actual-TVM checks and typed size-sensitive Max tests pass. |
| PASS, HyperCore and valuation scope | Exact canonical USDC token 0/eight decimals, independent official SDK signatures at indices 0/1/127, per-token failure isolation, strict spot transfer and original-action reconciliation. New default identities enter rational USDT totals with named missing prices. `reports/stablecoin-hypercore-valuation.json` records its execution-time source snapshot; subsequent spendable-balance changes have separate evidence below. |
| PASS, Max and encrypted recovery scope | Focused race/vet checks cover native fees/reserves, full token amount with separate gas, TON attachment, Core order holds, unknown/duplicate rejection and unchanged existing UNKNOWN signed artifacts. Default UI/approval tests retain password checks and historical promoted policy bytes/ciphertext. `reports/stablecoin-max-planning.json`, `reports/stablecoin-defaults-focused.json`. |
| FAIL, retained public provider attempt | Complete read-only TON deployment preparation reaches HTTP 429 at fee estimation through TON Center; single-request estimation separately succeeds. No broadcast is attempted. `reports/ton-deploy-public-acceptance.log` and the retained second attempt remain failures. |
| PASS, corrected TON provider | Three full production-Go read-only identity/state/StateInit-fee/canonical-USDT probes pass with stable source hashes: `reports/ton-provider-final-readonly.json`. Official keyless TON Center uses single-use TLS connections and a shared completion-based quota lease; configured proxies/TLS/custom transports remain intact. The unqualified Orbs alternative was rejected and is absent from the product. Local TVM deployment succeeds with exactly 0.2 GRAM for both immutable profiles in mainnet/testnet contexts. No broadcast is attempted. |
| PASS, critical coverage and portable recovery | Final critical statement measurements: EVM 95.5%, TON 95.839% with actual TVM enabled, HyperCore 96.6%, prices 96.1%; no floor or exclusion is changed. Meaningful state/cursor/receipt tests correct the retained initial 87.6% TON failure. Final binary `15245e447239c4b04342f25eee9cd5ee62923ed4e09f8db8b2b58c888069eaf0` restores 24 descriptors across eight networks, passes ten disposable installer checks and eight actual private-geth send/restart checks. `reports/stablecoin-critical-coverage.log`, `reports/stablecoin-ton-coverage.log`, `reports/portable-phrase-recovery.json`, `reports/portable-install.json`, `reports/portable-send.json`. |
| PASS, final local acceptance | `make test-ci`, `make test-security-ci`, `make test-race-ci`, interoperability and dependency checks pass. All 25 fuzz targets execute with stable source hashes; all 13 real local protocol gates pass. All 86 compiling semantic mutants are killed with passing controls and stable sources. The final binary passes 29 complete uninstrumented X11 checks, including generated-root/fresh-copy recovery, ETH/USDT/USDC rows, Max recipient guidance, clipboard and address-book restart; four separate TON graphical checks pass. Full race includes the isolated stress package (56.932 seconds). `reports/stablecoin-test-ci-final.log`, `reports/stablecoin-security-final.log`, `reports/stablecoin-race-final.log`, `reports/stablecoin-final-fuzz-integration.json`, `reports/wails-wallet.json`, `reports/wails-ton-deployment-final.json`. |
| PASS with stated limits, dependency checks | Module verification, vet, actionlint, Go vulnerability scan and npm high-severity gates pass. The Go scan reports no reachable finding but one uncalled module vulnerability; signing-tool npm dependencies retain six moderate findings without an available fix. These tool findings and independent review are not silently treated as complete security acceptance. |
| FAIL, retained earlier attempts; corrected gates PASS | Initial TON coverage failed at 87.6%; meaningful storage/cursor/linked-receipt cases bring the final result to 95.839%. Earlier mutation runs correctly fail source stability when source/helpers change. The actual graphical driver caught an ETH/USDT-only selector whitelist and a Max explanatory tooltip mistaken for a private window; the exact USDC selector and moving the pointer before the unchanged capture guard correct those failures. The final 29-step run is source-stable. |
| PASS, hosted candidate and publication | Exact implementation `e382f06d42798fad6a77d9506c8404e9d2d39303` passes both [hosted test jobs](https://github.com/neodix42/crypto-wallet/actions/runs/41194378788) and [build/publication](https://github.com/neodix42/crypto-wallet/actions/runs/41194378639). Normal [release 0.1.28](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.28) has one four-file portable archive, verified publisher/source/version and archive SHA256 `fca97de515522408d52941321426a88766dbe0a60b1d2e7117d6d3e7e5d63656`. The complete combined Go/native coverage workflow remains NOT_RUN; four measured packages are not a global claim. These results precede the additional deployment-dialog fix above. |
| NOT_RUN / BLOCKED | Funded public stablecoin/TON deployment roundtrips, complete supported OS/X11/Wayland matrix, 24-hour soak and independent review. Base/Arbitrum public history-index HTTP 403 and private-index acceptance without a key remain separate blocked gates. |

## Current provider, Arbitrum, GRAM and TON activation update — 2026-10-30

Evidence applies to disposable roots and the stated local/read-only scope. No user profile or secret was used, and no mainnet transaction was broadcast. New canonical TON accounts use standard V5 subwallet 42; original funded V1 identities remain unchanged and explicitly recoverable. Native currency labels and new exchange pairs use GRAM; frozen `:TON` journal identities and old exchange operations are preserved. [Behavior, providers and limits](RPC_TON_ARBITRUM_VALUATION.md).

| State | Evidence |
|---|---|
| PASS, current provider reads | Production Go verifies FastNear mainnet/testnet identity, synthetic-unfunded balance, final block, protocol costs, gas price and absent-key denial; PublicNode Base mainnet/Sepolia identity and OP fee oracle; official Arbitrum mainnet/Sepolia identity, Nitro gas methods and canonical ARB proxy/implementation metadata. `reports/near-provider-live-full-readonly.log`, `reports/providers-live-readonly.log`. Shared providers remain trusted external assertions without a bundled SLA. |
| PASS, 11 actual local chain gates | Native NEAR, standard-token WASM cycles, staking cycle/expiry control, Aptos validator/rotation, retained historical DCR simnet, TON transfer and both V1/42 zero-outgoing deployments on the actual TVM, Go-signed ERC-20 execution on Ethereum/Base/Arbitrum-shaped ledgers, geth native ETH and canonical Base ZEN runtime. These are local execution proofs, not public funded acceptance or an actual Nitro validator. `reports/provider-upgrade-integration.log`, `reports/integration.json`. |
| PASS, semantic security | 71 compiling mutants killed: 25 generic, 5 Bybit client, 5 exchange signer, 6 native exchange, 13 NEAR token, 4 Arbitrum, 5 TON deployment, 8 NEAR staking. All campaigns retain unmodified controls and source stability. `reports/provider-upgrade-final-mutator-campaign.json` and its eight final semantic JSON records. Sources were stable during each campaign; subsequent changes are confined to the desktop test helper/locator. |
| PASS, public prices and display | Nine fresh public quotes including GRAMUSDT; fixed unauthenticated bounded requests, exact identities/rational sums, named missing balance/price hints, partial/unknown states, cancellation/cache/timeout/privacy tests. Price package 95.9% statement coverage, EVM 95.8% with local execution, TON 96.3% with TVM execution. Frontend 109 tests pass. `reports/marketdata-live-gram.log`, `reports/marketdata-final.cover`, `reports/marketdata-controller-retirement-race.log`, `reports/arbitrum-gram-race.log` and frontend logs. This does not claim candidate-wide coverage-floor acceptance. |
| PASS, recovery and retirement | Fresh independent binary copies restore 24 active descriptors at indices 0/1/127 using the same or a different local password. Existing-vault tests preserve retired Decred accounts/contacts/endpoints/UNKNOWN signed artifacts and previous ciphertext while adding Arbitrum once; hidden groups retain their hidden flag. Old TON profiles, pending artifacts and delisted exchange operation IDs remain immutable. `reports/provider-upgrade-recovery.log`, `reports/provider-upgrade-race-final.log`, `reports/marketdata-controller-retirement-race.log`, `reports/arbitrum-gram-race.log`. |
| PASS, actual desktop and portable installation | All 29 generated-root Wails/X11 workflows pass sourceStable=true on binary SHA256 `64d659d5196691f5160b46bb9ff14c344d4dee4c4098bebf41920a75b828e632`; four additional source-stable TON checks verify GRAM/whole-coin labels, honest unavailable status, no deployment without verified funding, and profile recovery controls. Ten actual four-file archive/installer/upgrade/rollback/move/uninstall checks pass. The final locator rerun includes all nine exact native clipboard comparisons and fresh-copy matching of all eight addresses; 146 offline helper regressions pass. `reports/provider-upgrade-wails-final.json`, `reports/clipboard-locator-offline.log`, `reports/ton-deployment-layout-final.json`, `reports/portable-install.json`. |
| PASS, private-chain headless send | Eight actual portable protocol checks approve exactly one EIP-1559 transaction on private geth, verify its independent receipt/recipient credit, nonce 1/source transaction count 1, and one CONFIRMED journal entry after restart. Sources are stable. This is a headless send proof, separate from graphical workflows. `reports/provider-upgrade-portable-send.log`, `reports/portable-send.json`. |
| PASS, dependency/workflow checks | Go modules authenticate, actionlint passes, govulncheck reports no reachable vulnerabilities, frontend and provenance audits report zero vulnerabilities. An uncalled vulnerability in a required module is reported separately by govulncheck. `reports/provider-upgrade-dependencies.log`. |
| PASS, final local aggregates | The complete current unit/helper/React aggregate, full Go race/stress suite and permanent 23-target fuzz campaign pass. Fuzz reports actual mutations/sourceStable=true. Later changes affect only the desktop helper/locator and its passing regressions. `reports/provider-upgrade-test-ci-final.log`, `reports/provider-upgrade-race-final.log`, `reports/provider-upgrade-fuzz-final.log`. |
| FAIL, retained intermediate attempts | Old active-Decred fixtures and one pre-GRAM exchange fixture failed during the scope update; tests now assert retirement and exact GRAM identity. One TON GUI attempt exercised all four steps successfully but correctly failed source stability after a test-file edit; its unchanged rerun passes. `reports/provider-upgrade-test-ci.log` and the earlier TON GUI record remain failures; no production guard or coverage floor was relaxed. |
| FAIL / CANCELLED, retained CI attempts | [Run 41080604753](https://github.com/neodix42/crypto-wallet/actions/runs/41080604753) passes all 29 GUI steps but rejects the new TON command before launch because its exact CI helper allowance was omitted. Commit `7919d07` fixes that allowance with 24 helper regressions. [Run 41083137076](https://github.com/neodix42/crypto-wallet/actions/runs/41083137076) passes seven GUI steps/copy-button use, then cannot locate a random public address for native selection. The locator now uses unique public-cell geometry while retaining exact independent clipboard equality and private-window guards; 146 regressions and the full 29-step local rerun pass. The intermediate `c687f53` local attempt also fails the locator and is retained; its hosted run is cancelled without a failed step, not a pass. |
| PASS, hosted build/publication and consumer verification | [Build/release 41088343500](https://github.com/neodix42/crypto-wallet/actions/runs/41088343500) publishes normal [release 0.1.27](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.27) for exact commit `4a20e5afbb001c3cf33166bb0b620867f5e6c529`. The only asset is the portable archive; publisher authentication binds its repository ID/ref/commit. Independent download verifies archive SHA256 `777a28b5423ed4d79fad8d2b716c2f8f066a7eceac51b943e19caa413f384b72`, four-file inventory, executable mode and matching version. Release executable SHA256 is `a1cc7fbb8fbc92c099526591fa2bc742bfa4a4065cf32d319e5926be07b5f139`, separately version-stamped from the local development binary. `reports/provider-upgrade-published-release-4a20.json`, `reports/provider-upgrade-release-verification-4a20.log`. Earlier verified publications 0.1.24–0.1.26 do not pass cancelled or failed test jobs. |
| PASS, complete hosted desktop job | [Wails job 124175576880](https://github.com/neodix42/crypto-wallet/actions/runs/41088343394/job/124175576880) passes the complete 29-step generated-root GUI, four dedicated TON/GRAM checks, independent-copy recovery, portable installation, bridge restrictions and eight headless private-geth send checks. The GUI/TON/send records report sourceStable=true; the hosted artifact is retained locally under `reports/provider-upgrade-hosted-success-4a20/`, with summary `reports/provider-upgrade-hosted-wails-final.json`. Its GUI producer hash matches the current locator exactly. |
| PASS, complete hosted backend job | [Checks job 124175576305](https://github.com/neodix42/crypto-wallet/actions/runs/41088343394/job/124175576305) passes all steps at exact commit `4a20e5afbb001c3cf33166bb0b620867f5e6c529`: unit/frontend/developer tools, security and semantic mutants, full Go race/stress, independent interoperability, actual local chain integrations, bounded fuzzing, isolated signed USDT execution, dependency/workflow review, fresh-copy recovery and crash/secret-canary checks. Both jobs in [run 41088343394](https://github.com/neodix42/crypto-wallet/actions/runs/41088343394) finish SUCCESS with no failed or skipped steps. The retained summary is `reports/provider-upgrade-hosted-checks-final.json`; all 23 hosted fuzz targets report source stability and their Go/module/fuzzer source hashes match locally. Passing hosted tests remain scoped evidence; they do not pass the external gates below. |
| BLOCKED / NOT_RUN | Base/Arbitrum public Blockscout index HTTP 403 and live configured private-index acceptance (no indexing key supplied); public funded Arbitrum/TON deployment and funded positive deployment GUI; actual Nitro-node local acceptance; full supported X11/Wayland OS matrix, 24-hour soak and independent review. Historical NEAR unit-only 91.2% coverage remains below its 95% floor; full candidate coverage-counter merging/floor workflow is NOT_RUN. |

## Historical address activity correction — 2026-10-30

The previous wallet history missed ordinary account activity because it searched Ethereum/Base's last 128 blocks, Aptos's last 256 global versions and NEAR's last 12 final blocks/25 FT candidates. These public-network wallet paths now page address indexes, independently checking candidate transactions through the selected chain and reviewed archives. The local-node windows remain explicitly scoped. No signing path, user storage or network coverage was removed. [Exact sources, interpretation and limits](WALLET_TRANSACTIONS.md).

| State | Evidence and limits |
| --- | --- |
| PASS, supplied Ethereum address | The actual production candidate/checked-receipt functions find two RPC-checked confirmed incoming transactions for `0x73410EA1FcbE1b8bCA883762dC56beF46403A469`: `0xe1d5b4c2904967a69761b6b263637c98f0028de23872ea1a330ff72c5d66e521` has 961000629563232 wei (0.000961000629563232 ETH), and `0x75c2e1f126c10309efe50c9c400c16d136e9917bd3adbf435932c6658352b7aa` has 800000 six-decimal USDT units (0.8 USDT). This receiving-only public probe does not invent its unknown public key or bypass production owned-account validation; it tests the production functions after that boundary, not that user's vault or a populated UI. `reports/address-history-public-ethereum-final.log`, `reports/address-history-public-ethereum-final.json`. |
| PASS, actual Aptos historical reads | Full production `HistoryPage` on the public interoperability-vector account returns 14 checked mainnet transactions, including incoming/outgoing/failed attempts dating to 2023. This exercises current chain/LegacyEd25519 authority, the official account index, actual selected-node pruning and fixed official archive fallback. The testnet fixture's empty indexed observation remains incomplete; it is not funded testnet acceptance. `reports/address-history-public-aptos-final.log`. The first real HTTP 410 failure is retained in `reports/aptos-history-public-read-only.log`. |
| PASS, historical NEAR reads and regressions | A December 2022 public transaction is read by the production interpreter through the verified FastNear archive, retaining exact Unix time 1672530800 and all 10 checked receipt payloads. Controlled pages exercise 30 older native transfers and 30 FT effects beyond the old limits, contract transfers, multi-action account-creation funding, delayed FT transaction links, canonical stream overlap, frozen-head bounds and malformed/foreign/failed receipt graphs. No live NEAR token-completeness claim follows from the native attached-deposit probe. `reports/address-history-public-near-final.log`, `reports/near-history-final-race.log`. |
| PASS, Base historical behavior; public acceptance BLOCKED | Controlled production-adapter tests find old native/multiple-token effects beyond block 128, preserve different precision/contracts, paginate both directions and use a configured Alchemy-compatible RPC when the public index is unavailable. Actual Go probes of Base Blockscout legacy/v2 transaction/token endpoints all return Cloudflare HTTP 403; default Base RPC answers chain ID but rejects `alchemy_getAssetTransfers`. A working compatible configured RPC or restored public index is required here. No demo key or successful-empty recent-window fallback is introduced. `reports/evm-indexed-history-race.log`, `reports/evm-base-provider-probe.log`. |
| PASS, controllers and all chain families | Full affected adapter/core/nativewallet race suites and repository-wide vet pass. Core advances at most four empty/fully overlapping upstream pages per request, preserves a one-use continuation, caps scans at 256 upstream pages and suppresses only exact reviewed cross-stream repeats. Contradictory effects, cursor cycles, duplicate rows within a page and legacy-adapter repeats fail. The UI separates failed, paused, filtered, incomplete and completed empty observations. `reports/address-history-all-families-final-race.log`, `reports/address-history-controller-final-race.log`, `reports/address-history-vet-final.log`. |
| PASS, current aggregate and bounded fuzz | `make test-ci` exits zero, including all 107 React tests, current helper checks and Go/stress suites. All 22 bounded fuzz targets execute mutations and pass with sourceStable=true, including new Aptos native-history and NEAR action parsers. `reports/address-history-test-ci-final-stable.log`, `reports/address-history-fuzz-final.log`, `reports/fuzz.json`. |
| PASS, final security completion | `make test-security-ci` exits zero. All 25 generic, 5 Bybit-client, 5 exchange, 6 native-exchange and 13 NEAR-token mutants are KILLED with passing controls and sourceStable=true. The separate 8 staking mutants also pass with stable sources. Every kill requires the designated runtime assertion; build failures, timeouts and source-changing attempts do not count. `reports/address-history-security-ci-final.log`, `reports/address-history-staking-mutations-final.log`. |
| PASS, local execution | All 10 existing actual local integration gates pass, including Ethereum/Base token out/back history, seven official-WASM NEAR token calls, staking, Aptos validator/rotation/failure, Decred simnet, TON emulator and geth. The later read-only NEAR unit-action/delayed-index corrections have separate passing final adapter/race regressions; these local nodes have no public index. `reports/address-history-integration.log`, `reports/integration.json`. |
| PASS, portable binary and isolated recovery | The final one-file Go/Wails binary is built, packaged and installed with SHA256 `29c83bfd969770a9037a0d8f9e1d22c13dd55be3f437ba633e4a9da81cdd4b4a`. The four-file archive and disposable per-user installer pass. Seven fresh-copy backend recovery checks compare 24 descriptors across all eight networks with the same/different local password. No real profile was opened. `reports/address-history-build-final.log`, `reports/address-history-package-final.log`, `reports/address-history-installer-test-final.log`, `reports/address-history-portable-recovery-final.log`. |
| PASS, scoped actual desktop | Nine owned-X11 checks pass with sourceStable=true on that exact binary, including all seven table headers and honest offline failure scope, rightmost Settings, fullwidth panels and retained exchange selection. This proves actual offline presentation/navigation, not a populated public-chain table or the full generated-root/OS acceptance matrix. `reports/address-history-layout-final.json`. |
| BELOW FLOOR / NOT_RUN, coverage | Local Aptos package statement coverage is 96.6%. NEAR unit-only coverage is 91.2%, below the unchanged 95% critical-package floor; it is not a coverage pass. Full native/local execution coverage-counter merging and the candidate-wide coverage-floor workflow are NOT_RUN. The previous full-GUI coverage failures below remain retained. |
| FAIL, retained development attempts | An initial aggregate failed package discovery because ignored probe `.go` files under `reports/` formed conflicting accidental Go packages; preserving them as `.go.txt` fixes local discovery. Another run collided when concurrent Make targets reinstalled the same frontend dependencies; those stages were rerun sequentially. A source-changing campaign killed all mutants but correctly failed source stability while the final NEAR edge cases were repaired. None is relabeled as a passing final run. `reports/address-history-test-ci.log`, `reports/address-history-build-final-frontend-collision.log`, `reports/address-history-security-ci-final-frontend-collision.log`, `reports/address-history-delayed-ft-source-changed-mutation.json`. |
| PASS, hosted build and publication | Code commit `eb5d21ec24f4836317771043911a2ac2da235ae8` passes [build/release 41032575979](https://github.com/neodix42/crypto-wallet/actions/runs/41032575979) and publishes normal [release 0.1.23](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.23), with one archive asset and matching tag/name/executable version. An independently downloaded archive passes publisher authentication against the exact repository/ref/commit, GitHub SHA256 `f155eebc9ca9833e33fe431ab6b3d67ff07eedb81c8c4652eb0350c2fc04e1cb`, four-file inventory and version/runtime-only execution without opening a profile. Release binary SHA256 is `26d300c110c5b398798eb6f3b8dc0f464f2c742e56e4f37d602daee2b75c469c`; it is separately stamped from the local development binary. `reports/address-history-release-consumer-verify.log`, `reports/address-history-release-consumer-check.json`. |
| PASS, complete hosted desktop job | [Wails job 123985589279](https://github.com/neodix42/crypto-wallet/actions/runs/41032576003/job/123985589279) passes every stage on Ubuntu 24.04. Verified artifact digest `ecf5be6f91519d726e645127cd587df6882084c5dbd51879b01f9b5e48b7c521` contains 29 uninstrumented full generated-phrase GUI steps with sourceStable=true/eight wallets compared, seven independent backend recovery steps/24 descriptors, and eight private-geth steps with exactly one approved transaction and one confirmed journal entry after restart. WebKit restrictions, installation, cleanup and upload also pass. This is hosted X11 acceptance, not the physical-machine/Wayland matrix or instrumented coverage. `reports/address-history-hosted/wails-verified-summary.json`. |
| PASS, complete hosted backend job | [Checks job 123985588498](https://github.com/neodix42/crypto-wallet/actions/runs/41032576003/job/123985588498) passes every stage: unit/frontend/tool regressions, security/mutations, full Go race detection, independent interoperability, actual local-chain integrations, bounded fuzz, actual Go-signed USDT execution, dependency checks, fresh-copy recovery and crash/security canaries. Both jobs in [tests 41032576003](https://github.com/neodix42/crypto-wallet/actions/runs/41032576003) are green for the exact implementation commit. No hosted fix, retry, timeout increase or weaker assertion was needed. The earlier account billing block below is historical; this commit received actual runners. Job metadata/logs and uploaded evidence are retained under `reports/address-history-hosted/`. |
| NOT_RUN, production gates | Funded public-testnet roundtrips, exhaustive third-party index/archival completeness, historical token upgrades/precision changes, the clean installed physical-machine X11/Wayland matrix, 24-hour soak and independent review are not certified by these reads. No user secrets or automated mainnet transfers are used. |


## Wallet history, layout and exchange providers — 2026-10-30

This change places Settings last, expands page content to the window width, adds an account-wide native/token transaction table, uses accurate read-only feedback for token verification, and adds separately encrypted Binance/KuCoin connections and provider selection. The table combines the durable local payment journal with bounded chain observations without turning an unresolved payment into a confirmed one. See [WALLET_TRANSACTIONS.md](WALLET_TRANSACTIONS.md) and [EXCHANGE_PROVIDERS.md](EXCHANGE_PROVIDERS.md) for coverage and provider-specific limits.

| State | Evidence and limits |
| --- | --- |
| PASS, presentation and controllers | React's 107 tests, TypeScript, and unchanged local frontend coverage floors pass. The seven-column table renders literal public values and fixed-route explorer links. Full nativewallet race tests pass, including account-scoped background paging, partial/unavailable observations, stale callbacks, immutable pending statuses, TON raw/friendly-address deduplication, exact journal totals and local refresh after a lost payment acknowledgement. `reports/history-presentation-react.log`, `reports/history-presentation-typecheck.log`, `reports/history-presentation-coverage.log`, `reports/wallet-history-provider-controller-race.log`. |
| PASS, chain history and EVM execution | Adapter/journal race suites and structured native/token controls pass. Actual disposable Ethereum/Base-shaped Ganache contracts retain native and multiple-token effects together; unavailable token metadata does not erase healthy effects. These are bounded observations, not full archive indexing or public-network acceptance. `reports/transaction-history-adapters-race.log`, `reports/transaction-history-evm-near-race.log`, `reports/transaction-history-erc20-local.log`. |
| PASS, NEAR execution and read cancellation | Seven actual password-approved Go/official-WASM token calls retain their exact final identity, time, peers, amount and token precision in history. The shared NEAR receipt checker rejects cycles without enabling another call. Supervisor/core tests verify exact-request cancellation before worker start and across the final-response race, while unrelated requests and the unlocked signer survive. `reports/transaction-history-near-local.json`, `reports/transaction-history-core-race.log`, `reports/transaction-history-supervisor-race.log`, `reports/transaction-history-vet.log`. |
| PASS, exchange protocols and encrypted state | Full focused exchange/signer/vault/child/core units, race and vet pass. Client tests use independent HMAC expectations and actual owned TLS servers; native write tests bind exact approved bytes, price/quantity/spending limits, current password, durable SUBMITTING and original-operation recovery. New-provider secrets stay separate in encrypted storage; legacy Bybit behavior is retained. The final client floors pass unchanged at Binance 97.31% and KuCoin 96.00%. `reports/binance-reviewed-final-race.log`, `reports/kucoin-reviewed-final-race.log`, `reports/wallet-history-client-floors-final.log`, `reports/wallet-history-full-vet.log`. |
| PASS, final aggregate and semantic guards | `make test-ci` and `make test-security-ci` exit zero. All 25 generic, 5 retained Bybit-client, 5 retained exchange, 6 native exchange and 13 NEAR-token mutants are KILLED with stable source hashes and passing controls. The separate 8 staking mutants also are KILLED with stable sources. Every kill requires its designated runtime assertion; build errors, skips and timeouts are not proof. All 20 bounded fuzz targets and all 10 real local integration gates pass. `reports/wallet-history-test-ci-final.log`, `reports/wallet-history-security-ci-final.log`, `reports/wallet-history-staking-mutations-final.log`, `reports/fuzz.json`, `reports/integration.json`. |
| PASS, portable binary and recovery | The final single Go/Wails executable builds, packages and installs with SHA256 `d8b54c8119839de6bc214352960e7d62e970fa7828a0e6d865defe33bc303114`. The archive contains executable, optional user installer and two icons. Disposable installer checks and seven fresh-copy backend recovery checks pass, comparing 24 descriptors across all eight networks under the same/different passwords. No real profile was opened. `reports/wallet-history-build.log`, `reports/wallet-history-package.log`, `reports/wallet-history-installer-test.log`, `reports/wallet-history-portable-recovery.log`. |
| PASS, actual scoped desktop | Nine uninstrumented owned-X11 checks pass with sourceStable=true on that exact binary: rightmost Settings, all seven actual history headers with explicit offline scope, wallet/Exchange/Settings/Address book width, acknowledged Bybit/Binance/KuCoin selection on both pages, disconnected funding controls, KuCoin passphrase hint and selected Appearance subtab. This uses a fresh imported public fixture, not generated-secret OCR, successful RPC data or real credentials. `reports/wallet-history-layout-final.json`; 139 current GUI-helper tests pass in the final aggregate. |
| FAIL, retained earlier attempts; corrected gates now PASS | Initial client coverage failed the unchanged 95% floors at 90.51%/93.00%; meaningful funding/status/pagination/unknown controls bring the final results above the floors. Two initial actual GUI attempts stopped at public locators: the history disclosure below the newly found section heading, then Wallet text in explanatory prose. The final helper scrolls to the full table/disclosure and selects the actual subtab. The first generic mutation attempt killed all 25 mutants but correctly failed source stability when that GUI helper changed; the final unchanged-source campaign passes. `reports/wallet-history-client-floors.log`, `reports/wallet-history-layout-first-locator-failure.json`, `reports/wallet-history-layout-second-locator-failure.json`, `reports/wallet-history-generic-mutations-helper-changed.json`. |
| BLOCKED, KuCoin capabilities | Classic spot trades cannot safely establish the absence of additional Funding/Trading/staked KCS fee debits through the documented read APIs. New swaps and automatic internal transfers are explicitly rejected in core/signer; the UI explains the spot limitation. A withdrawal needing Funding first returns manual guidance before any write. Deposits and owned-wallet withdrawals from sufficient Funding remain separately supported. This is a visible capability restriction, not a passing funded test or permission to debit another asset. |
| NOT_RUN, broader coverage | The complete combined Go/native coverage workflow and generated-root full GUI campaign were not rerun for this candidate. Local frontend coverage and the new client package floors pass separately; earlier full-GUI coverage failures remain documented below. |
| BLOCKED, hosted tests/build/publication | Pushed implementation commit `de29356bda7a7d1191f37a2d8799f4c16cbc6c5f`: [tests 41026084843](https://github.com/neodix42/crypto-wallet/actions/runs/41026084843) and [build/release 41026084608](https://github.com/neodix42/crypto-wallet/actions/runs/41026084608) stop before runner allocation. Checks, wails-wallet and build have runnerId=0 and zero steps; every annotation states that recent account payments failed or the spending limit needs increasing in Billing & plans. Hosted tests/build are NOT_RUN and release is skipped. This is an infrastructure block, not a passing test or a code-test failure. No billing change or automatic rerun is attempted. `reports/wallet-history-hosted-blocked.json`. |
| NOT_RUN | Real exchange-account authentication and funded deposit/trade/withdraw cycles; complete public-chain historical indexing; funded public-chain acceptance; the clean physical-machine X11/Wayland matrix; independent security review. No user profile, real user secret or automated mainnet payment is used. |


## NEAR fungible tokens and Base verification — 2026-10-30

The NEAR adapter previously supported native NEAR and staking only. The owner now authorizes additional standard NEP-141/148 tokens, with exact-contract tracking, encrypted approved policies, per-token balances, whole-token sending and explicit self-only NEP-145 receiving registration. Base already implements ERC-20 discovery/imports/balances/transfers and needs no production adapter replacement. No network or secret-handling rule is removed. See [NEAR_TOKENS.md](NEAR_TOKENS.md) and [ERC20.md](ERC20.md).

| State | Evidence and limits |
| --- | --- |
| PASS, Base verification | Mainnet 8453/Sepolia 84532 controlled tests cover two same-symbol contracts with 6/18 decimals, independent balances, exact signed chain/contract/native value and fees, unapproved-policy denial, drift/false-return/missing-gas failures. Full EVM race/vet and the final focused EVM/signer/controller race aggregate pass. Actual disposable Ethereum/Base-shaped Ganache nodes execute eight Go-signed out/back transfers over two real contracts per chain, with twelve mined transactions and independent receipt/balance/gas checks; sourceStable=true. These fixtures do not establish actual Base rollup economics or public acceptance. `reports/base-evm-full-race.log`, `reports/base-evm-vet.log`, `reports/base-token-focused-race-final.log`, `reports/base-erc20-execution.json`, `reports/erc20-execution.json`. |
| PASS, NEAR adapter/oracle | Eighteen independent pinned official SDK byte/hash/Ed25519 vectors span three indices and three precisions for transfers/self-registration. Hostile metadata, exact method/deposit/gas, runtime/precision, separate unknown balances, account/storage/fee checks and complete final receipt/event controls pass. NEAR/model race and local unit coverage pass (97.0%/100%); native/staking regressions are retained. Bounded policy/plan fuzzing executes mutations. `reports/near-token-final-race.log`, `reports/near-token-unit-coverage.log`; fixture provenance under `tests/oracles/near/TOKENS.md`. |
| PASS, backends/recovery | Encrypted policy roundtrip, fresh-engine reload, phrase-only same-address recovery without watch policies, exact typed IPC, real Go signing, wrong password/cancel/stale/lock/persistence checks, separate native fees/max and denied Bybit routes pass. Review fixes localnet policy environment classification and makes only exact unsigned CANCELLED-operation cancellation idempotent; signed/UNKNOWN reservations remain protected. Final focused race passes; final local coverage: vault 97.1%, signer 96.9%, child 97.4%, core 96.3%, with unchanged floors. `reports/near-token-backend-final-coverage.log`, `reports/near-token-backend-final-focused-race.log`, `reports/near-token-backend-vet.log`. |
| PASS, controller/helper | Ten new controller tests and full nativewallet race checks pass for independent balances/identity, NEAR imports, whole-token Send/native fees/shared Receive, storage-state binding/unknown/lock, preserved exact registration IDs and account changes. Current actual-GUI helper suite has 139 passing controls; new offline NEAR mode never invents imported tokens or successful RPC responses. `reports/near-tokens-controller-race.log`, `reports/near-token-gui-helper-tests.log`. |
| PASS, real NEAR contract and signer lifecycle | Two official FT WASM contracts with 6/18 decimals execute seven actual Go-signed calls: two self-registrations, four out/back transfers and one transfer with a deliberately lost acknowledgement. Every call uses the real Engine preparation, exact consent, app-password check, signing and encrypted journal. Wrong-password/cancellation controls reject. The UNKNOWN operation survives lock, file close and fresh-engine unlock with identical signed bytes, policies and whole-account reservation; only its original transaction is reconciled. A final restart retains seven CONFIRMED operations. Independent contract/native-balance/nonce checks pass with sourceStable=true. These are disposable local funds and scripted approval peers, not graphical or public-network acceptance. `reports/near-tokens-local.json`, `reports/near-tokens-engine-run.log`. |
| PASS, final portable candidate/recovery | The single Go/Wails executable builds, packages and installs with SHA256 `2da9e1d43928ce39def6910a19d5c28f727c5de6cf66dac18b820497e27788bd`. Seven fresh-copy backend recovery checks compare 24 descriptors across all eight networks under the same/different app passwords, locked restart and legacy-directory migration; tested secret canaries remain absent from ordinary public IPC/files/logs. Build-input verification and portable installer tests pass. The archive contains the executable, optional user installer and two icons, with no Electron or Debian package. `reports/near-tokens-build.log`, `reports/near-tokens-package.log`, `reports/near-tokens-install-test.log`, `reports/near-tokens-installed.json`, `reports/near-tokens-portable-recovery.log`, `reports/portable-phrase-recovery.json`. |
| PASS, semantic security mutations | All thirteen new NEAR-token mutants are KILLED by their designated runtime assertions after thirteen unchanged passing controls; sourceStable=true. Guards cover consent/password, exact one-yocto deposit, fixed gas/methods, current runtime/precision, self-registration arguments/deposit, exact events, successful downstream receipts and denied Bybit authority. Build errors, skips, panics, deadlines and unrelated failures are INVALID. All 25 existing generic security mutants also are KILLED with sourceStable=true. The complete final `make test-security-ci` target exits zero, including the retained Bybit/exchange mutations and current signer API/DTO surface checks. `reports/near-tokens-security-ci-final.log`, `reports/near-token-mutation.json`, `reports/near-token-mutation-helper-tests.log`, `reports/mutation.json`, `reports/near-tokens-generic-security-mutations.log`. |
| PASS, aggregate units/fuzz/integration | `make test-ci` passes. All twenty bounded fuzz targets execute mutations and pass with stable sources. The complete ten-gate local integration run passes, including the strengthened NEAR Engine/WASM acceptance and both EVM token profiles. These retain the other supported chains' local gates. `reports/near-tokens-test-ci.log`, `reports/fuzz.json`, `reports/near-tokens-fuzz.log`, `reports/integration.json`, `reports/near-tokens-full-integration.log`. |
| PASS, local frontend coverage | The final frontend coverage command exits zero with unchanged local floors. Two legacy DTO fixture source hashes were regenerated for the changed NEAR source; the eight-network/ten-pinned-asset registry is unchanged. This fixture maintenance does not turn legacy Electron tests into current GUI acceptance. `reports/near-tokens-frontend-coverage-final.log`, `reports/near-token-dto-registry-review.json`. |
| PASS, actual scoped NEAR UI | Nine uninstrumented owned-X11 checks pass with sourceStable=true on executable SHA256 `2da9e1d43928ce39def6910a19d5c28f727c5de6cf66dac18b820497e27788bd`. A fresh public fixture shows the exact owned receive address/copy, native NEAR/Unknown/24-decimal table, token-contract controls, invalid-URL rejection without approval and a real offline metadata-query failure without installing a token or inventing balances. Whole-NEAR Send and native Staking/unknown-state/disabled-Withdraw/navigation regressions pass. No transaction is prepared or sent. Custom-token graphical import, balance, registration and send success are outside this offline scope. `reports/near-tokens-gui.json`. |
| FAIL, retained initial attempts | The first frontend coverage run failed on stale source hashes in the two legacy DTO fixtures; its result remains `reports/near-tokens-frontend-coverage.log`. The first scoped NEAR GUI attempt timed out before the imported-account recovery-limits dialog; no new token step passed in that attempt. An unchanged second attempt completed all nine checks. `reports/near-tokens-gui-first-import-failed.json`. These failures are retained, not relabeled as passes. |
| FAIL, first broad Go-coverage workflow | The first full local coverage run stopped after seven actual GUI steps when the public address-selection locator found no unique token. Generated-root setup, eight-row layout, native Staking and direct main-row copy had passed; the remaining clipboard/backup/restore campaign did not run. No application clipping or selection bug was reproduced: generated-root diagnostics passed the unchanged exact native selection checks both with explicit fonts and with the failed run's default font/OCR environment. The transient locator failure remains unresolved; fonts are not established as its cause or fix. `reports/near-tokens-coverage-first-go-coverage.json`, `reports/near-tokens-coverage-first-wails-wallet-coverage.json`, `reports/address-selection-random-probe.json`, `reports/address-selection-unconfigured-probe.json`. The latter two are diagnostics, not full acceptance. |
| FAIL, second broad Go-coverage workflow | The unchanged driver/assertions with explicit committed font fixture `tests/e2e/fixtures/hosted-font-families.conf` stop before any complete GUI step: recovery-phrase OCR reports 12 detected ordinals and three complete measured grid rows, then cannot validate a decoded mnemonic. Geometry found all twelve cells; the sanitized report cannot distinguish incomplete character reads, word-list mismatch or checksum rejection. No application clipping defect or font cause is established. All Go tests and all five real local coverage gates pass independently in this attempt, but later graphical steps and the combined coverage-floor evaluation are NOT_RUN. No complete generated-root GUI or aggregate Go-coverage pass is claimed. Both failed attempts remain retained: `reports/near-tokens-coverage-second-go-coverage.json`, `reports/near-tokens-coverage-second-wails-wallet-coverage.json`, `reports/near-tokens-full-go-coverage-final.log`, `reports/near-tokens-coverage-final-environment.json`. |
| BLOCKED, hosted tests/build/publication | Pushed implementation commit `7ae11390fe80a7d12b1c41011d5bcbe02d2e7e3c`: [tests 41009158936](https://github.com/neodix42/crypto-wallet/actions/runs/41009158936) and [build/release 41009159040](https://github.com/neodix42/crypto-wallet/actions/runs/41009159040) stop before runner allocation, with zero steps in checks, wails-wallet and build. All three annotations state that recent account payments failed or the spending limit needs increasing in Billing & plans. Hosted tests/build are NOT_RUN and release is skipped; this is not a code test failure. No billing change or automatic rerun is attempted. `reports/near-tokens-hosted-blocked.json`. |
| NOT_RUN | Funded public-network NEAR/Base token transfers or registration, public RPC/token acceptance, actual custom-token import/balance/registration/send GUI success, clean installed Ubuntu/physical-machine/Wayland matrix, and independent security review. The new portable executable is built/tested/installed locally; no new hosted release was published. |

No real wallet profile, user secret or mainnet funds are used. Local fixtures and scripted approval peers are explicitly identified; the transaction encoder, signatures, password checks, encrypted persistence and actual node execution are not mocked.


## Immediate public-address copy — 2026-10-30

The overview and wallet-tab copy buttons previously entered the generic wallet mutation queue, displayed “Waiting for wallet confirmation…” and reached the core/signer even though their public addresses were already visible. They now pass that exact visible address to the ordinary native clipboard runtime directly. Copy remains available during other wallet work. Only native clipboard writes are ordered together, so rapid clicks on different addresses leave the last requested address in the clipboard; wallet operations do not delay them. No confirmation, balance query or signing request is needed.

| State | Evidence and limits |
| --- | --- |
| PASS, Go/race | All eight networks have matching displayed/copy values in overview and wallet tabs, including busy views. Changed descriptors update both values; locked, unconfirmed and empty addresses remain unavailable. Affected nativewallet/webui race suites pass. `reports/immediate-copy-go-tests.log`, `reports/immediate-copy-go-race.log`. |
| PASS, helper controls | 131 current desktop-helper checks pass. Fresh exact native clipboard data plus success text cannot pass with a wallet-confirmation message; a disabled main copy icon fails. Native clipboard observation is recorded before expensive status OCR without a latency threshold. `reports/immediate-copy-helper-tests.log`. |
| PASS, final frontend/build | 98 React tests, TypeScript and unchanged local coverage floors pass. Deferred distinct-address controls fail before the ordering guard and pass after it, including a rejected first write. Tests also cover a stalled/missing wallet bridge, strict native acknowledgment, fixed failure messages, seven-second repeated-copy feedback and stale-result suppression. `reports/clipboard-frontend-ordering-red.log`, `reports/clipboard-frontend-coverage.log`, `reports/clipboard-frontend-typecheck.log`. Final executable SHA256 `29a1b735d3b0f35ac8a758628ac4442df2fc5524365c66b277820ff6df800928`; `reports/immediate-copy-build-final.log`. |
| PASS, actual clipboard | Seven uninstrumented owned-X11 checks pass on the exact final executable with sourceStable=true. One main-row click writes the exact address, leaves its icon enabled and shows no wallet-confirmation message; the wallet-tab button also passes. Native clipboard observation upper bounds are 0.374/0.632 seconds including input settling/window guards, before separate status OCR, without a performance cutoff. All nine overview/wallet/Receive selection shortcuts, Receive copy and password paste followed by Go authentication and exact phrase recovery pass. `reports/immediate-copy-clipboard.json`. This does not certify a new clean OS or Wayland matrix. |
| PASS, final aggregate | `make test-ci` passes the current Go/stress suites, all 98 React tests and 131 current desktop-helper checks. `reports/immediate-copy-test-ci-final.log`. |
| BLOCKED, hosted CI/publication | Commit `06e4bad2bb2e9cfa185079114f5f2574cd5b73f8`: [tests 41003838683](https://github.com/neodix42/crypto-wallet/actions/runs/41003838683) and [build/release 41003838691](https://github.com/neodix42/crypto-wallet/actions/runs/41003838691) fail before runner allocation, with zero steps. All three annotations say recent account payments failed or the spending limit needs increasing in Billing & plans. These are infrastructure failures, not passing tests or evidence of a code failure; release is skipped. `reports/immediate-copy-hosted-blocked.json`. No automatic rerun or billing change is attempted. |
| NOT_RUN for this candidate | New hosted tests/build, physical-machine/clean OS matrix, funded public-chain/Bybit acceptance and independent review. The fixed executable is built, tested and installed locally; no new release is published. The previous architecture's acceptance below remains scoped to its recorded candidate. |

Only public fixtures and disposable test profiles are used. The KDF, key handling, derivation, transaction approvals and blockchain coverage are unchanged.


## Single trusted UI and normal clipboard — 2026-10-29–30

The owner explicitly replaced the separate prompt trust boundary. Passwords, import, recovery, Receive and transaction confirmations now use reusable dialogs in the main Wails window. The private UI self-role, separate HTML entry, inherited UI pipes, one-use renderer transport and per-view copy restrictions are removed. Ordinary bindings/runtime, Copy/Cut/Paste and the native context menu are enabled. Go still owns keys, encrypted storage, exact transaction validation and password/recovery checks. See [TRUSTED_UI.md](TRUSTED_UI.md).

| State | Evidence and limits |
| --- | --- |
| PASS, build | One-file Go/Wails candidate SHA256 `919ac96d29c90a78b336dbb8329e9a5704622e55dbdee956c4f03ba7671d6b3b`. `reports/trusted-ui-build-final-verified.log`. Local development version 0.1.1; publication assigns its own increasing version. No Electron, prompt helper or Debian package. |
| PASS, component/fault controls | 71 React tests, TypeScript and unchanged local frontend coverage floors. Dialog statements/branches 97.58%/90.56%; aggregate 98.09%/93.45%. Repeated dialogs, focus/Enter/Escape, clear-on-dismiss, stale copy IDs, startup snapshot/event ordering and failed-Reply empty-form recovery are covered. Fault controls use explicit component peers; they do not claim real transport-fault injection. |
| PASS, Go/race | Current dialog/CLI race tests cover the removed role, repeatable snapshots, startup attachment, PNG/input limits, cancellation/lock/close/activity, failed native writes and old-Receive/new-recovery copy correlation. Signer/uiprompt/controller/protocol race suites also pass. Decred receive refresh tests keep the displayed/copied current address consistent while preserving other balances/plans/drafts. |
| PASS, actual owned Wayland | `reports/wayland-clipboard-unified.json`: nine source-stable steps on the exact candidate. Independent fresh clipboard observations verify three address buttons and all nine shortcuts (overview/wallet/Receive × Ctrl+C/Ctrl+Shift+C/Ctrl+Insert), ordinary recovery-word copying, explicit phrase copy, password Ctrl+V authentication and Lock → Unlock with Ctrl+V/Enter. Dialogs share the main window/process. This is native Wayland in an owned nested Sway compositor backed by private Xvfb, with no DISPLAY/Xwayland in the wallet. It is not physical GNOME or the clean OS matrix. |
| PASS, complete actual X11 | All 29 canonical steps pass with sourceStable=true on the exact candidate: generated-root setup/recorded-word checks and initial Copy phrase, all nine address shortcuts/buttons, password Ctrl+V authentication, all eight wallets, token/contact workflows, authenticated backup/manual-word copy/fit, Appearance/Bybit cancellation, independent fresh-copy eight-wallet restore under a different password and locked restart/Enter unlock. Every dialog stays in its main window/process; no private UI role appears. `reports/trusted-ui-full.json`. Unlock form observation: 0.293/0.301 seconds on the owned display, not a general hardware benchmark. |
| PASS, actual portable backend | Seven fresh-copy phrase-recovery checks compare 24 descriptors across all eight networks with same/different passwords and locked restart. Eight isolated real-geth payment checks verify a single confirmed exact payment, fee/nonce, reconciliation and restart. Current artifact hashes are recorded in `reports/portable-phrase-recovery.json` and `reports/portable-send.json`. These are headless protocol tests, not mainnet or GUI-funded sends. |
| PASS, engine/package | Actual system-WebKit clipboard/native keyboard, ephemeral/no-sandbox, local origin/CSP/network/storage and inspector probes pass. Fork provenance verifies 963 upstream files and 21 explicit wallet patches. Portable archive and disposable installer tests pass with exactly executable, optional installer and two icons. Dependency/vet/lint/audit checks pass; the vulnerability scan reports no called vulnerabilities and one uncalled required-module finding. |
| PASS, final aggregate | `make test-ci` and `make test-security-ci` pass. All 25 semantic mutants are KILLED with sourceStable=true; existing Bybit/exchange mutant and signer-API/DTO checks pass. Current Go/stress suites, 71 React tests and 126 GUI-helper regressions remain required. Logs: `reports/trusted-ui-test-ci-final.log`, `reports/trusted-ui-security-ci-final.log`. |
| Retained failures / superseded diagnostics | The previous release's native keyboard policy denies selected-address copying; actual Wayland fresh sentinels establish that baseline. Earlier migration attempts fail on startup allocation, white dialog-gap/caret field locators and a test-owned GTK clipboard client not servicing paste requests. Those are retained separately and never counted as full acceptance. Superseded source-changing mutation attempts kill all selected mutants but have sourceStable=false and remain FAIL. The repaired helpers require exact field counts, actual Go authentication and exact full independent clipboard values; no glyph repair or clipboard-success-by-click assertion is used. |
| NOT_RUN at local commit checkpoint | New hosted CI/release, separate physical machines, clean Ubuntu X11/Wayland/lifecycle matrix, funded public-chain/Bybit acceptance, 24-hour soak and independent review. Historical private-prompt/renderer-isolation evidence below does not certify this new architecture. |

No real user profile, secret or mainnet funds are used. Existing backend cryptography/KDF, account derivation, reauthentication and durable operation identities are preserved. The full packaged UI is now trusted with entered/displayed secrets and approval intent; it has no separate secret-renderer isolation claim. Dialog/DOM clearing is best effort, and normal selection/copy may expose words to clipboard/PRIMARY/history services.

## Unlock latency and unchanged-vault reads — 2026-10-29

| State | Evidence and limits |
| --- | --- |
| PASS, diagnosis | The original actual executable takes about 332 ms to map its fresh private WebKit window and 853 ms to show its enabled password form. No KDF or RPC precedes input; the ciphertext read takes about 0.1 ms. After input, an unconditional `persist()` needlessly seals, verifies and writes an unchanged vault after authenticated Open. That means three production Argon2id calls. Account validation takes about 3 ms. Numeric disposable-profile probes: `reports/unlock-engine-baseline.log`, `reports/unlock-paint-baseline.json`. |
| PASS, measured optimization | Read-only unlock authenticates once and preserves both encrypted generations. Initial production-KDF backend samples improve from 690 ms to 241 ms; the actual password-to-overview paint sample improves from 1,206 ms to 692 ms. A separate three-iteration production-KDF benchmark with all active mainnet descriptors improves from 604 ms/op to 203 ms/op. These local samples are not hardware-independent guarantees. The private form still takes about 0.85 seconds; its separate process is retained. `reports/unlock-engine-after.log`, `reports/unlock-paint-after.json`, `reports/unlock-benchmark-{baseline,after}.log`. |
| PASS, regression controls | Applying the former engine through a Go overlay fails the encrypted-generation preservation assertion. Review additionally identifies the optimization's same-session retry after a failed ordinary write; the pre-guard candidate fails the exact `read-only unlock revived a failed-persistence session` assertion. The explicit early `persistFailed` guard corrects it. Neither expected negative-control failure is counted as acceptance. `reports/unlock-persistence-baseline-regression.log`, `reports/unlock-failed-session-before-guard.log`. |
| PASS, focused final security | Real failed-write tests require locked/nil secret state and unchanged ciphertext; fresh signer reopening succeeds. Payment cancellation, `SUBMITTING` → `UNKNOWN`, retired flag cleanup and unsigned exchange cancellation commit a new authenticated generation before success. Independently decrypted disk state, original signed identity/bytes, unresolved reservations, wrong-password rejection and repeated read-only reopen are checked. All final `TestUnlock*` cases pass normally and under the race detector. `reports/unlock-guard-final-focused.log`, `reports/unlock-guard-race.log`. |
| PASS, final crash recovery | Freshly rebuilt current components pass all seven actual core/signer crash, cancellation, reauthentication and secret-canary checks over 13 processes, 13 persisted files and 20 public frames. `reports/unlock-guard-crash.log`, `reports/crash-security.json`. |
| PASS, initial actual recovery/payment | Before the additional early failed-session guard, all 24 canonical actual desktop steps pass with stable sources. Independent portable copies restore all 24 descriptors over eight networks and three indices using the same and different passwords. Eight actual private-geth payment/restart/receipt checks pass with stable sources. `reports/wails-unlock-optimized.json`, `reports/portable-phrase-recovery.json`, `reports/portable-send.json`. These bind the earlier optimized executable, SHA256 `5103bddd4f12649621d246fad8b5462c078094320e6d2dca7e834b38e9de6a3b`. |
| PASS, final aggregate and security | Current `make test-ci` passes Go/stress suites, all 66 React tests, 106 GUI-helper regressions and eight process/crash helper checks. `make test-security-ci` passes all 25 general mutants with stable sources, both five-mutant exchange campaigns and actual public/private DTO boundary checks. The new durability mutant is killed by two exact runtime assertions after passing unmodified controls; build failures, panics and timeouts do not count. `reports/unlock-guard-test-ci.log`, `reports/unlock-guard-security-ci.log`, `reports/mutation.json`. |
| PASS, final actual application | All 24 canonical uninstrumented desktop steps pass again after the failed-session guard with stable sources. Generated-root setup, all eight wallets, token/contact actions, private backup, Appearance, fresh-profile restore with a different password, exact eight-address comparison, restart and Enter unlock remain required. The exact executable SHA256 is `98b2a1d6ce9c7f3fd5ca4196a3853834f44dab090a045c0e27d971cb4d70c430`; the same executable is installed as root `./cryptowallet`. `reports/wails-unlock-final.json`, `reports/unlock-guard-full-gui.log`. |
| NOT_RUN at local commit checkpoint | New hosted CI/publication, separate physical-machine/clean OS/Wayland workflows, funded public-chain/Bybit acceptance and independent security review. A superseded local security campaign was stopped when review changed its inputs; it is not counted as passing. |

No real profile or user secret is opened. All measurements use disposable roots
or public fixtures and no mainnet payment is sent. The production 256 MiB,
three-pass, four-lane Argon2id default, authenticated descriptor checks, isolated
one-use password process and confirmation requirements remain. No key cache or
weaker KDF is introduced. Recovery-changing unlocks retain their authenticated
atomic commit and independent decrypt-and-compare verification. See
[unlock behavior](APPEARANCE.md) and [vault persistence](VAULT_FORMAT.md).

## Hosted tooltip and crash-harness follow-up — 2026-10-29

| State | Evidence and limits |
| --- | --- |
| FAIL, hosted at `abd29c8` | [Run 40760159215](https://github.com/neodix42/crypto-wallet/actions/runs/40760159215/job/123069590093) passes recovery/startup and seven complete graphical steps, then cannot recognize the full USDT contract in the public hover tooltip. The phrase-grid failure is passed in this run; later token/contact/recovery steps are not. The source-stable artifact contains no tooltip image or per-attempt decoder metadata, so it cannot itself identify a locator or OCR failure. |
| PASS, diagnosis | Actual disposable-profile reproduction with official Ubuntu 24 Tesseract 5.3.4 and verified DejaVu Sans Mono reproduces the exact failure. The bounded tooltip locator succeeds repeatedly; all four former OCR modes misread the prefix or merge header/address lines. The guarded public crop displays the complete correct address. `reports/ci-tooltip-correct-mono-baseline.json`, `reports/ci-tooltip-correct-mono-baseline-public-tooltip-block.png`. |
| PASS, control only | The first actual probe passes because its legacy font configuration incorrectly selects proportional DejaVu Sans even for `monospace`. This is not mono-font equivalence. Explicit family checks expose that mismatch before the corrected reproduction. `reports/ci-tooltip-mono-baseline.json`. |
| PASS, exact reader and controls | All 106 current GUI-helper regressions pass with both system OCR and official Ubuntu 24 OCR. Two actual public crops and a matching synthetic positive pass; eight rendered altered-address controls reject through the complete combined decoder, including `O` prefixes, `l`/`I`, changed hex, missing/extra bytes and duplicates. Complete-ring/dot, clipping, supported dark normalization, exact-byte, deadline/error and private-capture guards pass. Six real font-family checks preserve sans/mono separation. `reports/ci-tooltip-helper-tests.log`, `reports/ci-tooltip-helper-ubuntu24-tests.log`. |
| PASS, complete actual desktop | All 24 canonical uninstrumented steps pass with stable sources using official Ubuntu 24 OCR and the corrected mono profile. Both initial and independently restored profiles use the additional exact whole-line decoder after the four former modes fail. Save/retry/rejections/Load/Use/restart, authenticated backup, all eight matching recovered wallets and clean public-window exits remain required. `reports/wails-ci-tooltip-full-mono.json`, `reports/ci-tooltip-full-mono.log`. |
| PASS, narrow artifact routing | All 23 CI desktop regressions pass. Only the bounded public EVM tooltip image is added to uploads; broad image paths remain forbidden. Fontconfig and DejaVu prerequisites are explicitly installed. `reports/ci-tooltip-artifact-routing.log`. |
| FAIL, separate hosted crash harness | The checks job passes units, security/mutation, race, interoperability, all local-chain integrations (including repaired staking/expiry), fuzzing, USDT, dependency review and all seven headless recovery steps. The final crash drill reports `ProcessLookupError` after three passing core SIGKILL/reopen cases. Its stale `lastCase` label cannot identify the exact subsequent site. This is not a passing complete crash campaign. [Actual job](https://github.com/neodix42/crypto-wallet/actions/runs/40760159215/job/123069590407). |
| PASS, controlled crash diagnosis | An actual owned child exits and is reaped between the former cleanup `poll` and raw `os.kill`; the unchanged method raises `ProcessLookupError`. A sibling real SIGKILL/writer-lock control passes. This reproduces a concrete defect, but the old hosted metadata cannot prove that exact site caused its exception. `reports/crash-helper-before.log`. A stale local component build fails the storage-path assertion and is excluded from crash acceptance (`reports/ci-crash-trace.log`). |
| PASS, corrected crash boundaries | Eight regressions cover the actual exit race, SIGKILL/reap/lock release, process-handle signaling, rejection of recycled numeric targets, disappearing cleanup tasks, mandatory active-process probes, surviving signer rejection and sanitized failure locations. Normal cleanup races are distinguished from missing required crash targets. Both local and hosted-unit targets include these regressions. `reports/crash-helper-expanded.log`. |
| PASS, fresh full crash drill | Freshly built current components pass all seven actual crash/canary checks over 13 processes, 13 persisted files and 20 public frames. Pending roots/confirmation boundaries, core and signer crashes, failed reauthentication, lock release and all secret canaries remain required; requested core SIGKILL must actually occur. Signer signals use pinned process handles, and new failure diagnostics retain only fixed phases/function/line. Current harness SHA256 `f229d4971a33efd3ec71932338525e7aab716413ed031dec1082f6a457fb152e` matches its report. `reports/ci-crash-final-after.log`, `reports/crash-security.json`. |
| PASS, publication only | The separate [build/publication workflow](https://github.com/neodix42/crypto-wallet/actions/runs/40760159231) publishes regular release `0.1.19`. That publication does not pass the failed graphical job. |
| PASS, final aggregate | `make test-ci` passes current Go/stress suites, all 66 React tests, 106 current GUI-helper tests, the eight new process-race regressions and existing build/security-routing tools. `reports/ci-tooltip-crash-test-ci.log`. No application Go/frontend source changes are needed for these hosted harness failures. |
| NOT_RUN at local commit checkpoint | New hosted execution of these repairs; funded networks/Bybit, the clean OS/Wayland matrix and independent security review remain separate unpassed gates. |

No real user profile, secret or public funds are used. The reproduction uses the
same clean-`cf3c0e8` executable as the preceding grid campaign; the later commit
changes only fixtures/readers. The full run uses byte-identical font configuration
to [the committed profile](../tests/e2e/fixtures/hosted-font-families.conf), SHA256
`35c206510b1cc54ccac1393739289d0d196f25d84c0072afdb2ac8efb091cc59`.
See [current desktop checks](CI_DESKTOP.md) and
[public fixture provenance](../tests/e2e/fixtures/evm-public-contract.json).

## Hosted phrase-reader and local staking CI repairs — 2026-10-29

| State | Evidence and limits |
| --- | --- |
| FAIL, hosted at `cf3c0e8` | [Run 40752321716](https://github.com/neodix42/crypto-wallet/actions/runs/40752321716) passes Wails build/archive, controller/frontend/race, NEAR authorization, portable recovery and actual WebKit policy checks, then finds 12 ordinals but no valid phrase/grid rows before any complete GUI step. Sources are stable; phrase words/private pixels are not retained. Downloaded report: `reports/ci-wails-40752321716/wails-wallet.json`. Later graphical steps are not passed. |
| PASS, diagnosis | Forced fallback on actual 12- and 24-word 920px windows reproduces zero rows. Numeric rasterized edges are 29/247/464/682; the old floored-width probes are 29/246/463/680. Both recovery kinds override the base shell width, ruling out the first centered-panel hypothesis. `reports/ci-grid-old12.json`, `reports/ci-grid-old24.json`. |
| PASS, corrected helper/current units | Fractional edges are calculated independently and bounded actual border/interior pixels confirm each complete uniform row. Missing, shifted, ambiguous, wrong-fill and invalid-dimension grids reject. All 95 current helpers, 66 React tests and current Go/stress suites pass through `make test-ci`. `reports/ci-private-grid-helper-tests.log`, `reports/ci-grid-test-ci.log`. |
| PASS, forced actual decoder | The same executable reproduces both old failures and passes corrected 12- and 24-word forced fallbacks with stable sources. Generated 12-word decoding is accepted by Go's private word confirmation; authenticated 24-word backup equals its complete public fixture and passes explicit copy/fit checks. Numeric geometry/counts only are retained. `reports/ci-grid-new12.json`, `reports/ci-grid-new24.json`. |
| PASS, unchanged workflow assertions | AST comparison proves the forced complete-driver variant adds only a temporary broad-reader override/reference and explicit scope; every canonical assertion remains. The measured grid and all wordlist/checksum code are identical. `reports/ci-grid-forced-source-binding.json`. |
| PASS, complete forced-grid recovery | All 24 complete uninstrumented steps pass with stable sources and eight matching restored wallets. Both generated-root and authenticated backup reads use the corrected grid, with broad phrase OCR deliberately disabled only during those reads. Fresh-copy recovery with a different app password, restart, all contact actions and no-payment/private-canary assertions remain. `reports/ci-grid-full.json`, `reports/ci-grid-full.log`. |
| FAIL, separate hosted integration | The same run's checks job passes current units, security/mutation, race and interoperability gates. Local native NEAR, Aptos, Decred, TON and EVM/ERC-20 integrations pass, but the final NEAR staking withdrawal after sandbox epoch advancement returns UNKNOWN on an RPC rejection (`tests/staking/local_test.go:298`). Later fuzz, dependency and recovery/crash steps are skipped, not passed. [Actual job logs](https://github.com/neodix42/crypto-wallet/actions/runs/40752321716/job/123042004076). |
| PASS, controlled staking diagnosis | With the former 20-block validity, a 12-second pre-submit delay on the old fixture produces an independently identified node `Expired` rejection. The corrected fixture completes the full four-transaction contract cycle with the same delay, including lost-ack restart/reconciliation. `reports/near-staking-baseline20-pre-submit12-canonical-tmp.log`, `reports/near-staking-fixed128-pre-submit12.log`. |
| PASS, expiry safety control | A separate real-node 20-block fixture advances 21 blocks and rejects the exact signed transaction as `Expired`. Balance and nonce remain unchanged; restart retains the original UNKNOWN bytes, identity and conflicting-operation reservation. This control is added to the integration command rather than replacing the positive cycle. `reports/near-staking-expiry-control.log`, `reports/near-staking-expiry-local.json`. |
| FAIL, retained diagnosis probes | A proposed 240-block validity with ten-block epochs is rejected by the pinned node, which requires validity at most twice the epoch length. An in-flight delayed RPC probe exceeds the unchanged production HTTP timeout. Neither is counted as a passing fixture; the final controlled comparison delays before submission. `reports/near-staking-startup-240.log`. |
| PASS, publication only | The separate [build/publication run](https://github.com/neodix42/crypto-wallet/actions/runs/40752321795) publishes regular release `0.1.18` with matching app/tag/name. Publication does not pass the failed test workflow. |
| PASS, final aggregate | `make test-ci` passes all current Go/stress suites, 66 React tests and 95 GUI-helper tests. The original integration command passes all nine actual local-chain gates, including the full staking cycle and separate expiry control. All tracked Go/MJS/WASM inputs remain unchanged during that run. `reports/ci-repair-test-ci.log`, `reports/ci-repair-integration.log`, `reports/ci-repair-integration-binding.json`, `reports/integration.json`. |
| NOT_RUN at local commit checkpoint | New hosted execution of this test-only repair. Funded public-network acceptance, the full OS/Wayland matrix and independent review remain separate, unpassed gates. |

See [the grid diagnosis and required guards](CI_DESKTOP.md).
The grid reproductions and corrected decoder runs bind executable SHA256
`112db058866e2b353b57d1b4fdfcfaba5b501a0b25c03f524454d2fd30a5f59e`,
whose Go build metadata identifies clean commit `cf3c0e8`. The phrase-grid repair
changes only the test reader and documentation, not the application. The staking
repair changes test fixtures only: 64-block epochs and 128-block validity give
64 seconds at fixed 500 ms blocks. Fast-forward adds a permanent timestamp
offset, so it is bounded to 48 seconds and the remaining withdrawal epochs are
waited in real time. Production approval, future-head, nonce, RPC and receipt
checks are unchanged. See [the staking fixture scope](../tests/oracles/near/STAKING.md).

## Address-book Save diagnosis and repair — 2026-10-28

The former controller assigned `Address book unavailable` before every read or
mutation and retained it on rejection. Valid saves work across all active network
validators; an invalid address, conflicting contact or storage/session failure
was previously reduced to the same misleading page state. A reproduced frontend
race also allowed an older echoed field value to overwrite newer typing. Finally,
the controller required a list read after a durable save; failure of that read
misreported a committed contact as failed, and retrying could then hit a duplicate.
An actual desktop diagnostic also reproduced a fast successful retry whose form
stayed filled: React could coalesce the busy and completed snapshots, leaving
unchanged canonical empty values unable to reset local inputs. Fourteen observed
success messages and the persisted row distinguish this from a rejected save.
Explicit Go-owned composer replacement fixes successful Save, Clear and Edit
without relying on a transient busy view. The user's exact input is unknown;
no real profile is opened to infer it.

Save now consumes the validated durable acknowledgement directly and exact create
retries return the existing identity without another write. Fixed error categories
identify the blocker without returning submitted text, filesystem paths or raw
provider errors. Input conflicts preserve the draft and unchanged contacts;
uncertain writes invalidate selectable cache, and actual session/storage failures
still revoke authority. Acknowledged public input echoes preserve newer edits.

Earlier tests set controller fields directly and exercised only a fresh valid
graphical contact. They did not cover delayed partial echoes, rejected Save UI,
committed-save/read failure or exact repeated creation. These gaps are now
explicit regressions, including full-length Aptos addresses and contact names,
and coalesced same-value form resets. Baseline reproduction records are
`reports/addressbook-field-echo-baseline.json` and
`reports/addressbook-coalesced-reset-baseline.json`.

| State | Evidence and limits |
| --- | --- |
| PASS, backend and protocol | All eight active mainnets and 11 testnet/local descriptors, existing encrypted vaults, exact retry without generation/ciphertext changes, duplicate/size categories, actual failed-write lock, strict IPC and private error canaries. A real encrypted UNKNOWN payment/reservation survives contact retries and restart unchanged. Full affected suites and focused six-package race pass: `reports/addressbook-save-all-backend-tests.log`, `reports/addressbook-save-diagnostics-race.log`. |
| PASS, controller/race | Durable Save/Delete require no second list RPC; correctable rejections keep draft/contacts; forged account/network/field/edit-ID acknowledgements reject; incomplete lists remain explicitly partial; storage/session failure locks; unknown write acknowledgement never claims failure to commit. Existing epoch, selection and lifecycle guards pass. `reports/addressbook-save-controller-race.log`. |
| PASS, current aggregate | `make test-ci`: current Go suites, stress regressions and all 66 React tests pass. All 90 final current GUI-helper tests pass separately, including exact bounded status-bar observation and private/out-of-bounds/body-text rejection. Frontend tests cover paste then Save without blur, delayed echoes at 66/80/4096 characters, authoritative resets, disabled state, changed field identity and explicit same-value composer replacement. `reports/addressbook-save-ci.log`, `reports/addressbook-save-final-helper.log`. |
| PASS, portable artifact and recovery | Fresh single-Go build/package and isolated extraction; seven recovery/migration checks across three disposable installations/24 descriptors; eight real private-geth payment checks; eight actual WebKit security and three inspector checks; ten installation checks. No real profile or public funds. Logs: `reports/addressbook-save-{build,recovery,payment,webkit-security,inspector,installer}.log`. |
| FAIL, first graphical attempt | The new observer checked the seven-second success message only after locating the saved row. It timed out with stable sources. A guarded public-only diagnostic confirmed the contact was saved, its composer cleared and its Use control available; the transient message had expired. This is an observer-order failure, not a passing desktop campaign. `reports/wails-addressbook-save-first-failed.json`. |
| FAIL, intermediate product acceptance | The stronger repeated-save check then exposed a genuine uncleared local composer after a successful fast save. Stable guarded public diagnostics establish the defect; no rejection or unchanged form was treated as success. `reports/wails-addressbook-save-repeat-failed.json`, `reports/addressbook-coalesced-reset-baseline.json`. An unrelated full-run generated-phrase observer read only 11 ordinals; later workflow steps were not passed in that attempt. `reports/wails-addressbook-save-full-phrase-ocr-failed.json`. |
| FAIL, broad feedback observer | Targeted and complete attempts then stopped at duplicate-name feedback (the complete run had passed nine earlier steps). An immediate guarded diagnostic confirmed the exact correct message and preserved row with 1× footer OCR; broad 2× page OCR missed the prefix. The final observer checks the exact message only inside the owned status bar, without glyph repair or body-text acceptance. Earlier failed results remain separate: `reports/wails-addressbook-save-full-duplicate-feedback-failed.json`, `reports/wails-duplicate-name-diagnostic.json`. |
| PASS, targeted actual desktop | All five targeted uninstrumented steps pass with stable sources on the recorded final binary. Initial and repeated Save visibly clear a freshly filled composer and retain one selectable row; invalid-address, duplicate-name and duplicate-recipient feedback are exact; the cached row remains usable. Actual exit/restart, Enter unlock and Load/Use restore the exact full recipient from the encrypted profile. No payment is prepared, approved or sent. `reports/wails-addressbook-save.json`. |
| PASS, complete actual desktop | All 24 uninstrumented steps pass with `sourceStable=true` on the recorded final binary. Generated-root setup, all eight wallets, actual NEAR/Ethereum views, Settings/backup/Appearance/Bybit cancellation and Enter unlock pass. Save/retry/all three rejections/Load/Use are repeated after independent phrase restore with a different app password; all eight restored addresses match. `reports/wails-wallet.json`, `reports/addressbook-save-full-gui.log`. |
| NOT_RUN at local commit checkpoint | Hosted workflow for the new commit. Local results do not certify a later release build; follow that exact commit's checks. |
| NOT_RUN | Separate physical-machine migration, full clean OS/Wayland matrix, funded public networks/Bybit and independent review. |

The tested local executable is SHA256
`4d712a69cc01772b28188ebcd3449a732a7cd82e6c57ed778cbe34a199ec763a`.
The checklist records this candidate only; it is not production or funded-network
acceptance. See [address-book behavior](ADDRESS_BOOK.md).

## Address book, compact assets and USDC spot directions — 2026-10-28

| State | Evidence and limits |
| --- | --- |
| PASS, encrypted contacts and protocol | Contacts are scoped to each owned account and exact automatically assigned network, with existing chain-specific validators for all eight active mainnets and 11 testnet/local descriptors. Tests cover old-vault compatibility, encrypted reload, malformed/duplicate/oversized data, Unicode display controls, retired-network refusal, final-delete recovery identity, strict IPC, persistence failures and unchanged prepared payments. Backend and focused race logs: `reports/addressbook-backend-tests.log`, `reports/addressbook-backend-hardening-race.log`. |
| PASS, controller/race | Recipient save/load icons, named contact edit/delete, TON comment, same-account asset-preserving draft fill, no implicit signing, stale/foreign reply rejection, lock cleanup, draft-preserving tab navigation and ongoing-read completion. Removed monitor exposition preserves actual session-lock callbacks and internal fault state. `reports/addressbook-controller-race.log`. |
| PASS, USDC backend | Exact USDT/USDC quote allowlist, checked provider base/quote, buy/sell wire/HMAC, received-asset fees/taxes, separately approved funding, price/spend/fee private summaries, tamper rejection and encrypted restart/no replay. Existing USDT digests and pinned on-chain assets remain unchanged. Full affected-package tests/race and focused USDC regressions pass; `reports/usdc-exchange.json`. Live authenticated/funded acceptance is NOT_RUN. |
| PASS, current units/security/stress | `make test-ci` passes current Go suites, all 59 frontend tests and stress regressions. All 82 final GUI helper regressions pass. Full affected-package race and focused controller/backend hardening race pass. Ten Bybit-client/signer semantic overlay mutants are killed. Five-second Bybit-auth and strict-JSON fuzz campaigns execute 16,271 and 84,933 cases without failure. Public scope only, no real credentials. |
| FAIL, retained desktop attempts | Initial sparse OCR omitted the USDT decimal cell; later broad OCR confused the contract prefix, merged an enabled selector with its border, and misread a contact button/recipient. Guarded public crops established the correct app output. The final driver uses exact bounded cells/tooltip blocks, independently guarded normal/contrast selectors and 1×/2× label/recipient observations, with no character repairs or weakened private-window guards. Earlier failed reports remain separate, including `reports/wails-addressbook-tokens-first-failed.json`, `reports/addressbook-tooltip-failed-wails-wallet.json` and `reports/addressbook-recipient-ocr-failed-wails-wallet.json`; their later steps were not passed. |
| PASS, actual targeted and complete GUI | Four targeted steps and all 24 complete uninstrumented Wails steps pass with `sourceStable=true`: exact Token/Balance/Decimals rows, full hover-only contract and dismissal, USDT selection/units/owned receive address, and actual recipient Save → persist → Use → clear → Load → Use. The complete campaign repeats token/contact checks after independent phrase restore, compares all eight owned addresses, and checks Settings, backup, Appearance, Bybit cancellation, restart and Enter unlock. `reports/wails-addressbook-tokens.json`, `reports/wails-wallet.json`. No transaction is prepared or approved by the contact flow. |
| PASS, final portable artifact | Fresh Go build/extraction and exact four-file archive; ten disposable installation checks; seven headless independent-profile recovery/migration checks covering all 24 descriptors; eight real private-geth payment checks; eight actual WebKit security and three inspector checks. Reports: `go-only-build.json`, `portable-install.json`, `portable-phrase-recovery.json`, `portable-send.json`, `wails-security.json`, `wails-inspector.json` under `reports/`. |
| NOT_RUN | New hosted workflow, real Bybit account eligibility/funded USDC trade, public funded-network roundtrips, clean OS/Wayland matrix and independent security review. No real user storage/secrets or mainnet funds are used. |

See [address-book behavior and checklist](ADDRESS_BOOK.md) and [Exchange scope](EXCHANGE.md).

The recorded local executable is SHA256 `300fa572bf8fcb5a3d1cdc3963a735f3df0b920e80fbb113072e79100a578c72`.
Release builds have their own version/artifact identity and require their own checks;
this record does not certify a later executable or a funded Bybit account.

## Storage directory rename — 2026-10-28

| State | Evidence and limits |
| --- | --- |
| PASS, migration/security units | Shared `cryptowallet` path for coordinator, preferences and Settings. Atomic no-replace whole-root migration preserves both profiles, current/previous/interrupted ciphertext, permissions/inodes and public preferences. Tests authenticate moved ciphertext, reject busy writers on either network, simultaneous roots, unsafe links/files/modes and relative configuration, and exercise 20 concurrent migrations. Startup conflict stops before preferences/backend creation; public diagnostics redact private error details. |
| PASS, current units/race/build | `make test-ci`, focused race checks across migration/core/controller/Wails/CLI, checkout-input regressions and a fresh Go build/extraction/package pass. All unchanged secret-handling, derivation and chain policies remain. First draft tests exposed an overly restrictive check on ordinary Ubuntu configuration parents (0775); compatibility is retained while wallet roots/profiles remain owner-only and no permissions are rewritten. |
| PASS, actual portable migration/recovery | Seven headless steps on the built executable: disposable generated legacy layout migrates with exact ciphertext/preferences before unlock, then unlocks all 24 unchanged descriptors across eight networks at indices 0, 1 and 127. Separate installations restore the same descriptors from the phrase with the original or a different local password. Public IPC/files/logs pass secret-canary checks. `reports/portable-phrase-recovery.json`. |
| PASS, commit guards | Destination collisions introduced immediately before the rename, including empty directories, are never overwritten. Replaced source inodes reject. Three copied-package semantic mutants (no-replace, source identity and writer lock) are killed by their exact assertions after passing controls; production sources are unchanged by the campaign. `reports/storage-migration-mutants.json`. |
| PASS, actual desktop and installation | All 22 actual Wails steps pass with stable sources: generated-root setup, all eight wallets, token controls, new Settings storage path, authenticated backup, appearance persistence, fresh-profile restore and Enter unlock. Actual per-user install/uninstall preserves synthetic profile data. Native WebKit security and inspector rejection pass. `reports/wails-wallet.json`, `reports/portable-install.json`, `reports/wails-security.json`, `reports/wails-inspector.json`. Installation does not launch the application or migrate real user data. |
| PASS, actual local-chain payment | Eight source-stable checks execute the real Go signer/payment pipeline against isolated genesis-funded geth, verify the new testnet vault location, exact receipt/balances/fee/nonce and reject public RPC/secret canary leaks. No mainnet funds. `reports/portable-send.json`. |
| NOT_RUN | New hosted workflow, clean OS/Wayland upgrade matrix and independent review. Existing funded-network acceptance gates are unchanged; no real profiles/secrets or mainnet funds are used. |

See [storage directory and conflict recovery](STORAGE_DIRECTORY.md).

## Window layout, storage location and desktop integration — 2026-10-28

| State | Evidence and limits |
| --- | --- |
| PASS, current units and race | `make test-ci`: current Go/frontend/tool checks pass, including all 55 React tests. Focused controller/Wails/CLI race checks pass. Window sizing covers monitor bounds, all supported recovery word counts and fonts, unchanged private prompt authority, and exact mainnet/testnet and HOME/XDG storage-path display without opening storage. |
| PASS, layout supplement | Thirteen actual system WebKit rendering cases with compiled React and public fixtures/mock bridges: eight-wallet overview and default 18px 12/24-word backups fit tested normal viewports. At 24px with 24 words and a 1080px monitor cap, 38px of safe body scrolling remains necessary; constrained viewports keep overflow and footer access. This is layout evidence, not a real-wallet authorization/recovery campaign. `reports/window-layout.json`. |
| PASS, original icons | SVG and matching 512px desktop/128px embedded PNGs regenerate exactly; independent PNG decoding checks dimensions/transparency. The actual X11 window's icon property matches the embedded ARGB pixels exactly. No external icon or brand copied. `python3 scripts/app-icons.py --check`. |
| PASS, installer and package | Exact four-file archive hashes/modes and real extracted executable diagnostics. Thirty-seven current build/tool tests, including 13 installer cases, unsafe destination/ancestor refusal and atomic rollback. Ten actual-binary disposable installation checks cover menu/icons, GIO diagnostic execution, upgrade/retry, download-directory removal and uninstall preserving a synthetic profile. `reports/portable-install.json`. |
| FAIL, corrected startup diagnostic | First actual run exposed a main window origin above the monitor after startup height clamping. Centering after GTK allocation corrects it. A separate exact-icon test decoded Xlib's sign-extended native longs incorrectly; decoding their specified low 32-bit CARDINAL values preserves exact ARGB identity. Failed reports remain separate from later passes. |
| PASS, actual 24-word backup | Final real Go application: eight rows without vertical wheel movement, main window at `[80,32,1440,1036]`, exact embedded icon, Settings storage label/profile suffix and existing disposable vault. Password-authenticated 24-word backup at `[340,60,920,980]` shows every numbered word and Copy phrase initially, stays within the display, does not scroll and copies only after the private click. Four steps pass with stable sources. `reports/wails-recovery-layout.json`. |
| FAIL, first complete GUI attempt | Eight steps pass through generated-root setup, overview, staking, table copy and ETH/USDT metadata; the subsequent USDT Send observation exceeds its per-operation deadline. A separate targeted run and guarded public diagnostic establish that OCR missed the real selector and clicked its repeated balance symbol while ETH stayed selected. Later steps are not passed by those runs. `reports/desktop-layout-first-full-failed-wails-wallet.json`. |
| PASS, repaired selector observation | Exact contrast-decoded symbol must lie inside an observed bounded enabled button, left of its independently matched balance. Wrong glyphs, balance-only candidates, disabled controls and unbounded fills reject. All 71 current helper tests and the actual targeted token campaign pass; exact contract/units, owned address and no-payment/authority checks remain. No production asset code or timeout changes. |
| PASS, complete actual application | All 22 steps pass with stable sources and the final binary: generated phrase, overview, all eight wallets, NEAR staking, USDT selection, Receive/Send, Settings storage, authenticated 12-word no-scroll backup/copy, Appearance/Bybit geometry, independent fresh-profile phrase restore with all eight exact addresses, restart and Enter unlock. `reports/wails-wallet.json`. Separate final 24-word checks pass. |
| PASS, native security and build | Actual ephemeral WebKit/network/storage restrictions and production inspector rejection pass with stable sources. Fresh Go build/extraction, embedded notices, exact four-file archive, root installation and pinned workflow lint pass. No Electron/Debian build tools run. `reports/wails-security.json`, `reports/wails-inspector.json`, `reports/go-only-build.json`. |
| NOT_RUN at commit checkpoint | New hosted workflow, clean supported OS/Wayland/monitor matrix, public funded acceptance and independent review. No real profile or mainnet funds are used. |

## Hosted native-security display startup follow-up — 2026-10-28

| State | Evidence and limits |
| --- | --- |
| FAIL, hosted at `44a8c69` | [Run 40701103846](https://github.com/neodix42/crypto-wallet/actions/runs/40701103846) passes archive, controller/security and independent binary recovery checks, then the native WebKit policy probe's private X11 display never signals readiness. Native policy runtime, inspector and complete wallet GUI steps are not passed. No display stderr was retained, so the historical report cannot establish the precise cause. |
| PASS, separate hosted release | The same commit's build and publication workflow succeeds. That does not pass its failed test workflow. |
| PASS, complete hosted checks job | Its checks job passes current units, mutation/security, the complete two-phase race command, interoperability, all local-chain integrations, fuzzing, isolated EVM transfers, dependency review and headless recovery/crash checks. The overall run remains failed because of the separate Wails startup. |
| PASS, controlled diagnosis | The unchanged full driver reproduces the readiness timeout when public diagnostics exceed its stderr-pipe capacity. This demonstrates a real harness deadlock mechanism, without establishing the lost historical stderr. Shared display-file offsets alone did not reproduce failure. The failed reproduction is retained separately. |
| PASS, repaired actual security probe | Frozen normal and noisy runs execute all eight checks with identical native policy/clipboard producers; 270,468 startup diagnostic bytes no longer block readiness. Both complete an owned X11 setup handshake within 0.08 seconds, preserve the five-second deadline, receive zero witness HTTP requests and clean their display processes. `reports/wails-security-stderr-deadlock-after.json`. |
| PASS, negative control and regressions | Controlled early exit remains FAIL with exit 23, a bounded 4 KiB diagnostic tail and policy/clipboard explicitly NOT_RUN. Sixty-five current helper regressions cover announcement framing, owned PID/UID, delayed fragmented setup, bounds, descriptor closure and stubborn descendant cleanup. |
| PASS, complete local security target | `make test-wails-security`: pinned fork verification, actual Go policy tests, native WebKit/clipboard policy and actual app inspector rejection all pass with stable sources. No production C/Go policy or wallet driver changes. The prior full 20-step GUI evidence still binds the unchanged application and driver. |
| NOT_RUN at commit checkpoint | New hosted execution of this startup correction. Public funded operations, clean supported OS matrix and independent security review retain their separate gates. |

## Hosted table-copy and race-stress follow-up — 2026-10-28

| State | Evidence and limits |
| --- | --- |
| PASS, hosted NEAR checks at `ece6768` | [Run 40695614368](https://github.com/neodix42/crypto-wallet/actions/runs/40695614368) recognizes the exact 25-byte public contract at native resolution and passes every staking assertion. This establishes the prior OCR repair on the hosted runner. |
| FAIL, hosted GUI | The next main-table copy step receives no verified dialog. Its fixed window-edge click did not observe the actual button. The evidence cannot establish a product defect or successful copy; subsequent GUI steps are skipped. |
| PASS, diagnosis only | Actual guarded public pixels at the hosted window geometry show a partly clipped button. The first whole-button locator probe rejects it; that failed probe remains failed. A bounded horizontal table reveal must precede measurement. No private pixels are retained or public-network funds used. |
| FAIL, hosted race stress | The same run completes its functional stress workloads without a reported data race but measures signer-lifecycle p99 at 60.440580 seconds, above the unchanged 60-second budget. The stress and signer packages compete under two-package race execution. Subsequent checks-job steps are skipped. |
| PASS, local race isolation | The full uncached race stress package passes under two-CPU affinity: lifecycle p99 28.834226 seconds against 60 seconds, production-KDF p99 2.470457 seconds against 15 seconds, all 1,000 signed fake-ledger payments reconciled and no unresolved payments. Existing workload/resource limits and source files are unchanged. Seven routing regressions require every package exactly once, sequential execution, fresh stress measurement and both phases even after failure. `reports/ci-race-stress-two-cpu.json`. |
| PASS, focused actual GUI | Final Ubuntu 24 OCR run at the hosted window geometry uses one ordinary horizontal table reveal and one measured-button click, copies the exact independent fixture address and keeps the account overview open. Stable sources. The failure crop is only a public row region, including an address suffix; it contains no private window pixels. `reports/wails-main-row-copy-final-ubuntu24.json`. |
| PASS, local current checks | `make test-ci`, 52 current-interface helper regressions on both OCR versions, all 67 local helper regressions, 23 CI routing/privacy checks, pinned workflow lint and root specification checksums. Narrow public-row failure artifacts remain guard-checked; no general screenshot glob is uploaded. |
| PASS, complete actual local GUI | Final `make test-wails-wallet` with Ubuntu 24 OCR passes all 20 steps with stable sources: generated phrase, NEAR staking, measured table copy matching the independently opened Ethereum wallet, all eight addresses, token controls, authenticated backup/copy, Appearance/Bybit geometry, fresh independent phrase restore and Enter unlock. `reports/wails-wallet.json`. Local rendering is not a clean Ubuntu 24 OS matrix. |
| NOT_RUN at commit checkpoint | Next hosted execution. Separate public funded operations, clean supported OS matrix and independent review remain outstanding. |

## Hosted contract-text observation follow-up — 2026-10-28

| State | Evidence and limits |
| --- | --- |
| PASS, hosted checks job at `8e677a2` | [Run 40690429440](https://github.com/neodix42/crypto-wallet/actions/runs/40690429440) passes the complete checks job: current units/helpers, mutation/security, race, interoperability, real local integrations, fuzz, isolated EVM transfers, dependency review and headless recovery/crash checks. Its separate GUI job fails; the overall run is not green. |
| FAIL, hosted GUI | Precise diagnostics show correct NEAR wallet, first-attempt navigation and AstroStakers, but full contract OCR remains false. Sixteen repeated tab clicks do not fix that recognition error. The overall GUI campaign remains failed. |
| PASS, diagnosis only | Ubuntu 24/Tesseract 5.3.4 and DejaVu Sans Mono reproduce `poolv1` → `poolvl` on synthetic public text. Earlier sans-matched local GUI probes did not preserve the mono fallback and therefore did not establish hosted equivalence. See [the corrected diagnosis](CI_DESKTOP.md). |
| PASS, exact decoder | Both OCR versions reproduce the raw public-crop misread and read the exact 25 contract bytes after anchored segmentation/padding. Both reject the committed synthetic wrong-`l`/wrong-`I` image fixtures; 72 additional synthetic near-misses reject. No whitelist, address rewriting or reduced identity check. Genuine mono-font false negatives remain failures. |
| PASS, local final tests | `make test-ci`, all `make test-security-ci` checks, 35 current-interface regressions on both OCR versions, 50 complete helper regressions, 23 CI routing/privacy-artifact checks and pinned workflow lint. All 24 general, five Bybit and five Exchange mutants are killed with current stable sources. |
| PASS, full local GUI with Ubuntu 24 OCR | `make test-wails-wallet`: all 20 steps and stable sources using extracted official Tesseract 5.3.4. Focused five-step campaigns also pass under 5.3.4 and 5.5. This is local system rendering, not a clean Ubuntu 24 desktop matrix. |
| NOT_RUN at commit checkpoint | New hosted execution of the contract-crop correction. The local full GUI and raw fixture results do not certify hosted rendering, public funded operations or independent review. |

## Hosted mutation/navigation repair — 2026-10-28

The failed [run 40683603591](https://github.com/neodix42/crypto-wallet/actions/runs/40683603591) is retained as a failure: four mutation campaigns timed out and the Wails navigation observer did not reach its NEAR Staking assertions. See [the diagnosis and repair scope](CI_DESKTOP.md). No wallet security policy, accepted network, production timeout or release authentication check is changed by this repair.

| State | Evidence and limits |
| --- | --- |
| FAIL, hosted at `59e063f` | Current unit/frontend/helper checks and Go security units pass; 20 general mutants are killed and four are INVALID at 120 seconds. Wails startup/phrase setup passes, then the coarse NEAR-navigation stage times out. Later job steps are skipped, not passed. |
| PASS, diagnosis only | Unmodified signer package takes 68.348 seconds locally. A two-CPU broad-mutant diagnostic observes the intended assertion, then expires in unrelated receive/QR work; that diagnostic is not a passing security campaign. Original-source targeted staking and a CI-like font probe reach the real page. The original hosted GUI timeout remains unreproduced. |
| PASS, repaired security | All 24 general mutants killed in 95.868 seconds with stable sources. Four affected campaigns also pass under two-CPU affinity in 42.950 seconds, with all six required controls and exact failures. Five Bybit and five Exchange mutants, Go security packages and the current Go/React surface checks pass. `reports/ci-security-validation.json`. |
| PASS, regressions | `make test-ci`: current Go packages, all 55 React tests, 11 mutation-driver and 27 current Wails startup/navigation regressions. Twelve build-input regressions, 23 namespace/routing checks, all three pinned workflow lints and independent read-only review pass. |
| PASS, targeted GUI | Final actual CI-font staking: five steps, stable sources, complete validator, unknown real offline state and inert disabled withdrawal. An intermediate overly strict heading detector failed and was corrected using guarded public observations; its failed report is retained separately. `reports/wails-staking-ci-fonts-fixed.json`. |
| PASS, complete local GUI | Final `make test-wails-wallet`: all 20 steps, stable sources, generated-root setup, real NEAR Staking, all eight addresses, ETH/USDT controls, authenticated phrase backup/copy, Appearance and private Bybit geometry, fresh independent phrase restore and Enter unlock. `reports/wails-wallet.json`. No real user profile or public-network funds are used. |
| NOT_RUN at commit checkpoint | Revised hosted execution follows commit/push. Funded public-network/Bybit operations, the full OS matrix and independent review remain separate. |

## Hosted test scope update — 2026-10-28

The owner removed legacy Electron tests and Go/frontend coverage measurement/enforcement from GitHub jobs. Explicit CI targets retain current Go/Wails/React tests and shared security/recovery protocols while full local targets and coverage thresholds remain available. No application code, network support, signing policy or release publication check is relaxed. See [the CI scope and historical results](CI_DESKTOP.md).

| State | Evidence and limits |
| --- | --- |
| PASS, local current targets | `make test-ci`, `make test-security-ci`, `make test-race-ci` and `make check-deps-ci`. Dynamic Go discovery retains 37 packages, excluding only the legacy Electron launcher. All 55 current React tests pass; security runs kill all 24 general, five Bybit transport and five Exchange authorization mutants. Module verification, vet, reachable-vulnerability checks and current frontend/provenance npm audits pass. |
| PASS, scoped tooling | Pinned actionlint v1.7.12 accepts all three workflows; 12 build-input, 23 CI namespace/routing, three Go package-selection and three surface-routing regressions pass. Current helper modes run 22 build, 16 Wails startup and 12 notice tests. |
| PASS, local retention | Full default helper modes: 58 build, 31 startup and 15 notice tests; the default legacy surface check still builds/tests its 163 Electron cases locally. Local coverage collectors/thresholds and explicit legacy GUI commands remain unchanged and resolve in dry-runs. No new full graphical or coverage campaign is claimed. |
| PASS, read-only audit | All three workflows and their expanded command graph contain no legacy Electron test execution or Go/frontend coverage measurement. Current Wails GUI isolation/cleanup, chain integrations, shared recovery/crash security and release provenance checks remain. Local aggregate: `reports/ci-current-scope.json`; command logs are retained beside it. |
| NOT_RUN | Hosted execution of the revised workflow follows push. Prior coverage or legacy Electron results remain tied to their original source commits. |
| NOT_RUN, outside this change | New coverage, graphical acceptance, funded network/Bybit tests, full OS matrix and independent review. Removing a hosted gate records no passing evidence for it. |

## Appearance, unlock, Bybit and Base update — 2026-10-28

The owner request adds Light/Dark and public font preferences (Light/18px by default), distinct selected Settings tabs, Enter-based unlock, a larger Bybit credential prompt and a Connect-only exception to repeated password entry. It explicitly removes active Horizen support while retaining authenticated historical encrypted records and every other family. Base retains canonical ZEN and gains exact-contract ERC-20 import plus bounded read-only candidate discovery. See [APPEARANCE.md](APPEARANCE.md) and [ERC20.md](ERC20.md).

| State | Evidence and limits |
| --- | --- |
| PASS, prior immutable CI | [run 40667566633](https://github.com/neodix42/crypto-wallet/actions/runs/40667566633) on e51d21e passed both jobs, including coverage, actual Wails workflows and the repaired legacy Unlock timer observer. This does not certify the new feature changes. |
| PASS, scoped local | Frontend appearance/protocol suites with unchanged per-file floors; Go public preference safety, private prompt wire serialization, current Connect consent/session/persistence guards, Base candidate authorization separation and retired-vault compatibility under race detection. |
| PASS, scoped real execution | Two actual standard-token contracts with 6/18 decimals on each of Ethereum/Base Sepolia-shaped owned local EVMs: 8 signed transfers, exactly 12 mined transactions including 4 deployments; independent receipt/event/balance/nonce/native-gas checks. Base fee oracle is a deterministic fixture, not actual rollup economics. |
| BLOCKED, live provider | Base Blockscout candidate-inventory request returned HTTP403 in this environment. Controlled indexer/RPC tests pass; live inventory completeness/availability is not claimed. Exact-contract import is independent. |
| PASS, actual local GUI | Final normal and instrumented Wails campaigns: 20 steps each, unchanged source, all eight addresses restored in a fresh independent app copy using a different app password. Targeted Appearance also passes; actual private Bybit fields/footer at 24px and Enter unlock are verified. No Bybit credentials are committed or live requests made. |
| PASS, full local aggregate | `make test`, `make test-security`, all-package `go test -race -p 2 ./...`, interoperability, all eight real local integration gates, 18 actual bounded fuzz targets, vet, and six fresh-copy headless recovery checks comparing 24 descriptors. All 24 semantic mutants killed with unchanged source and every required passing control. |
| PASS, enforced coverage | `make coverage`: all 33 original package floors and four required local execution gates; both frontend campaigns pass. Controller 97.04%, Wails adapter 95.10%, EVM 96.81%. Full instrumented GUI passes 20 steps and every observed private process has real counters. Raw source/runtime bindings verify against the frozen files. |
| PASS, local artifact | The tested ordinary one-file Go binary is installed as repository-root `./cryptowallet`; existing profiles are not opened, replaced or migrated by installation. |
| NOT_RUN at this checkpoint | Hosted tests for this new feature commit follow push; the separate earlier e51 CI success is not promoted to a result for these changes. |
| NOT_RUN | Full clean supported X11/Wayland/monitor matrix, live/funded Bybit acceptance, public-network token roundtrips and independent security/legal review. No real user secret or automated mainnet funds are used. |

The actual Appearance drill caught a private prompt JSON marshaling defect: a promoted kind-specific marshaler omitted its sibling appearance field. Explicit serialization and all-kind one-use wire regressions fix it. Retained desktop registry assertions also needed the exact user-authorized 8 networks/10 assets on mainnet and 11 networks/12 assets on testnet; no other network or security threshold was removed. An intermediate mutation campaign was invalid because its input driver changed and one broad password test timed out under competing race instrumentation. The password mutant now requires an unmodified passing control and the exact wrong-reauthentication assertion; the final full 24-mutant run passes with unchanged source. Larger typography also required bounded real backup-body scrolling and guarded Light-theme OCR contrast handling in the GUI driver; exact control-state, phrase and clipboard comparisons remain mandatory.

## CI status timing observer — 2026-10-28

The remaining failure in hosted run
[40653531321](https://github.com/neodix42/crypto-wallet/actions/runs/40653531321)
was a legacy Unlock test that counted two OCR passes as message-expiry delay.
The Wails job and security/race/interoperability/integration/fuzz/coverage gates
passed; the later legacy payment regression was skipped after the observer
failure. See [CI_DESKTOP.md](CI_DESKTOP.md) for the exact diagnosis and captures.

The test now captures the guarded public status bar at 6.8/8.0 seconds before
decoding either image. Capture deadlines remain before 7.0/8.5 seconds, actual
visible/absent text is required, and private/unknown windows block pixel access.
The app's seven-second timer and production payloads are unchanged.

| State | Evidence and limits |
| --- | --- |
| PASS | 22 focused startup/timing regressions, seven existing OCR regressions, 45 release-evidence integrity checks, all 163 retained desktop tests, syntax/whitespace checks and independent read-only review. Exact 7,000 ms timer assertions remain enforced. |
| PASS, actual local UI | Normal and deliberately slowed real-Tesseract runs on an isolated X11 display and public fixture profile. Both verify pre-expiry visibility, absence by 8.5 seconds, geometry, no outline, unchanged vault, canaries and cleanup. Delayed decoding finishes at 15.032 seconds after valid 6.811/8.013-second captures. |
| PASS, scoped local execution | Previously skipped legacy payment check: seven actual private-geth receipt/balance/fee/nonce and canary assertions; no public-network funds. |
| NOT_RUN at this source checkpoint | Full revised hosted CI after commit/push. Earlier successful coverage and local scoped tests do not certify this follow-up's full workflow. |

## Multiple Ethereum ERC-20 assets — 2026-10-28

Ethereum mainnet/Sepolia wallets now show balances for every configured asset,
with exact contract/precision and per-token unknown states. Contract import
requires a private exact-policy confirmation and current password; the signer
persists the approved policy in the encrypted vault and restores it on unlock.
Native ETH fees, standard-transfer-only signing, canonical USDT/ZEN policies,
all existing networks and derivation identities remain intact. Imported assets
are excluded from unreviewed Bybit routes. See [ERC20.md](ERC20.md) for commands,
manual tracking/recovery behavior and issuer/proxy limitations.

| State | Evidence and limits |
| --- | --- |
| PASS | Actual two-token local EVM execution (6/18 decimals): four Go-signed transfers out/back, independent ethers calldata/receipt/log/balance/gas/nonce checks, exactly six transactions including two deployments; runtime/precision/false-result faults reject safely. |
| PASS | Private import authorization/cancellation, current password, stale session/generation, persistence failure, encrypted fresh-engine reload and exact signing; direct vault/child-handler malformed/null/duplicate/cross-profile/boundary tests. Explicit zero decimals is supported; missing/null precision is rejected. |
| PASS | Nine controller tests plus actual isolated Wails presentation: separate ETH/USDT rows, full contract, exact units and same verified owned receive address. Public RPC remains deliberately unavailable; graphical balance observations are unknown, not mocked successes. |
| PASS | Full local unit/security/race/interoperability/integration/fuzz/dependency commands. Twenty-two semantic mutants are killed, including four ERC-20 policies; all eighteen bounded fuzz targets execute mutations. Scope-specific reports retain their own source snapshots. |
| PASS | Rebuilt/installed ordinary one-file Go binary; actual ephemeral WebKit/inspector restrictions and fresh-copy headless recovery comparing 27 canonical descriptors on nine networks. Installation opens no real profile. |
| PASS | Final combined source-stable coverage: all 33 package floors and all four required local execution gates. Wails adapter 95.43%, controller 96.87%, EVM 97.05%, retained GTK 95.09%; all six raw profiles and independent source/runtime verifiers pass. Both frontend campaigns pass. |
| NOT_RUN at this source checkpoint | Hosted CI follows commit/push. Inspect the exact commit's Actions results; this checked-in checklist records local acceptance. |
| NOT_RUN | Public funded ERC-20 transfers, full clean OS/Wayland acceptance, combined GUI-approved real-node payments and independent security/legal review. No mainnet funds or user secrets were used. |

## CI production-runtime repair — 2026-10-28

Run [40632779639](https://github.com/neodix42/crypto-wallet/actions/runs/40632779639)
passed its Wails job, but the broader checks failed during coverage. Production
Wails attempted GTK initialization in a test with no display, and the graphical
coverage campaign ran before its CI-only namespace permission was installed.
Missing counters then obscured that startup error. These were actual failures;
the earlier passing development-tag tests did not exercise this configuration.
The later NEAR approval-title refactor had also invalidated the literal native
confirmation mutation anchor; its repair now requires a passing control and the
specific cancelled-confirmation assertion to kill that mutant.

The application now rejects missing/blank X11 and Wayland display settings before
starting child roles or opening profile storage. CI sets up its scoped AppArmor
test profile before coverage, preserves cleanup, and reports unit, security,
race, interoperability, integration, fuzz and coverage failures as separate steps.
No application sandbox setting or production security requirement changes.

Coverage also now measures the shipped React UI and actual private Wails
processes, keeping the existing package/file thresholds. Only diagnostic
`walletcoverage` builds inherit a validated private counter directory and flush
real statement counters before a reply; ordinary builds retain their restricted
prompt environment. Every observed private window PID must have its own counters.
Updated NEAR registry fixtures retain all network/asset identities and bind the
current implementation hash.

| State | Evidence and limits |
| --- | --- |
| PASS | Production-tag missing-display regression: both profiles reject empty/whitespace settings without creating profile files. Focused controller race/vet checks also pass. |
| PASS | CI helper ordering/command allowlist, build-tool regressions and all three pinned actionlint workflow checks. No local AppArmor policy was changed. |
| PASS, scoped | Actual V8 coverage of all shipped React/TypeScript modules, including both mount entrypoints; private/protocol floors remain 95% statements/90% branches, other executable modules 90%/85%. Component coverage does not establish WebKit or public-network acceptance. |
| PASS | Final source-stable combined Go/frontend coverage, all original package floors/local gates and the added real two-token execution gate; no skipped external test is promoted to passing. Coverage integrity: 12 regressions; release-evidence validation: 45 regressions; startup guard: 10 regressions. |
| NOT_RUN at this source checkpoint | Hosted execution follows commit/push. Clean OS/Wayland, GUI-approved real-node payments, remaining funded-network and independent-review gates retain their separate scopes. |

A later local coverage rerun timed out in the portable memory test. A covered
200-repeat reproducer established a test-harness race: an exiting traced thread
returned `ESRCH`, then fatal-assertion cleanup blocked in `exec.Cmd.Wait`. The
test-only tracer now handles this exit race and drains only its own process
group with bounded cleanup, preserving the required injected fault and normal
helper exit. Actual aborted exec-stop/clone-stop regressions verify complete
reaping and helper termination. This changes no production memory protection.
The fixed covered stress run passes 250/250 iterations without skips in
130.811 seconds; ten legacy/memory race repetitions, focused portable race,
nonportable unit and vet checks pass.
The failed run is retained as failed evidence; prior full passes do not certify
the tracer follow-up's full coverage or hosted checks.

## NEAR staking extension — 2026-10-28

Implemented **NEAR Wallet → Staking** through the actual Go FunctionCall/signing/journal pipeline: stake, partial/all unstake, withdraw all, exact `get_account` state and private password-authenticated approvals. No generic contract call or new secret export is exposed. [TP-100–104 checklist, commands, trust limits and precise test evidence](NEAR_STAKING.md).

| State | Evidence and limits |
| --- | --- |
| PASS | Twelve independent official SDK staking vectors, unchanged transfer vectors, strict state/plan tests, 10,000 malformed cases, 36 submission/reconciliation cases and 104 downstream-receipt checks. |
| PASS | Actual official contract on pinned local NEAR: full stake → partial/all unstake → epoch-gated withdraw, independent liquid/delegated balances, four encrypted durable confirmations, cancellation and lost-ack restart/original-hash reconciliation. Validator proposals are explicitly paused; consensus rewards are outside this fixture. |
| PASS, recorded GUI scope | Five actual isolated Wails checks for Staking navigation, exact pool/units, unknown/offline state, disabled Withdraw and graceful exit. No mocked RPC and no funded graphical approval. |
| PASS, scoped | Affected race/vet/frontend/type checks; seven semantic mutants killed; 10-second staking-policy fuzz campaign; fresh NEAR/signer/core/dispatcher statement coverage exceeds unchanged 95% floors. |
| PASS, partial public-testnet scope | Fresh random faucet-funded account, actual password-authenticated 0.01-NEAR stake and unstake_all confirmed; independent pool state verified. No public seed fixture or mainnet funds were used. |
| PARTIAL / NOT_RUN | Testnet withdrawal awaits real pool epochs (`can_withdraw=false`). Actual GUI-approved staking execution, full clean-OS/Wayland/coverage/soak and independent review remain separate. Existing production gates are not waived. |

## CI checkout repair — 2026-10-28

Release run [40631055106](https://github.com/neodix42/crypto-wallet/actions/runs/40631055106) failed in `setup-node` because the configured npm lockfile was absent from commit `b874fde`. The Wails adapter/frontend, pinned fork and new helpers existed only as untracked local files. The cache path was correct; disabling caching would have hidden the first missing input without repairing the build. This repair commits the complete source inventory and adds a Python-only checkout preflight before compiler/cache setup.

| State | Evidence and limits |
| --- | --- |
| PASS | Full pinned-fork inventory verification: 963 upstream files, 20 explicit wallet patch entries, 976 final files. Generated frontend output, `node_modules/`, `.tools/`, executable artifacts and profiles stay excluded from Git. |
| PASS | 58 build/install/release regressions, 15 license-inventory regressions, 16 React tests and focused Wails/controller race tests. The Go results reused valid cached test results for unchanged code. All three workflows pass pinned actionlint. |
| PASS | Twelve checkout-preflight regressions, including missing/untracked lockfile and fork sources, ignored uncommitted frontend source, lock drift and fork tampering. The actual index contains all 1,015 checked build inputs. |
| PASS, clean Git checkout | `python3 scripts/go-build-test.py` rebuilt locked npm dependencies, production frontend, notices and the one-file Go archive from a disposable committed worktree. No application source or generated asset was copied from the development tree; only development SDK/compiler/module caches were reused. Extracted diagnostics work without those caches or toolchains and create no profile. Electron/Debian tool invocations: zero. Report: `reports/ci-checkout-build.json`; this build check does not certify a new GUI/network campaign. |
| NOT_RUN | Hosted build/release for the repair commit, pending push. No additional security, funded-network, OS-matrix or production-readiness gate is claimed. |

## Initial Wails / React distribution — recorded 2026-10-28 candidate

The owner selected the sibling charting project's main UI architecture: Wails v2.17.0 and React/TypeScript with system WebKitGTK 4.1, replacing the handwritten GTK interface. Charting's optional Chromium Screener is not included. CryptoWallet retains one Go executable containing embedded frontend assets and coordinator/signer self-roles, unchanged profile/vault/derivation identities and all nine networks/twelve asset identities. Node/npm compile the frontend only; runtime prerequisites are system GTK3/WebKitGTK. There is no Electron/Chromium bundle or SUID-helper setup. The Go roles apply no syscall sandbox; the pinned Wails implementation also explicitly disables WebKitGTK's renderer sandbox while enforcing local-asset and ephemeral-storage policy. [Current trust boundary and evidence](WAILS_UI.md).

| State | Evidence and limits |
| --- | --- |
| PASS — local build-tool regressions | 58 build/install/archive/release continuity checks and 15 dependency-license provenance checks passed after adapting their runtime identity to Wails/WebKitGTK. Twenty CI-only namespace-helper regressions and all three pinned actionlint workflow checks pass. These are tool regressions, not an actual Wails GUI pass. |
| PASS, current recorded candidate | Actual Wails build/package/extracted diagnostics and six disposable actual-binary installation checks bind the b82b8c executable. No Electron/Debian tool was used, the archive has one regular executable, system WebKitGTK is required and notices/frontend assets are embedded. |
| PASS, actual Wails GUI | `reports/wails-wallet.json`: nine uninstrumented workflows plus an extra graceful-exit row covering all three window closes pass with sourceStable=true, including random phrase/word confirmation, full wallet addresses/tabs/copy, Receive QR, Send presentation, authenticated numbered phrase backup/copy, fresh restoration under a different password and locked restart/unlock. Actual GUI payments and clean OS/Wayland acceptance remain separate. |
| PASS, root installed candidate | Atomically installed regular 0755 `./cryptowallet` has exact tested SHA256 `b82b8c06efd7f7ed849e9467f0a0aabd328f08f0e92f81e4a740ce47eaabb260`, version 0.1.1 and runtime `wails-webkitgtk4.1; portable-go; sandbox=none`. Installation opened no real profile. |
| PASS, recorded headless candidate | Six fresh-copy recovery checks compare 27 canonical descriptors on nine networks/three indices; eight actual private-geth Send checks verify a real receipt, exact balances/fee, nonce 1/no duplicate and durable reconciliation after locked restart. Both bind version 0.1.1 executable SHA256 `b82b8c06efd7f7ed849e9467f0a0aabd328f08f0e92f81e4a740ce47eaabb260`. No GUI payment approval, real user secret or mainnet funds were used. |
| PASS, current source-stable Go scope | `reports/wails-go-tests.json` binds full Go package tests, focused Wails/controller/session/IPC/CLI race checks and repository vet to unchanged sources and exact logs. Optional integration gates retain their own scopes. |
| PASS, focused local test scope | Fourteen Wails adapter tests, controller and CLI race tests cover current private lifecycle/copy guards. Sixteen React component tests pass on unchanged frontend sources. These are separate from actual WebKit/GUI and funded-network acceptance; historical GTK results are not reused. |
| NOT_RUN, coverage driver implemented | Current Wails frontend/runtime coverage measurement must run on unchanged sources; historical GTK/Electron counters do not certify Wails. The production-evidence verifier remains a separate migration gate. |
| NOT_RUN / unfinished integration | Combined Wails-GUI-approved real-node Send acceptance, clean Ubuntu 24.04/26.04 X11/Wayland lifecycle/upgrade/uninstall matrix, funded public-network/Bybit acceptance, 24-hour soak and independent security/legal review. |

This checklist distinguishes implemented migration work from executed acceptance. No real profile, user secret or mainnet payment is authorized for tests. [Detailed commands and current results](WAILS_UI.md) retain remaining gates. Earlier sections below are historical, not evidence for a rebuilt Wails executable.

## Historical handwritten GTK distribution — 2026-10-28

The owner's portable-binary request replaces the default Electron distribution with one Go executable using system GTK3. The old launcher started Chromium, which required a configured sandbox; renaming that launcher did not make it a self-contained Go wallet. The new `cryptowallet` contains the UI, coordinator and signer roles and starts its own child roles through private inherited pipes. It installs no syscall sandbox or SUID helper. The existing vault formats, configuration paths and all nine networks/twelve asset identities remain unchanged. [Build, security boundary and evidence checklist](PORTABLE_GO.md).

| State | Evidence and limits |
| --- | --- |
| PASS | Native ELF/version/dependency checks and a single regular `cryptowallet` member in the archive. Actual build succeeds with Node, npm, Electron and Debian packaging executables forbidden. Safe temporary installation and unrelated-file rejection pass. |
| PASS | Full default Go package tests; focused native controller, private-prompt lifecycle, supervisor and session-monitor race tests. Private-bus lock/suspend/shutdown tests pass; they do not establish real OS acceptance. |
| PASS | Current native binary: six headless recovery checks across three isolated copies, matching all 27 canonical descriptors on nine networks and three indices. Eight isolated actual-geth execution checks independently verify the approved amount, transaction, receipt, fees, balances, nonce and durable reconciliation. No public-chain funds or user secrets were used. |
| PASS — scoped adapter | Seven race-enabled native GTK private-dialog adapter tests on an owned Xvfb display. These are instrumented adapter tests, not a replacement for the actual application drill. |
| PASS — actual native GUI | All nine source-stable scenarios on the uninstrumented installed candidate: generated phrase and recorded-word confirmation, all nine wallet addresses/copy controls, tabs, Receive QR, Send form/units, authenticated numbered phrase backup/copy, an independent fresh-profile restore with a different app password, and locked restart. |
| PASS floors; aggregate FAIL / BLOCKED | All 31 unchanged Go coverage floors pass across five source-stable profiles. The original pinned Decred simnet prerequisite remains BLOCKED, so the aggregate remains FAIL. TON and actual local USDT execution gates pass. [Exact measurements and skipped cases](COVERAGE.md). |
| NOT_RUN — unfinished integration | Native production-evidence verifier migration and a combined native-GUI-approved local-node Send campaign. The headless private-node transfer and graphical Send-form checks are separate evidence; neither establishes this combined gate. The retained Electron production verifier cannot certify this executable. |
| NOT_RUN | Clean Ubuntu 24.04/26.04 X11/Wayland and real OS lifecycle matrix, hosted execution of the changed workflows, public funded testnet/Bybit acceptance, full 24-hour soak, independent security and license review. |

Native reports are `reports/native-wallet.json`, `reports/native-ui.json`, `reports/portable-phrase-recovery.json`, `reports/portable-send.json`, `reports/sessionwatch.json`, `reports/go-coverage.json` and `dist/portable-build-verification.json`. The installed version 0.1.1 executable has SHA256 `bfc3652c18274f807eb823084bfd68b0c94c9fc0cd3e4d12d7e5612bb4dc18dd`; the GUI, recovery, private-node Send, build and temporary-install checks bind those exact bytes. The separate instrumented GUI run is coverage evidence only. A failed attempt is not a passing gate. Production readiness remains unestablished, and a new development build is not an audit claim.

## Historical Electron Copy phrase update — 2026-10-27

The authenticated **Back up recovery phrase** dialog now offers **Copy phrase**. It copies the ordered Go-provided words without numbering. Only this explicit button may export the phrase: setup and keyboard copying remain blocked. The dialog explains that other apps and clipboard history may retain the words and asks the user to clear the clipboard after use. No automatic or guaranteed erasure is claimed.

The private command accepts no text parameters and returns a value-free acknowledgment. Electron main binds it to the live delivered backup prompt, exact trusted main frame/window and pending `backupPhrase` request. Closed, locked, stale, ordinary-renderer, setup and other prompt requests fail closed. Clipboard failures use fixed feedback without exposing native error contents. Copying does not approve or close the dialog, change vault files or bypass the existing per-view Go confirmation/password check. This is the owner's narrow exception to the earlier blanket clipboard prohibition; no other secret export is added.

| Status | Evidence and scope |
| --- | --- |
| PASS | **163 frontend tests**, zero skipped; all eight shipped JS files **100% statements**. Main branches **98.58%**, portfolio **98.27%**, remaining six including secret prompt/preload **100%**. Tests reject wrong frames, kinds, delivery states, arguments, stale callers and native clipboard failures; duplicate clicks and late completions cannot repopulate closed UI. |
| PASS | **14 actual installed backup checks** on an owned private X11 display, including exact copied word order, no numbering, keyboard-copy rejection, no automatic copy, cancellation/wrong-password protection, fresh repeat authentication, unchanged ciphertext and original optional BIP39 passphrase warnings. Only a published synthetic phrase was intentionally copied to the private display clipboard; no user desktop clipboard or secret screenshot was used. |
| PASS | **39** canonical packaged recovery checks, **eight** Unlock/status checks and **seven** actual isolated-geth Send checks pass on the same final artifact. Build/install, all **12** packaged payload/fuse checks and runtime versions pass. |
| PASS | Fresh-copy Go recovery **six checks**, **27 matching descriptors** across nine networks/three indices; owned-process crash/canary **seven checks**, bound to the rebuilt Go binaries. |
| PASS — unchanged source | All **193 Go source/test/module hashes** match retained package/coverage evidence. No Go, derivation, network, signing or vault code changed. |
| FAIL / BLOCKED — unchanged | The retained Go aggregate is still **FAIL** because pinned **dcrd v1.10.9** is unavailable; all **25** measured package floors passed, and nine skipped aggregate tests remain explicit. |
| FAIL — production gate | `make verify-release` still rejects existing incomplete acceptance requirements, the blocked Go aggregate and missing external gates. Current frontend, artifact, packaged recovery and local Send bindings pass. |
| NOT_RUN | Full supported OS/Wayland/lifecycle acceptance, new hosted CI/profile execution, funded public-network/Bybit acceptance, full 24-hour soak and independent review. No real user secrets or mainnet spending. |

Source/artifact-bound evidence is in `reports/phrase-copy.json`; source/test logs remain under the existing ignored report/evidence directories. [Recovery instructions](RECOVERY.md) explain clipboard retention and the separate BIP39-passphrase requirement.

## Previous phrase-backup and CI update — 2026-10-27

First-run **Restore from recovery phrase** already existed; the page now makes that choice explicit. **Settings → Wallet → Back up recovery phrase** confirms the request and verifies the current app password before showing numbered words in the isolated Electron dialog. Every view authenticates again. The operation preserves the encrypted vault, generation, recovery completion, keys and journal and adds no file/clipboard/print/QR export. [Behavior and requirement-to-test checklist](PHRASE_BACKUP.md).

| Status | Current evidence and limits |
| --- | --- |
| PASS | **159 frontend tests**, zero skipped; every shipped JS file **100% statements**. **Four** modified Go packages pass fresh tests and focused race checks; both new backend display functions have **100% statements**. Strict prompt/method binding and cleanup are covered. |
| PASS | **13/13 actual installed X11 backup checks**, including first-run import, cancellation/wrong-password refusal, exact numbered words, repeat authentication, clipboard/ciphertext preservation, lock/restart and separate BIP39-passphrase warning. No private screenshots retained. |
| PASS | Full **39/39** canonical packaged recovery regression, **eight** Unlock/status checks and **seven** actual isolated-geth Send checks on the final installed artifact; **six** fresh-copy headless recovery checks and **seven** owned-process crash/canary checks pass on its Go binaries. |
| PASS | Four focused backup semantic mutants killed with passing controls; **16** short fuzz campaigns, explicit bounded stress, vet, public API/type checks and coverage/release-evidence regression tests pass. Full default **18-mutant** campaign was **NOT_RUN** for this change. |
| PASS / FAIL aggregate | All **25** current Go package coverage floors pass against **193** source/test/module hashes. Aggregate remains **FAIL** because pinned **dcrd v1.10.9** is unavailable; nine aggregate skips remain explicit, including optional local/network/soak prerequisites. No floor or prerequisite was removed. |
| PASS / NOT_RUN remote | CI/release workflows now grant userns only to explicitly started desktop-test processes using a temporary named AppArmor profile and always remove it before publication. **20** offline CI-helper checks, **42** build-tool tests, **three** startup-diagnostic checks and workflow lint pass. New hosted profile loading/workflow execution is **NOT_RUN**. |
| FAIL — intentional reproduction | The current wallet under an otherwise unconfined AppArmor context aborts before a window with Chromium's sandbox-helper fatal; the same artifact starts under the existing IDE's userns-enabled profile. This supports the runner-prerequisite diagnosis; the original remote artifact discarded startup logs, so remote resolution is not yet established. [CI evidence and scope](CI_DESKTOP.md). |
| FAIL — production gate | `make verify-release` still rejects incomplete acceptance, blocked Go aggregate and missing external gates. Current frontend, artifact, recovery, local Send and provenance/evidence bindings introduce no new verifier failure. |
| NOT_RUN | Physical-machine restore, full installed Ubuntu X11/Wayland/lifecycle matrix, funded public testnet/Bybit acceptance, complete 24-hour soak and independent security review. No real user secrets or automatic mainnet payments. |

Scoped source/artifact identities and report hashes are in `reports/phrase-backup.json`; the existing ignore policy keeps generated reports/evidence local. Earlier failed automation attempts remain separate from final passes. The original production release gates below remain required.

## Previous Unlock/status correction — 2026-10-27

The previous correction made the compact **Unlock local wallet** form fit without its internal scrollbar and rendered status messages without a rectangular focus highlight. Input-only bottom spacing was reduced; longer prompts kept their scrolling and reachable controls. Secret handling, authorization and seven-second notice expiry were unchanged.

| Status | Measured scope and limit |
| --- | --- |
| FAIL — reproduced before correction | The old installed artifact has a **14-pixel** internal rail, asymmetric input clearances and input movement under a wheel event. Its focused public error has long outline rows. The existing **620×304** size and **32–33-pixel** input/button gap still pass, exposing the previous test gap. Numeric credential geometry only; no private pixels retained. |
| PASS | **154 frontend tests**, zero skipped; all eight shipped JS files at **100% statements**. Error alerts retain focus/announcements without an outline/border/box. Wrapped long labels, full-size masked fields and reachable keyboard controls remain covered. |
| PASS | **Eight focused installed checks**: **zero** internal rail columns, symmetric **27/27-pixel** input clearances and identical input/button bounds under both wheel directions. Compact **620×304** size and **32-pixel** button gap preserved. No public status-outline runs; notice timing, cancellation byte preservation and log canaries pass. Private pixels stayed in memory. |
| PASS | Build/install, all **12** payload comparisons/fuses and matching versions; **42** build-tool tests; **seven** actual isolated-geth Send checks, **six** headless recovery and **seven** owned-process crash/canary checks bound to final installed binaries. |
| PASS | Full **39-check** source-stable packaged regression on the same final artifact. The targeted test supplements the existing workflow and is now required by `make test-packaged`, including its CI/release callers. |
| FAIL — existing release gates | `make verify-release` still reports incomplete required acceptance, blocked Go aggregate and unrun external gates. No new frontend, artifact, packaged recovery or isolated Send binding failure. |
| FAIL / BLOCKED — unchanged | Required pinned Decred prerequisite and other existing production acceptance gates remain incomplete. |
| NOT_RUN | Real user secrets, mainnet spending, private/funded Bybit acceptance, full installed X11/Wayland/lifecycle matrix, complete soak and independent review. |

The current scoped report is [unlock-scroll.json](evidence/unlock-scroll.json), with [focused installed checks](evidence/unlock-layout.json) and the [old failing reproduction](evidence/unlock-layout-before-fix.json). Detailed generated evidence remains under the repository’s existing ignored report/evidence directories; the ignore policy is unchanged. These passes cover the named local scopes, not the missing production gates.

The earlier **2026-10-27** interface update uses a larger display-bounded main window, compact masked Unlock dialog, a **52-pixel** status bar and **seven-second** automatic notice expiry without a Dismiss button. Bybit configuration remains in **Settings → Exchange**; the main Exchange page no longer has its settings shortcut. Secret, authorization, network and recovery rules are unchanged.

## Previous compact-window verification — 2026-10-27

| Status | Measured scope and limit |
| --- | --- |
| PASS | **154 frontend tests**, zero skipped; all eight shipped JS files have **100% statements**, main **98.53% branches**, renderer **98.26%**, remaining six 100%. Deterministic-clock tests cover exactly seven seconds, new-message renewal, obsolete callbacks, idle locks, focus, unload and preserved recovery/payment gates. |
| PASS | Final **0.1.0** portable build/install, all **12** packaged payload comparisons, production fuses and consistent versions. Main default **1440×960**, display bounded; Unlock **620×304 content pixels**, with larger scrollable layouts retained for other prompt types. |
| PASS | **Seven** actual isolated-geth packaged Send checks with independent receipt, exact recipient credit, source fee debit and delayed nonce; **six** headless recovery and **seven** owned-Go-process crash/canary checks match final installed binaries. |
| PASS | **39/39** source-stable actual packaged X11 checks: main **1248×960** on a **1280×1024** display; no locked-screen horizontal scrollbar/movement; Unlock **620×304** with a **32-pixel** input-to-OK gap; four fixed **52-pixel** footer/automatic-expiry observations; no Dismiss or Exchange settings shortcut. Pending recovery remains actionable beyond notice expiry. Private Unlock pixels stayed in memory and only numeric geometry was retained. |
| PASS | Final-producer-bound X11 driver regression: a vanished owned window is absent, original handler/getter restored, unexpected native errors remain fatal. Its intentionally failing child is required rejection evidence, not a passing wallet run. |
| FAIL | `make verify-release`: existing required acceptance remains incomplete, including the blocked Go aggregate and unrun external gates. No new frontend, artifact, packaged recovery or isolated Send binding failure. |
| FAIL / BLOCKED — unchanged | Full Go aggregate requires the unavailable pinned Decred simnet prerequisite. No Go code or dependencies changed for this interface task. |
| NOT_RUN | Funded/private Bybit acceptance, public-chain payments, complete installed Ubuntu X11/Wayland/lifecycle matrix, full soak and independent review. |

The scoped source/artifact-bound report is [window-compact.json](evidence/window-compact.json). An initial component test rewrite incorrectly moved every action into Settings; the retained failed log and corrected guard remain distinct from final passing coverage. The first 39-check desktop run passed its assertions but contained an unsupported metadata clause about component DOM-width measurement. Its exact source/report/log are retained; the clause was removed and all 39 checks reran on the unchanged application. The current measurements use public pixels and native input, not DOM geometry or private dialog screenshots.

The previous 2026-10-25 interface update uses a reserved fixed-height bottom status bar, including informational validation failures and pending Receive guidance. Wallet rows show exact native amounts with observation details on hover and complete untruncated addresses. Open wallets always show the receive address/copy icon, use asset buttons and identify the selected asset in their titles. Send uses whole-asset **Amount** wording and no QR-image scan control. Tab navigation no longer outlines page headings. See [WALLET_STATUS.md](WALLET_STATUS.md) for behavior, approval boundaries and current evidence.

The preceding balance update distinguishes a NEAR implicit account that has not been created on chain from an unavailable RPC. A zero requires structured absence at an exact fresh final block; network errors, removed/restricted keys and ambiguous responses remain unavailable. An unconfigured Decred wallet displays authenticated-TLS node guidance and skips futile balance queries. Its historical synchronization limits remain unchanged. See [BALANCE_CONNECTIVITY.md](BALANCE_CONNECTIVITY.md) for setup and that candidate's evidence.

The preceding launcher update filters only three complete, precisely identified Chromium X11 atom-cache messages. Other errors, unknown atoms, FATAL output, malformed/partial/binary data and oversized lines remain visible. The bounded stderr helper has no coordinator IPC descriptors; Electron still replaces the launcher on its locked creator thread, preserving coordinator parent-death behavior. See [X11_DIAGNOSTICS.md](X11_DIAGNOSTICS.md) for that historical candidate's implementation and verification.

The earlier interface update makes **Settings** a main-window tab immediately to the right of **Exchange**, with **Wallet**, **Exchange** and **Journal** subtabs. Bybit configuration remains under Settings → Exchange and the local payment journal under Settings → Journal. Asset controls distinguish owned addresses, EVM token contracts and HyperCore token identifiers. Clearer signer credential labels preserve the authentication design. [The Settings evidence](EXCHANGE_SETTINGS.md) describes its previous source/artifact; its floating notices have now moved into the status bar.

Earlier ASAR hashes, counts and candidate-specific PASS results below are historical. The previously RUNNING soak no longer has its recorded process or a completion report; it is **NOT_RUN/partial**, not active or passing.

The current local build is an **unsigned development candidate**, version **0.1.0**, with mainnet selected by default. Production acceptance and independent review remain incomplete. The owner deferred Decred-specific implementation work and public funded testnet campaigns for this hardening batch; their original release gates remain open. See [PRODUCTION_HARDENING.md](PRODUCTION_HARDENING.md) and the [remaining checklist](PRODUCTION_READINESS.md).

PASS means the named scope ran successfully. RUNNING does not mean complete. NOT_RUN identifies missing execution, and BLOCKED identifies a demonstrated obstacle. Local nodes, same-host installations and component tests do not establish public-network, physical-machine or complete installed-OS acceptance. Tests used public/disposable fixtures only; no real user profile or secret was accessed and no mainnet funds were automatically sent.

Every root specification and applicable instruction was read; no applicable AGENTS.md was present. Source/test hashes and binary/ASAR identities identify the modified working tree; a base Git commit alone does not. [candidate.json](evidence/candidate.json), [production-hardening.json](evidence/production-hardening.json) and generated source inventories retain the candidate bindings.

## Previous wallet/status interface verification — historical 2026-10-25 evidence

| Status | Measured scope and limit |
| --- | --- |
| PASS | **148 frontend tests**, zero skipped; all eight shipped JS files at **100% statements**, main **98.47% branches**, renderer **98.26%**, remaining six 100%. Tests cover all twelve assets, exact amount strings, asset-change approval invalidation, keyboard focus, complete addresses, signer-bound copy, locked cleanup and fixed safe error guidance. |
| PASS | Six added notice-boundary regression groups exercise actual main-process frame handling: only informational notices receive a negative automatic dismissal; password, phrase, Receive and approval windows retain explicit replies. Exact method/title/summary matches yield one fixed recovery mismatch code; raw notice text and injected backend codes remain unavailable to the portfolio. |
| FAIL — first packaged attempt | Actual Go creation can return a successful pending wallet after wrong words. The first notice-routing version reported completion. Final code reports the fixed mismatch and refreshes the existing wallet; new tests require actionable pending controls and no replacement creation, receive or send. This real integration failure remains retained separately. |
| PASS | Final **0.1.0** build/install, all **12** production payload comparisons, fuses and version checks. Five focused Go amount/coordinator/approval tests pass; `1` remains a whole-asset decimal value converted exactly in Go. |
| PASS | **Six** fresh-install headless recovery and **seven** owned-Go-process crash/canary checks against the final installed Go hashes. These do not establish separate physical-machine or complete Electron/OS crash acceptance. |
| PASS | **Seven** actual packaged Send checks on the final ASAR against isolated real geth: independent successful receipt, exact recipient credit, source fee debit and delayed nonce. Public genesis fixtures and no outside network route. |
| PASS | **34/34** source-stable actual packaged X11 checks on the final candidate: three fixed **88-pixel** footer/layout observations, four heading-outline observations, independently verified complete addresses, asset buttons and whole-asset units, Receive QR/copy, recovery, restart, profile isolation and secret-canary/log scans. Earlier failures remain retained separately. |
| PASS — unchanged source | All **192** Go source/test/module hashes exactly match the prior package-test and **25** coverage-floor evidence, including TON emulator and isolated USDT execution gates. Those full scopes were not rerun for frontend-only changes. |
| FAIL / BLOCKED | Overall Go coverage remains **FAIL** because required pinned **dcrd v1.10.9** is unavailable. Nine aggregate skips remain explicit; no original floor or prerequisite was removed. |
| NOT_RUN | Private Bybit/funded acceptance, live configured Decred balance, complete clean Ubuntu X11/Wayland/lifecycle matrix, complete soak and independent review. Local interface verification does not close production gates. |
| FAIL | `make verify-release`: required acceptance requirements remain incomplete, including the blocked Go aggregate and external gates. No new frontend, artifact, packaged recovery or isolated Send binding failure. [Verifier log](evidence/wallet-status-production-gate.log). |

The scoped report is [wallet-status.json](evidence/wallet-status.json), with commands and source/artifact identities. Earlier component expectation failures and VM coverage-attribution measurements remain distinct from the final passing suite. [WALLET_STATUS.md](WALLET_STATUS.md) explains the resulting interface and meaning of Bybit approvals.

## Previous NEAR and Decred balance candidate — historical 2026-10-25 evidence

| Status | Measured scope and limit |
| --- | --- |
| PASS | Ten new hermetic NEAR regression groups cover verified absence, exact final-block context, malformed/error ambiguity, stale/wrong chain, funding races, invalid descriptors, missing/restricted keys and transport/cancellation failures. Preparation still refuses an uncreated sender. |
| PASS | Actual pinned NEAR sandbox: fresh implicit account zero before creation, real signed local funding, exact funded balance afterward, independent recipient queries and rejected removed/restricted keys. Explicit **read-only** default-mainnet probe also verifies absence of a public-fixture account at a final block; no public transaction or user wallet involved. |
| PASS | **135 frontend tests**, zero skipped; all eight shipped JS files at **100% statements**, renderer **98.40% branches**, main **98.41%**. Missing Decred configuration avoids RPC calls; configured failures/stale replies remain unknown. |
| PASS | Full Go package tests and all **25** unchanged coverage floors, bound to **192** source/test/module hashes. NEAR measures **98.03%** statements. Actual TON V5R1 emulator, isolated USDT execution and focused NEAR/core race-detector checks pass. |
| FAIL / BLOCKED | Overall Go coverage gate remains **FAIL** because pinned **dcrd v1.10.9** is unavailable. Nine aggregate skips are explicit; the NEAR sandbox and public read-only probe ran separately. No gate or floor was waived. |
| PASS | Rebuilt and installed **0.1.0** wallet; all **12** packaged payload comparisons, production fuses and consistent versions pass. **Seven** actual packaged Send checks execute against isolated real geth; **six** headless fresh-install recovery and **seven** owned-Go-process crash/canary checks pass against these binaries. |
| PASS | **29/29** source-stable actual packaged X11 recovery checks, including two new Decred overview/wallet setup-guidance observations. Six live-log observations contain no Mesa, ordinary IPC stack or known X11 atom diagnostic. Public-pixel automation uses disposable profiles only; this is not the full installed OS matrix. |
| NOT_RUN / deferred | Authenticated live Decred mainnet balance: no configured synchronized trusted-TLS node. Persistent historical synchronization remains deferred; increasing the bounded scan budget alone does not overcome its sequential requests and 30-second deadline. |
| NOT_RUN | Public funded testnets, complete installed X11/Wayland/lifecycle matrix, complete soak, private Bybit acceptance and independent review. This fix does not establish production readiness. |

That candidate's scoped report is [near-dcr-balances.json](evidence/near-dcr-balances.json). The first public-probe command selected a nonexistent test and ran none; its result is **NOT_RUN**, retained separately from the correctly selected passing probe. The first formal frontend run caught a stale static-text assertion after the wording changed; that assertion was corrected and the full suite reran successfully. Earlier candidates below retain their historical results and bindings.

## Previous X11 diagnostic candidate — historical 2026-10-25 evidence

| Status | Measured scope and limit |
| --- | --- |
| PASS | Exact diagnostic filter: six top-level tests, 45 named subcases and bounded-line/chunk loops, with **100% filter-function statement coverage**. Existing **32** real launcher exec/private-pipe checks and **12** new isolated helper lifecycle cases pass. Final complete launcher coverage is **94.23%** (**147/156** statements), above its unchanged **90%** floor. Genuine queued diagnostics survive ordinary and abrupt parent termination. |
| PASS | `make install`, **12** artifact payload comparisons, production fuses/ASAR inventory and matching **0.1.0** versions; actual disposable X11 startup and **27/27** source-stable final-candidate packaged recovery checks. Six live-log observations contain no known X11 atom message, Mesa diagnostic or IPC stack trace. The same final runtime passes **seven** actual isolated-geth packaged Send checks. No real user profile, secret or mainnet funds used. |
| PASS — unchanged source | The **132** frontend tests and all eight files' **100% statement coverage** remain bound to unchanged frontend source; renderer branches **98.38%**, main **98.41%**. This does not reuse the earlier candidate's launcher or packaged acceptance. |
| PASS | Source-stable full Go package tests and all **25** coverage floors, bound to **190** source/test/module hashes; actual TON V5R1 emulator and isolated USDT execution gates pass. Complete launcher and supervisor race-detector runs pass; a new whole-repository race campaign is not claimed. |
| FAIL / BLOCKED | Full Go coverage aggregate **FAIL** solely because required pinned **dcrd v1.10.9** is unavailable and its simnet gate is **BLOCKED**; eight optional cases remain explicitly NOT_RUN. Owner-deferred Decred provisioning did not remove the prerequisite or reduce any floor. |
| PASS | **Six** fresh-install headless Go protocol recovery checks and **seven** owned Go-process crash/canary checks rerun against the changed launcher/final binaries; these do not establish separate physical-machine or full Electron/OS crash acceptance. |
| NOT_RUN | Full supported X11/Wayland OS matrix, complete soak, independent review and live private Bybit/funded network acceptance. The exact-message workaround does not close these gates. |

The scoped report is [x11-diagnostics.json](evidence/x11-diagnostics.json). Earlier source/artifact-specific reports below retain their historical scopes; current aggregate status must be read separately from individual passing checks.

## Previous Settings and notice candidate — historical 2026-10-25 evidence

| Status | Measured scope and limit |
| --- | --- |
| PASS | **145 frontend tests**, zero skipped; all eight shipped JS files have **100% statement coverage**. Renderer branches **98.38%**, main **98.41%**, other six files **100%**. Component checks cover main-window Settings order/navigation, journal isolation, fixed-position dismissible notices, token/owned-address labels, HyperCore/EVM identifier isolation, cancellation and sanitized stale/error handling. |
| PASS | Full Go package tests and all **25** measured package floors; native-input regressions, actual TON V5R1 emulator and actual isolated USDT execution also pass. The retained GTK input tests describe unshipped legacy code. |
| FAIL / BLOCKED | The full Go coverage wrapper reports **FAIL** because its required pinned **dcrd v1.10.9** executable is unavailable. Its Decred simnet gate is **BLOCKED**; eight optional cases are explicitly NOT_RUN. Decred provisioning is deferred by the owner. No floor, prerequisite or aggregate requirement was removed to obtain a pass. |
| PASS | **16** bounded local fuzz targets at **three seconds each**, source stable; **five** Exchange signer policy mutants killed. These do not establish long-duration stress or independent review. |
| PASS | Final **0.1.0** portable build/install, **12** payload comparisons and production fuses/ASAR inventory. The actual final-candidate X11 drill passes **26** source-stable checks: Settings/Journal navigation and persistence, full owned Ethereum address versus USDT contract through public-pixel OCR, three floating-notice layout observations, empty API-input/app-password cancellation with unchanged vault, receive QR/copy, Send-form navigation, restart, profile isolation, nine network wallets and synthetic secret canaries. API-secret field labels were not independently read by the packaged drill. |
| PASS | **Seven** final-candidate packaged Electron Send checks with independently queried actual isolated geth receipt, exact recipient credit, source fee debit and nonce; **six** headless fresh-install phrase-recovery checks and **seven** Go-process crash/canary checks bound to the final binaries. These do not establish separate physical-machine or complete Electron/OS crash acceptance. |
| NOT_RUN | Live private Bybit authentication, credited deposits, spot fills and independently verified withdrawals; no real API credential or mainnet funds used. Original full OS, soak, public-network and independent-review gates remain open. |

The scoped source/artifact-bound report is [settings-main.json](evidence/settings-main.json), with referenced frontend, packaged, recovery, crash, fuzz and mutation measurements. The broader [Exchange aggregate](evidence/exchange.json) is **FAIL** because the current Go wrapper's required Decred simnet prerequisite is blocked. Source bindings and aggregate status must be checked alongside individual passing results.

## Original Exchange implementation candidate — historical 2026-10-24 evidence

The explicitly requested Bybit extension was implemented and installed as `./wallet`, version **0.1.0**. The optional tab uses real Go Bybit V5 requests for separately approved deposits, spot asset/USDT swaps and withdrawals to the selected owned wallet. It retains all nine mainnet domains and adds canonical Ethereum USDT for twelve asset identities. This requires a Unified Trading Account; Classic-only flow and unsupported regional withdrawal questionnaires are not implemented. The hashes and counts in this section describe that original artifact, not the later Settings layout. See [EXCHANGE.md](EXCHANGE.md).

| Component | Original candidate SHA-256 |
| --- | --- |
| `wallet-core` | `79f9efee548a857e64f6c1a38097ef236c2030eb169d5b075ed294736afc8af7` |
| `wallet-launcher` | `164b9c11ee193392dab11ea0cf484bcd94fb1d91e02281609a5b6bbd13c34065` |
| `wallet-signer` | `6340d8f4a7773e873ffc6a98d8e5cafa20dddaa3d5b553158240fe5df09db077` |
| `app.asar` | `013c01b218cf05e1a5a295e9333e7d67a66a29488281c78ba8b82b2064c2d9d6` |

| Status | Original measured scope |
| --- | --- |
| PASS | Source-stable full Go/native coverage: **186** source/test/module hashes, **25** measured package floors; original dcrd/TON gates and the new actual isolated USDT EVM execution gate pass. Core **96.84%**, Bybit client **99.54%**, exchange routes **100%**, signer **96.75%**, vault **96.93%**. Critical floors remain 95%; launcher glue retains 90%. Seven optional cases explicitly skip, including the all-chain soak and separately gated local-node cases; the report lists every skip. |
| PASS | **125 frontend tests**, zero skipped; all eight shipped JS files have **100% statements**. That candidate's renderer branch coverage is **98.24%**, main **98.41%**. These are component tests, separate from packaged execution. |
| PASS | **365 core tests/subtests** and **131 Bybit client tests/subtests**, including hostile provider data, wrong routes, actual TON registry identity/memo, auth/state/persistence/lock faults, complete fills/taxes and overflow that must not become zero. The coordinator fixture models signer/provider responses; it is not a live exchange. |
| PASS | **23 actual packaged X11 checks**, including all three new Exchange checks: permanent tab navigation, visibly disabled disconnected money buttons, and cancellation at app-password/API-input dialogs with unchanged vault. No API key was entered or custody confirmation approved. The same candidate passes the separate **seven-check actual isolated geth Send** drill, with exact receipt, recipient credit, source fee debit and nonce. |
| PASS | Six headless recovery checks across three independent fresh application copies, and seven owned-process crash/canary checks, bound to the current binaries. These do not establish separate physical-machine or complete Electron/OS crash acceptance. |
| PASS | Three actual Go-signed USDT transactions execute against retained canonical USDT runtime in isolated Ganache, independently decoded with ethers; exact credit/debit/log/gas/nonce/no-extra-transaction checks and malformed/pending issuer-state regressions pass. No public consensus or funded Ethereum acceptance is implied. |
| PASS | Full Go race, vet, dependency/module checks, workflow lint, 16 actual bounded three-second fuzz targets, five client policy mutants, five signer policy mutants and 14 retained wallet mutants. The Bybit package also has two separately bounded 15-second fuzz campaigns. No reachable Go/npm vulnerabilities were reported; one advisory remains in an uncalled required Go module. |
| PASS | 42 build-tool, five coverage-integrity, five campaign-integrity, 18 release-authentication, **28** release-evidence and 13 notice-collection regressions. The evidence verifier now also requires the actual USDT execution gate; missing or duplicate substitutes cannot pass. |
| NOT_RUN — partial | A replacement source/test-binary-bound **86,400-second non-Decred soak** was started for this candidate, but it no longer has its recorded process or a terminal completion result. It exercised the production KDF/lifecycle and fake-ledger journal, not Bybit. Incomplete state is retained in `reports/soak.json` and `reports/nondecred-soak-run.json`; neither this campaign nor the earlier interrupted campaign passes the scoped or all-chain gate. |
| NOT_RUN | Actual private Bybit authentication, credited deposits, accepted spot fills, regional/whitelist eligibility and independently verified withdrawal credit. No real API key or mainnet funds were used. Independent review and the original public-network/full OS/release gates remain incomplete. |

The original candidate's detailed evidence remains in repository history. The current [exchange.json](evidence/exchange.json) is regenerated for the changed source and reports **FAIL** because the required Decred simnet prerequisite is blocked; historical passing counts above do not override it. [exchange-live.json](evidence/exchange-live.json) records the unrun private acceptance. A missing or changed report fails the local evidence collector. Reproduce it after the named checks with `python3 scripts/exchange-evidence.py`; this does not perform any exchange call. Local PASS never grants production acceptance.

## Previous hardening candidate — historical evidence

The hashes, counts and results in this section predate the Exchange extension. Current Exchange evidence is recorded separately in [EXCHANGE.md](EXCHANGE.md) and `evidence/exchange.json`; these older artifact hashes do not identify the changed build.

Both the 20-check packaged recovery report and the separate seven-check packaged Send report identify this same artifact:

| Component | SHA-256 |
| --- | --- |
| `wallet-core` | `d0a9cab95799361ed288a457e5bc5243e224ffc814546ae496bb2dee9ddd3e71` |
| `wallet-signer` | `5f9d835ff32180c58dd332e1e9e9fd708f46a0e577c2204b7375ab5d19497f59` |
| `wallet-launcher` | `39bf5716b5527b0af4df2a86083b24ae6641f74b65dad6754e41b93d016588d5` |
| `app.asar` | `3b3c86affdc042288f7b878c8dccb65b1a779bf67e060d9163b0491a9f2bfa10` |

| Status | Evidence and limits |
| --- | --- |
| PASS | Source-stable Go coverage: **163** source/test/module hashes, **23** measured floors in **64.214 seconds**. Twenty-two measured packages ship; the retained GTK package is unshipped legacy code. Core 95.36%, launcher 93.55%, signer command 96.77%, signer 97.56%, TON 96.26%, HyperCore 96.95%, supervisor 96.72%, isolation 100%, prompt protocol 95% and vault 96.31%. [COVERAGE.md](COVERAGE.md) reviews all **203** uncovered blocks/**219** statements. Go measures statements, not branches; C/Chromium/third-party internals remain outside these percentages. |
| PASS | **107 frontend tests**, zero skips; all eight shipped JS files at **100% statements**. Main branches 98.41%, portfolio renderer 98.18%, other six files 100%. Secret-bearing prompt logic retains the critical 95% statement/90% branch floor. [Frontend coverage](evidence/frontend-coverage.json). |
| PASS | Headless real Go prompt-protocol recovery: **six checks**, three fresh application copies with separate HOME/config/processes, same/different app passwords, restart locked, and **27 exact descriptors** across nine mainnet domains at indices 0/1/127. No original vault or keyring was copied. [Recovery report](evidence/phrase-recovery.json). |
| PASS | **20 uninstrumented packaged Electron X11 checks**: password/phrase validation, random phrase setup and wrong-word denial, pending-root cancellation/resume/reauthentication, fresh-profile phrase restore, independent public address, table balances/copy, Settings journal, independently decoded receive QR, tabs, restart and profile isolation. Default 12-word GUI scope is separate from all-five-length component tests. [Packaged recovery](evidence/packaged-recovery.json). |
| PASS | **Seven actual packaged Send checks** against pinned geth 1.17.9. The real Electron form, Go-authored approval, masked reauthentication and signing/submission produced a successful type-2 receipt, exact recipient credit of `12345678912345678` atomic ETH, source debit including the execution fee and delayed nonce 1. The app/node ran as an ordinary UID in a loopback-only network namespace with public genesis fixtures and no outside route. This is real local EVM execution with test Engine-API block production, not public-chain/beacon consensus acceptance. [Packaged Send](evidence/packaged-send.json). The recovery report's own unrun-send entry applies to that recovery drill, not this separate passing Send scope. |
| PASS | **Seven owned-process crash/canary checks** across 13 actual Go process clients: core kill during password/recording/challenge, signer kill/abort, failed reauthentication/cancellation, same-root locked restart and tested public IPC/log/file/argv/env canaries, including entropy, seed and derived-key encodings. The driver emulates only typed prompts; it does not establish Electron/host crash-collection, clipboard/browser-storage/QR/network or live-send crash acceptance. [Crash report](evidence/crash-security.json). |
| PASS | Complete desktop plus Go release inventories and publisher-bound OIDC/Sigstore verification implementation: **18 authentication tests**, including real frozen upstream signatures and tamper/wrong-key/identity rejection; **27 evidence-verifier regressions** reject stale source, partial coverage and substituted/incomplete artifacts. No LocalWallet publisher attestation or remote publication was fabricated. [Authentication](evidence/release-auth.json), [evidence verifier](evidence/release-evidence.json), [verification instructions](BUILD.md). |
| PASS | Technical upstream notice/provenance collection and bundling for **39 Go components/40 desktop components**, **13 regression tests** and repeated deterministic collection. Independent license/compatibility/redistribution review remains NOT_RUN. [Notice evidence](LICENSE_NOTICES.md). |
| PASS | Full Go race, final actual TON emulator race, vet, dependency checks, workflow lint, **42 build-tool regressions**, and **14/14 killed semantic mutants**. No reachable Go or npm vulnerabilities were reported; one uncalled advisory remains in a required Go module. Candidate-bound logs retain their exact scope. |
| PASS — scoped execution | **13 non-Decred fuzz targets**, **60 seconds each**, source unchanged. The excluded Decred target and full aggregate remain **NOT_RUN**. The scheduled workflow specifies 300 seconds per target; remote scheduled execution is NOT_RUN. [Long fuzz](evidence/fuzz-long.json). |
| NOT_RUN — interrupted | The pre-Exchange source/test-binary-bound **86,400-second non-Decred soak** was interrupted before its required duration when this extension changed the baseline: production 256 MiB Argon2id, encrypted signer restart/phrase recovery, bounded discovery/growing history and exact signed-journal EVM fake-ledger reconciliation. Live ignored files are `reports/soak.json` and `reports/nondecred-soak-run.json`; retained evidence is a snapshot. No final resources/latency/reconciliation result is claimed. The all-chain 24-hour gate remains **NOT_RUN**. |

For that historical candidate, the pinned local dcrd simnet and actual TON V5R1 emulator passed in its Go wrapper. Optional NEAR/Aptos/geth cases and the full soak explicitly skipped without separate prerequisites. Fourteen retained GTK tests passed with one optional five-minute skip; production signer dependency/linkage contained no GTK window implementation. The historical GTK/XTest long-input evidence does not establish current Electron/Wayland or OS lock/suspend acceptance. The current wrapper's missing dcrd prerequisite is recorded separately above.

## Implemented behavior and remaining milestones

| Milestone | Implemented and tested scope | Remaining release requirement |
| --- | --- | --- |
| 0 Repository/feasibility | Pinned Go 1.27.3, Node 24.19.0/npm 11.17.0, Electron 45.0.0; Ubuntu 26.04 amd64 local portable launch, seccomp and isolated Electron prompts | Independent build/supply-chain review and full supported clean-OS matrix NOT_RUN |
| 1 Vault/profiles/recovery | Argon2id 256 MiB/3/4, XChaCha20-Poly1305, private atomic generations, all BIP39 import lengths, immutable independent profiles, Go word/password checks and canonical phrase restoration | Separate physical-machine/complete OS recovery acceptance NOT_RUN; whole-directory rollback cannot be detected |
| 2 Desktop/receive/history | Mainnet default and separate explicit testnet profile; account/wallet tabs, table balances/copy, main-window Settings with Wallet/Exchange/Journal, floating notices, on-demand Send, verified Receive QR and account/history pages with session/epoch/query/revision-bound single-use cursors | Full Ubuntu 24.04/26.04 X11/Wayland, high-DPI/resize, screen lock/logout/suspend and install/upgrade matrix NOT_RUN |
| 3 Transaction foundation/EVM | Exact integer plans, Go-validated Electron approval/reauthentication, durable original signed journal/reservations, uncertainty handling, independent fixtures, earlier local ZEN runtime tests and current actual packaged geth Send | Required public ETH/HyperEVM/Base/Horizen acceptance NOT_RUN |
| 4 NEAR/Aptos | Real signing/serialization, authority/rotation checks and independent fixtures; earlier source-bound actual local validator/sandbox reports remain available | Current optional local-node cases skip in the aggregate; public acceptance and identified wallet-application imports NOT_RUN |
| 5 Decred/TON | Existing official Decred Child/script/maturity/tree checks and historical simnet regressions; TON exact V5R1 StateInit, actual TVM source/recipient execution, linked archival pages and bounded exact reconciliation | Current simnet gate BLOCKED by unavailable pinned dcrd; Decred-specific work deferred; public network acceptance and exhaustive archival recovery remain open |
| 6 HyperCore | Official pinned SDK fixtures, exact owner/spot/domain/precision checks, committed time-window pages, saturated-query/nonprogress handling and source/recipient effect matching | Actual accepted public Core action NOT_RUN; fresh recipient activation **BLOCKED** by unresolved authoritative fee-selection/debit/receipt semantics |
| 7 Security/recovery/stress | Current prompt/IPC/canary/coverage/race/mutation/fuzz scopes and bounded production-KDF/signed-journal workloads | Pre-Exchange scoped 24-hour run interrupted; all-chain 24-hour, complete Electron/host crash campaign, installed lifecycle matrix and independent review NOT_RUN |
| 8 Packaging/release | Ready-to-run local `./cryptowallet`, portable-only release asset with identical bare numeric tag/name/app version, retained runtime notices and provenance verification; manual Go packaging remains separate; no Debian package | Actual remote OIDC issuance/publication/consumer install, independent supply-chain and legal review NOT_RUN; production aggregate deliberately fails |

Account and journal pages now avoid transporting entire archives through a 1 MiB pipe. The signer keeps the complete authenticated state and reservations; public journal pages redact signed artifacts, and reconciliation retrieves one exact private operation. Tests unlock a real encrypted archive exceeding 1 MiB with 300 independently derived accounts/300 synthetic operations and page 10,000 public account descriptors. The portfolio installs one complete account revision and rejects stale, duplicate, truncated or oversized pages. [HISTORY_PAGINATION.md](HISTORY_PAGINATION.md) records the budgets and limits.

TON continuation follows exact BOC previous-transaction identities; its bounded search reaches beyond the former latest-100 window. HyperCore commits fetched pages, handles inclusive timestamp overlap and rejects unsafe nonprogress. Missing traces or exhausted budgets remain UNKNOWN/SUBMITTED with original reservations retained. Persisted incremental reconciliation beyond current budgets and exhaustive historical recovery remain **NOT_RUN**. Decred retains its existing bounded scan ceiling; no new Decred synchronization is claimed.

## Secret boundary and recovery policy

The owner requires Electron for every application window. Go generates and durably encrypts the BIP39 root, authors prompts, verifies recorded words/passwords, reconstructs immutable spend effects and signs. The separate temporary prompt origin/preload/session handles masked credentials and pending phrase recording; the ordinary portfolio has no prompt retrieval/reply API. Cancellation preserves the same pending root, resume requires reauthentication, under the former policy confirmed roots had no repeated display (the 2026-10-27 owner update adds authenticated manual backup), and changing the app password preserves addresses.

This intentionally trusts the coordinator/supervisor, Electron main and dedicated prompt renderer/preload with transient credential/phrase frames. Ordinary public requests/snapshots, logs, plaintext files, browser storage, clipboard, QR and network requests must stay secret-free; entropy/binary seeds/private keys remain in Go. Go generation does not protect against compromised trusted prompt/main code. Core and signer dump protections are tested; Electron inherits zero core-size limits but post-exec Electron non-dumpability and immunity to privileged host collection are not established. Runtime/OS copies prevent guaranteed erasure. See [ELECTRON_INTERFACE.md](ELECTRON_INTERFACE.md) and [THREAT_MODEL.md](THREAT_MODEL.md).

Written-phrase recovery supersedes the former encrypted-backup workflow; all-Go/GTK application windows were then superseded by the owner's Electron-only instruction. Earlier backup/native reports retain their historical scope. The release-banner removal report is also historical presentation evidence; the current hardening artifact was rebuilt and independently exercised as described above. SDK vectors do not establish imports into unidentified third-party wallet applications.

A phrase restores canonical keys/accounts, not unknown named/rotated associations, Decred discovery counters, RPC credentials, labels or the local payment journal. Same-host independent installations are not separate physical machines. Reconcile original uncertain identities before creating replacements. [RECOVERY.md](RECOVERY.md), [WALLET_ACTIONS.md](WALLET_ACTIONS.md) and the [traceability table](traceability.json) retain these distinctions.

## Distribution and open gates

`make build` creates Go components without Node/Electron or Debian packaging. `make install` separately builds the complete portable desktop and ready-to-run `./cryptowallet`; `.tools` is an ignored developer/test cache and is unnecessary for installed/downloaded runtime users. Local profiles remain separate from binaries and caches. The workflow publishes only **cryptowallet-<version>-linux-amd64.tar.gz**, with the matching automatically incremented bare numeric app version, tag and title. With **0.1.2** already published under the previous name, the renamed archive is available after the updated workflow publishes **0.1.3**. Detached signing records stay in its Actions artifact, not release assets. The public desktop executable is **cryptowallet**, inside **CryptoWallet-linux-x64/**; existing `~/.config/localwallet` and `$XDG_CONFIG_HOME/localwallet` profile paths remain the same to preserve keys and settings without migration or replacement wallets. See [the current release-layout evidence checklist](PORTABLE_RELEASE.md). Publisher verification pins repository ID, workflow, branch, source commit and trusted OIDC/Sigstore identity; checksums alone do not authenticate a publisher. Current local artifacts remain unsigned, and no remote workflow was triggered. Automatic updating remains disabled. See [BUILD.md](BUILD.md) and [DEPENDENCIES.md](DEPENDENCIES.md).

All nine mainnet domains remain represented; the Exchange extension adds canonical Ethereum USDT for twelve assets. Earlier read-only provider checks passed 29 assertions across eight domains; those observations do not establish payment acceptance. Authenticated, synchronized Decred mainnet access remains **BLOCKED** pending an operator-provided trusted TLS node. Earlier container startup probes remain **BLOCKED** by sandbox configuration; no sandbox bypass was used, and these probes do not prove failure on stock supported desktops.

Production remains incomplete: deferred Decred features/public funded testnet roundtrips; fresh Core activation; third-party wallet/version interoperability; complete clean Ubuntu/display/lifecycle/upgrade and separate physical-machine recovery; full Electron/host crash and network-canary acceptance; finished scoped and all-chain soak requirements; incremental reconciliation beyond budgets; independent security and legal review; and actual authenticated remote release/consumer installation. `make verify-release` rejects these missing mandatory gates. Local passes and a development release do not close them.

# Wallet-to-wallet Near intents swaps

For `PAYMENT_PENDING`, use the original-payment panel to identify and resolve the
paying wallet's saved operation. [Pending payment recovery](SWAP_PENDING_RECOVERY.md)
describes unsigned cancellation and original-only status checks.

Open **Near intents** in the main window's top-right header, beside Import.
The page is independent of Exchange and preserves the selected Main/Imported
wallet. Use existing owned paying, receiving and refund wallets; a BTC-to-ETH
swap does not need a NEAR account, new seed, exchange account, solver or
prefunded Intents balance. [UI and recovery controls](NEAR_INTENTS_UI.md).

Get quote is a read-only, public, exact-input preview. Review obtains fresh
executable terms and exact source gas, then opens one exact native swap review.
The unlocked, recovery-confirmed session supplies authentication; Intents and
Bybit swaps do not repeat the app-password prompt. Only that confirmed payment
can be signed. Ordinary wallet-transfer authentication is unchanged.
The executable terms in this dialog supersede the indicative preview; changing
the approved binding during consent is rejected. The signed quote and reserved
source plan are committed together in one encrypted generation before signing.
Original quote bytes survive IPC, encryption and restart without JSON formatting
changes. Review consumes its draft identity before requesting an executable
address; double clicks and uncertain results cannot create another payment.
Both trusted Go verifiers enforce the requested slippage against the quoted
output with integer atomic arithmetic. EVM checksum casing may change during
preparation; the exact twenty destination bytes, original signed quote and memo
remain bound. No address-format substitution is applied to other chains.

Review checks the source amount together with native fees and required wallet
storage. Insufficient NEAR now reports **Not enough NEAR**, rather than a provider
fee-estimation error. Sub-one-NEAR amounts are supported when those costs fit.
If preparation fails before recording a payment, the page says nothing was
prepared or sent and permits a fresh quote after editing the amount. The consumed
quote cannot be reviewed again; uncertain or submitted originals still require
their original status checks.

Choose a source asset that can pay on its exact network. Token transfers require
separate native gas. Owned NEAR NEP-141 source/receiving wallets must be tracked
and registered. The page's registration buttons perform a **separate** exact
owned-wallet storage deposit with native approval; they never fund a swap.
Registration of an unowned provider deposit is not authorized. The provider must
supply an already usable deposit account. Native NEAR uses its managed deposit
address; direct native payments to `intents.near`, `intents.far` or `wrap.near`
are refused. TON comments are carried by the existing native or canonical
jetton forward-payload path. Other adapters refuse unsupported deposit memos.

Source plans retain existing Bitcoin UTXO/change/dust reservations, EVM chain
and direct-transfer policy, TON V5R1 profile/master/owner/fee checks and NEAR
native/NEP-141 policy. No allowance, arbitrary calldata, general intent/message
signature, replacement payment or automatic top-up is enabled. BTC requires at
least 45 minutes of remaining signed funding/refund validity; other sources
require five minutes. The normal source-plan signing expiry also applies.

## Route coverage

“Yes” means an implemented reviewed identity/funding/refund/receipt path, subject
to a **fresh valid signed quote**, current gas/balance/storage and provider
availability. It is not a live liquidity or settlement guarantee. All allowed
distinct pairs of the 16 usable asset identities are exercised offline: 240
directions across the 22 wallet asset cases below. The remaining six cases stay
disabled with specific reasons. Exact provider IDs and native/token contracts
are pinned in `internal/intents/routes`; ticker matches never enable a route.

| Wallet network | Asset | Send | Receive | Refund | Evidence / restriction |
| --- | --- | --- | --- | --- | --- |
| TON | GRAM | Yes | Yes | Yes | V5R1 native BOC, memo, recipient fee and exact incoming proof |
| TON | canonical USDT | Yes | Yes | Yes | Pinned master/derived wallets, forward comment, checked linked jetton graph |
| Ethereum | ETH | Yes | Yes | Yes | Signed EVM transfer; finalized exact receipt, bounded internal-call trace when needed |
| Ethereum | USDC | Yes | Yes | Yes | Exact native-USDC contract/6 decimals; checked Transfer logs |
| Ethereum | USDT | Yes | Yes | Yes | Exact Tether contract/6 decimals; checked Transfer logs |
| NEAR | NEAR | Yes | Yes | Yes | Managed native deposit; FINAL native/child-receipt graph |
| NEAR | canonical USDC | Yes* | Yes* | Yes* | Exact NEP-141 contract/6 decimals, reviewed tracking/storage and FINAL execution |
| NEAR | canonical USDT (`USDt`) | Yes* | Yes* | Yes* | Exact Tether NEP-141 contract/6 decimals; separate registration |
| Arbitrum One | ETH | Yes | Yes | Yes | Exact chain; ETH gas and finalized EVM receipt/trace |
| Arbitrum One | ARB | Yes | Yes | Yes | Pinned ARB contract, ETH gas and checked Transfer logs |
| Arbitrum One | native USDC | Yes | Yes | Yes | Circle native contract/6 decimals, distinct from USDC.e |
| Arbitrum One | USDT0 | Yes | Yes | Yes | Reviewed USDT0 contract/6 decimals; no symbol substitution |
| Bitcoin | BTC | Yes† | Yes† | Yes† | BIP84 amounts/UTXO/dust/change; original raw transaction, prevouts and confirmations |
| HyperEVM | HYPE | No | No | No | No exact listed provider identity in the observed catalogue |
| HyperEVM | native USDC6 | No | No | No | Origin explicitly refused; `hypercore:erc20` listing does not establish an ERC-20 wallet delivery/refund ledger |
| HyperCore spot | HYPE | No | No | No | No exact listed provider identity |
| HyperCore spot | USDC8 | No | No | No | Destination is perps; a spot refund is unverified even though spotSend source quoting exists |
| Base | ETH | Yes | Yes | Yes | Additional reviewed EVM native route |
| Base | native USDC | Yes | Yes | Yes | Additional pinned Circle contract route |
| Base | bridged USDT | No | No | No | Exact reviewed wallet identity is not listed |
| Base | canonical ZEN | No | No | No | Exact reviewed wallet identity is not listed |
| Aptos | APT | Yes | Yes | Yes | Additional native BCS payment and exact committed transaction proof |

\* Canonical NEAR stablecoins appear only after the wallet's separate reviewed
token-tracking approval; they are not silently imported by this feature.
The issuer's actual Tether metadata reports `USDt`; that spelling and a retained
legacy `USDT` descriptor match only the same exact pinned contract/precision.
USDC.e is a different contract even at the same EVM address. A separate public
catalogue read at **2026-12-01 12:49:21 UTC** found no Arbitrum USDC.e identity;
it is not substituted for native USDC. Bitcoin-side stablecoins are not offered:
this wallet's Bitcoin transfer policy supports native BTC.

† BTC funding and receipt support pass offline tests, but observed BTC-related
production dry quotes failed signature verification. The feature rejects such
responses as provider incompatibility; it never changes keys or bypasses checks.
A later valid signed quote is still required before any BTC route can execute.

## Recovery and independent receipt checks

Saved swaps and paged older records retain the original quote, owned identities,
deposit address/memo, plan digest and source operation. Lock, crash, timeout or
restart never signs a second payment. Reopening is read-only; interrupted unsigned
reviews are cancelled by unlock recovery before a fresh quote can be reviewed.
Returning to the paying wallet links to the original Intents progress rather
than opening a generic pending-payment dialog. Its history and reservation remain
recorded. Expired quotes cannot sign. Rebroadcast, if explicitly selected through
the existing payment dialog, retains the original bytes and approval policy.
The public swap ID and the adapter's canonical source-payment ID are separate:
the journal preserves both and never replaces the adapter's transaction-plan ID.
Saved asset labels remain visible when the live catalogue is unavailable.
An explicit new **Review swap** first checks the exact earlier submitted source
payment read-only, on the current page. Confirmed terminal source evidence can
release its reservation before the new swap's own review; it never repeats the
earlier transfer or asks for its approval. Uncertain results remain visible
inline with **Check original transaction status**. See
[source-payment recovery](SWAP_PENDING_RECOVERY.md). Polling does not insert a
"Reading Near intents…" row or hide route warnings, keeping the form stable.

Inactivity locking pauses while an approved swap is being funded or its funded
original is being tracked, including when you visit another wallet page. It
returns to the normal five-minute interval when tracking finishes or you select
**Stop tracking**. That button stops runtime observation without cancelling,
resending or deleting the original payment. **Check original swap status** or
opening the saved swap resumes read-only tracking. Opening this page, listing
saved swaps and previews alone do not pause locking. Manual **Lock** and closing
the app remain available and retain the original operations for recovery.

Status requests use the original deposit address **and memo**. The embedded
signed quote must match the saved complete request and quote. Status and payout
hashes themselves are provider observations, not covered by the quote signature.
An optional, unsigned `correlationId` can be absent or null in saved status
responses; this tracing metadata is not part of the swap's identity. Every
signed request/economic field and the original deposit address/memo still match.
Progress shows quote preparation, original source submission, network finality,
provider processing, and independently verified owned-wallet delivery or refund.
Provider delivery can precede Ethereum finalized-block confirmation; neither
observation substitutes for the other, and the original source keeps reconciling
after verified delivery until its reservation is resolved. Last-check times and
original source/delivery/refund transaction identities accompany these steps.
Each status poll checks provider/destination observations first with a bounded
20-second budget, then checks the original source even if the provider read failed.
TON source checks have up to 25 seconds for the paced exact jetton trace; other
source checks retain their eight-second budget, all inside the overall
45-second read deadline. A source timeout cannot erase a verified payout or
release an unresolved source reservation.
Successful status checks update the matching saved-swap row as well as the open
progress view. Verified delivery queues a read-only refresh of the receiving
wallet's transaction history; a verified refund refreshes the source wallet.
The history row comes from independently checked chain activity, rather than
being created from a balance increase or the provider's success label.
Waiting, detected deposit, processing, incomplete, failed and temporarily unknown
remain distinct. Provider delivery/refund is displayed separately from a matching
confirmed on-chain transfer. An unrelated balance increase is never evidence.

The chain adapter checks the exact reported hash, network, recipient, token,
precision, net amount, creation time and finality. A matching direct native EVM
payout can reach the wallet before its block is finalized. Step 5 reports that
state and rechecks the same transaction until the RPC reports finality. A mined
transaction does not complete Step 5 by itself. EVM internal native payouts
need a supported bounded `debug_traceTransaction` callTracer; unavailable traces
stay unverified. NEAR needs an available signer-index lookup and complete FINAL
receipt graph. TON needs bounded linked archival BOCs and excludes outgoing,
failed or bounced paths; native credit subtracts recipient transaction fees.
When a TON payout names the sender's transaction, a separately bounded lookup
must prove every full-message BOC edge from that exact transaction to the
recipient credit. A message hash or an unrelated sender transaction cannot
replace this proof; recipient time and net amount still control completion.
BTC checks original bytes/prevouts and a checked confirmation snapshot; Aptos
checks committed transactions and the selected ledger. These are checked RPC
observations, not independent light-client/consensus proofs. Missing archival
or index evidence leaves provider-reported delivery/refund explicit and unresolved.

## Signature, privacy and terms

The Go client verifies the fixed reviewed production Ed25519 manager key and
upstream SDK canonicalization. Three official upstream vectors retain their
original staging signatures and ISC notice; production rejects their staging
key. Both coordinator and signer independently bind returned fields to the
selection. Native consent snapshots the full immutable binding and rechecks it
after the native review. A private one-use capability binds the exact payment,
vault generation, full source/target descriptors and expiry; no public request
can turn off password checks. [Exact signed/excluded fields](ONECLICK_CLIENT_CONTRACT.md).

The client has no JWT or app fee. Provider, solver, bridge, source gas, withdrawal
and refund costs can apply; unauthenticated public API use currently adds a
documented 0.25% infrastructure fee. Public origin/refund/receiving addresses,
request metadata and IP information reach the provider. Keys, phrases, backups
and wallet passwords do not. Public-mode and no-app-fee checks cover fields
excluded from the upstream signature.

Provider terms were reviewed on 2026-12-01. The page discloses public data use;
the final native dialog includes user risk/eligibility, warranty/liability and
provider-terms notices. Distribution must also satisfy the developer's applicable
legal, privacy and end-user obligations; this implementation is not legal
clearance. See [provider terms](https://docs.near-intents.org/security-compliance/terms-of-service).
API catalogues expire after five minutes, preview payloads after five minutes,
and unfunded preview metadata before 24 hours, including while other pages remain
active. Lock clears session observations. Immutable original wallet-operation
evidence and minimal state/hash/receipt history persist encrypted, including
prepared, cancelled and expired originals needed for history and safe recovery.
Applying the terms' static-transaction-history exception to these original
operation records is an implementation interpretation, not legal clearance. Synthetic
route fixtures contain no captured market prices; raw live probes were removed.

## Reproduce checks

Fast offline application, signer, client, route, receipt and controller tests:

```sh
./scripts/with-go.sh go test -race ./internal/intents/... ./internal/vault ./internal/signer ./internal/walletsigner ./internal/walletcore ./internal/nativewallet ./internal/supervisor ./internal/webui -run 'Intents|OneClick|ReceiptMatches|Incoming' -count=1
./scripts/with-go.sh go test -race ./internal/chains/bitcoin ./internal/chains/evm ./internal/chains/near ./internal/chains/aptos ./internal/chains/ton -run 'Incoming|Intents' -count=1
./scripts/with-toolchain.sh npm --prefix internal/webui/frontend test
./scripts/with-go.sh go vet ./...
make test-ci
make test-security-ci
make test-interop
make test-integration
make test-fuzz
```

`make test-integration` uses disposable local nodes, actual EVM/NEAR execution,
official NEP-141 contracts and TON emulator fixtures. They are real local-chain
checks, **not** 1Click settlement. The fixture server replaces only 1Click;
adapter serialization/signing and incoming evidence have separate real-byte
and local-execution tests. [Actual Wails commands](NEAR_INTENTS_UI.md#verification).

The optional commands below use fixed public disposable addresses, the real
catalogue and a **dry** quote. They cannot fund,
allocate a live deposit, approve, sign or execute. Results are time-bound and
separate from offline/local tests; signed quote failure remains failure.

```sh
sh scripts/oneclick-read-smoke.sh --read-only eth-base-usdc
sh scripts/oneclick-read-smoke.sh --read-only ton-usdt-arb-usdc
sh scripts/oneclick-read-smoke.sh --read-only near-arb
```

### Observed provider compatibility, 2026-12-01

The catalogue contained 234 entries at these observations. These are public
read-only requests, not mainnet settlement or a promise of future availability.
Raw quote payloads and market prices are not retained in these notes.

| Actual dry direction | Result |
| --- | --- |
| Ethereum ETH → Base native USDC | Production signature verified |
| TON canonical USDT → Arbitrum native USDC | Production signature verified, 13:13:17 UTC |
| Native NEAR → Arbitrum ARB | Production signature verified, 13:13:17 UTC |
| Native NEAR → Ethereum USDT | Production signature verified; managed native flow |
| NEAR canonical USDT → Ethereum USDT | Production signature verified |
| Ethereum ETH → BTC | HTTP 201, signature rejected by both this client and the pinned official SDK on fresh untouched replies |
| BTC → Ethereum ETH | HTTP 201, production signature rejected by this client |
| HyperCore spot USDC8 → Ethereum USDT | Signed quote obtained; route remains blocked because spot refund is unverified |
| HyperEVM USDC6 → Ethereum USDT | HTTP 400; this origin was refused |
| Ethereum USDT → the provider's HyperEVM-USDC6-labelled asset | Signed quote obtained; wallet ledger delivery/refund remains unverified |

The fixed smoke cases log their observation time, exact provider asset IDs and
SDK quote digest. They do not save live deposit addresses, quote prices or outputs.
No verification rule was relaxed to make the BTC responses pass.

At 18:37:52 UTC, the production client also accepted `SUCCESS` for the owner's
already-funded TON USDT → Aptos APT swap. A separate read of the exact committed
Aptos transaction verified 154.06906886 native APT credited to the owned
recipient at 18:30:34 UTC, above its 153.23966348 APT minimum. This was a public
read-only investigation of an existing user transaction, not a developer-funded
mainnet test or evidence that every route settled live.

1Click has no public testnet. No public-testnet transactions ran for this change:
no native-approved funded test wallet, faucet issuance or transaction receipts
were supplied for Sepolia, Arbitrum Sepolia, NEAR/TON/Bitcoin/HyperEVM/HyperCore
testnets. `scripts/testnet.py` remains an explicit NOT_RUN placeholder, not a
passed test. To perform opt-in funded chain checks, create a dedicated disposable
testnet profile through the app's existing wallet flow, fund only test assets,
cap the reviewed amount/gas, approve each source and refund payment natively,
and retain original signed identity plus independently checked recipient effects.
Local fixture stablecoins are labelled substitutes rather than public issuer
tokens. Never fund public phrase/signature fixtures or run these on mainnet.

No live mainnet deposit, trade, bridge, settlement or refund was performed.

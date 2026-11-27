# Base history fallback

Base's former keyless Blockscout account index now returns HTTP 403. Its
[current API documentation](https://docs.blockscout.com/base-api) requires a paid
plan and API key for Base. The default PublicNode RPC answers ordinary Base
reads but does not implement `alchemy_getAssetTransfers`.

Configured address-index APIs remain preferred. When those are unavailable,
Base history reads the public Basescan address page's explicitly named normal
transaction table and its public token-transfer pages. It never executes HTML
or scripts, follows advertised links/redirects, forwards RPC credentials or
cookies, or attempts to bypass a challenge page. Basescan is operated by the
Etherscan team; see [its explorer description](https://info.etherscan.com/what-is-basescan/).

Explorer data supplies transaction-hash candidates only. The configured Base
RPC independently supplies each transaction, canonical block membership,
receipt/status and owned native or pinned/explicitly tracked ERC-20 effect.
Displayed explorer amounts, token names, decimals, timestamps and execution
labels provide no authority. Transactions from unknown/untracked tokens can
be omitted; history does not silently import tokens.

The address summary exposes at most 25 recent normal-transaction candidates.
There is no reviewed older normal-transaction continuation for this fallback.
Public token candidates are paginated in batches of 25, with repeated-page
commitments and the existing 10,000-candidate stream budget. All pages remain
explicitly partial. Older normal transactions, internal calls and bridge credits
may be missing, and index exhaustion never proves complete account history or
absence of funds. If one public stream is unavailable, checked rows from the
other stream remain available with the missing scope explained. Malformed or
challenged tables never become fabricated empty history.

The chain snapshot is frozen before explorer requests. Dynamic public tables
can include transactions mined afterward. Such candidates are excluded only
after their transaction, canonical block membership, receipt and owned effects
pass the same RPC checks; the page explains the exclusion and a refresh can
include them. Continuations retain their original snapshot. Malformed chain
data still fails the request, and an API queried with an explicit end block
still fails if it returns a newer transaction.

Focused verification:

```sh
./scripts/with-go.sh go test ./internal/chains/evm ./internal/walletcore -run 'History|BaseSummary|PublicIndex'
CRYPTOWALLET_PUBLIC_BASE_HISTORY=1 ./scripts/with-go.sh go test ./internal/chains/evm -run TestPublicBaseSummaryHistoryReadOnly -v -count=1
```

The opt-in public check uses only the public Wrapped Ether predeploy address,
parses native/token candidates and checks up to four receipts. It opens no
profile, imports no secret and signs or submits no transaction. It is not an
exhaustive history or full application acceptance claim. Deterministic tests
cover incoming ETH, ZEN, USDT and USDC effects, unavailable streams, invalid
tables/owners, cookies, cancellation, moving public tables, malformed newer
receipts, strict API end-block bounds and continuation/snapshot binding. The
public probe freezes the snapshot before its explorer reads and samples each
stream's newest and oldest displayed candidates within its four-receipt bound.

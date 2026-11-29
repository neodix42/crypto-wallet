# Bybit acknowledgements and compact transaction history

The reported transfers and swap had provider acknowledgement IDs, but the
coordinator replaced PENDING with UNKNOWN whenever an immediate read could not
establish the exact result. The foreground UI then mislabeled that uncertainty
as Operation failed. A successful create response and a verified completed
transfer/order are separate observations; Bybit's order creation is asynchronous.

A second path promoted a failed wizard-state reload into the operation's error,
even after the action had returned an acknowledged or confirmed result. That
reload now produces a sanitized read warning while retaining the returned result
and original ID. Real action errors, lost acknowledgements and lock/session
failures keep their error paths; stale callbacks still cannot apply.

The original acknowledged request now remains PENDING through missing, delayed,
unavailable, malformed or mismatched follow-up records. Its ID and immutable
payload remain stored. Background reads check that same identity; they do not
resubmit or replace it, and independent current-funds wizard actions remain
available. Older UNKNOWN records with an acknowledged ID can recover to PENDING
through a read-only check. A fixed public read-stage code retains the diagnostic
without exposing provider bodies or credentials.

Completion still requires exact identity, direction, quantity/unit and, for spot
orders, executed amounts and fee checks. A 5 USDT Buy budget remains a quote-coin
quantity, while gross received GRAM and the GRAM trading fee are separate values.
An inconsistent record never certifies success. Balances alone never certify an
operation. An acknowledgement lost before its ID was stored remains UNKNOWN;
the UI calls that Submission status unknown. Genuine explicit refusals still
open their reason dialog, including a rejection after initial acknowledgement.

See Bybit's primary contracts for [asynchronous order creation](https://bybit-exchange.github.io/docs/v5/order/create-order),
[order records](https://bybit-exchange.github.io/docs/v5/order/realtime),
[executions](https://bybit-exchange.github.io/docs/v5/order/execution) and
[internal transfer records](https://bybit-exchange.github.io/docs/v5/asset/transfer/inter-transfer-list).
No authenticated response from the reported account was inspected, so this
diagnoses the proven acknowledgement-loss bug without claiming its private
follow-up response shape or cause.

The transfer-status follow-up correction (2026-11-29) fixes another demonstrated
parser defect: the reader required an empty `nextPageCursor`, although Bybit's
documented response includes a nonempty cursor alongside a successful record.
The reader now accepts bounded, control-free cursor metadata while requiring
at most one record with the exact queried UUID. The coordinator still checks
the original coin, amount and direction before confirming completion. Invalid
cursors, duplicate/foreign records and mismatched payloads remain unresolved.
No pagination request or transfer resubmission is needed to verify that exact
record. Empty lists still provide no completion proof.

Synthetic HTTP-through-coordinator tests cover APT and USDT in both directions,
and pending-record recovery with the original identity and one POST only.
Client tests cover every documented status, missing records, cursor bounds and
malformed/ambiguous responses. These reproduce the invalid-response error before
the fix; the reported account's private responses were not inspected.

Recent withdrawals show one canonical lowercase status word. The adjacent Info
icon exposes the complete safe reason, code, raw status, source, original IDs
and timestamps on hover, keyboard focus or click. Unknown values stay unknown.
These disclosures cannot authorize a transfer or retry.

Every wallet's Transaction history uses an external-link icon in Explorer cells,
with the URL on hover and the existing fixed-network URL checks before opening.
Source/destination addresses longer than twelve characters show their first six,
` . . . ` and last six characters. Full addresses remain available on hover and
to assistive technology. Unknown peer labels and short named accounts remain
intact. Valid named NEAR accounts beginning with words such as `unknown` or
`pending` are still addresses and use the same abbreviation. Actual blockchain
comments preserve their exact text but occupy one
visual line, with ellipsis and complete text on hover. Backend records, exact
approval addresses and receive-address copying are unchanged.

## Evidence checklist

| State | Scope |
|---|---|
| PASS | 2026-11-29 cursor correction: full exchange-provider, coordinator, native-wallet and IPC suites; affected transfer/acknowledgement races; vet; all five existing Bybit client mutants killed; portable build including TypeScript. `reports/bybit-transfer-cursor-tests.log`, `reports/bybit-transfer-cursor-race.log`, `reports/bybit-transfer-cursor-vet.log`, `reports/bybit-transfer-cursor-mutations.log`, `reports/bybit-transfer-cursor-build.log`. This local fixture evidence does not establish live account acceptance. |
| PASS | Coordinator matrix for Funding→Unified, Unified→Funding, spot and withdrawal: missing/transient/malformed/foreign follow-up, durable PENDING/ID, later exact proof with one POST only, legacy recovery and truly lost acknowledgement. Reported 5 USDT Buy units and gross/net fee arithmetic are checked; inconsistent converted quantities are refused. |
| PASS | Complete Bybit client/coordinator/IPC tests, focused races and vet. Current documented fee-detail and exact transfer schemas are checked without relaxing production parsing. `reports/bybit-ack-core-all-final.log`, `reports/bybit-ack-race.log`, `reports/bybit-ack-vet.log`. |
| PASS | All 185 frontend tests and TypeScript checks: compact peers across networks, exact comment text/escaping, icon-only safe Explorer routing and one-word withdrawal status/accessible Info. `reports/transaction-table-frontend-literal-final.log`, `reports/transaction-table-typecheck-literal-final.log`. |
| PASS | Native foreground regressions distinguish acknowledged pending/legacy results, actual post-acknowledgement refusals and lost-ack uncertainty. Twelve reload-feedback subcases and their races retain accepted results through a failed later read, while action/lock errors and stale callbacks remain protected. `reports/exchange-followup-feedback-native.log`, `reports/exchange-followup-feedback-race.log`. |
| PASS | CI race routing command/failure tests retain all 43 discovered current packages exactly once, including uncached stress, with serial execution and an explicit 30-minute cumulative package deadline. Timeout-style failure remains failure; no KDF, individual test, protocol, stress or mutation budget is weakened. |
| PASS | Final complete `make test-ci`, `make test-security-ci`, affected native/core/client/IPC races, vet and portable build. All 81 mutants in ten stable-source campaigns are killed; 7,703 hash comparisons match 1,688 current files. `reports/bybit-ack-test-ci-final.log`, `reports/bybit-ack-security-final.log`, `reports/bybit-ack-local-security-summary.json`, `reports/bybit-ack-race-final.log`, `reports/bybit-ack-native-race-final.log`, `reports/bybit-ack-vet-final.log`, `reports/bybit-ack-build-final.log`. |
| PASS | Six actual offline GUI checks on initial candidate `73b23db`, including theme/restart/Enter unlock and Exchange navigation, all five stablecoin summaries, independent selections and recent-request guidance. Stable source fingerprint `089d956023b272faad2b5edcaff6e2726362afd39fc6c176f024e17489ba7c41` and executable SHA256 `d9aedc14a21a8d67614da196abffe70c093fd2a5e8e01c05c35d95754349e618` match that candidate. `reports/bybit-ack-appearance-final.json`. Positive authenticated withdrawal rows and funded Bybit actions are not fabricated. |
| PASS | Final named-address follow-up: complete aggregate/185 frontend tests, TypeScript/portable build, surface checks and three actual offline Exchange GUI checks. Source fingerprint `6aa53d15325fedb8ffe35af597f0ac0a1fee5f6d54041435168e169cc4fa034f` and executable SHA256 `f4479cf147bd3087ad11afa4b06efc090bda70b26804cf851a65733a986adedb` match this build. `reports/bybit-ack-address-final-ci.log`, `reports/bybit-ack-address-final-build.log`, `reports/bybit-ack-address-final-surface.log`, `reports/bybit-ack-address-final-gui.json`. |
| PASS | Final source integrity: the affected 25-mutant campaign is reexecuted with stable final UI inputs; the other nine passing campaigns retain byte-identical recorded inputs. All 81 valid kills and 7,703 hash comparisons/1,688 files match the final source. No stale UI hashes are reused. `reports/bybit-ack-address-final-mutation.json`, `reports/bybit-ack-address-final-security-inputs.json`. |
| PASS | Complete exact-source [hosted tests 41788836704](https://github.com/neodix42/crypto-wallet/actions/runs/41788836704) at `85484b24fc442487948852bcee5433aec8f9ab8a`: backend job 126437662830 passes all 25 steps; Wails job 126437663043 passes all 23. No failed or skipped step. Backend artifact 13304038541 SHA256 `489615f8317a71dfecd3ce900dbf06e8d591e29332430bc070a8019fa4963337` independently verifies all 30 required gates, 81 mutants/ten campaigns, 26 measured fuzz targets, 13 local integrations and 24 recovered descriptors/eight networks. All 9,095 hash comparisons match 1,723 unique source files from the 2,468 exact Git blobs, with zero mismatches. `reports/bybit-ack-final-hosted-checks/verification.json`. |
| PASS | Actual hosted full race routing: the recorded wrapper invocation and exact committed script bind both phases to serial packages and `-timeout=30m`; signer completes in 553.941 seconds and uncached isolated stress in 63.690 seconds. `reports/bybit-ack-final-hosted-checks/race-routing-success.json`, `race-routing-success.log`. |
| PASS | Final Wails job 126437663043 in that exact-source run: all 23 steps and nine independently verified reports pass, including 38 full GUI, five TON, seven recovery and nine actual private-geth checks. Artifact 13304105425 SHA256 `27a51fe36a0de569e9c25bb93126a352c30529db030357c2c5d3442aac60d10d`, test executable `83bd981fdebff416d172658f64f4b53855cf65e39aa99d8ad87177fb9bfc065d`, final UI fingerprint and all 2,468 exact Git blobs match. All five stablecoin summaries, six selectors and new request guidance remain verified. `reports/bybit-ack-final-hosted-gui/summary.json`. |
| PASS | Final [build/release 41788836716](https://github.com/neodix42/crypto-wallet/actions/runs/41788836716) and regular [release 0.1.56](https://github.com/neodix42/crypto-wallet/releases/tag/0.1.56), exact source `85484b24fc442487948852bcee5433aec8f9ab8a`. Publisher/repository/ref/source/tag/name/app version, signed payload and sole four-member portable archive verified before execution. Archive SHA256 `96416b1e5a6159ced2b38e33bda9fb1f9725cf0da64a90c66f05e1b28442e69d`; executable SHA256 `e6bbac74533fcabd6e235061a7bec6c515cb4e1c61aadd4a6eff5651415f2831`. Payload artifact 13301798917 and verification artifact 13302825620 match their authenticated digests. `reports/named-near-release/summary.json`. |
| PASS | The authenticated downloaded 0.1.56 executable passes three actual offline Exchange GUI checks with the final stable source fingerprint. All five stablecoin summaries and six independent selectors, automatic guidance, removed redundant refreshes and recent-request section remain verified. `reports/named-near-release/published-summary.json`, `reports/named-near-published.json`. Funded/live Bybit responses are not fabricated. |
| NOT_RUN | Authenticated funded Bybit acceptance and the reported private account's response diagnostics. No real user profile, secrets or automatic mainnet funds are used. Physical installed OS matrix and independent external review remain separate gates. |

The preceding `a6760cd` candidate's Wails job and release 0.1.54 passed. Its
backend job failed at Go's ten-minute cumulative signer race timeout during
production Argon2 work, with no reported data race/assertion failure. Later gates
in that job did not run; the partial artifact is not whole-suite PASS evidence.
The serial race scheduling/package deadline fix preserves the full suite.

Initial candidate `73b23db` release 0.1.55 passes publisher/source/version/archive
verification and three actual downloaded offline GUI checks. Its Wails test
attempt fails before display readiness: no Xvfb announcement or stderr within
the unchanged five-second startup deadline, clean owned-process shutdown, and
runtime policy/clipboard/native-copy assertions NOT_RUN. All sixteen security
source inputs and three probe binaries match the preceding passing run. The
same unchanged full probe passes locally with a 0.062-second startup; the failed
hosted artifact cannot establish the specific stall cause. No timeout or
assertion is weakened. Backend unit/security stages pass before the final
named-address follow-up; incomplete/cancelled race and downstream stages cannot
be counted as passed. Preserve `reports/bybit-acknowledgement-hosted-gui/summary.json`
and `reports/bybit-ack-hosted-checks/partial-before-cancel.json` separately from
the final source's complete test evidence.
Final source `85484b2` passes that unchanged native probe: READY in 2.329 seconds
with the same three probe hashes, followed by the complete desktop workflow.
This passing result does not establish the earlier stall's specific cause or
turn the preserved failure into a pass.

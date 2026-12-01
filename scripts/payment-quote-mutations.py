#!/usr/bin/env python3
"""Compile quote/reservation and Intents security mutants in a disposable source copy.

Controls must execute the exact test successfully. Only its named runtime
assertion kills a mutant; build failures, skips, timeouts and panics are invalid.
No wallet profile, public RPC, secret input or funds are used.
"""
import importlib.util
import json
import os
import pathlib
import shutil
import subprocess
import sys
import tempfile
import time

ROOT = pathlib.Path(__file__).resolve().parents[1]
REPORT = ROOT / 'reports/payment-quote-mutations.json'
spec = importlib.util.spec_from_file_location('payment_quote_mutation_helpers', ROOT / 'scripts/near-token-mutation.py')
helpers = importlib.util.module_from_spec(spec)
spec.loader.exec_module(helpers)

MUTANTS = [
    helpers.mutant('quote-cannot-create-reservation', 'Max and fee previews never durably prepare an operation.',
        'internal/walletcore/main.go', [('if readOnly {\n\t\t\tif !validPaymentQuotePlan', 'if false && readOnly {\n\t\t\tif !validPaymentQuotePlan')],
        './internal/walletcore', 'TestPaymentQuoteAndLegacyMaxNeverReserveAnAccount', '',
        'read-only quote created a durable PREPARED operation'),
    helpers.mutant('pending-original-signed-bytes-stay-private', 'Pending review exposes original public effects without signed bytes.',
        'internal/walletcore/payment_quote.go', [('public := *operation\n\t\tpublic.Signed = nil', 'public := *operation\n\t\t// MUTANT: retain the original signed artifact')],
        './internal/walletcore', 'TestPaymentQuotePreservesOriginalSignedReservationAndPendingLookupStripsBytes', '',
        'pending lookup leaked signed authority or lost original plan'),
    helpers.mutant('prepare-keeps-original-account-reservation', 'Explicit preparation cannot overwrite an unresolved original operation.',
        'internal/walletcore/main.go', [('if pending != nil {\n\t\t\t\treturn nil, ipc.NewRequestError("PAYMENT_PENDING")', 'if false && pending != nil {\n\t\t\t\treturn nil, ipc.NewRequestError("PAYMENT_PENDING")')],
        './internal/walletcore', 'TestPaymentQuoteAndLegacyMaxNeverReserveAnAccount', '',
        'existing prepared operation was replaced or fresh RPC ran'),
    helpers.mutant('intents-production-signature-key', 'An upstream staging signature cannot enter production trust.',
        'internal/intents/oneclick/signature.go', [('if !ed25519.Verify(key, []byte(hash), sig) {', 'if false && !ed25519.Verify(key, []byte(hash), sig) {')],
        './internal/intents/oneclick', 'TestOfficialSDKQuoteSignatureVectors', 'official-dry.json',
        'staging key entered production trust'),
    helpers.mutant('intents-original-canonical-payment-id', 'The actual adapter plan ID survives the workflow-to-signer handoff.',
        'internal/walletcore/intents.go', [('if p.ID == "" {\n\t\tp.ID = id', 'if true {\n\t\tp.ID = id')],
        './internal/walletcore', 'TestIntentsNormalCoordinatorThroughRealSignerIPCAndEVMCrypto', 'offline-real-signer',
        'normal coordinator did not reach actual private EVM signature and one submit'),
    # The one-use session capability and the final snapshot independently bind
    # the same consent. This compound policy mutant bypasses both; deleting
    # either redundant check alone must remain safely denied.
    helpers.mutant('intents-economic-binding-after-consent', 'A newly signed lower minimum cannot replace the binding displayed in native consent (both independent binding checks bypassed).',
        'internal/signer/engine.go', [('if intentCapability != nil {\n\t\t\tcurrent, err := e.intentsAuthorizationOperation(intentCapability, "AWAITING_CONFIRMATION", depositGeneration)', 'if false && intentCapability != nil {\n\t\t\tcurrent, err := e.intentsAuthorizationOperation(intentCapability, "AWAITING_CONFIRMATION", depositGeneration)'),
                                      ('!bytes.Equal(approvedIntent, currentBinding)', '(false && !bytes.Equal(approvedIntent, currentBinding))')],
        './internal/signer', 'TestIntentsRechecksExpiryAndCurrentQuoteAfterConsent', 'quote-change',
        'stale or changed quote crossed exact consent'),
    helpers.mutant('intents-dry-quote-has-no-payment-authority', 'A dry quote cannot bind an executable original payment.',
        'internal/intents/binding.go', [('&& !b.Request.Dry &&', '&& true &&')],
        './internal/intents', 'TestBindingRejectsDetachedOriginalPaymentAndChangedFeeBudget', 'dry-quote-replay',
        'altered original payment or quote retained its binding'),
    helpers.mutant('intents-payout-finality', 'Provider success plus an unfinalized payout is not completed delivery.',
        'internal/intents/receipts.go', [('r.State != "CONFIRMED"', 'false')],
        './internal/walletcore', 'TestIntentsCoordinatorProviderSuccessNeedsExactFinalizedIncomingEffect', 'unfinalized',
        'provider/balance/ambiguous receipt became final'),
    helpers.mutant('intents-approved-net-minimum', 'A finalized but under-minimum payout cannot complete the swap.',
        'internal/intents/receipts.go', [('total.Cmp(minimumAtomic) >= 0', '(total.Cmp(minimumAtomic) >= 0 || minimumAtomic.Sign() > 0)')],
        './internal/walletcore', 'TestIntentsCoordinatorProviderSuccessNeedsExactFinalizedIncomingEffect', 'under-minimum',
        'provider/balance/ambiguous receipt became final'),
]


def source_paths(env):
    raw = subprocess.check_output(['go', 'list', '-deps', '-test', '-json', './internal/walletcore', './internal/signer', './internal/intents/...'],
                                  cwd=ROOT, env=env, text=True, timeout=60)
    decoder = json.JSONDecoder()
    paths = {'go.mod', 'go.sum', 'third_party/wails/go.mod', 'third_party/wails/go.sum',
             'scripts/payment-quote-mutations.py', 'scripts/payment-quote-mutation-test.py',
             'scripts/near-token-mutation.py'}
    while raw.strip():
        item, end = decoder.raw_decode(raw.lstrip())
        raw = raw.lstrip()[end:]
        directory = pathlib.Path(item.get('Dir', '/'))
        for key in ('GoFiles', 'CgoFiles', 'TestGoFiles', 'XTestGoFiles', 'EmbedFiles'):
            for name in item.get(key, []):
                path = directory / name
                if path.is_file() and path.is_relative_to(ROOT):
                    paths.add(str(path.relative_to(ROOT)))
    for path in (ROOT / 'tests/oracles').rglob('*'):
        if path.is_file() and not {'node_modules', '__pycache__'} & set(path.parts):
            paths.add(str(path.relative_to(ROOT)))
    for path in (ROOT / 'internal/intents').rglob('*'):
        if path.is_file() and (path.suffix in ('.json', '.md') or path.name == 'LICENSE'):
            paths.add(str(path.relative_to(ROOT)))
    return sorted(paths)


def write_report(report):
    REPORT.parent.mkdir(exist_ok=True)
    temporary = REPORT.with_suffix('.tmp')
    temporary.write_text(json.dumps(report, indent=2) + '\n')
    temporary.replace(REPORT)


def main():
    os.umask(0o077)
    started = time.monotonic()
    report = dict(status='RUNNING', scope=__doc__, controls=[], mutants=[])
    env = {key: value for key, value in os.environ.items()
           if not key.startswith(('WALLET_', 'LOCALWALLET_'))}
    env['GOWORK'] = 'off'
    try:
        subprocess.run([sys.executable, str(ROOT / 'scripts/payment-quote-mutation-test.py')],
                       cwd=ROOT, env=env, check=True, timeout=30)
        paths = source_paths(env)
        report['sourceSHA256'] = {name: helpers.sha(ROOT / name) for name in paths}
        report['goVersion'] = subprocess.check_output(['go', 'version'], env=env, text=True, timeout=30).strip()
        write_report(report)
        with tempfile.TemporaryDirectory(prefix='cryptowallet-payment-quote-mutants-') as directory:
            temporary = pathlib.Path(directory)
            snapshot = temporary / 'source'
            snapshot.mkdir()
            ignore = shutil.ignore_patterns('node_modules', 'dist', '__pycache__')
            for name in ('internal', 'tests/oracles'):
                shutil.copytree(ROOT / name, snapshot / name, ignore=ignore)
            for name in ('go.mod', 'go.sum', 'third_party/wails/go.mod', 'third_party/wails/go.sum',
                         'scripts/payment-quote-mutations.py', 'scripts/payment-quote-mutation-test.py', 'scripts/near-token-mutation.py'):
                target = snapshot / name
                target.parent.mkdir(parents=True, exist_ok=True)
                shutil.copy2(ROOT / name, target)
            if any(helpers.sha(snapshot / name) != expected for name, expected in report['sourceSHA256'].items()):
                raise RuntimeError('source changed while copying mutation inputs')
            for item in MUTANTS:
                row = {'id': item['id'], **helpers.run(snapshot, item, env, control=True)}
                report['controls'].append(row)
                write_report(report)
                if row['status'] != 'PASS':
                    raise RuntimeError('unmodified exact control failed')
            print('Payment quote mutation controls: PASS', flush=True)
            for index, item in enumerate(MUTANTS):
                overlay, digest = helpers.overlay_mutant(snapshot, temporary, index, item)
                row = {'id': item['id'], 'policy': item['policy'], 'mutantSHA256': digest,
                       **helpers.run(snapshot, item, env, overlay)}
                report['mutants'].append(row)
                write_report(report)
                print(item['id'], row['status'], flush=True)
        report['sourceSHA256After'] = {name: helpers.sha(ROOT / name) for name in source_paths(env)}
        report['sourceStable'] = report['sourceSHA256After'] == report['sourceSHA256']
        report['status'] = 'PASS' if report['sourceStable'] and len(report['mutants']) == len(MUTANTS) and all(row['status'] == 'KILLED' for row in report['mutants']) else 'FAIL'
    except (OSError, ValueError, RuntimeError, subprocess.SubprocessError):
        report.update(status='FAIL', reason='Control, source snapshot or mutation execution did not establish the required assertions')
    report['elapsedSeconds'] = round(time.monotonic() - started, 3)
    write_report(report)
    return int(report['status'] != 'PASS')


if __name__ == '__main__':
    raise SystemExit(main())

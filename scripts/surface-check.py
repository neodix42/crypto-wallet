#!/usr/bin/env python3
"""Check independent public API/DTO policies; Go tests cover runtime isolation."""
import argparse
import pathlib
import re
import subprocess

root = pathlib.Path(__file__).resolve().parents[1]

def check_go_policy():
    for name in ['internal/walletsigner/main.go', 'internal/walletcore/main.go']:
        source = (root / name).read_text()
        for forbidden in ['GetMnemonic', 'ExportPrivateKey', 'SignBytes', 'pprof', 'net.Listen', 'http.ListenAndServe']:
            assert forbidden not in source, (name, forbidden)
        # Removed file-backup operations must not remain callable through either
        # private dispatch or the public coordinator, including grouped cases.
        cases = re.findall(r'^\s*case\s+([^:]+):', source, re.M)
        callable_names = {value for case in cases for value in re.findall(r'"([A-Za-z][A-Za-z0-9]*)"', case)}
        assert not callable_names.intersection({'backup', 'restore', 'revealPhrase', 'exportPhrase', 'getMnemonic'}), name
        assert 'confirmRecovery' in callable_names, name
        assert 'backupPhrase' in callable_names, name

    # This policy is deliberately independent of the implementation's method list:
    # public state can describe recovery completion, never a recovery secret. A new
    # DTO field needs explicit review here as well as its actual dispatch tests.
    # Reviewed account presentation is local public metadata, separate from
    # immutable descriptors and secrets. Check its exact nested shape and types
    # as well as explicitly allowing the snapshot's per-wallet account indices.
    expected_snapshot = {'locked', 'walletExists', 'vaultState', 'environment', 'recoveryConfirmed',
                         'accounts', 'operations', 'nextAccountIndex', 'nextAccountIndices', 'presentation'}
    page_metadata = {'accountsCursor','totalAccounts','totalOperations','revision'}
    for name, typename, expected in [
        ('internal/signer/engine.go', 'Snapshot', expected_snapshot),
        ('internal/walletcore/main.go', 'snapshot', expected_snapshot | page_metadata),
        ('internal/signer/engine_public.go', 'SnapshotPage', page_metadata),
        ('internal/signer/engine_public.go', 'JournalPage', {'operations','nextCursor','complete','revision','total','managedIntents'}),
        ('internal/walletcore/public_pages.go', 'journalPage', {'operations','nextCursor','complete','revision','total','managedIntents'}),
        ('internal/model/model.go', 'HistoryPage', {'entries','nextCursor','complete','scope'}),
        ('internal/model/account_presentation.go', 'AccountPresentation', {'walletLabels','groupLabels','deletedGroups'}),
    ]:
        source = (root / name).read_text()
        dto = re.search(r'type ' + typename + r' struct\s*\{([^}]+)\}', source)
        assert dto, (name, 'missing public DTO')
        assert set(re.findall(r'json:"([^",]+)', dto.group(1))) == expected, (name, 'unreviewed public state fields')
        if typename in ('JournalPage', 'journalPage'):
            # Public original-payment -> workflow IDs only. Runtime checks bind
            # both IDs to this exact page; quotes, signatures and grants stay private.
            assert re.search(r'\bManagedIntents\s+map\[string\]string\s+`json:', dto.group(1)), (name, 'unreviewed managed swap type')
        if typename in ('Snapshot', 'snapshot'):
            assert re.search(r'\bNextAccountIndex\s+\*uint32\s+`json:', dto.group(1)), (name, 'unreviewed next-index type')
            assert re.search(r'\bNextAccountIndices\s+map\[string\]uint32\s+`json:', dto.group(1)), (name, 'unreviewed wallet next-index type')
            assert re.search(r'\bPresentation\s+model\.AccountPresentation\s+`json:', dto.group(1)), (name, 'unreviewed presentation type')
        if typename == 'AccountPresentation':
            for field, value in [('WalletLabels','string'), ('GroupLabels','string'), ('DeletedGroups','bool')]:
                assert re.search(r'\b'+field+r'\s+map\[string\]'+value+r'\s+`json:', dto.group(1)), (name, 'unreviewed presentation value type')


def check_legacy_desktop():
    desktop = (root / 'desktop/src/main.ts').read_text()
    assert '--no-sandbox' not in desktop
    assert 'LOCALWALLET_INHERITED_CORE' in desktop
    assert 'spawn(' not in desktop
    subprocess.run(['npm', '--prefix', 'desktop', 'run', 'build'], cwd=root, check=True)
    # Exercise the compiled validator rather than trusting the TypeScript text.
    # The only public inputs to setup are choices/IDs; phrase words and passwords
    # are accepted exclusively by the dedicated ephemeral Electron prompt surface.
    # The portfolio preload never receives or replies to those prompts.
    subprocess.run(['node', '-e', r'''
    const assert = require('node:assert/strict');
    const {validate, methods} = require('./desktop/app/validation.js');
    validate('confirmRecovery', {});
    validate('backupPhrase', {});
    for (const method of ['accounts','history','chainHistory']) {
      const base=method==='chainHistory'?{accountId:'public'}:{};
      validate(method,{...base,cursor:'ab'.repeat(16)});
      for(const cursor of ['https://untrusted.invalid','',null,'A'.repeat(32),'a'.repeat(33)])assert.throws(()=>validate(method,{...base,cursor}));
    }
    for (const method of ['exchangeAuth','exchangePrepare','exchangeAuthorize','exchangeUpdate','exchangeReject','exchangeOperation','exchangeCancel','account','accountPage','operation','journalPage','pending','backup','restore','getMnemonic','revealPhrase','exportPhrase','exportPrivateKey','signBytes','promptReply','prompt']) {
      assert.ok(!methods.includes(method), method);
      assert.throws(() => validate(method, {}), method);
    }
    validate('exchangeConnect',{endpoint:'https://api.bybit.com'});
    for(const method of ['exchangeStatus','exchangeDisconnect','exchangeConnect','exchangeQuote','exchangeDeposit','exchangeSwap','exchangeWithdraw','exchangeReconcile']){
     const base=method==='exchangeConnect'?{endpoint:'https://api.bybit.com'}:method==='exchangeReconcile'?{id:'a'.repeat(32)}:method==='exchangeQuote'?{accountId:'public',assetId:'public:native',side:'Sell'}:method==='exchangeSwap'?{accountId:'public',assetId:'public:native',side:'Sell',amount:'1',slippage:'0.5'}:['exchangeDeposit','exchangeWithdraw'].includes(method)?{accountId:'public',assetId:'public:native',amount:'1'}:{};
     validate(method,base);
     for(const key of ['apiKey','apiSecret','secret','signature','payload','address','beneficiary','questionnaire'])assert.throws(()=>validate(method,{...base,[key]:'PUBLIC_FORBIDDEN_FIELD'}));
    }
    for (const method of ['create','import','unlock','confirmRecovery','backupPhrase']) {
      const base = method === 'create' || method === 'import' ? {words:12} : {};
      for (const key of ['password','phrase','mnemonic','passphrase','seed','privateKey','recordedWords']) {
        assert.throws(() => validate(method, {...base, [key]:'PUBLIC-SYNTHETIC-FORBIDDEN'}), method + ':' + key);
      }
    }
    '''], cwd=root, check=True)
    subprocess.run(['npm', '--prefix', 'desktop', 'test'], cwd=root, check=True)
    # The secret-bearing prompt bridge is intentionally separate from the portfolio
    # bridge. It has no generic request, file, clipboard-value or signing capability.
    prompt_preload = (root / 'desktop/src/prompt-preload.ts').read_text()
    assert "exposeInMainWorld('walletPrompt'" in prompt_preload
    for forbidden in ['wallet:request', 'wallet:version', 'readFile', 'process.env', 'writeText', 'signBytes']:
        assert forbidden not in prompt_preload, forbidden
    assert "const promptOrigin='wallet://prompt'" in desktop
    assert "'wallet-prompt-'+randomBytes(16)" in desktop
    assert "preload:path.join(__dirname,'prompt-preload.js')" in desktop
    assert 'clearStorageData()' in desktop
    portfolio_preload = (root / 'desktop/src/preload.ts').read_text()
    assert 'wallet:prompt' not in portfolio_preload
    assert 'promptReply' not in portfolio_preload
    print('PASS public API/DTO policy, isolated Electron prompt boundary and regression checks')


def check_current_ui():
    # Dialogs share the ordinary application bindings and webview. This check
    # prevents accidentally restoring the retired self-role/one-use pipe UI.
    window = (root / 'internal/webui/window.go').read_text()
    prompt = (root / 'internal/webui/prompt.go').read_text()
    assert '&PublicBridge{window: w}' in window
    assert '&DialogBridge{window: w}' in window
    for retired in ['runPromptProcess', 'RunPrivate', 'PrivateBridge', '--internal-prompt', 'os/exec']:
        assert retired not in prompt, ('retired isolated UI mechanism', retired)
    # Execute the current role/lifecycle/DTO checks and compiled React protocol
    # validators. No Electron source, runtime or coverage command is touched.
    subprocess.run(['go', 'test', './internal/webui'], cwd=root, check=True)
    subprocess.run(['npm', '--prefix', 'internal/webui/frontend', 'test'], cwd=root, check=True)
    print('PASS signer API/DTO policy and single-window Wails/React dialog regressions')


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--current-ui', action='store_true',
                        help='Check only current Wails/React UI and shared Go policies; keep legacy checks local.')
    args = parser.parse_args(argv)
    check_go_policy()
    if args.current_ui:
        check_current_ui()
    else:
        check_legacy_desktop()


if __name__ == '__main__':
    main()

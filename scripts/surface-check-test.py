#!/usr/bin/env python3
"""Surface-check routing and authority regressions without launching either UI."""
import contextlib
import importlib.util
import io
from pathlib import Path
import re
import shutil
import tempfile
import unittest
from unittest import mock

spec = importlib.util.spec_from_file_location('wallet_surface', Path(__file__).with_name('surface-check.py'))
surface = importlib.util.module_from_spec(spec)
spec.loader.exec_module(surface)


class SurfaceRouting(unittest.TestCase):
    def test_reviewed_public_account_metadata_passes_exact_policy(self):
        surface.check_go_policy()

    def test_public_metadata_policy_rejects_secret_fields_and_changed_value_types(self):
        files=('internal/walletsigner/main.go','internal/walletcore/main.go',
               'internal/signer/engine.go','internal/signer/engine_public.go',
               'internal/walletcore/public_pages.go','internal/model/model.go',
               'internal/model/account_presentation.go')
        mutations=(
            ('internal/signer/engine.go',r'type Snapshot struct \{','type Snapshot struct {\nSeed []byte `json:"seed"`'),
            ('internal/model/account_presentation.go',r'type AccountPresentation struct \{','type AccountPresentation struct {\nPassword string `json:"password"`'),
            ('internal/walletcore/main.go',r'\bPresentation\s+model\.AccountPresentation\b','Presentation vault.Data'),
            ('internal/signer/engine.go',r'\bNextAccountIndex\s+\*uint32\b','NextAccountIndex []byte'),
            ('internal/signer/engine.go',r'\bNextAccountIndices\s+map\[string\]uint32\b','NextAccountIndices map[string][]byte'),
            ('internal/walletcore/main.go',r'\bNextAccountIndices\s+map\[string\]uint32\b','NextAccountIndices map[string]vault.Data'),
            ('internal/model/account_presentation.go',r'map\[string\]string','map[string][]byte'),
            ('internal/signer/engine_public.go',r'\bManagedIntents\s+map\[string\]string\b','ManagedIntents map[string][]byte'),
            ('internal/walletcore/public_pages.go',r'\bManagedIntents\s+map\[string\]string\b','ManagedIntents map[string]vault.Data'),
        )
        for name, before, after in mutations:
            with self.subTest(name=name,mutation=after), tempfile.TemporaryDirectory(prefix='surface-metadata-policy-') as temporary:
                root=Path(temporary)
                for source in files:
                    destination=root/source;destination.parent.mkdir(parents=True,exist_ok=True)
                    shutil.copy2(surface.root/source,destination)
                target=root/name;source=target.read_text()
                changed, count = re.subn(before, lambda match: after, source, count=1)
                self.assertEqual(count, 1, f'{name}: mutation did not match its field')
                target.write_text(changed)
                with mock.patch.object(surface,'root',root), self.assertRaisesRegex(AssertionError,'unreviewed'):
                    surface.check_go_policy()

    def test_default_retains_legacy_and_current_mode_never_calls_it(self):
        for arguments, current in [([], False), (['--current-ui'], True)]:
            with self.subTest(arguments=arguments), mock.patch.object(surface, 'check_go_policy') as shared, \
                    mock.patch.object(surface, 'check_current_ui') as wails, \
                    mock.patch.object(surface, 'check_legacy_desktop') as legacy:
                surface.main(arguments)
            shared.assert_called_once_with()
            self.assertEqual(wails.call_count, int(current))
            self.assertEqual(legacy.call_count, int(not current))

    def test_current_runtime_commands_include_go_and_react_and_no_legacy_or_measurement(self):
        with mock.patch.object(surface.subprocess, 'run') as execute, contextlib.redirect_stdout(io.StringIO()):
            surface.check_current_ui()
        self.assertEqual([call.args[0] for call in execute.call_args_list], [
            ['go', 'test', './internal/webui'],
            ['npm', '--prefix', 'internal/webui/frontend', 'test']])
        for call in execute.call_args_list:
            self.assertTrue(call.kwargs['check'])
            self.assertEqual(call.kwargs['cwd'], surface.root)

    def test_retired_prompt_process_fails_before_any_runtime_command(self):
        for mechanism in ('runPromptProcess', 'PrivateBridge', '--internal-prompt'):
            with self.subTest(mechanism=mechanism), tempfile.TemporaryDirectory(prefix='surface-policy-') as temporary:
                root = Path(temporary)
                folder = root / 'internal/webui'
                folder.mkdir(parents=True)
                for path in (surface.root / 'internal/webui').glob('*.go'):
                    if not path.name.endswith('_test.go'):
                        shutil.copy2(path, folder / path.name)
                path = folder / 'prompt.go'
                path.write_text(path.read_text() + '\n// ' + mechanism + '\n')
                with mock.patch.object(surface, 'root', root), mock.patch.object(surface.subprocess, 'run') as execute, \
                        self.assertRaisesRegex(AssertionError, 'retired isolated UI mechanism'):
                    surface.check_current_ui()
                execute.assert_not_called()


if __name__ == '__main__':
    unittest.main(verbosity=2)

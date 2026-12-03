"""Cron packaging, preservation, locking and permission contracts; no live crontab."""
import fcntl
import importlib.machinery
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import unittest
from unittest.mock import patch

import test_release as R


class CronInstallation(unittest.TestCase):
    def setUp(self):
        self.fixture = R.ReleaseInstallerTests()
        self.fixture.setUp()
        self.addCleanup(self.fixture.doCleanups)
        self.prefix = self.fixture.work/'cron-prefix'
        self.fixture.install(self.fixture.package('cron-test'), self.prefix)
        self.tools = self.fixture.work/'fake-tools'
        self.tools.mkdir()
        self.store = self.fixture.work/'crontab'
        self.store.write_text('# unrelated\n5 2 * * * /usr/bin/true\n')
        self.original = self.store.read_text()
        self.command('systemctl', '#!/bin/sh\nexit 3\n')
        self.command('crontab', '#!'+sys.executable+'\nimport os,sys\nfrom pathlib import Path\np=Path(os.environ["CRON_STORE"])\nif sys.argv[1]=="-l": print(p.read_text(),end="")\nelse: p.write_text(sys.stdin.read())\n')
        self.env = dict(os.environ, PATH=str(self.tools)+':'+os.environ['PATH'], CRON_STORE=str(self.store))
        loader = importlib.machinery.SourceFileLoader('cron_install_fixture', str(self.prefix/'bin/install-cron'))
        spec = importlib.util.spec_from_loader(loader.name, loader)
        self.module = importlib.util.module_from_spec(spec)
        loader.exec_module(self.module)

    def command(self, name, text):
        path = self.tools/name
        path.write_text(text)
        path.chmod(0o755)

    def install(self, *args, uid=1000):
        with patch.object(self.module.os, 'geteuid', return_value=uid), patch.dict(os.environ, self.env), \
                patch.object(sys, 'argv', ['install-cron', *args]), patch('builtins.print'):
            self.module.main()

    def test_preview_install_repeat_remove_preserves_other_jobs(self):
        self.install('--print')
        self.assertEqual(self.store.read_text(), self.original, 'Cron preview must not activate jobs')
        self.install('--install')
        installed = self.store.read_text()
        self.assertIn('*/5 * * * * '+str(self.prefix/'bin/cron-run'), installed)
        self.assertTrue(installed.startswith(self.original), 'Cron setup must preserve unrelated entries exactly')
        self.install('--install')
        self.assertEqual(self.store.read_text(), installed, 'Repeated installation must not duplicate jobs')
        self.install('--remove')
        self.assertEqual(self.store.read_text(), self.original)
        # The release now prepares an empty private state directory for systemd.
        self.assertEqual(list((self.prefix/'state').iterdir()), [],
                         'Installing cron must not execute a cycle or create runtime state/log files')

    def test_ambiguous_blocks_and_root_or_systemd_conflict_are_rejected(self):
        for text in [self.module.BEGIN+'\n', self.module.END+'\n'+self.module.BEGIN+'\n']:
            with self.assertRaises(ValueError): self.module.replace_block(text, '')
        with self.assertRaises(ValueError): self.install('--install', uid=0)
        self.command('systemctl', '#!/bin/sh\nexit 0\n')
        with self.assertRaises(ValueError): self.install('--install')
        self.assertEqual(self.store.read_text(), self.original)

    def test_crontab_read_failure_never_overwrites_jobs(self):
        self.command('crontab', '#!/bin/sh\necho "permission denied" >&2\nexit 1\n')
        with self.assertRaises(ValueError): self.install('--install')
        self.assertEqual(self.store.read_text(), self.original)

    def test_cron_tick_lock_and_log_rotation_use_only_fixture_binary(self):
        state = self.prefix/'state'
        state.mkdir(mode=0o700, exist_ok=True)
        with (state/'cron.lock').open('w') as lock:
            fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
            result = subprocess.run([str(self.prefix/'bin/cron-run')], capture_output=True, text=True)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertFalse((state/'cron.log').exists(), 'Overlapping cron ticks must skip before execution/log writes')
        (state/'cron.log').write_text('x'*1048576)
        result = subprocess.run([str(self.prefix/'bin/cron-run')], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual((state/'cron.log.1').stat().st_size, 1048576)
        self.assertEqual((state/'cron.log').read_text().strip(), 'cron-test')
        self.assertEqual((state/'cron.log').stat().st_mode & 0o777, 0o600)


if __name__ == '__main__':
    unittest.main()

"""Manual background lifecycle with a real compiled, offline-idle controller."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import unittest

import test_release as R


class ManualDaemon(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        supplied = os.environ.get('AIRTHINGS_CONTROLLER_TEST_BINARY')
        if supplied:
            cls.binary = Path(supplied)
            return
        cls.binary = R.ROOT/'tmp/manual-daemon-test-controller'
        subprocess.run(['go', 'build', '-o', str(cls.binary), './src'], cwd=R.ROOT,
                       env=dict(os.environ, GOCACHE=str(R.ROOT/'tmp/go-cache')), check=True)

    def setUp(self):
        self.fixture = R.ReleaseInstallerTests()
        self.fixture.setUp()
        self.addCleanup(self.fixture.doCleanups)
        self.prefix = self.fixture.work/'manual-prefix'
        package = self.fixture.package('daemon-test')
        self.fixture.install(package, self.prefix)
        shutil.copy2(self.binary, self.prefix/'current/bin/airthings-controller')
        (self.prefix/'config/config.json').write_text(json.dumps(dict(
            plugins=dict(readers=dict(reader=dict(implementation='airthings', settings=dict(
                client_id='synthetic', client_secret='synthetic', base_url='https://example.invalid')))),
            interactions=[])))
        self.tools = self.fixture.work/'tools'
        self.tools.mkdir()
        for name, content in [('systemctl', '#!/bin/sh\nexit 3\n'),
                              ('crontab', '#!/bin/sh\nexit 1\n')]:
            path = self.tools/name
            path.write_text(content)
            path.chmod(0o755)
        self.env = dict(os.environ, PATH=str(self.tools)+':'+os.environ['PATH'])
        self.addCleanup(self.stop_if_running)

    def call(self, name, *args):
        return subprocess.run([str(self.prefix/'bin'/name), *args], env=self.env,
                              text=True, capture_output=True, timeout=20)

    def stop_if_running(self):
        if (self.prefix/'state/daemon.pid').exists():
            self.call('stop-daemon')

    def test_daemon_start_duplicate_prevention_and_safe_stop(self):
        result = self.call('run', '--daemon')
        self.assertEqual(result.returncode, 0, result.stderr)
        record = json.loads((self.prefix/'state/daemon.pid').read_text())
        self.assertEqual((self.prefix/'state/daemon.pid').stat().st_mode & 0o777, 0o600)
        self.assertNotEqual(self.call('run', '--daemon').returncode, 0,
                            'Starting another manual daemon must fail before another control process is launched')
        result = self.call('stop-daemon')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertFalse((self.prefix/'state/daemon.pid').exists(), 'Graceful stop must remove its own PID record')
        self.assertIn('controller_stopped', (self.prefix/'state/daemon.log').read_text())
        self.assertGreater(record['pid'], 1)

    def test_mismatched_pid_is_never_signalled(self):
        result = self.call('run', '--daemon')
        self.assertEqual(result.returncode, 0, result.stderr)
        path = self.prefix/'state/daemon.pid'
        original = path.read_text()
        record = json.loads(original)
        record['start'] = '0'
        path.write_text(json.dumps(record))
        try:
            result = self.call('stop-daemon')
            self.assertNotEqual(result.returncode, 0, 'A mismatched PID start time must never be trusted for stopping')
            os.kill(record['pid'], 0)
        finally:
            path.write_text(original)


    def test_foreground_controller_excludes_other_startup_modes(self):
        process = subprocess.Popen([str(self.prefix/'bin/run')], env=self.env,
                                   stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        try:
            self.assertIn('controller_started', process.stderr.readline())
            result = self.call('controller', 'run-once')
            self.assertNotEqual(result.returncode, 0, 'A foreground controller must exclude every other active startup mode')
            self.assertIn('another controller operation', result.stderr)
            other_state = self.prefix/'state/other.json'
            result = self.call('controller', 'run-once', '--state-file', str(other_state))
            self.assertNotEqual(result.returncode, 0, 'A different state-file argument must not bypass the shared configuration lock')
            result = self.call('run', '--daemon')
            self.assertNotEqual(result.returncode, 0, 'Daemon startup must reject an existing foreground controller')
            result = self.call('controller', 'evaluate')
            self.assertEqual(result.returncode, 0, 'Read-only evaluation must remain available while active control owns the lock')
        finally:
            process.terminate()
            process.communicate(timeout=10)

    def test_daemon_startup_survives_log_rotation(self):
        state = self.prefix/'state'
        state.mkdir(mode=0o700, exist_ok=True)
        log = state/'daemon.log'
        log.write_text('old-log-record\n'*200)
        log.chmod(0o600)
        result = self.call('run', '--daemon', '--log-max-bytes', '1024', '--log-backups', '2')
        self.assertEqual(result.returncode, 0, 'Rotating the log at startup must not break readiness detection: '+result.stderr)
        self.assertTrue((state/'daemon.log.1').exists())
        self.assertIn('controller_started', log.read_text())
        self.assertEqual(self.call('stop-daemon').returncode, 0)

    def test_pending_inspection_and_cancellation_use_private_saved_state(self):
        state = self.prefix/'state/controller.json'
        data = dict(version=1, health=[], pending=[dict(plugin='removed-writer', destination='synthetic-plug',
                    expected=dict(code='1', value=True), accepted_at='2026-01-01T00:00:00Z',
                    deadline='2026-01-01T00:10:00Z', warned=True)])
        state.write_text(json.dumps(data)); state.chmod(0o600)
        result = self.call('controller', 'pending', '--state-file', str(state))
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(result.stdout)[0]['device'], 'synthetic-plug')
        result = self.call('controller', 'cancel-pending', '--state-file', str(state),
                           '--instance', 'removed-writer', '--device', 'synthetic-plug')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(json.loads(state.read_text())['pending'], [])


if __name__ == '__main__':
    unittest.main()

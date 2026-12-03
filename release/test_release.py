import hashlib
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parent.parent
SCRIPTS = ['controller', 'plugins', 'run', 'monitor', 'validate', 'evaluate', 'run-once', 'install-service', 'install-cron', 'cron-run', 'daemon-control', 'stop-daemon', 'start', 'stop', 'status']


class ReleaseInstallerTests(unittest.TestCase):
    def setUp(self):
        (ROOT / 'tmp').mkdir(exist_ok=True)
        self.temp = tempfile.TemporaryDirectory(prefix='release-test-', dir=ROOT / 'tmp')
        self.addCleanup(self.temp.cleanup)
        self.work = Path(self.temp.name)

    def package(self, version, marker=None):
        root = self.work / ('package-' + version + '-' + str(len(list(self.work.iterdir()))))
        (root / 'bin').mkdir(parents=True)
        (root / 'config').mkdir()
        shutil.copy2(ROOT / 'release/install.sh', root / 'install.sh')
        shutil.copytree(ROOT / 'release/systemd', root / 'systemd')
        for script in SCRIPTS:
            shutil.copy2(ROOT / 'bin' / script, root / 'bin' / script)
        binary = root / 'bin/airthings-controller'
        binary.write_text('#!/bin/sh\nprintf "%s\\n" "' + (marker or version) + '"\n')
        binary.chmod(0o755)
        (root / 'VERSION').write_text(version + '\n')
        (root / 'config/config.example.json').write_text('{"synthetic":true}\n')
        files = sorted(p for p in root.rglob('*') if p.is_file())
        (root / 'SHA256SUMS').write_text(''.join(
            hashlib.sha256(p.read_bytes()).hexdigest() + '  ' + str(p.relative_to(root)) + '\n'
            for p in files))
        return root

    def install(self, package, prefix, config=None, success=True):
        args = [str(package / 'install.sh'), '--prefix', str(prefix)]
        if config is not None:
            args += ['--config', str(config)]
        result = subprocess.run(args, capture_output=True, text=True)
        self.assertEqual(result.returncode == 0, success,
                         'Installer success/failure must match the requested integrity and preservation behavior: ' + result.stderr)
        return result

    def test_install_upgrade_preserves_private_config_and_old_release(self):
        prefix = self.work / 'installed prefix with spaces'
        private = self.work / 'synthetic-private.json'
        private.write_text('{"password":"synthetic-password"}\n')
        first = self.package('test-1')
        self.install(first, prefix, private)
        original = (prefix / 'config/config.json').read_bytes()
        self.assertEqual((prefix / 'config/config.json').stat().st_mode & 0o777, 0o600)
        self.assertEqual((prefix / 'state').stat().st_mode & 0o777, 0o700)
        self.assertEqual((prefix / 'config/.controller-locks').stat().st_mode & 0o777, 0o700)
        state = prefix / 'state/controller.json'
        state.write_text('{"version":1,"health":[],"pending":[]}\n')
        state.chmod(0o600)
        original_state = state.read_bytes()
        second = self.package('test-2')
        private.write_text('{"password":"synthetic-replacement"}\n')
        self.install(second, prefix, private)
        self.assertEqual((prefix / 'config/config.json').read_bytes(), original,
                         'Upgrades must preserve existing credentials, stable identities and disabled/enabled rules')
        self.assertEqual(state.read_bytes(), original_state,
                         'Upgrades must preserve pending commands and outage history')
        self.assertEqual((prefix / 'current').resolve(), prefix / 'releases/test-2')
        self.assertTrue((prefix / 'releases/test-1/bin/airthings-controller').is_file())
        result = subprocess.run([str(prefix / 'bin/controller'), 'version'], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0)
        self.assertEqual(result.stdout.strip(), 'test-2', 'Installed launchers must select the current release without a Go compiler')
        result = subprocess.run([str(prefix / 'bin/monitor')], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, 'Installed monitoring must launch without a Go compiler: ' + result.stderr)
        self.assertEqual(result.stdout.strip(), 'test-2')
        self.install(second, prefix, private)
        self.assertEqual((prefix / 'config/config.json').read_bytes(), original)

    def test_tampered_payload_is_rejected_before_install(self):
        package = self.package('test-1')
        (package / 'bin/airthings-controller').write_text('tampered')
        prefix = self.work / 'not-installed'
        self.install(package, prefix, success=False)
        self.assertFalse(prefix.exists(), 'Checksum failure must prevent creating or activating an installation')

    def test_same_version_different_payload_does_not_replace_release(self):
        prefix = self.work / 'prefix'
        self.install(self.package('test-1', 'original'), prefix)
        before = (prefix / 'current/bin/airthings-controller').read_bytes()
        self.install(self.package('test-1', 'replacement'), prefix, success=False)
        self.assertEqual((prefix / 'current/bin/airthings-controller').read_bytes(), before)

    def test_prefix_inside_bundle_and_real_current_directory_are_rejected(self):
        package = self.package('test-1')
        self.install(package, package / 'nested-prefix', success=False)
        prefix = self.work / 'existing'
        (prefix / 'current').mkdir(parents=True)
        self.install(package, prefix, success=False)
        self.assertTrue((prefix / 'current').is_dir())

    def test_service_rendering_is_nonroot_and_does_not_start(self):
        package = self.package('test-1')
        prefix = self.work / 'service-prefix'
        self.install(package, prefix)
        result = subprocess.run([str(prefix / 'bin/install-service'), '--user', 'synthetic_user', '--print'], capture_output=True, text=True)
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertIn('User=synthetic_user', result.stdout)
        self.assertIn('NoNewPrivileges=true', result.stdout)
        self.assertIn('ProtectSystem=strict', result.stdout)
        self.assertIn(str(prefix / 'bin/run'), result.stdout)
        self.assertIn('--state-file '+str(prefix / 'state/controller.json'), result.stdout,
                      'Systemd startup must persist health and pending-command state')
        self.assertIn('ReadWritePaths='+str(prefix / 'config/.controller-locks')+' '+str(prefix / 'state'), result.stdout,
                      'Only runtime state and instance locks should be writable inside the service sandbox')
        self.assertNotIn('@APP_ROOT@', result.stdout)
        denied = subprocess.run([str(prefix / 'bin/install-service'), '--user', 'root', '--print'], capture_output=True, text=True)
        self.assertNotEqual(denied.returncode, 0, 'The packaged service must reject root execution')


if __name__ == '__main__':
    unittest.main()

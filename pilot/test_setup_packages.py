import hashlib
import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import device
import setup_packages


class BuildPackages(unittest.TestCase):
    def test_passes_valid_team_id_and_collects_manifest(self):
        digests = {
            'windows-amd64': 'a' * 64,
            'macos-universal': 'b' * 64,
            'linux-amd64': 'c' * 64,
            'linux-arm64': 'd' * 64,
        }
        calls = []

        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            local = base / '.local'
            local.mkdir()
            (local / 'raytone-setup-windows.sha256').write_text('e' * 64 + '\n')
            settings = local / 'settings.json'
            settings.write_text('{"apple_team_id": "ABC1234567"}\n')
            settings.chmod(0o600)
            (base / 'tools').mkdir()
            (base / 'tools' / 'build_setup.py').write_text('')

            def fake_output(args, **kwargs):
                calls.append(args)
                output = Path(args[3])
                for target, digest in digests.items():
                    (output / f'setup-{digest}.bin').write_bytes(target.encode())
                return ','.join(f'{target}:{digest}' for target, digest in digests.items()) + '\n'

            with patch.object(setup_packages, 'BASE', base), patch.object(device, 'BASE', base), \
                    patch.dict(os.environ, {}, clear=True), \
                    patch.object(setup_packages.subprocess, 'check_output', side_effect=fake_output):
                packages = setup_packages.build_packages()

        self.assertEqual(packages, {target: target.encode() for target in digests})
        args, = calls
        team = args[args.index('--macos-team-id') + 1]
        self.assertRegex(team, r'^[A-Z0-9]{10}$')
        self.assertEqual(team, 'ABC1234567')
        self.assertEqual(args[args.index('--macos-archive') + 1],
                         str(base / '.local' / 'raytone-setup-macos.zip'))
        self.assertEqual(args[args.index('--windows-sha256') + 1], 'e' * 64)

    def test_team_id_requires_valid_private_configuration(self):
        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            local = base / '.local'
            local.mkdir()
            path = local / 'settings.json'
            path.write_text('{"apple_team_id": "abc"}\n')
            path.chmod(0o600)
            with patch.object(setup_packages, 'BASE', base), patch.object(device, 'BASE', base), \
                    patch.dict(os.environ, {}, clear=True):
                with self.assertRaises(ValueError):
                    setup_packages.team_id()
                with patch.dict(os.environ, {'APPLE_TEAM_ID': 'ENV1234567'}):
                    self.assertEqual(setup_packages.team_id(), 'ENV1234567')
                with patch.dict(os.environ, {'APPLE_TEAM_ID': 'bad'}):
                    with self.assertRaises(ValueError):
                        setup_packages.team_id()
            path.chmod(0o644)
            with patch.object(setup_packages, 'BASE', base), patch.object(device, 'BASE', base), \
                    patch.dict(os.environ, {}, clear=True):
                with self.assertRaises(RuntimeError):
                    setup_packages.team_id()


class InstalledSetup(unittest.TestCase):
    def test_reuse_requires_regular_read_only_matching_file_without_stat(self):
        data = b'test-only'
        digest = hashlib.sha256(data).hexdigest()
        with tempfile.TemporaryDirectory() as temp, patch.object(setup_packages, 'CHECK', 'set -eu\n'):
            root = Path(temp)
            for name in ['ls', 'cut', 'shasum']:
                (root / name).symlink_to(shutil.which(name))
            sha = shutil.which('sha256sum')
            if sha:
                (root / 'sha256sum').symlink_to(sha)
            prefix = '' if sha else 'sha256sum() { shasum -a 256 "$@"; }\n'

            def run(script):
                return subprocess.check_output(['/bin/sh', '-c', prefix + script], cwd=temp, text=True, env={'PATH': temp}).strip()

            file = root / f'setup-{digest}.bin'
            for mode in [0o444, 0o644, 0o400, 0o555, 0o446]:
                for content in [data, b'changed']:
                    for link in [False, True]:
                        with self.subTest(mode=mode, content=content, link=link):
                            target = root / 'target' if link else file
                            target.write_bytes(content)
                            target.chmod(mode)
                            if link:
                                file.symlink_to(target)
                            if mode == 0o444 and content == data and not link:
                                self.assertEqual(setup_packages.publish_package(run, data), digest)
                            else:
                                with self.assertRaises(subprocess.CalledProcessError):
                                    setup_packages.publish_package(run, data)
                            self.assertEqual(file.read_bytes(), content)
                            file.unlink()
                            if link:
                                target.unlink()

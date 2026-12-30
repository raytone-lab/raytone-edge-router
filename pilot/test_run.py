import tempfile
import unittest
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch

import device
import run


class Build(unittest.TestCase):
    def make_base(self, temp, content):
        base = Path(temp)
        local = base / '.local'
        local.mkdir(exist_ok=True)
        settings = local / 'settings.json'
        settings.write_text(content)
        settings.chmod(0o600)
        return base

    def test_build_uses_configured_ssids(self):
        calls = []

        def fake_run(args, **kwargs):
            calls.append(args)
            Path(args[args.index('-o') + 1]).write_bytes(b'binary')
            return SimpleNamespace(returncode=0)

        with tempfile.TemporaryDirectory() as temp:
            base = self.make_base(temp, '{"ssid24": "Lab-24", "ssid5": "Lab-5G"}')
            with patch.object(device, 'BASE', base), patch.object(run, 'BASE', base), \
                    patch.dict(device.os.environ, {}, clear=True), \
                    patch.object(run.sp, 'run', side_effect=fake_run):
                self.assertEqual(run.build('edgeadmin'), b'binary')

        args, = calls
        flags, = [arg for arg in args if isinstance(arg, str) and arg.startswith('-ldflags=')]
        self.assertIn('-X main.ssid24=Lab-24', flags)
        self.assertIn('-X main.ssid5=Lab-5G', flags)

    def test_build_rejects_missing_or_unsafe_ssids(self):
        cases = [
            ('{}', RuntimeError),
            ('{"ssid24": "Lab 24", "ssid5": "Lab-5G"}', ValueError),
            ('{"ssid24": "Lab-24", "ssid5": "Lab\\"5G"}', ValueError),
        ]
        for content, error in cases:
            with self.subTest(content=content), tempfile.TemporaryDirectory() as temp:
                base = self.make_base(temp, content)
                with patch.object(device, 'BASE', base), patch.object(run, 'BASE', base), \
                        patch.dict(device.os.environ, {}, clear=True), \
                        patch.object(run.sp, 'run') as mocked:
                    with self.assertRaises(error):
                        run.build('edgeadmin')
                    mocked.assert_not_called()

    def test_build_accepts_ssid_from_environment(self):
        calls = []

        def fake_run(args, **kwargs):
            calls.append(args)
            Path(args[args.index('-o') + 1]).write_bytes(b'binary')
            return SimpleNamespace(returncode=0)

        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            with patch.object(device, 'BASE', base), patch.object(run, 'BASE', base), \
                    patch.dict(device.os.environ, {'RB_SSID24': 'Env-24', 'RB_SSID5': 'Env-5G'}, clear=True), \
                    patch.object(run.sp, 'run', side_effect=fake_run):
                self.assertEqual(run.build('edgeadmin'), b'binary')

        flags, = [arg for arg in calls[0] if isinstance(arg, str) and arg.startswith('-ldflags=')]
        self.assertIn('-X main.ssid24=Env-24', flags)
        self.assertIn('-X main.ssid5=Env-5G', flags)
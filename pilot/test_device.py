import base64
import hashlib
import itertools
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import patch

import device


def hardware_ports(*blocks):
    return '\n\n'.join(
        f'Hardware Port: {port}\nDevice: {interface}\nEthernet Address: 00:00:00:00:00:00'
        for port, interface in blocks
    ) + '\n\nVLAN Configurations\n===================\n'


class PhysicalDevices(unittest.TestCase):
    def test_skips_wifi_and_accepts_any_interface_number(self):
        cases = [
            [('Wi-Fi', 'en0'), ('USB 10/100 LAN', 'en10')],
            [('USB 10/100 LAN', 'en17'), ('Wi-Fi', 'en2')],
            [('Wi-Fi', 'en3'), ('Ethernet Adapter (en4)', 'en4')],
            [('Thunderbolt Bridge', 'bridge0'), ('USB 10/100 LAN', 'en27'), ('Wi-Fi', 'en0')],
        ]
        for blocks in cases:
            for ordering in itertools.permutations(blocks):
                with self.subTest(ordering=ordering):
                    with patch.object(device.sp, 'check_output', return_value=hardware_ports(*ordering)):
                        self.assertEqual(
                            device.physical_devices(),
                            [interface for port, interface in ordering if port != 'Wi-Fi'],
                        )


class WiredLink(unittest.TestCase):
    def test_selects_unique_valid_wired_interface_in_any_order(self):
        for interface, address in [('en10', '192.168.8.50'), ('en8', '192.168.8.20'), ('en23', '192.168.8.249')]:
            for candidates in itertools.permutations([interface, 'en4', 'en6']):
                with self.subTest(interface=interface, candidates=candidates), \
                        patch.object(device, 'physical_devices', return_value=list(candidates)), \
                        patch.object(device, 'interface_address',
                                     side_effect=lambda name, interface=interface, address=address:
                                     address if name == interface else None):
                    self.assertEqual(device.wired_link(), (interface, address))
                    self.assertEqual(device.wired_address(), address)

    def test_rejects_zero_or_multiple_valid_wired_interfaces(self):
        for candidates, lookup in [
            (['en4', 'en6'], lambda name: None),
            (['en4', 'en6'], lambda name: '192.168.8.50'),
        ]:
            with self.subTest(candidates=candidates), \
                    patch.object(device, 'physical_devices', return_value=candidates), \
                    patch.object(device, 'interface_address', side_effect=lookup):
                with self.assertRaises(RuntimeError):
                    device.wired_link()


class InterfaceAddress(unittest.TestCase):
    def test_accepts_only_lan5_unicast_non_router_address_with_interface_route(self):
        valid = ['192.168.8.2', '192.168.8.99', '192.168.8.249']
        invalid = ['192.168.8.1', '192.168.8.0', '192.168.8.255', '192.168.9.2',
                   '10.0.0.2', '169.254.1.2', '', 'not-an-ip', '192.168.8.999']
        for address in valid + invalid:
            with self.subTest(address=address):
                def check(args, **kwargs):
                    if address == '':
                        raise device.sp.CalledProcessError(1, args)
                    return address

                route = SimpleNamespace(returncode=0, stdout='destination: 192.168.8.1\n  interface: en10\n')
                with patch.object(device.sp, 'check_output', side_effect=check), \
                        patch.object(device.sp, 'run', return_value=route):
                    self.assertEqual(device.interface_address('en10'), address if address in valid else None)

    def test_rejects_missing_or_mismatched_route(self):
        for route in [
            SimpleNamespace(returncode=1, stdout=''),
            SimpleNamespace(returncode=0, stdout='destination: 192.168.8.1\n  interface: en9\n'),
        ]:
            with self.subTest(route=route), \
                    patch.object(device.sp, 'check_output', return_value='192.168.8.50'), \
                    patch.object(device.sp, 'run', return_value=route):
                self.assertIsNone(device.interface_address('en10'))


class Settings(unittest.TestCase):
    def write_settings(self, base, content, mode=0o600):
        local = base / '.local'
        local.mkdir(exist_ok=True)
        path = local / 'settings.json'
        path.write_text(content)
        path.chmod(mode)
        return path

    def test_env_overrides_private_local_settings(self):
        with tempfile.TemporaryDirectory() as temp:
            base = Path(temp)
            self.write_settings(base, '{"ssid24": "Local-24", "router_fingerprint": "' + 'A' * 43 + '"}')
            with patch.object(device, 'BASE', base), patch.dict(device.os.environ, {}, clear=True):
                self.assertEqual(device.setting('ssid24', 'RB_SSID24'), 'Local-24')
                self.assertEqual(device.router_fingerprint(), 'A' * 43)
                with patch.dict(device.os.environ, {'RB_SSID24': 'Env-24', 'RB_ROUTER_FINGERPRINT': 'B' * 43}):
                    self.assertEqual(device.setting('ssid24', 'RB_SSID24'), 'Env-24')
                    self.assertEqual(device.router_fingerprint(), 'B' * 43)
            self.write_settings(base, '{"ssid24": "Local-24"}', mode=0o644)
            with patch.object(device, 'BASE', base), patch.dict(device.os.environ, {}, clear=True):
                with self.assertRaises(RuntimeError):
                    device.setting('ssid24', 'RB_SSID24')

    def test_fingerprint_from_private_local_record(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            base = root / 'repo'
            base.mkdir()
            record = root / '000.device.md'
            record.write_text('## 当前系统 OpenWrt 25.12\nSHA256:' + 'C' * 43 + '\n')
            record.chmod(0o600)
            env = {'RB_USE_LOCAL_RECORD': '1'}
            with patch.object(device, 'BASE', base), patch.dict(device.os.environ, env, clear=True):
                self.assertEqual(device.router_fingerprint(), 'C' * 43)
            record.chmod(0o644)
            with patch.object(device, 'BASE', base), patch.dict(device.os.environ, env, clear=True):
                with self.assertRaises(RuntimeError):
                    device.router_fingerprint()


class Connect(unittest.TestCase):
    def test_ssh_proxy_binds_to_detected_interface_and_address(self):
        key = base64.b64encode(b'k' * 32)
        scan = b'192.168.8.1 ssh-ed25519 ' + key + b'\n'
        pin = base64.b64encode(hashlib.sha256(base64.b64decode(key)).digest()).decode().rstrip('=')
        calls = []

        def fake_run(args, **kwargs):
            calls.append(args)
            return SimpleNamespace(returncode=0, stdout=b'ok\n', stderr=b'')

        with patch.object(device, 'router_fingerprint', return_value=pin), \
                patch.object(device, 'wired_link', return_value=('en42', '192.168.8.50')), \
                patch.object(device.sp, 'check_output', return_value=scan), \
                patch.object(device.sp, 'run', side_effect=fake_run):
            with device.connect() as execute:
                self.assertEqual(execute('true'), 'ok')

        args, = calls
        proxy, = [arg for arg in args if arg.startswith('-oProxyCommand=')]
        self.assertIn('-b en42 -s 192.168.8.50', proxy)


if __name__ == '__main__':
    unittest.main()

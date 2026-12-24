"""Destructive integration tests for a fresh, disposable systemd VM only."""
import grp
import json
import os
from pathlib import Path
import platform
import pty
import shutil
import socket
import subprocess
import sys
import tempfile
import threading

config = Path('/etc/kpa500-host.json')
unit = Path('/etc/systemd/system/kpa500-host.service')
port = Path('/dev/ttyUSB998')
by_id = Path('/dev/serial/by-id/usb-FTDI_KPA500_TEST')
arch = {'x86_64': 'amd64', 'aarch64': 'arm64'}[platform.machine()]
asset = 'kpa500-host-linux-' + arch

if (os.geteuid() or sys.argv[1:] != ['--disposable-vm'] or
        not Path('/run/systemd/system').exists() or
        any(os.path.lexists(p) for p in (config, unit, port, by_id,
            '/usr/local/bin/kpa500', '/usr/local/bin/kpa500-host'))):
    sys.exit('Requires root, --disposable-vm and a clean test VM.')


def run(command, text='', want='', success=True):
    p = subprocess.run(command.split(), input=text, text=True,
                       stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=80)
    if (p.returncode == 0) != success or want not in p.stdout:
        raise RuntimeError(f'{command} returned {p.returncode}: {p.stdout}')
    return p.stdout


def test_login():
    settings = json.loads(config.read_text())
    with socket.create_connection(('127.0.0.1', 4626), timeout=5) as s, s.makefile('rb') as f:
        s.sendall(('server::login::operator::' + settings['password'] + '\n').encode())
        assert f.readline().strip() == b'server::login::valid'
        run('kpa500 status', want='1 of 10')
        assert settings['password'] not in run('kpa500 status')
        assert settings['password'] not in run('kpa500 logs')


class Cable:
    """Bind a virtual serial port in the guest and reject all amplifier writes."""
    def __init__(self):
        self.master, self.slave = pty.openpty()
        self.replies = {'^'+k: '^'+k+v for k,v in dict(RVM='01.73', SN='12345', ON='1',
                            OS='0', BN='03', SP='1', FL='00', TM='029', FC='2',
                            WS='000 000', VI='612 000').items()}
        self.replies['^Sp'] = '^SP1'
        self.replies[''] = ''
        self.replies['I'] = ''  # Bootloader identification after a timeout
        self.unknown = []
        self.respond = True

    def __enter__(self):
        port.touch(exist_ok=False)
        by_id.parent.mkdir(parents=True, exist_ok=True)
        run('mount --bind ' + os.ttyname(self.slave) + ' ' + str(port))
        by_id.symlink_to(port)
        os.chmod(port, 0o660)
        threading.Thread(target=self.emulate, daemon=True).start()
        return self

    def emulate(self):
        buf = b''
        while True:
            try:
                buf += os.read(self.master, 128)
                while b';' in buf:
                    cmd, buf = buf.split(b';', 1)
                    cmd = cmd.decode()
                    if cmd not in self.replies:
                        self.unknown.append(cmd)
                    elif self.respond:
                        os.write(self.master, (self.replies[cmd]+';').encode())
            except OSError:
                return

    def __exit__(self, *_):
        by_id.unlink()
        run('umount ' + str(port))
        port.unlink()
        os.close(self.slave)
        os.close(self.master)


def test():
    with tempfile.TemporaryDirectory() as td:
        shutil.copy('install.sh', td)
        Path(td, asset).write_text('bad')
        run('bash '+td+'/install.sh', want='Checksum verification failed', success=False)
    wizard = 'simulate\n127.0.0.1\n\n\n\n\n\n'
    run('bash install.sh', wizard+'n\n', 'cancelled', False)
    assert not config.exists()
    with socket.socket() as busy:
        busy.bind(('127.0.0.1', 4626))
        busy.listen()
        run('bash install.sh', wizard+'y\n', 'address already in use', False)
    assert not config.exists()
    print('PASS checksum, cancellation and port conflict', flush=True)
    run('bash install.sh', wizard+'y\n', 'Ready for Windows')
    assert config.stat().st_mode & 0o777 == 0o640
    before = config.read_bytes()
    run('systemd-analyze verify '+str(unit))
    run('kpa500 version', want='v')
    run('kpa500 help', want='uninstall')
    run('kpa500 test', want='SIMULATION ONLY')
    run('kpa500 logs', want='SIMULATION ONLY')
    test_login()
    run('kpa500 restart', want='SIMULATION ONLY')
    run('kpa500 stop')
    run('kpa500 status', want='inactive')
    run('kpa500 test', want='No hardware')
    run('bash install.sh --update', want='Update complete')
    run('kpa500 status', want='inactive')
    run('kpa500 start', want='SIMULATION ONLY')
    run('bash install.sh --update', want='Update complete')
    assert before == config.read_bytes()
    run('kpa500 setup', '\n\n99999\n\n\n\n\n\nn\n', 'cancelled', False)
    assert before == config.read_bytes()
    print('PASS install, service, TCP login, live status, test, logs and offline upgrades', flush=True)
    with Cable() as cable:
        tested = []
        for group in ('dialout', 'uucp'):
            try:
                gid = grp.getgrnam(group).gr_gid
            except KeyError:
                continue
            os.chown(port, 0, gid)
            run('kpa500 setup', str(by_id)+'\n\n\n\n\n\n\ny\n', '12345')
            assert 'SupplementaryGroups='+group in unit.read_text()
            run('kpa500 test', want='61.2 V')
            run('kpa500 stop')
            run('kpa500 test', want='12345')
            run('kpa500 start', want='12345')
            test_login()
            tested.append(group)
        assert tested and not cable.unknown
        print('PASS physical serial path via PTY with groups', tested, flush=True)
        saved = config.read_bytes()
        # Device stops responding during an upgrade. Recovery must retain settings.
        cable.respond = False
        run('bash install.sh --update', want='Restoring prior files', success=False)
        cable.respond = True
        assert saved == config.read_bytes()
        run('kpa500 test', want='12345')
        run('kpa500 setup', 'simulate\n\n\n\n\n\n\ny\n', 'SIMULATION ONLY')
        assert not cable.unknown
    run('kpa500 uninstall', 'y\nn\n', 'Kept')
    assert config.exists() and not unit.exists()
    run('bash install.sh', want='Keeping existing')
    test_login()
    run('kpa500 uninstall', 'y\ny\n', 'Host removed')
    assert not config.exists() and not unit.exists() and not Path('/usr/local/bin/kpa500').exists()
    print('PASS rollback, recovery, reinstall and uninstall with/without config', flush=True)


test()

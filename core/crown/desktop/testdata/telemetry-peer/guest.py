#!/usr/bin/python3
"""Exclusive Debian 13 KVM guest only. Run from the freshly unpacked kit."""
import ctypes as ct
import errno
import hashlib
import os
from pathlib import Path as P
import resource
import socket
import stat
import subprocess as sp
import sys

if sys.flags.optimize:
    raise SystemExit("assertions required")

base = P.cwd().resolve()
uid = os.getuid()
assert str(base).startswith('/home/farm/c294-')
assert uid == os.geteuid() != 0 and base.stat().st_uid == uid
assert os.environ.get('CROWN_LIBRARY_TEST_VM') == '1'
assert not any(k in os.environ for k in ('DISPLAY', 'WAYLAND_DISPLAY', 'DBUS_SESSION_BUS_ADDRESS'))
assert os.uname().machine == 'x86_64'
assert P('/etc/debian_version').read_text().split('.')[0] == '13'
assert sp.check_output(['/usr/bin/systemd-detect-virt', '--vm']).strip() == b'kvm'

exe = base / 'linked-guest'
peer = base / 'ThroneCore'
schema = base / 'experiments/qt-296/schema.sql'
manifest = base / 'SHA256SUMS'
work = base / 'core/crown/desktop'
out = base / 'proof-linked-guest'
ipc = P('/tmp') / ('crown-telemetry-ipc-' + str(uid))
test = 'TestSystemPeerReopen'


def checked_file(p):
    info = p.lstat()
    assert p.resolve() == p and stat.S_ISREG(info.st_mode)
    assert info.st_uid == uid and info.st_nlink == 1 and not info.st_mode & 0o6022
    return info


def digest(p):
    return hashlib.sha256(p.read_bytes()).hexdigest()


def verify():
    checked_file(manifest)
    seen = set()
    for line in manifest.read_text('ascii').splitlines():
        expected, name = line.split('  ', 1)
        p = base / name
        assert p.is_relative_to(base) and '..' not in p.parts and not P(name).is_absolute()
        assert p not in seen and p != manifest
        checked_file(p)
        assert digest(p) == expected
        seen.add(p)
    assert {exe, peer, schema} <= seen
    checked_file(base / 'guest.py')
    assert digest(schema) == '9486be0d4c14713f5df1bdf81c90db373235f6c2054e8f5db17abad6ea5db142'
    for p in (exe, peer):
        assert p.stat().st_mode & 0o100
        with p.open('rb') as binary:
            assert binary.read(6) == b'\x7fELF\x02\x01'
    print('verified linked-guest ThroneCore schema', flush=True)


def landlock():
    libc = ct.CDLL(None, use_errno=True)
    assert libc.prctl(38, 1, 0, 0, 0) == 0  # PR_SET_NO_NEW_PRIVS
    abi = libc.syscall(444, 0, 0, 1)
    assert abi >= 4
    # Handle all filesystem rights up through RESOLVE_UNIX (ABI 9).
    # TCP bind and connect are denied independently of seccomp.
    fs = (1 << (16 if abi >= 9 else 15 if abi >= 5 else 14)) - 1
    attrs = (ct.c_uint64 * 3)(fs, 3, 3 if abi >= 6 else 0)
    rules = libc.syscall(444, ct.byref(attrs), 24 if abi >= 6 else 16, 0)
    assert rules >= 0

    class Beneath(ct.Structure):
        _pack_ = 1
        _fields_ = [('mask', ct.c_uint64), ('fd', ct.c_int)]

    def allow(path, mask):
        fd = os.open(path, os.O_PATH | os.O_CLOEXEC)
        try:
            rule = Beneath(mask, fd)
            assert libc.syscall(445, rules, 1, ct.byref(rule), 0) == 0
        finally:
            os.close(fd)

    try:
        # File-specific execute rights. No directory receives EXECUTE.
        for path in (exe, peer, '/lib64/ld-linux-x86-64.so.2'):
            allow(path, 1 | 4)
        for lib in ('libgcc_s.so.1', 'libdl.so.2', 'libpthread.so.0', 'libc.so.6'):
            allow('/usr/lib/x86_64-linux-gnu/' + lib, 4)
        for path in (schema, '/etc/ld.so.cache', '/etc/localtime', '/dev/urandom'):
            allow(path, 4)
        allow('/dev/null', 2 | 4)
        # No open grant for /proc. Linux permits readlink/stat for executable identity.
        # Regular files and directories only under TMPDIR. No sockets here.
        allow(out, 2 | 4 | 8 | 16 | 32 | 128 | 256 | 8192 | (16384 if abi >= 5 else 0))
        # READ_DIR | REMOVE_FILE | MAKE_SOCK. No regular files or subdirectories.
        allow(ipc, 8 | 32 | 512)
        assert libc.syscall(446, rules, 0) == 0
    finally:
        os.close(rules)
    return abi


def seccomp(sc):
    class Compare(ct.Structure):
        _fields_ = [('arg', ct.c_uint), ('op', ct.c_uint),
                    ('a', ct.c_uint64), ('b', ct.c_uint64)]

    sc.seccomp_init.restype = ct.c_void_p
    ctx = ct.c_void_p(sc.seccomp_init(0x7fff0000))
    assert ctx.value

    def deny(name, test=None):
        nr = sc.seccomp_syscall_resolve_name(name.encode('ascii'))
        assert nr >= 0
        action = 0x50000 | (errno.ENOSYS if name == 'clone3' else errno.EPERM)
        n, tests = (0, None) if test is None else (1, ct.byref(test))
        assert sc.seccomp_rule_add_array(ctx, action, nr, n, tests) == 0

    try:
        for name in ('socketpair', 'sendto', 'sendmsg', 'recvmsg', 'sendmmsg', 'recvmmsg',
                     'ptrace', 'process_vm_writev', 'process_vm_readv', 'pidfd_getfd',
                     'io_uring_setup', 'unshare', 'setns', 'fork', 'vfork', 'clone3'):
            deny(name)
        # Require AF_UNIX, protocol zero and SOCK_STREAM. Allow only the
        # NONBLOCK and CLOEXEC flags used by Go and the Python probes.
        ne, masked = 1, 7
        deny('socket', Compare(0, ne, socket.AF_UNIX, 0))
        deny('socket', Compare(2, ne, 0, 0))
        deny('socket', Compare(1, masked, 1, 0))
        allowed = socket.SOCK_STREAM | socket.SOCK_NONBLOCK | socket.SOCK_CLOEXEC
        for bit in range(1, 32):
            mask = 1 << bit
            if not (allowed & mask):
                deny('socket', Compare(1, masked, mask, mask))
        # Allow Go threads and clone(CLONE_VM | CLONE_VFORK | SIGCHLD)
        # for the pinned child. Deny namespace creation.
        for mask in (0x02000000, 0x04000000, 0x08000000, 0x10000000,
                     0x20000000, 0x40000000, 0x00020000):
            deny('clone', Compare(0, masked, mask, mask))
        assert sc.seccomp_load(ctx) == 0
    finally:
        sc.seccomp_release(ctx)


def denied(operation):
    try:
        operation()
    except OSError as exc:
        assert exc.errno in (errno.EPERM, errno.EACCES)
    else:
        raise AssertionError('unexpected access')


def probes():
    for family in (socket.AF_INET, socket.AF_INET6):
        for kind in (socket.SOCK_STREAM, socket.SOCK_DGRAM):
            denied(lambda: socket.socket(family, kind))
    for kind in (socket.SOCK_DGRAM, socket.SOCK_SEQPACKET):
        denied(lambda: socket.socket(socket.AF_UNIX, kind))
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as local:
        denied(lambda: local.bind(str(out / 'forbidden.sock')))
    for path in (manifest, base / 'guest.py'):
        denied(path.read_bytes)
    for path in (exe, peer, schema):
        denied(lambda: os.close(os.open(path, os.O_WRONLY | os.O_APPEND)))
    denied(lambda: (base / 'forbidden-file').touch(exist_ok=False))
    assert digest(schema) == '9486be0d4c14713f5df1bdf81c90db373235f6c2054e8f5db17abad6ea5db142'
    print('denied IPv4/IPv6 stream+datagram, nonstream Unix, TMPDIR socket, '
          '2 kit reads, kit writes; schema read-only', flush=True)


def launch():
    # No inherited communications channel other than the test log.
    os.closerange(3, os.sysconf('SC_OPEN_MAX'))
    for fd in (0, 1, 2):
        assert not stat.S_ISSOCK(os.fstat(fd).st_mode)
    os.chdir(work)
    sc = ct.CDLL('libseccomp.so.2')
    abi = landlock()
    seccomp(sc)
    print('confined Landlock ABI', abi, flush=True)
    probes()
    resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
    resource.setrlimit(resource.RLIMIT_FSIZE, (8 << 20, 8 << 20))
    resource.setrlimit(resource.RLIMIT_CPU, (100, 100))
    env = dict(HOME=str(out), TMPDIR=str(out), LC_ALL='C.UTF-8',
               CROWN_LIBRARY_TEST_VM='1', GOMAXPROCS='2')
    os.execve(exe, [str(exe), '-test.run=^' + test + '$', '-test.v',
                    '-test.count=3', '-test.timeout=90s'], env)


def run():
    read_end, write_end = os.pipe()
    pid = os.fork()
    if pid == 0:
        try:
            os.close(read_end)
            os.dup2(write_end, 1)
            os.dup2(write_end, 2)
            launch()
        except BaseException as exc:
            print('runner failure', type(exc).__name__, getattr(exc, 'errno', 0), flush=True)
        os._exit(79)
    os.close(write_end)
    passed = 0
    with os.fdopen(read_end, 'rb') as output:
        for line in output:
            if line.startswith(('--- PASS: ' + test + ' (').encode('ascii')):
                passed += 1
            sys.stdout.buffer.write(line)
            sys.stdout.buffer.flush()
    _, status = os.waitpid(pid, 0)
    assert os.waitstatus_to_exitcode(status) == 0 and passed == 3


verify()
work.mkdir(mode=0o700, parents=True)
assert work.resolve() == work
out.mkdir(mode=0o700)
try:
    ipc.mkdir(mode=0o700)
    try:
        for path in (out, ipc):
            info = path.lstat()
            assert path.resolve() == path and stat.S_ISDIR(info.st_mode)
            assert info.st_uid == uid and stat.S_IMODE(info.st_mode) == 0o700
            assert not list(path.iterdir())
        run()
    finally:
        ipc.rmdir()
finally:
    out.rmdir()
print('COMPLETE TestSystemPeerReopen x3; TMPDIR and IPC empty', flush=True)

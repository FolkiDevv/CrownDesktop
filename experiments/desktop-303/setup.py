import socket, struct, os, sys, fcntl, ctypes
from pathlib import Path
assert os.geteuid()==0
assert os.readlink('/proc/self/ns/net')!=sys.argv[2] and os.readlink('/proc/self/ns/mnt')!=sys.argv[3]
if sys.argv[1]=='lo':
    assert socket.if_nameindex()==[(1,'lo')]
    import json, subprocess
    for family, proc in (('-4', 'route'), ('-6', 'ipv6_route')):
        label = 'ipv' + family[-1]
        try:
            rows = len((Path('/proc/net') / proc).read_bytes().splitlines())
        except OSError:
            rows = 'unavailable'
        reason = 'ip_failed'
        try:
            result = subprocess.run(['ip', '-j', family, 'route', 'show', 'table', 'all'],
                                    capture_output=True, timeout=3, check=True)
            reason = 'ip_warning'
            if not result.stderr:
                reason = 'invalid_json'
                routes = json.loads(result.stdout)
                if isinstance(routes, list):
                    reason = 'routes_present' if routes else 'all_tables_empty'
        except (OSError, ValueError, subprocess.SubprocessError):
            pass
        print(f'{label} proc_lines={rows} reason={reason}', flush=True)
        if reason != 'all_tables_empty':
            sys.exit(1)
    with socket.socket(socket.AF_INET,socket.SOCK_DGRAM) as s:
        ifr=fcntl.ioctl(s,0x8913,struct.pack('16sH22x',b'lo',0))
        flags=struct.unpack_from('H',ifr,16)[0]
        assert flags&8
        fcntl.ioctl(s,0x8914,struct.pack('16sH22x',b'lo',flags|1))
    print('lo up, no other interfaces or external routes')
else:
    assert sys.argv[1] in ('grant','remove')
    assert Path.cwd()==Path('/run/root/run/lab')
    core=Path('ThroneCore')
    assert core.is_file() and not core.is_symlink() and core.stat().st_uid==0
    assert not (core.stat().st_mode&0o022)
    lib=ctypes.CDLL('libcap.so.2',use_errno=True)
    lib.cap_from_text.argtypes=[ctypes.c_char_p]
    lib.cap_from_text.restype=ctypes.c_void_p
    lib.cap_set_file.argtypes=[ctypes.c_char_p,ctypes.c_void_p]
    if sys.argv[1]=='grant':
        assert all('security.capability' not in os.listxattr(f) for f in ('Crown','ThroneCore'))
        caps=b'cap_net_admin,cap_net_raw,cap_net_bind_service,cap_sys_ptrace,cap_dac_read_search=ep'
        data=lib.cap_from_text(caps)
        assert data
        if lib.cap_set_file(b'ThroneCore',data)!=0:
            e=ctypes.get_errno()
            raise OSError(e,os.strerror(e))
        print('ThroneCore tmpfs '+caps.decode())
    else:
        os.removexattr(core,'security.capability')
        assert 'security.capability' not in os.listxattr(core)
        print('transient file capabilities removed')

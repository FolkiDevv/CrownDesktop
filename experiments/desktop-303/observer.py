import stat, datetime, os, sys, time, subprocess as sp, socket, signal, json, hashlib, re, select, ipaddress
from pathlib import Path as P
uid,gid,case,oldnet,oldmnt=sys.argv[1:]
assert case in ('A','B','C','F') and os.geteuid()==0 and os.getppid()==1
root='/run/root'
net=os.readlink('/proc/self/ns/net')
assert net!=oldnet and os.readlink('/proc/self/ns/mnt')!=oldmnt
assert P.cwd()==P(root+'/run/lab') and os.statvfs(root+'/proc').f_flag & os.ST_RDONLY
assert {i for _,i in socket.if_nameindex()}=={'lo'}
A,B,T='198.18.11.80','198.18.11.53','throne-tun'
src,dst='198.19.0.1','198.19.0.2'
def log(label,**kw):
    print(json.dumps(dict(utc=datetime.datetime.now(datetime.timezone.utc).isoformat(timespec='milliseconds'),case=case,stage=label,**kw)),flush=True)
def run(*a):
    return sp.check_output(a,text=True,timeout=3).strip()
def ip(*a): return run('ip',*a)
def fw():
    v=[int(P('/proc/sys/net/'+p).read_text()) for p in ('ipv4/ip_forward','ipv6/conf/all/forwarding')]
    assert v==[0,0]
    return v
def check_routes(names):
    assert {i for _,i in socket.if_nameindex()}==set(names)
    defaults=0
    for family in ('-4','-6'):
        for r in json.loads(ip('-j',family,'route','show','table','all')):
            assert r.get('dev') in names and not ('via' in r or 'nexthops' in r or 'nhid' in r)
            if r.get('dst','default')=='default':
                assert family=='-4' and r['dev']=='g303' and r.get('gateway')==dst and r.get('table','main') in (254,'main')
                defaults+=1
                continue
            if str(r.get('table'))=='2022':
                assert family=='-4' and r['dev']==T and r.get('gateway')=='172.19.0.2'
                continue
            n=ipaddress.ip_network(r['dst'],strict=False)
            assert n.is_loopback or n.is_multicast or n.is_link_local or (n.version==4 and (n.subnet_of(ipaddress.ip_network('198.18.0.0/15')) or n.subnet_of(ipaddress.ip_network('172.19.0.0/24'))))
            if 'gateway' in r:
                assert (r['dev'],r['gateway']) in (('g303',dst),(T,'172.19.0.2'))
    assert defaults==int("g303" in names)
    fw()
def isolated(client=False):
    caps='-all,+net_admin,+net_raw,+net_bind_service,+sys_ptrace,+dac_read_search' if client else '-all'
    return ['chroot',root,'/usr/bin/setpriv','--reuid='+uid,'--regid='+gid,'--clear-groups','--bounding-set='+caps]+([] if client else ['--no-new-privs'])
def lab(stage): return isolated()+['/usr/bin/python3','-IBu','/run/lab/lab.py',uid,stage]
def waitbyte(s,b,limit=6):
    assert select.select([s],[],[],limit)[0] and s.recv(1)==b
def configure():
    fw()
    P('/proc/sys/net/ipv6/conf/default/addr_gen_mode').write_text('1')
configure()
ctl,peer=socket.socketpair()
peerpid=os.fork()
if not peerpid:
    ctl.close()
    os.unshare(os.CLONE_NEWNET)
    assert os.readlink('/proc/self/ns/net')!=net
    configure()
    assert socket.if_nameindex()==[(1,'lo')]
    for family in ('-4','-6'): assert json.loads(ip('-j',family,'route','show','table','all'))==[]
    ip('link','set','lo','up')
    peer.sendall(b'I')
    waitbyte(peer,b'L')
    ip('addr','add',dst+'/30','dev','p303')
    ip('link','set','p303','up')
    ip('addr','add','198.19.1.2/30','dev','q303')
    ip('link','set','q303','up')
    for host in (A,B): ip('addr','add',host+'/32','dev','lo')
    check_routes(['lo','p303','q303'])
    log('isolated_peer',fw=fw(),routes=ip('-4','route','show','table','all'),links=ip('-br','addr'))
    # Only bind the synthetic listeners here. No I/O until after setpriv.
    sockets=[peer]
    for host,port in ((A,18080),(B,53)):
        for kind in (socket.SOCK_DGRAM,socket.SOCK_STREAM):
            s=socket.socket(socket.AF_INET,kind)
            s.bind((host,port))
            sockets.append(s)
    for s in sockets: s.set_inheritable(True)
    os.execvp('chroot',lab('peer')+[str(s.fileno()) for s in sockets])
peer.close()
waitbyte(ctl,b'I')
assert os.readlink(f'/proc/{peerpid}/ns/net') not in (net,oldnet)
ip('link','add','g303','type','veth','peer','name','p303','netns',str(peerpid))
ip('addr','add',src+'/30','dev','g303')
ip('link','set','g303','up')
ip('link','add','h303','type','veth','peer','name','q303','netns',str(peerpid))
ip('addr','add','198.19.1.1/30','dev','h303')
ip('link','set','h303','up')
ctl.sendall(b'L')
waitbyte(ctl,b'R')
ip('route','add','default','via',dst,'dev','g303')
def status(pid,k):
    return next(l.split(':',1)[1].strip() for l in P(f'/proc/{pid}/status').read_text().splitlines() if l.startswith(k+':'))
caps5=0x83404
crown_argv=['/run/lab/Crown','-test.run','^TestTunLab$','-test.v','-test.timeout=120s']
handles={}
def pin(pid):
    assert pid>1 and pid not in handles
    handles[pid]=os.pidfd_open(pid)
    return pid

def alive(pid):
    assert not select.select([handles[pid]],[],[],0)[0],('unexpected exit',pid)

def dead(pid,timeout=0):
    poll=select.poll()
    poll.register(handles[pid],select.POLLIN)
    events=poll.poll(timeout*1000)
    assert events in ([(handles[pid],select.POLLIN)],[(handles[pid],select.POLLIN|select.POLLHUP)]),('expected exit',pid,events)

def identity(pid,exe,parent,caps,args=()):
    alive(pid)
    assert int(status(pid,'PPid'))==parent and os.readlink(f'/proc/{pid}/ns/net')==net
    st=os.stat(f'/proc/{pid}/exe')
    assert os.path.samestat(st,trusted[exe])
    assert os.path.samefile(f'/proc/{pid}/root',root)
    for ns in ('pid','mnt','user'):
        assert os.readlink(f'/proc/{pid}/ns/{ns}')==os.readlink('/proc/self/ns/'+ns)
    argv=['/run/lab/'+exe,*args]
    assert P(f'/proc/{pid}/cmdline').read_bytes()==('\0'.join(argv)+'\0').encode()
    assert status(pid,'Uid').split()==[uid]*4 and int(uid)>0
    assert status(pid,'Gid').split()==[gid]*4 and not status(pid,'Groups')
    assert int(status(pid,'CapBnd'),16)==caps5
    cap={k:int(status(pid,k),16) for k in ('CapInh','CapPrm','CapEff','CapAmb')}
    assert cap==dict(CapInh=0,CapEff=caps,CapPrm=caps,CapAmb=0)
    alive(pid)
    log('identity',exe=exe,pid=pid,ppid=parent,uid=uid,argv=argv,dev=st.st_dev,ino=st.st_ino,CapBnd=caps5,**cap)
def static(state):
    return dict(state,nft=re.sub(r'counter packets \d+ bytes \d+','counter',state['nft']))
def snap(stage):
    names=sorted(i for _,i in socket.if_nameindex())
    assert set(names) in ({'lo','g303','h303'},{'lo','g303','h303',T})
    check_routes(names)
    state=dict(interfaces=names,addresses=ip('-br','address'),forwarding=fw(),rp_filter={p.parent.name:int(p.read_text()) for p in P('/proc/sys/net/ipv4/conf').glob('*/rp_filter')})
    for f in ('4','6'):
        state['route'+f]=ip('-'+f,'route','show','table','all')
        state['rule'+f]=ip('-'+f,'rule','show')
    data=P(root+'/etc/resolv.conf').read_bytes()
    state['dns_bytes']=len(data)
    state['dns_hash']=hashlib.sha256(data).hexdigest()
    nft=run('nft','-nn','-a','list','ruleset')
    state['nft']=nft
    diff=[k for k in state if 'baseline' in globals() and state[k]!=baseline[k]]
    log(stage,changed=diff,**{k:v for k,v in state.items() if k!='nft'},nft_lines=len(nft.splitlines()),nft_static_hash=hashlib.sha256(static(state)['nft'].encode()).hexdigest())
    print('NFT_BEGIN',case,stage,flush=True)
    print(nft or '[]',flush=True)
    print('NFT_END',case,stage,flush=True)
    assert not data
    return state
def probes(stage):
    assert os.waitpid(peerpid,os.WNOHANG)==(0,0)
    fw()
    res=sp.run(lab(stage),stdout=sp.PIPE,text=True,timeout=11)
    print(res.stdout,flush=True)
    res.check_returncode()
    return json.loads(next(l[7:] for l in res.stdout.splitlines() if l.startswith('RESULT ')))
def absent(*names):
    for name in names:
        assert not os.path.lexists(P('state',name)),('unexpected marker',name)

def marker(name):
    until=time.monotonic()+30
    while True:
        try:
            fd=os.open(P('state',name),os.O_RDONLY|os.O_NOFOLLOW|os.O_NONBLOCK)
        except FileNotFoundError:
            if time.monotonic()>=until: raise TimeoutError('missing marker '+name)
            if owner.poll() is not None:
                # The last marker can be published between open and poll.
                if not os.path.lexists(P('state',name)): raise RuntimeError('missing marker '+name)
            time.sleep(.015)
            continue
        with os.fdopen(fd,'rb') as f:
            st=os.fstat(fd)
            assert stat.S_ISREG(st.st_mode) and st.st_uid==int(uid)
            data=f.read(12)
        assert re.fullmatch(rb'[1-9][0-9]{0,9}\n',data) and 1<int(data)<=0x7fffffff,(name,data)
        log('marker',name=name,pid=int(data))
        return int(data)

def publish(name,deadline):
    assert time.monotonic()<deadline,('late input',name)
    with P('state',name).open('xb') as f:
        assert stat.S_ISREG(os.fstat(f.fileno()).st_mode) and f.tell()==0
    log('input',name=name)

def same(stage,want,got):
    changed=[k for k in want if want[k]!=got[k]]
    log(stage,equal=not changed,diff=changed)
    assert not changed,(stage,changed)

def rows(state):
    return [r.strip() for r in state['route4'].splitlines()]

def local_routes(active):
    rules=active['rule4'].splitlines()
    extra=[r for r in rules if r not in baseline['rule4'].splitlines()]
    assert [r.split(':')[0] for r in extra]==['1','9000','9001','9002','32768'],extra
    table=re.fullmatch(r'1:\s+from all lookup (\d+)',extra[0]).group(1)
    assert 255<int(table)<=0x7fffffff and table!='2022'
    local=[f'local 127.0.0.1 dev {dev} table {table} scope host' for dev in ('g303','h303')]
    assert sorted(r for r in rows(active) if f' table {table} ' in f'{r} ')==local
    return extra,local

def check_plan(active):
    extra,local=local_routes(active)
    config=P('config.json').read_bytes()
    assert hashlib.sha256(config).hexdigest()=='440f14f62a1affffd280c20f204e340c503109424b0420b7ff58769377f6c3dc'
    tun,=json.loads(config)['inbounds']
    net4=ipaddress.IPv4Network
    excluded=[net4(x) for x in tun['route_exclude_address'] if ':' not in x]
    elements,=re.findall(r'set inet4_route_exclude_address_set \{[^}]*elements = \{([^}]*)\}',active['nft'])
    assert sorted(net4(x.strip()) for x in elements.split(','))==sorted(excluded)
    plan=[net4('0.0.0.0/0')]
    for skip in excluded:
        parent,=[p for p in plan if skip.subnet_of(p)]
        plan.remove(parent)
        plan.extend(parent.address_exclude(skip))
    plan.append(net4('172.19.0.2/32'))
    actual=[r for r in rows(active) if ' table 2022 ' in f'{r} ']
    def route(p):
        prefix=str(p.network_address) if p.prefixlen==32 else str(p)
        return f'{prefix} via 172.19.0.2 dev {T} table 2022'
    assert len(plan)==73 and sorted(actual)==sorted(map(route,plan))
    for host in (A,B):
        assert any(ipaddress.ip_address(host) in p for p in plan)
    log('simple_plan',rules=extra,routes=local,table2022=len(actual))

def residue(ended,active):
    # Both local routes survive loss of the TUN, along with rules and nft.
    changed=[k for k in baseline if ended[k]!=baseline[k]]
    assert set(changed)=={'rule4','route4','nft'},changed
    assert ended['nft']==active['nft'] and ended['rule4']==active['rule4']
    extra,local=local_routes(active)
    assert sorted(rows(ended))==sorted(rows(baseline)+local)
    log('residue',rules=extra,routes=local)

def foreign(ended):
    assert case=='F' and os.readlink('/proc/self/ns/net')==net!=oldnet
    own='9001:\tfrom all fwmark 0x2023 lookup 2022'
    other=own.replace('0x2023','0x303')
    assert not any(r.startswith('9001:') for r in baseline['rule4'].splitlines())
    assert [r for r in ended['rule4'].splitlines() if r.startswith('9001:')]==[own]
    assert ip('-4','rule','show','pref','9001')==own
    ip('-4','rule','del','pref','9001','fwmark','0x2023','lookup','2022')
    ip('-4','rule','add','pref','9001','fwmark','0x303','lookup','2022')
    changed=snap('foreign_before')
    same('only_9001_changed',dict(ended,rule4=ended['rule4'].replace(own,other)),changed)
    return changed

baseline=snap('baseline')
assert not baseline['nft'] and T not in baseline['interfaces']
before=probes('baseline')
assert len(before)==4 and all(v[0]=='peer' for v in before.values())
assert set(before)=={'tcp','udp','dns_tcp','dns_udp'}
env=dict(PATH='/usr/sbin:/usr/bin:/sbin:/bin',LC_ALL='C',HOME='/run/lab/state',TMPDIR='/run/lab/state',TUNLAB_DIR='/run/lab/state',TUNLAB_CASE=case)
trusted={}
for path in (P.cwd(),P('Crown'),P('ThroneCore')):
    assert not path.is_symlink() and path.stat().st_uid==0 and not path.stat().st_mode&0o022
    if path.name in ('Crown','ThroneCore'):
        assert path.is_file()
        trusted[path.name]=path.stat()
assert not os.path.samestat(trusted['Crown'],trusted['ThroneCore'])
assert 'security.capability' not in os.listxattr('Crown')
assert set(os.listdir('state'))=={'config.json'}
assert P('state/config.json').read_bytes()==P('config.json').read_bytes()
check_routes(['lo','g303','h303'])
if case=='C':
    # Adopt the orphaned watcher to verify its EOF exit status in this PID namespace.
    import ctypes
    assert ctypes.CDLL(None).prctl(36,1,0,0,0)==0 # PR_SET_CHILD_SUBREAPER

def verify(ipc=True):
    identity(owner.pid,'Crown',os.getpid(),0,crown_argv[1:])
    identity(watcher,'ThroneCore',owner.pid,caps5,['--watch-tun'])
    if ipc: identity(core,'ThroneCore',owner.pid,caps5)

def collect(rc):
    output,_=owner.communicate(timeout=30)
    print(output,flush=True)
    assert owner.returncode==rc,owner.returncode
    dead(owner.pid)

def finish():
    result='refused' if case=='F' else 'restored'
    assert marker(result)==watcher
    dead(watcher)
    collect(0)
    absent('restored' if case=='F' else 'refused')
    log('exit',adapter_rc=owner.returncode,result=result,watcher=watcher)

def eof():
    verify(False)
    absent('restored','refused','restore')
    assert time.monotonic()<deadline
    log('SIGKILL_Crown',pid=owner.pid)
    signal.pidfd_send_signal(handles[owner.pid],signal.SIGKILL)
    collect(-signal.SIGKILL)
    dead(watcher,30)
    info=os.waitid(os.P_PIDFD,handles[watcher],os.WEXITED)
    assert info.si_pid==watcher and info.si_code==os.CLD_EXITED and info.si_status==0,info
    # Crown may have already reaped the IPC child before it was killed.
    try: os.waitid(os.P_PIDFD,handles[core],os.WEXITED|os.WNOHANG)
    except ChildProcessError: pass
    absent('exited','restored','refused','restore')
    log('eof',adapter_rc=owner.returncode,watcher=watcher,watcher_rc=info.si_status)

owner=None
try:
    owner=sp.Popen(isolated(True)+crown_argv,env=env,stdin=sp.DEVNULL,stdout=sp.PIPE,stderr=sp.STDOUT,text=True)
    pin(owner.pid)
    assert marker('crown')==owner.pid
    watcher=pin(marker('observer'))
    verify(False)
    core=pin(marker('tracked'))
    verify()
    assert marker('up')==core
    deadline=time.monotonic()+30
    verify()
    absent('stop','stopped','close','exited','restore','restored','refused')
    active=snap('active_before')
    assert T in active['interfaces'] and active['nft']
    assert int(P(root+'/sys/class/net/'+T+'/tun_flags').read_text(),0)&1
    check_plan(active)
    verify()
    live=probes('active')
    checked=snap('active_after')
    same('active_static',static(active),static(checked))
    confirmed=[k for k,(response,d) in live.items() if response=='core' and d and min(d.values())>0]
    log('tun_confirmed',probes=confirmed)
    assert live.keys()==before.keys() and all(v[0]=='core' for v in live.values()),live
    assert confirmed
    expected=baseline
    if case=='A':
        verify()
        publish('stop',deadline)
        assert marker('stopped')==core
        deadline=time.monotonic()+30
        verify()
        same('stop_clean',baseline,snap('after_stop'))
        verify()
        absent('exited','restored','refused')
        publish('close',deadline)
        assert marker('exited')==core
        dead(core)
        finish()
    else:
        if case=='F':
            verify()
            checked=foreign(checked)
        verify()
        assert time.monotonic()<deadline
        log('SIGKILL_IPC',pid=core)
        signal.pidfd_send_signal(handles[core],signal.SIGKILL)
        if case=='C':
            dead(core,30)
            verify(False)
            residue(static(snap('before_eof')),static(checked))
            eof()
        else:
            assert marker('exited')==core
            deadline=time.monotonic()+30
            dead(core)
            verify(False)
            ended=snap('after_exit')
            residue(static(ended),static(checked))
            broken=probes('foreign_probes' if case=='F' else 'after_exit')
            assert broken.keys()==before.keys()
            log('before_recovery',baseline=before,observed=broken,equal=before==broken)
            prior=snap('residue_after_probes')
            same('residue_static',static(ended),static(prior))
            verify(False)
            absent('restored','refused')
            if case=='F':
                expected=prior
                with socket.socket(socket.AF_NETLINK,socket.SOCK_RAW,0) as rt, \
                     socket.socket(socket.AF_NETLINK,socket.SOCK_RAW,12) as nf:
                    rt.bind((0,0x40|0x80|0x400|(1<<18))) # IPv4 and IPv6 routes and rules
                    nf.bind((0,1<<6)) # NFNLGRP_NFTABLES
                    publish('restore',deadline)
                    finish()
                    same('foreign_unchanged',expected,snap('foreign_after'))
                    assert not select.select([rt,nf],[],[],0)[0], 'network mutation during refusal'
                    log('no_write_notifications')
            else:
                publish('restore',deadline)
                finish()
    if case!='A': absent('stop','stopped','close')
    if case=='A': absent('restore')
    if case!='F': same('restored',baseline,snap('after_eof' if case=='C' else 'after_restore'))
    after=probes('final')
    final=snap('after_probes')
    same('final_static',static(expected),static(final))
    log('summary',baseline_equal=static(baseline)==static(final),baseline_probes=before,
        final_probes=after,probes_equal=before==after,confirmed=confirmed)
    if case=='F':
        same('foreign_probe_results',broken,after)
    else:
        same('restored_probe_results',before,after)
except BaseException as exc:
    log('failure',error=repr(exc),adapter_rc=owner.poll() if owner else None)
    try: snap('on_failure')
    except Exception as diagnostic: log('snapshot_failed',error=repr(diagnostic))
    raise
finally:
    if owner and not owner.stdout.closed:
        if owner.poll() is not None:
            print(owner.communicate(timeout=3)[0],flush=True)
        else:
            owner.stdout.close()
    for fd in handles.values(): os.close(fd)

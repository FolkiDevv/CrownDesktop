import socket, sys, os, struct, time, secrets, json, hashlib, threading, select
from pathlib import Path
from datetime import datetime, timezone
A, B, L = '198.18.11.80','198.18.11.53','127.0.0.1'
DGRAM,STREAM = socket.SOCK_DGRAM,socket.SOCK_STREAM
phase=sys.argv[2]
def log(stage, **kw):
    print(json.dumps(dict(utc=datetime.now(timezone.utc).isoformat(timespec='milliseconds'),phase=phase,stage=stage,**kw)),flush=True)
def digest(b): return hashlib.sha256(b).hexdigest()
info=dict(line.split(':',1) for line in Path('/proc/self/status').read_text().splitlines() if ':' in line)
assert os.geteuid()==os.getuid()==int(sys.argv[1])>0 and not os.getgroups()
assert all(int(info[k],16)==0 for k in ('CapInh','CapPrm','CapEff','CapAmb','CapBnd'))
assert int(info['NoNewPrivs'])==1
log('unprivileged',uid=os.getuid(),caps=0,no_new_privs=True)
def exact(s,n):
    buf=b''
    while len(buf)<n:
        b=s.recv(n-len(buf))
        if not b: raise EOFError
        buf+=b
    return buf
def frame(b): return struct.pack('!H',len(b))+b
def tcpdns(s): return exact(s,struct.unpack('!H',exact(s,2))[0])
def answer(b,local):
    assert len(b)>=12 and b[4:6]==b'\0\1'
    end=b.index(b'\x00',12)+5
    q=b[12:end]
    assert q.lower().endswith(b'\x07tunlive\x04test\x00\x00\x01\x00\x01')
    log('dns_received',local=local,question=digest(q.lower()))
    return b[:2]+struct.pack('!HHHHH',0x8180,1,1,0,0)+q+b'\xc0\x0c'+struct.pack('!HHIH',1,1,10,4)+socket.inet_aton(A if local else '198.18.11.81')
def serve(entries,local,ready):
    for s,is_dns in entries.items():
        if s.type==STREAM: s.listen()
    ready()
    while True:
        reads,_,_=select.select(list(entries),[],[],135 if phase=='peer' else 45)
        if not reads: return
        for s in reads:
            dns=entries[s]
            def reply(b,src):
                assert src==(L if local else '198.19.0.1')
                if dns: return answer(b,local)
                assert b.startswith(b'tunlab-') and b.endswith(b'\n')
                log('echo_received',local=local,sha256=digest(b),tcp=s.type==STREAM)
                return (b'core ' if local else b'peer ')+b
            try:
                if s.type==STREAM:
                    c,peer=s.accept()
                    with c:
                        c.settimeout(1)
                        data=tcpdns(c) if dns else c.makefile('rb').readline(128)
                        res=reply(data,peer[0])
                        c.sendall(frame(res) if dns else res)
                else:
                    data,peer=s.recvfrom(4096)
                    s.sendto(reply(data,peer[0]),peer)
            except Exception as e:
                log('receiver_error',kind=type(e).__name__,reason=str(e))
if phase=='peer':
    ready,*fds=map(int,sys.argv[3:])
    entries={socket.socket(fileno=fd):i>=2 for i,fd in enumerate(fds)}
    assert len(entries)==4
    serve(entries,False,lambda: os.write(ready,b'R'))
    sys.exit(0)
active=phase=='active'
if active:
    entries={}
    for kind,port in [(DGRAM,15353),(DGRAM,18080),(STREAM,18080)]:
        s=socket.socket(socket.AF_INET,kind)
        s.bind((L,port))
        entries[s]=port==15353
    event=threading.Event()
    threading.Thread(target=serve,args=(entries,True,event.set),daemon=True).start()
    assert event.wait(2)
def counts():
    p=Path('/sys/class/net/throne-tun/statistics')
    return {f:int((p/f).read_text()) for f in ('rx_bytes','tx_bytes','rx_packets','tx_packets')} if p.exists() else {}
def probe(kind,dns):
    marker=secrets.token_hex(10).encode()
    q=bytes([len(marker)])+marker+b'\x07tunlive\x04test\x00'+struct.pack('!HH',1,1)
    tx=secrets.token_bytes(2)
    data=tx+struct.pack('!HHHHH',0x0100,1,0,0,0)+q if dns else b'tunlab-'+marker+b'\n'
    log('sent',target=B if dns else A,sha256=digest(q if dns else data),tcp=kind==STREAM)
    with socket.socket(socket.AF_INET,kind) as s:
        s.settimeout(1.35)
        s.connect((B,53) if dns else (A,18080))
        s.sendall(frame(data) if dns and kind==STREAM else data)
        if kind==STREAM:
            res=tcpdns(s) if dns else s.makefile('rb').readline(128)
        else: res=s.recv(4096)
        if dns:
            assert res[:2]==tx and res[2]&128 and res[3]&15==0 and res[4:8]==b'\0\1\0\1'
            assert res[12:12+len(q)].lower()==q
            pos=12+len(q)
            if res[pos:pos+2]==b'\xc0\x0c': pos+=2
            else:
                assert res[pos:pos+len(q)-4].lower()==q[:-4]
                pos+=len(q)-4
            rr,cl,ttl,n=struct.unpack_from('!HHIH',res,pos)
            assert (rr,cl,n)==(1,1,4)
            ip=socket.inet_ntoa(res[pos+10:pos+14])
            log('dns_answer',address=ip,source=s.getsockname()[0])
            return {A:'core','198.18.11.81':'peer'}[ip]
        assert res[5:]==data and res[:5] in (b'core ',b'peer ')
        log('echo_answer',sha256=digest(res[5:]),source=s.getsockname()[0])
        return res[:4].decode()
results={}
for name,kind,dns in [('dns_udp',DGRAM,True),('dns_tcp',STREAM,True),('udp',DGRAM,False),('tcp',STREAM,False)]:
    c=counts()
    try: result=probe(kind,dns)
    except Exception as e: result=type(e).__name__+' '+str(e)
    end=counts()
    delta={k:end[k]-v for k,v in c.items() if k in end}
    log('probe_result',probe=name,result=result,tun_delta=delta)
    results[name]=[result,delta]
print('RESULT '+json.dumps(results),flush=True)

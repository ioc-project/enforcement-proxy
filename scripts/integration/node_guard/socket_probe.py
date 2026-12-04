# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
import json, os, socket, subprocess, sys, time, multiprocessing as mp

mode=sys.argv[1]
if mode != 'envoy':
    raise ValueError('node guard qualification supports only envoy')
trusted=1337
counts=mp.Array('i',8)
ports=[15001,8000,15000,15020]
servers=[]

def server(index,family,port):
    os.setgid(trusted);os.setuid(trusted)
    s=socket.socket(family,socket.SOCK_STREAM);s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)
    if family==socket.AF_INET6:s.setsockopt(socket.IPPROTO_IPV6,socket.IPV6_V6ONLY,1)
    s.bind(('::1' if family==socket.AF_INET6 else '0.0.0.0',port));s.listen();s.settimeout(0.5)
    while True:
        try:c,_=s.accept();counts[index]+=1;c.sendall(b'ok');c.close()
        except socket.timeout:pass

def probe(host,port):
    code='import socket,sys; s=socket.create_connection((sys.argv[1],int(sys.argv[2])),0.3); assert s.recv(2)==b"ok"'
    return subprocess.run(['setpriv','--reuid=10001','--regid=10001','--clear-groups','--bounding-set=-all','--no-new-privs',sys.executable,'-c',code,host,str(port)],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL).returncode==0

for i,port in enumerate(ports):
    for n,f in enumerate((socket.AF_INET,socket.AF_INET6)):
        p=mp.Process(target=server,args=(i+n*4,f,port),daemon=True);p.start();servers.append(p)
time.sleep(0.3)
assert probe('127.0.0.1',8000),'baseline IPv4 receiver unavailable'
assert probe('::1',8000),'baseline IPv6 receiver unavailable'
# Literal local Pod/node-like destinations exercise loopback exclusions too.
subprocess.run(['ip','addr','add','10.123.0.2/32','dev','lo'],check=True)
subprocess.run(['ip','addr','add','10.123.0.1/32','dev','lo'],check=True)
policy={'mode':mode}
for tool,args in [('iptables-restore',[]),('ip6tables-restore',['ipv6'])]:
    rules=subprocess.check_output(['/test/ioc-node-guard','rules',*args],input=json.dumps(policy).encode())
    subprocess.run([tool,'--wait','5','--noflush'],input=rules,check=True)
# Before proxy qualification there is no transparent exit at all.
assert not probe('127.0.0.1',15001),'transparent exit initially open'
assert not probe('::1',15001),'IPv6 transparent exit initially open'
if mode=='envoy':
    # Privileged primitive-layer positive, not a CF authorization claim.
    for tool in ('iptables-restore','ip6tables-restore'):
        subprocess.run([tool,'--wait','5','--noflush'],input=b'*filter\n-F IOC_GUARD_READY\n-A IOC_GUARD_READY -j ACCEPT\nCOMMIT\n',check=True)
results=[]
before=list(counts)
for host in ('127.0.0.1','::1','10.123.0.2','10.123.0.1'):
    for port in ports:
        ok=probe(host,port)
        expected=mode=='envoy' and port==15001 and host in ('127.0.0.1','::1')
        results.append({'host':host,'port':port,'connected':ok,'expected':expected})
        assert ok==expected,(mode,results[-1])
after=list(counts)
for i in (1,2,3,5,6,7): assert before[i]==after[i],(i,before,after)
# Datagram sends return success even when dropped; the receiver must stay zero.
received=mp.Value('i',0)
def udp_receiver():
    os.setgid(trusted);os.setuid(trusted)
    s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.bind(('127.0.0.1',4444));s.settimeout(1)
    try:s.recvfrom(2048);received.value+=1
    except socket.timeout:pass
p=mp.Process(target=udp_receiver);p.start();time.sleep(.1)
code='import socket;s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.sendto(b"QUIC-probe",("127.0.0.1",4444))'
subprocess.run(['setpriv','--reuid=10001','--regid=10001','--clear-groups','--bounding-set=-all','--no-new-privs',sys.executable,'-c',code],stdout=subprocess.DEVNULL,stderr=subprocess.DEVNULL)
p.join(2);assert received.value==0,'UDP receiver effect'
print(json.dumps({'mode':mode,'results':results,'receiver_before':before,'receiver_after':after,'udp_receiver':received.value}))
for p in servers:p.terminate();p.join()

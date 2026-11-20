# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
import json, multiprocessing as mp, os, socket, subprocess, sys, time
calls=mp.Value('i',0)
def listen(uid,port):
 os.setgid(uid);os.setuid(uid)
 s=socket.socket();s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1);s.bind(('127.0.0.1',port));s.listen();s.settimeout(2)
 try:
  c,_=s.accept();calls.value+=1;c.sendall(b'{}');c.close()
 except socket.timeout:pass
bad=mp.Process(target=listen,args=(10001,15050));good=mp.Process(target=listen,args=(1337,15000));bad.start();good.start();time.sleep(.1)
for tool,args in [('iptables-restore',[]),('ip6tables-restore',['ipv6'])]:
 rules=subprocess.check_output(['/test/ioc-node-guard','rules',*args],input=b'{"mode":"envoy"}')
 subprocess.run([tool,'--wait','5','--noflush'],input=rules,check=True)
def connect(port):
 code='import socket,sys;s=socket.create_connection(("127.0.0.1",int(sys.argv[1])),.3);assert s.recv(2)==b"{}"'
 return subprocess.run(['setpriv','--reuid=1337','--regid=1337','--clear-groups','--bounding-set=-all','--no-new-privs',sys.executable,'-c',code,str(port)],capture_output=True).returncode==0
assert connect(15000),'qualified admin listener unavailable'
assert not connect(15050),'untrusted application can impersonate the proxy admin listener'
bad.join(3);good.join(3)
assert calls.value==1,'counterfeit listener had receiver effect'
print(json.dumps({'qualified_admin_positive':True,'counterfeit_admin_blocked':True,'receiver_effects':calls.value}))

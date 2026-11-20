# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
import base64, copy, http.server, json, os, pathlib, subprocess, threading, time, socketserver, socket

# Only this disposable container's proc mount is made writable for netns tuning.
subprocess.run(['mount','-o','remount,rw','/proc/sys'],check=True)
binary='/test/ioc-node-guard'
root=pathlib.Path('/tmp/cni-fixture');root.mkdir()
secure=lambda uid:{'runAsUser':uid,'runAsNonRoot':True,'allowPrivilegeEscalation':False,'capabilities':{'drop':['ALL']}}
pod={'apiVersion':'v1','kind':'Pod','metadata':{'name':'app','namespace':'team','uid':'pod-1','resourceVersion':'1','annotations':{'ioc.cisco.com/node-guard':'envoy','ioc.cisco.com/configuration-hash':'generation-1'}},'spec':{'nodeName':'fixture-node','containers':[{'name':'app','image':'app','securityContext':secure(10001)},{'name':'istio-proxy','image':'qualified-proxy','securityContext':secure(1337)},{'name':'ioc-node-guard','image':'qualified-guard','command':['/usr/local/bin/ioc-node-guard','serve'],'securityContext':{'runAsUser':0,'allowPrivilegeEscalation':False,'readOnlyRootFilesystem':True,'capabilities':{'drop':['ALL'],'add':['NET_ADMIN']}}}]}}
class API(http.server.BaseHTTPRequestHandler):
 def do_GET(self):
  self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(json.dumps(pod).encode())
 def do_PATCH(self):
  patch=json.loads(self.rfile.read(int(self.headers['Content-Length'])))
  pod['metadata']['annotations'].update(patch['metadata']['annotations']);self.do_GET()
 def log_message(self,*args):pass
api=http.server.ThreadingHTTPServer(('127.0.0.1',0),API);threading.Thread(target=api.serve_forever,daemon=True).start()
config={'apiVersion':'v1','kind':'Config','current-context':'test','clusters':[{'name':'test','cluster':{'server':f'http://127.0.0.1:{api.server_port}'}}],'contexts':[{'name':'test','context':{'cluster':'test','user':'test'}}],'users':[{'name':'test','user':{}}]}
(root/'kubeconfig').write_text(json.dumps(config));(root/'seed').write_text(base64.b64encode(bytes(32)).decode())
sandbox=subprocess.Popen(['unshare','--net','--','sleep','120'])
try:
 time.sleep(.2);assert sandbox.poll() is None,'isolated netns unavailable'
 netns=f'/proc/{sandbox.pid}/ns/net'
 enter=['nsenter',f'--net={netns}','--']
 subprocess.run(enter+['ip','link','set','lo','up'],check=True)
 subprocess.run(enter+['sh','-c','echo 519 > /proc/sys/net/ipv4/tcp_fastopen'],check=True)
 # A virtual node and Pod are separate network namespaces connected by veth.
 subprocess.run(['ip','link','add','guard-host','type','veth','peer','name','guard-pod'],check=True)
 subprocess.run(['ip','link','set','guard-pod','netns',str(sandbox.pid)],check=True)
 for command in (['ip','addr','add','198.18.0.1/30','dev','guard-host'],['ip','-6','addr','add','fd10:123::1/64','dev','guard-host','nodad'],['ip','link','set','guard-host','up']):subprocess.run(command,check=True)
 for command in (['ip','addr','add','198.18.0.2/30','dev','guard-pod'],['ip','-6','addr','add','fd10:123::2/64','dev','guard-pod','nodad'],['ip','link','set','guard-pod','up']):subprocess.run(enter+command,check=True)
 effects=[0]
 class Receiver(socketserver.BaseRequestHandler):
  def handle(self):effects[0]+=1;self.request.sendall(b'ok')
 class IPv6Server(socketserver.TCPServer):address_family=socket.AF_INET6
 node4=socketserver.TCPServer(('198.18.0.1',18080),Receiver)
 node6=IPv6Server(('fd10:123::1',18080),Receiver)
 for server in (node4,node6):threading.Thread(target=server.serve_forever,daemon=True).start()
 def connect(host,uid):
  code='import socket,sys;s=socket.create_connection((sys.argv[1],18080),0.4);assert s.recv(2)==b"ok"'
  return subprocess.run(enter+['setpriv',f'--reuid={uid}',f'--regid={uid}','--clear-groups','--bounding-set=-all','--no-new-privs','python','-c',code,host],capture_output=True).returncode==0
 for host in ('198.18.0.1','fd10:123::1'):assert connect(host,10001),'baseline node receiver unavailable'
 cni={'cniVersion':'1.0.0','name':'isolated','type':'ioc-node-guard','guardImage':'qualified-guard','prevResult':{'cniVersion':'1.0.0','interfaces':[]},'namespaces':['team'],'kubeconfig':str(root/'kubeconfig'),'privateKey':str(root/'seed'),'dnsIPs':['198.18.0.1','fd10:123::1'],'transportImages':['qualified-proxy'],'installerImages':[]}
 env=dict(os.environ,CNI_COMMAND='ADD',CNI_ARGS='K8S_POD_NAMESPACE=team;K8S_POD_NAME=app;K8S_POD_UID=pod-1',CNI_NETNS=netns)
 first=subprocess.run([binary],input=json.dumps(cni).encode(),env=env,capture_output=True)
 if first.returncode:
  print(subprocess.check_output(enter+['iptables-save','-t','filter']).decode(),flush=True)
  print(subprocess.check_output(enter+['ip6tables-save','-t','filter']).decode(),flush=True)
  print(subprocess.check_output([binary,'rules'],input=b'{"mode":"envoy"}').decode(),flush=True)
 assert first.returncode==0,(first.stdout,first.stderr)
 before=effects[0]
 for host in ('198.18.0.1','fd10:123::1'):assert not connect(host,10001),'application reached local node'
 assert effects[0]==before,'node receiver effect from denied application'
 subprocess.run(enter+['ip','-6','neigh','flush','all'],check=True,stdout=subprocess.DEVNULL)
 for host in ('198.18.0.1','fd10:123::1'):assert connect(host,1337),'qualified proxy transport unavailable'
 assert subprocess.check_output(enter+['cat','/proc/sys/net/ipv4/tcp_fastopen']).strip()==b'0','server Fast Open survived ADD'
 token=pod['metadata']['annotations']['ioc.cisco.com/node-guard-receipt']
 # ADD retry must not create duplicate hooks; CHECK reads the actual installed rules.
 for command in ('ADD','CHECK'):
  done=subprocess.run([binary],input=json.dumps(cni).encode(),env=dict(env,CNI_COMMAND=command),capture_output=True)
  assert done.returncode==0,(command,done.stdout,done.stderr)
 directory=pathlib.Path('/run/ioc-node-guard');directory.mkdir(parents=True,exist_ok=True)
 public=base64.b64encode(bytes.fromhex('3b6a27bcceb6a42d62a3a8d02a6f0d73653215771de243a63ac048a18b59da29')).decode()
 waitenv=dict(os.environ,IOC_NODE_GUARD_PUBLIC_KEY=public,IOC_NODE_GUARD_MODE='envoy',POD_UID='pod-1',POD_NAMESPACE='team',POD_NODE='fixture-node',POD_GENERATION='generation-1')
 waitcmd=enter+['setpriv','--reuid=65534','--regid=65534','--clear-groups','--bounding-set=-all','--no-new-privs',binary,'wait']
 def blocked(value,extra=None):
  (directory/'receipt').write_text(value)
  proc=subprocess.Popen(waitcmd,env=dict(waitenv,**(extra or {})))
  time.sleep(.25);assert proc.poll() is None,'application barrier released without valid proof';proc.kill();proc.wait()
 blocked('');blocked(token+'x');blocked(token,{'POD_UID':'pod-2'});blocked(token,{'POD_GENERATION':'generation-2'})
 (directory/'receipt').write_text(token)
 allowed=subprocess.run(waitcmd,env=waitenv,timeout=3,capture_output=True)
 assert allowed.returncode==0,(allowed.stdout,allowed.stderr)
 # The helper opens only a private proxy session, then closes on disconnect.
 helper=subprocess.Popen(enter+['setpriv','--bounding-set=-all,+net_admin','--no-new-privs',binary,'serve'],env=dict(waitenv,XTABLES_LOCKFILE='/etc/sidecar/guard-control/xtables.lock'))
 control=pathlib.Path('/etc/sidecar/guard-control/control.sock')
 deadline=time.monotonic()+3
 while not control.exists():
  assert helper.poll() is None,'kernel helper exited'
  assert time.monotonic()<deadline,'kernel helper socket missing'
  time.sleep(.02)
 (root/'proxy_receiver.py').write_text('import socket,threading\ndef serve(family,host):\n s=socket.socket(family);s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1)\n if family==socket.AF_INET6:s.setsockopt(socket.IPPROTO_IPV6,socket.IPV6_V6ONLY,1)\n s.bind((host,15001));s.listen()\n while True:\n  c,_=s.accept();c.sendall(b"ok");c.close()\nthreading.Thread(target=serve,args=(socket.AF_INET6,"::1"),daemon=True).start()\nserve(socket.AF_INET,"127.0.0.1")\n')
 proxy=subprocess.Popen(enter+['setpriv','--reuid=1337','--regid=1337','--clear-groups','--bounding-set=-all','--no-new-privs','python',str(root/'proxy_receiver.py')])
 time.sleep(.1)
 def app_proxy(uid=10001):
  code='import socket;s=socket.create_connection(("127.0.0.1",15001),.25);assert s.recv(2)==b"ok"'
  return subprocess.run(enter+['setpriv',f'--reuid={uid}',f'--regid={uid}','--clear-groups','--bounding-set=-all','--no-new-privs','python','-c',code],capture_output=True).returncode==0
 assert not app_proxy(),'proxy exit open before qualification'
 control_client=socket.socket(socket.AF_UNIX);control_client.connect(str(control));stream=control_client.makefile('rwb',buffering=0)
 def signal_guard(action):
  stream.write((json.dumps({'action':action,'generation':'generation-1'})+'\n').encode());assert json.loads(stream.readline())['ok']
 signal_guard('block');assert not app_proxy(),'proxy exit open before supervisor release'
 # Model Istio's OUTPUT REDIRECT from an actual veth-routed destination.
 nat_rules=[]
 for tool,host in [('iptables','198.18.0.1'),('ip6tables','fd10:123::1')]:
  rule=['-p','tcp','-d',host,'--dport','18080','-m','owner','--uid-owner','10001','-j','REDIRECT','--to-ports','15001']
  subprocess.run(enter+[tool,'-t','nat','-A','OUTPUT',*rule],check=True)
  nat_rules.append((tool,rule,host))
  assert not connect(host,10001),'OUTPUT-NAT escaped the closed gate'
 signal_guard('open');assert app_proxy(),'qualified proxy exit unavailable'
 node_before=effects[0]
 for tool,rule,host in nat_rules:
  assert connect(host,10001),'qualified OUTPUT-NAT did not reach local proxy'
  subprocess.run(enter+[tool,'-t','nat','-D','OUTPUT',*rule],check=True)
 assert effects[0]==node_before,'redirected application reached node receiver directly'

 assert subprocess.run(enter+[binary,'status'],capture_output=True).returncode==0,'actual kernel readiness rejected'
 stream.close();control_client.close()
 time.sleep(.1);assert not app_proxy(),'proxy exit survives supervisor disconnect'
 assert subprocess.run(enter+[binary,'status'],capture_output=True).returncode!=0,'closed kernel reported ready'
 proxy.terminate();proxy.wait();helper.terminate();helper.wait()
 # Cold-start regression: a listening router-only proxy must never open TCP.
 profile=pathlib.Path('/etc/sidecar/profile');profile.mkdir(parents=True,exist_ok=True)
 (profile/'sidecar-spec.yaml').write_text('mediation:\n  outbound:\n    unmatched_action: deny\n    routes: []\n  inbound:\n    routes: []\n')
 (profile/'activation-kubernetes.json').write_text(json.dumps({'namespace':'team','binding':'binding','binding_uid':'binding-uid','epoch':'test','generation':'generation-1','pod_uid_path':'/uid','token_path':'/token'}))
 identity=pathlib.Path('/etc/sidecar/pod');identity.mkdir(parents=True,exist_ok=True);(identity/'hash').write_text('generation-1');(identity/'namespace').write_text('team')
 stub=pathlib.Path('/usr/local/bin/pilot-agent')
 stub.write_text("#!/usr/local/bin/python\nimport http.server,socketserver,threading,sys\nif sys.argv[1:2]==['istio-iptables']:\n print('validation-dispatched');sys.exit(0)\nclass A(http.server.BaseHTTPRequestHandler):\n def do_GET(self):self.send_response(200);self.end_headers();self.wfile.write(b'{}')\n def log_message(self,*args):pass\nclass P(socketserver.BaseRequestHandler):\n def handle(self):self.request.sendall(b'ok')\nadmin=http.server.HTTPServer(('127.0.0.1',15000),A)\nthreading.Thread(target=admin.serve_forever,daemon=True).start()\nsocketserver.TCPServer.allow_reuse_address=True\nsocketserver.TCPServer(('127.0.0.1',15001),P).serve_forever()\n");stub.chmod(0o755)
 validation=subprocess.run(['/test/ioc-proxy-entrypoint','istio-iptables','--run-validation','--skip-rule-apply'],capture_output=True)
 assert validation.returncode==0 and b'validation-dispatched' in validation.stdout,'validation init requires runtime volumes'
 tools=pathlib.Path('/etc/sidecar/guard-tools');tools.mkdir(parents=True,exist_ok=True)
 import shutil
 shutil.copyfile(binary,tools/'ioc-node-guard');(tools/'ioc-node-guard').chmod(0o755)
 helper=subprocess.Popen(enter+['setpriv','--bounding-set=-all,+net_admin','--no-new-privs',binary,'serve'],env=dict(waitenv,XTABLES_LOCKFILE='/etc/sidecar/guard-control/xtables.lock'))
 time.sleep(.15)
 supervisor=subprocess.Popen(enter+['setpriv','--reuid=1337','--regid=1337','--clear-groups','--bounding-set=-all','--no-new-privs','/test/ioc-proxy-entrypoint','proxy','sidecar'],env=dict(os.environ,IOC_NODE_GUARD_BINDING='binding'))
 time.sleep(1)
 assert supervisor.poll() is None,'cold proxy supervisor exited unexpectedly'
 assert app_proxy(1337),'cold-start test proxy was not listening'
 assert not app_proxy(),'unqualified listening proxy received application traffic'
 assert not pathlib.Path('/etc/sidecar/guard-control/ready').exists(),'router-only proxy opened kernel gate'
 supervisor.terminate();supervisor.wait(timeout=3);helper.terminate();helper.wait()

 # A receipt from the same Pod but another network namespace cannot release.
 proc=subprocess.Popen(['setpriv','--reuid=65534','--regid=65534','--clear-groups','--bounding-set=-all','--no-new-privs',binary,'wait'],env=waitenv)
 time.sleep(.25);assert proc.poll() is None,'netns receipt replay accepted';proc.kill();proc.wait()
 subprocess.run(enter+['sh','-c','echo 519 > /proc/sys/net/ipv4/tcp_fastopen'],check=True)
 changed=subprocess.run([binary],input=json.dumps(cni).encode(),env=dict(env,CNI_COMMAND='CHECK'),capture_output=True)
 assert changed.returncode!=0,'Fast Open drift accepted'
 subprocess.run(enter+['sh','-c','echo 0 > /proc/sys/net/ipv4/tcp_fastopen'],check=True)
 subprocess.run(enter+['iptables','-I','OUTPUT','1','-j','ACCEPT'],check=True)
 changed=subprocess.run([binary],input=json.dumps(cni).encode(),env=dict(env,CNI_COMMAND='CHECK'),capture_output=True)
 assert changed.returncode!=0,'firewall drift accepted'
 print(json.dumps({'validation_entrypoint_without_runtime_mounts':True,'router_only_proxy_never_released':True,'proxy_exit_closed_before_qualification_and_after_disconnect':True,'actual_veth_node_ipv4_ipv6_denied':True,'proxy_transport_positive':True,'cni_add':True,'idempotent_add':True,'kernel_check':True,'veth_output_nat_ipv4_ipv6_gated':True,'tcp_fastopen_disabled_and_drift_rejected':True,'unsigned_tampered_uid_generation_and_netns_blocked':True,'signed_startup_released':True,'changed_hook_rejected':True}))
finally:
 sandbox.terminate();sandbox.wait();api.shutdown()
 subprocess.run(['ip','link','del','guard-host'],stderr=subprocess.DEVNULL)

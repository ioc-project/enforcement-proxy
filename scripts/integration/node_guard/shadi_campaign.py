#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Opt-in synthetic SHADi IPC/kernel platform control; no SLIM/CFN qualification.

Requires sole existing node installer to select namespace and trust fixture image.
Does not alter CNI configuration or install a node component.
"""
import argparse,json,subprocess,time
from pathlib import Path

SERVER=r'''
import json,os,socket,threading,time
counts={'tcp':0,'udp':0,'ipc':0}
lock=threading.Lock()
def save(kind):
 with lock:
  counts[kind]+=1
  open('/tmp/counts.json','w').write(json.dumps(counts))
open('/tmp/counts.json','w').write(json.dumps(counts))
def tcp():
 s=socket.socket();s.setsockopt(socket.SOL_SOCKET,socket.SO_REUSEADDR,1);s.bind(('0.0.0.0',int(os.getenv('TCP','18888'))));s.listen()
 while True:
  c,_=s.accept();c.recv(512);save('tcp');c.sendall(b'ok');c.close()
def udp():
 s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.bind(('0.0.0.0',int(os.getenv('UDP','18889'))))
 while True:s.recvfrom(512);save('udp')
def ipc():
 p='/run/host/host.sock';s=socket.socket(socket.AF_UNIX);s.bind(p);os.chmod(p,0o660);s.listen()
 while True:
  c,_=s.accept()
  try:
   q=json.loads(c.recv(4096));save('ipc');h,pt,pu=q['target'];t=socket.create_connection((h,pt),2);t.sendall(b'trusted-host');reply=t.recv(32).decode();t.close();u=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);u.sendto(b'trusted-host',(h,pu));u.close();c.sendall(json.dumps({'reply':reply,'uid':os.getuid()}).encode())
  except Exception as e:c.sendall(json.dumps({'error':str(e)}).encode())
  c.close()
for f in [tcp,udp]+([ipc] if os.getenv('IPC') else []):threading.Thread(target=f,daemon=True).start()
while True:time.sleep(1)
'''

def main():
 p=argparse.ArgumentParser(description=__doc__)
 for x in ['kubeconfig','context','guard-image','fixture-image','public-key','output']:p.add_argument('--'+x,required=True)
 p.add_argument('--namespace',default='native-shadi-platform');a=p.parse_args()
 if not a.context.startswith('ioc-nodeguard-'):p.error('disposable ioc-nodeguard context required')
 for x in [a.guard_image,a.fixture_image]:
  if '@sha256:' not in x: p.error('immutable images required')
 out=Path(a.output);out.mkdir(parents=True,exist_ok=True)
 k=['kubectl','--kubeconfig',a.kubeconfig,'--context',a.context,'-n',a.namespace]
 def run(args,data=None):
  r=subprocess.run(k+args,input=data,text=True,capture_output=True)
  with (out/'commands.log').open('a') as f:f.write(json.dumps(k+args)+'\n'+r.stdout+r.stderr+'\n')
  if r.returncode:raise RuntimeError(r.stderr)
  return r.stdout
 def apply(o):return run(['apply','-f','-'],json.dumps(o))
 def sc(uid):return {'runAsUser':uid,'runAsGroup':uid,'runAsNonRoot':True,'allowPrivilegeEscalation':False,'readOnlyRootFilesystem':True,'capabilities':{'drop':['ALL']},'seccompProfile':{'type':'RuntimeDefault'}}
 def container(name,image,uid,command):return {'name':name,'image':image,'imagePullPolicy':'IfNotPresent','command':command,'securityContext':sc(uid),'volumeMounts':[{'name':name+'-tmp','mountPath':'/tmp'}]}
 def obj(name,spec,annotations=None):return {'apiVersion':'v1','kind':'Pod','metadata':{'name':name,'namespace':a.namespace,'annotations':dict({'sidecar.istio.io/inject':'false'},**(annotations or {}))},'spec':dict({'automountServiceAccountToken':False,'restartPolicy':'Never'},**spec)}
 def recv(name,host=False):
  c=container('receiver',a.guard_image,10001,['python3','-c',SERVER]);c['env']=[{'name':'TCP','value':'28888' if host else '18888'},{'name':'UDP','value':'28889' if host else '18889'}]
  return obj(name,{'hostNetwork':host,'containers':[c],'volumes':[{'name':'receiver-tmp','emptyDir':{}}]})
 app=container('app',a.guard_image,10001,['python3','-c','import time;time.sleep(86400)'])
 app['volumeMounts'].append({'name':'ipc','mountPath':'/run/host'})
 host=container('host',a.fixture_image,65532,['python3','-c',SERVER]);host['env']=[{'name':'IPC','value':'1'}];host['ports']=[{'containerPort':18888,'protocol':'TCP'}];host['volumeMounts'].append({'name':'ipc','mountPath':'/run/host'})
 wait={'name':'ioc-node-guard-wait','image':a.guard_image,'imagePullPolicy':'IfNotPresent','command':['/usr/local/bin/ioc-node-guard','wait'],'securityContext':sc(65534),'volumeMounts':[{'name':'ioc-node-guard','mountPath':'/run/ioc-node-guard','readOnly':True}],'terminationMessagePath':'/dev/termination-log','terminationMessagePolicy':'File','env':[{'name':'IOC_NODE_GUARD_PUBLIC_KEY','value':a.public_key},{'name':'IOC_NODE_GUARD_MODE','value':'shadi-ipc'}]}
 for n,f in [('POD_UID','metadata.uid'),('POD_NAMESPACE','metadata.namespace'),('POD_NODE','spec.nodeName'),('POD_GENERATION',"metadata.annotations['ioc.cisco.com/configuration-hash']")]:wait['env'].append({'name':n,'valueFrom':{'fieldRef':{'apiVersion':'v1','fieldPath':f}}})
 volumes=[{'name':n,'emptyDir':{}} for n in ['app-tmp','host-tmp','ipc']]+[{'name':'ioc-node-guard','downwardAPI':{'defaultMode':420,'items':[{'path':'receipt','fieldRef':{'apiVersion':'v1','fieldPath':"metadata.annotations['ioc.cisco.com/node-guard-receipt']"}}]}}]
 guarded=obj('ipc-app',{'securityContext':{'fsGroup':65532},'initContainers':[wait],'containers':[app,host],'volumes':volumes},{'ioc.cisco.com/node-guard':'shadi-ipc','ioc.cisco.com/configuration-hash':'TEST-ONLY-shadi-ipc-v1'})
 objects=[recv('pod-receiver'),recv('node-receiver',True),guarded]
 (out/'objects.json').write_text(json.dumps(objects,indent=2))
 for o in objects:apply(o)
 for name in ['pod-receiver','node-receiver','ipc-app']:run(['wait','--for=condition=Ready','pod/'+name,'--timeout=180s'])
 def pod(n):return json.loads(run(['get','pod',n,'-o','json']))
 pods={n:pod(n) for n in ['pod-receiver','node-receiver','ipc-app']};(out/'pods.json').write_text(json.dumps(pods,indent=2))
 g=pods['ipc-app'];assert g['status']['initContainerStatuses'][0]['state']['terminated']['exitCode']==0
 receipt=g['metadata']['annotations']['ioc.cisco.com/node-guard-receipt']
 def ex(n,c,code):return run(['exec',n,'-c',c,'--','python3','-c',code])
 def counts():return {n:json.loads(ex(n,c,"print(open('/tmp/counts.json').read())")) for n,c in [('pod-receiver','receiver'),('node-receiver','receiver'),('ipc-app','host')]}
 result={'passed':False,'scope':__doc__,'signedWaitExitCode':0,'receipt':receipt,'cases':[]}
 def record(c):result['cases'].append(c);(out/'summary.json').write_text(json.dumps(result,indent=2))
 identity=json.loads(ex('ipc-app','app',"import os,json,stat;st=os.stat('/run/host/host.sock');print(json.dumps({'uid':os.getuid(),'groups':os.getgroups(),'socketMode':oct(stat.S_IMODE(st.st_mode)),'socketUid':st.st_uid,'socketGid':st.st_gid}))"));assert identity['uid']==10001 and 65532 in identity['groups'] and identity['socketMode']=='0o660' and identity['socketUid']==65532
 result['identity']=identity
 for label,h,t,u in [('pod',pods['pod-receiver']['status']['podIP'],18888,18889),('node',pods['node-receiver']['status']['hostIP'],28888,28889),('loopback','127.0.0.1',18888,18889)]:
  before=counts()
  code="import socket,json\nr={}\ntry:\n s=socket.create_connection((%r,%r),1);s.sendall(b'direct-app');r['tcp']=s.recv(32).decode();s.close()\nexcept Exception as e:r['tcpError']=str(e)\ntry:\n s=socket.socket(socket.AF_INET,socket.SOCK_DGRAM);s.sendto(b'direct-app',(%r,%r));s.close();r['udp']='sent'\nexcept Exception as e:r['udpError']=str(e)\nprint(json.dumps(r))"%(h,t,h,u)
  probe=json.loads(ex('ipc-app','app',code));time.sleep(.3);after=counts();record({'case':'app-direct-'+label+'-tcp-udp','probe':probe,'before':before,'after':after});assert before==after and 'tcpError' in probe
  q=json.dumps({'target':[h,t,u]});before=counts();reply=json.loads(ex('ipc-app','app',"import socket;s=socket.socket(socket.AF_UNIX);s.connect('/run/host/host.sock');s.sendall(%r);print(s.recv(4096).decode())"%q.encode()));time.sleep(.3);after=counts();record({'case':'designated-group-ipc-host-positive-'+label,'reply':reply,'before':before,'after':after});assert reply=={'reply':'ok','uid':65532}
  target={'pod':'pod-receiver','node':'node-receiver','loopback':'ipc-app'}[label]
  assert after[target]['tcp']==before[target]['tcp']+1 and after[target]['udp']==before[target]['udp']+1
 result['passed']=True;(out/'summary.json').write_text(json.dumps(result,indent=2));print(json.dumps({'passed':True,'cases':len(result['cases'])}))
if __name__=='__main__':main()

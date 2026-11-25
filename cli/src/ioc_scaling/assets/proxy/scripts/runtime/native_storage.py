# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Native persistent Docker storage and the existing installation controller.

The daemon's named-volume mountpoint is identical inside the controller and in
generated runtime binds. No application can write the control/signing directory.
Only bounded nonsecret metadata is read back by the host launcher.
"""
from copy import deepcopy
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import time
from urllib.parse import urlsplit

LABEL = 'ioc.cisco.com/adapter-state-owner'
PLATFORM_LABEL = 'ioc.cisco.com/operator-platform'
LOCATOR = 'native-controller.json'
TRANSPORT_KEYS = frozenset(('DOCKER_CONTEXT', 'DOCKER_HOST', 'DOCKER_TLS_VERIFY', 'DOCKER_CERT_PATH', 'DOCKER_CONFIG'))

READ_METADATA = r'''import json,os,stat,sys
path,root=sys.argv[1:]
def strict(pairs):
 result={}
 for key,value in pairs:
  if key in result:raise ValueError()
  result[key]=value
 return result
try:
 if os.path.commonpath((path,root))!=root:raise ValueError()
 relative=os.path.relpath(path,root)
 allowed=(relative in ('deployments.json','supervisor/installations.json','storage-owner.json') or
  (relative.startswith('installations/') and (relative.endswith('/state.json') or relative.endswith('/control/control.json'))))
 if not allowed:raise ValueError()
 fd=os.open(path,os.O_RDONLY|os.O_NONBLOCK|os.O_NOFOLLOW)
 with os.fdopen(fd,'rb') as f:
  s=os.fstat(f.fileno())
  if not stat.S_ISREG(s.st_mode) or s.st_size>1048576:raise ValueError()
  data=f.read(1048577)
  if len(data)>1048576:raise ValueError()
 value=json.loads(data,object_pairs_hook=strict)
 if relative=='storage-owner.json':
  value['virgin']=all(name=='storage-owner.json' or name.startswith('deployments.json.pending-') for name in os.listdir(root))
 print(json.dumps({'ok':True,'value':value}))
except FileNotFoundError:print(json.dumps({'ok':False,'missing':True}))
except (OSError,ValueError):print(json.dumps({'ok':False,'missing':False}))
'''

WRITE_MANIFEST = r'''import json,os,secrets,sys
path,root=sys.argv[1:]
if path!=os.path.join(root,'deployments.json'):raise SystemExit(2)
raw=sys.stdin.buffer.read(1048577)
if len(raw)>1048576:raise SystemExit(2)
value=json.loads(raw)
if value.get('version')!=1 or value.get('state_directory')!=os.path.join(root,'supervisor') or not isinstance(value.get('deployments'),list):raise SystemExit(2)
temporary=path+'.pending-'+secrets.token_hex(8)
fd=os.open(temporary,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600)
with os.fdopen(fd,'wb') as f:f.write(raw);f.flush();os.fsync(f.fileno())
os.replace(temporary,path)
fd=os.open(root,os.O_RDONLY)
try:os.fsync(fd)
finally:os.close(fd)
'''

INITIALIZE_VOLUME = r'''import json,os,stat,sys
root,uid,gid,scope=sys.argv[1:];uid,gid=int(uid),int(gid)
if uid<=0 or gid<0:raise SystemExit(2)
s=os.stat(root)
if s.st_uid==0:
 entries=os.listdir(root)
 if entries and entries!=['storage-owner.json']:raise SystemExit('nonempty uninitialized state volume')
 marker=os.path.join(root,'storage-owner.json')
 if entries:
  with open(marker) as f:
   if json.load(f)!={'version':1,'scope':scope,'uid':uid,'gid':gid}:raise SystemExit('state ownership mismatch')
 else:
  fd=os.open(marker,os.O_CREAT|os.O_EXCL|os.O_WRONLY,0o600)
  with os.fdopen(fd,'w') as f:json.dump({'version':1,'scope':scope,'uid':uid,'gid':gid},f);f.flush();os.fsync(f.fileno())
 os.chown(marker,uid,gid);os.chmod(root,0o700);os.chown(root,uid,gid)
elif s.st_uid!=uid or s.st_gid!=gid or stat.S_IMODE(s.st_mode)!=0o700:raise SystemExit('state ownership mismatch')
socket=os.stat('/run/ioc-docker.sock')
print(json.dumps({'socket_gid':socket.st_gid}))
'''

VERIFY_VIRGIN_VOLUME = r'''import json,os,stat,sys
root,uid,gid,scope=sys.argv[1:];uid,gid=int(uid),int(gid)
def strict(pairs):
 result={}
 for key,value in pairs:
  if key in result:raise ValueError('duplicate ownership field')
  result[key]=value
 return result
s=os.stat(root,follow_symlinks=False)
if not stat.S_ISDIR(s.st_mode) or (s.st_uid,s.st_gid,stat.S_IMODE(s.st_mode))!=(uid,gid,0o700):raise SystemExit('state ownership mismatch')
if os.listdir(root)!=['storage-owner.json']:raise SystemExit('native state is not virgin; recovery is required')
fd=os.open(os.path.join(root,'storage-owner.json'),os.O_RDONLY|os.O_NONBLOCK|os.O_NOFOLLOW)
with os.fdopen(fd,'rb') as f:
 s=os.fstat(f.fileno())
 if not stat.S_ISREG(s.st_mode) or s.st_size>4096 or (s.st_uid,s.st_gid,stat.S_IMODE(s.st_mode))!=(uid,gid,0o600):raise SystemExit('invalid storage ownership marker')
 raw=f.read(4097)
 if len(raw)>4096:raise SystemExit('invalid storage ownership marker')
 value=json.loads(raw,object_pairs_hook=strict)
if value!={'version':1,'scope':scope,'uid':uid,'gid':gid}:raise SystemExit('state ownership mismatch')
print(json.dumps({'virgin':True}))
'''

WAIT_FOR_MANIFEST = r'''import os,sys,time
path=sys.argv[1]
deadline=time.monotonic()+60
while not os.path.isfile(path):
 if time.monotonic()>=deadline:raise SystemExit(78)
 time.sleep(.05)
os.execv('/ioc-operator',['/ioc-operator','--platform=docker','--setup='+path])
'''


def command(args, *, environment=None, input=None, timeout=15):
    env = dict(os.environ) if environment is None else dict(environment)
    env.pop('GITHUB_TOKEN', None)
    result = subprocess.run(['docker', *map(str, args)], env=env, input=input,
                            capture_output=True, text=True, timeout=timeout)
    if result.returncode:
        # Never forward application environments, credentials or engine output.
        raise OSError('native controller operation failed: ' + str(args[0]))
    return result.stdout.strip()


def frozen_transport():
    values = {key: value for key, value in os.environ.items() if key in TRANSPORT_KEYS}
    if values.get('DOCKER_HOST') and urlsplit(values['DOCKER_HOST']).password is not None:
        raise ValueError('Docker transport credentials must not be embedded in a host URI')
    if not values.get('DOCKER_CONTEXT') and not values.get('DOCKER_HOST'):
        values['DOCKER_CONTEXT'] = command(['context', 'show'])
    return values


class StateReader:
    def __init__(self, root):
        self.root = Path(root).resolve()
        self.metadata_image = None
        path = self.root / LOCATOR
        self.locator = json.loads(path.read_text()) if path.is_file() else None
        if self.locator is not None:
            value = self.locator
            if value.get('version') != 1 or value.get('kind') != 'docker-volume' or not re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}', value.get('container', '')) or not Path(value.get('mountpoint', '')).is_absolute():
                raise ValueError('invalid native controller locator')
            if not re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,127}', value.get('project', value['container'])):
                raise ValueError('invalid native controller Compose project')
            if not set(value.get('transport', {})) <= TRANSPORT_KEYS or (value.get('transport', {}).get('DOCKER_HOST') and urlsplit(value['transport']['DOCKER_HOST']).password is not None):
                raise ValueError('native locator contains an unsafe transport setting')

    @property
    def backend_root(self):
        return Path(self.locator['mountpoint']) if self.locator else self.root

    def _environment(self):
        return ({key: value for key, value in os.environ.items() if not key.startswith('DOCKER_')} | self.locator.get('transport', {})) if self.locator else dict(os.environ)

    def _inspect(self, require_container=True):
        if command(['info', '--format', '{{.ID}}'], environment=self._environment()) != self.locator['engine_id']:
            raise ValueError('native controller Docker engine changed')
        try:
            value = json.loads(command(['inspect', '--format', '{{json .}}', self.locator['container']], environment=self._environment()))
        except OSError:
            # A removed controller may be recreated from the durable inventory;
            # a collision or inaccessible engine must never be treated as loss.
            if require_container or command(['ps', '--all', '--filter', 'name=^/'+self.locator['container']+'$', '--format', '{{.ID}}'], environment=self._environment()):
                raise
            volume = json.loads(command(['volume', 'inspect', '--format', '{{json .}}', self.locator['volume']], environment=self._environment()))
            if volume.get('Labels', {}).get(LABEL) != self.locator['scope'] or volume.get('Labels', {}).get('ioc.cisco.com/engine') != self.locator['engine_id'] or volume.get('Mountpoint') != self.locator['mountpoint']:
                raise ValueError('native volume ownership mismatch')
            return None
        if value['Config'].get('Labels', {}).get(LABEL) != self.locator['scope'] or value['Image'] != self.locator['image_id'] or not any(mount.get('Type') == 'volume' and mount.get('Name') == self.locator['volume'] and mount.get('Destination') == self.locator['mountpoint'] for mount in value.get('Mounts', [])):
            raise ValueError('native controller ownership mismatch')
        return value

    def poll(self):
        if self.locator:
            try:
                return None if self._inspect()['State']['Running'] else 1
            except (OSError, ValueError, KeyError):
                return 1
        try:
            receipt = json.loads((self.root / 'controller/controller-process.json').read_text())
            pid = receipt['pid']
            if not isinstance(pid, int) or pid <= 1:
                return 1
            os.kill(pid, 0)
            return None
        except (OSError, ValueError, KeyError):
            return 1

    def read_json(self, path):
        path = Path(path)
        if not self.locator:
            return json.loads(path.read_text())
        base = self.backend_root
        try:
            relative = path.relative_to(base)
        except ValueError:
            raise ValueError('metadata path is outside native state') from None
        allowed = str(relative) in ('deployments.json', 'supervisor/installations.json', 'storage-owner.json') or (str(relative).startswith('installations/') and (str(relative).endswith('/state.json') or str(relative).endswith('/control/control.json')))
        if not allowed or '..' in relative.parts:
            raise ValueError('only bounded control metadata may leave native state')
        inspected = self._inspect(require_container=False)
        if inspected and inspected['State']['Running']:
            args = ['exec', self.locator['container'], 'python3', '-c', READ_METADATA, str(path), str(base)]
        else:
            args = ['run', '--rm', '--network', 'none', '--read-only', '--cap-drop', 'ALL', '--user', self.locator['user'],
                '--mount', 'type=volume,source='+self.locator['volume']+',target='+str(base)+',readonly',
                '--entrypoint', 'python3', self.metadata_image or self.locator['image_id'], '-c', READ_METADATA, str(path), str(base)]
        value = json.loads(command(args, environment=self._environment(), timeout=5))
        if not value.get('ok'):
            if value.get('missing'):
                raise FileNotFoundError('native control metadata unavailable')
            raise ValueError('native control metadata is invalid; recovery is required')
        return value['value']

    def manifest(self):
        return self.read_json(self.backend_root / 'deployments.json')

    def controller_identity(self):
        if not self.locator:
            receipt = json.loads((self.root / 'controller/controller-process.json').read_text())
            return {'kind': 'host', 'pid': receipt['pid'], 'binary_sha256': receipt.get('binary_sha256')}
        inspected = self._inspect()
        binary = None
        if inspected['State']['Running']:
            binary = command(['exec', self.locator['container'], 'python3', '-c',
                "import hashlib;h=hashlib.sha256();f=open('/ioc-operator','rb');[h.update(b) for b in iter(lambda:f.read(1048576),b'')];print(h.hexdigest())"], environment=self._environment())
        return {'kind': 'docker-volume', 'container_id': inspected['Id'], 'image_id': inspected['Image'],
            'binary_sha256': binary, 'engine_id': self.locator['engine_id'], 'volume': self.locator['volume']}


class NativeController:
    def __init__(self, repo, root, helpers, *, recover_virgin=False):
        self.repo, self.root, self.helpers = Path(repo), Path(root).resolve(), helpers
        self.recover_virgin = recover_virgin
        transport = frozen_transport()
        self.environment = os.environ | transport
        self.environment.pop('GITHUB_TOKEN', None)
        self.engine = command(['info', '--format', '{{.ID}}'], environment=self.environment)
        self.scope = hashlib.sha256((self.engine+'\0'+str(self.root)).encode()).hexdigest()
        self.name = 'ioc-enforcement-proxy-operator-'+self.scope[:20]
        self.project = self.name
        self.volume = 'ioc-adapter-state-'+self.scope[:20]
        self.reader = StateReader(self.root)
        if self.reader.locator and (self.reader.locator['engine_id'] != self.engine or self.reader.locator['scope'] != self.scope):
            raise ValueError('private native state belongs to another Docker engine')
        if self.reader.locator:
            self.name = self.reader.locator['container']
            self.project = self.reader.locator.get('project', self.name)
        if not self.reader.locator and not recover_virgin and self._docker('volume', 'ls', '--filter', 'name=^'+self.volume+'$', '--format', '{{.Name}}'):
            raise ValueError('native storage exists without its private locator; recovery is required')

    def _docker(self, *args, input=None, timeout=15):
        return command(args, environment=self.environment, input=input, timeout=timeout)

    def _configure_identity(self, owner):
        name = owner.get('RUNTIME_CONTROLLER_NAME') or self.name
        project = owner.get('RUNTIME_CONTROLLER_PROJECT') or self.project
        if not re.fullmatch(r'[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}', name) or not re.fullmatch(r'[a-z0-9][a-z0-9_-]{0,127}', project):
            raise ValueError('invalid native controller container name or Compose project')
        if self.reader.locator and (name != self.name or project != self.project):
            raise ValueError('controller name and project are immutable for existing native state')
        self.name, self.project = name, project

    def _image(self, owner):
        reference = owner.get('OPERATOR_DOCKER_IMAGE')
        if not reference:
            tag = owner.get('ENFORCEMENT_OPERATOR_TAG') or ('latest' if owner.get('RUNTIME_IMAGES') == 'pull' else 'dev')
            reference = (owner.get('ENFORCEMENT_REGISTRY') or owner.get('CF_REGISTRY') or 'ghcr.io/ioc-project').rstrip('/')+'/ioc-scaling-enforcement-proxy-operator-docker:'+tag if owner.get('RUNTIME_IMAGES') == 'pull' else 'ioc-operator-docker:'+tag
        image = json.loads(self._docker('image', 'inspect', '--format', '{{json .}}', reference))
        if image.get('Config', {}).get('Labels', {}).get(PLATFORM_LABEL) != 'docker':
            raise ValueError('the qualified docker-runtime operator image is required')
        return image['Id']

    def _volume(self, image, owner):
        listed = self._docker('volume', 'ls', '--filter', 'name=^'+self.volume+'$', '--format', '{{.Name}}').splitlines()
        if not listed:
            self._docker('volume', 'create', '--label', LABEL+'='+self.scope, '--label', 'ioc.cisco.com/engine='+self.engine, self.volume)
        volume = json.loads(self._docker('volume', 'inspect', '--format', '{{json .}}', self.volume))
        if volume.get('Driver') != 'local' or volume.get('Options') or volume.get('Labels', {}).get(LABEL) != self.scope or volume.get('Labels', {}).get('ioc.cisco.com/engine') != self.engine:
            raise ValueError('native volume ownership or driver mismatch')
        point = volume['Mountpoint']
        if not Path(point).is_absolute() or Path(point).name != '_data' or Path(point).parent.name != self.volume or '..' in Path(point).parts:
            raise ValueError('invalid native Docker volume mountpoint')
        uid = int(owner.get('OPERATOR_UID') or (os.getuid() if os.getuid() else 65532))
        gid = int(owner.get('OPERATOR_GID') or os.getgid())
        if uid <= 0 or gid < 0:
            raise ValueError('native controller requires nonroot platform ownership')
        if listed and not self.reader.locator:
            if not self.recover_virgin:
                raise ValueError('native storage exists without its private locator; recovery is required')
            # Only an interrupted first enrollment may reconstruct launch metadata.
            # Inspect before any initialization, controller recreation or publish.
            proof = json.loads(self._docker('run', '--rm', '--network', 'none', '--read-only', '--cap-drop', 'ALL', '--user', str(uid)+':'+str(gid),
                '--mount', 'type=volume,source='+self.volume+',target='+point+',readonly',
                '--entrypoint', 'python3', image, '-c', VERIFY_VIRGIN_VOLUME, point, str(uid), str(gid), self.scope, timeout=5))
            if proof != {'virgin': True}:
                raise ValueError('native enrollment state requires recovery')
        prepared = json.loads(self._docker('run', '--rm', '--network', 'none', '--read-only', '--user', '0:0', '--cap-drop', 'ALL', '--cap-add', 'CHOWN',
            '--mount', 'type=volume,source='+self.volume+',target='+point,
            '--mount', 'type=bind,source=/var/run/docker.sock,target=/run/ioc-docker.sock,readonly',
            '--entrypoint', 'python3', image, '-c', INITIALIZE_VOLUME, point, str(uid), str(gid), self.scope, timeout=30))
        return point, uid, gid, prepared['socket_gid']

    def _input_roots(self, entries):
        # One shared installation namespace permits later MAS enrollment without
        # changing the controller's read-only mount set or container identity.
        roots = {self.root.parent}
        for entry in entries:
            roots.add(Path(entry['project_directory']))
            for value in (*entry['files'], *entry['env_files'], entry['identity_file'], entry['environment_file']):
                roots.add(Path(value).parent)
            try:
                owner = self.helpers.load_environment([entry['environment_file']])
                for key in ('OPENSHELL_CLI_CONFIG_DIRECTORY', 'OPENSHELL_MIDDLEWARE_TLS_DIRECTORY'):
                    if owner.get(key):
                        value = Path(owner[key])
                        roots.add((Path(entry['project_directory']) / value).resolve() if not value.is_absolute() else value)
                if owner.get('OPENSHELL_GATEWAY_PUBLIC_KEY_FILE'):
                    value = Path(owner['OPENSHELL_GATEWAY_PUBLIC_KEY_FILE'])
                    roots.add(((Path(entry['project_directory']) / value).resolve() if not value.is_absolute() else value).parent)
            except (OSError, ValueError):
                pass
        if Path('/') in roots:
            raise ValueError('native controller input scope must not include the filesystem root')
        roots = {path for path in roots if path.is_dir()}
        return sorted(str(path) for path in roots if not any(path != other and path.is_relative_to(other) for other in roots))

    def _base_service(self, owner_file):
        owner = self.helpers.load_environment([owner_file])
        recipe = self.repo / 'deployments/compose/enforcement-proxy-runtime/compose.yaml'
        interpolation = {key: value for key, value in owner.items() if not key.startswith('DOCKER_') and key not in ('PATH', 'HOME', 'GITHUB_TOKEN')}
        result = json.loads(command(['compose', '--profile', 'controller', '--env-file', str(owner_file), '-f', str(recipe), 'config', '--format', 'json'], environment=self.environment | interpolation))
        return result['services']['operator']

    def _service(self, base, manifest, image, point, uid, gid, socket_gid):
        service = deepcopy(base)
        service.pop('profiles', None)
        service.pop('build', None)
        service.pop('depends_on', None)
        service['container_name'] = self.name
        service['image'] = image
        service['entrypoint'] = ['python3', '-c', WAIT_FOR_MANIFEST]
        service['command'] = [point+'/deployments.json']
        service['user'] = str(uid)+':'+str(gid)
        service['group_add'] = [str(socket_gid)]
        service['environment'] = {'DOCKER_CONFIG': '/tmp/docker'}
        service['volumes'] = [{'type': 'volume', 'source': 'native-state', 'target': point, 'volume': {'nocopy': True}},
            {'type': 'bind', 'source': '/var/run/docker.sock', 'target': '/var/run/docker.sock', 'bind': {'create_host_path': False}}]
        service['volumes'] += [{'type': 'bind', 'source': source, 'target': source, 'read_only': True, 'bind': {'create_host_path': False}}
                               for source in self._input_roots(manifest['deployments'])]
        service['labels'] = {LABEL: self.scope}
        digest = hashlib.sha256(json.dumps(service, sort_keys=True).encode()).hexdigest()
        service['labels']['ioc.cisco.com/controller-generation'] = digest
        return service

    def _ensure_container(self, service, point, image, uid, gid):
        config = {'services': {'operator': service}, 'volumes': {'native-state': {'external': True, 'name': self.volume}}}
        path = self.root / 'controller/native-compose.json'
        self.helpers.atomic_document(path, config)
        existing = self._docker('ps', '--all', '--filter', 'name=^/'+self.name+'$', '--format', '{{.ID}}')
        if existing:
            inspected = json.loads(self._docker('inspect', '--format', '{{json .}}', self.name))
            if inspected.get('Config', {}).get('Labels', {}).get(LABEL) != self.scope or inspected.get('Config', {}).get('Labels', {}).get('com.docker.compose.project') != self.project or not any(mount.get('Type') == 'volume' and mount.get('Name') == self.volume and mount.get('Destination') == point for mount in inspected.get('Mounts', [])):
                raise ValueError('native controller name belongs to another owner')
        self._docker('compose', '--project-name', self.project, '-f', str(path), 'up', '-d', '--no-deps', '--no-build', '--pull', 'never', 'operator', timeout=60)
        locator = {'version': 1, 'kind': 'docker-volume', 'scope': self.scope, 'engine_id': self.engine,
            'container': self.name, 'project': self.project, 'volume': self.volume, 'mountpoint': point, 'image_id': image,
            'user': str(uid)+':'+str(gid), 'transport': {key: value for key, value in self.environment.items() if key in TRANSPORT_KEYS},
            'service': service}
        self.helpers.atomic_document(self.root / LOCATOR, locator)
        self.reader = StateReader(self.root)
        self.reader._inspect()

    def _publish(self, manifest):
        self._docker('exec', '-i', self.name, 'python3', '-c', WRITE_MANIFEST,
                     str(self.reader.backend_root / 'deployments.json'), str(self.reader.backend_root),
                     input=json.dumps(manifest), timeout=5)

    def _manifest(self):
        try:
            manifest = self.reader.manifest()
            if not isinstance(manifest, dict) or set(manifest) != {'version', 'state_directory', 'deployments'} or manifest['version'] != 1 or manifest['state_directory'] != str(self.reader.backend_root / 'supervisor') or not isinstance(manifest['deployments'], list):
                raise ValueError('native enrollment metadata is invalid; recover it before changing scope')
            return manifest
        except FileNotFoundError:
            # A new volume has no generated inventory yet. Existing state may
            # never be silently replaced after a lost enrollment descriptor.
            marker = self.reader.read_json(self.reader.backend_root / 'storage-owner.json')
            if marker.get('version') != 1 or marker.get('scope') != self.scope or not marker.get('virgin'):
                raise ValueError('native enrollment state requires recovery') from None
            return {'version': 1, 'state_directory': str(self.reader.backend_root / 'supervisor'), 'deployments': []}

    def enroll(self, entry, timeout):
        with self.helpers.enrollment_lock(self.root):
            if not self.reader.locator and (self.root / LOCATOR).exists():
                raise ValueError('native controller locator changed; retry enrollment')
            if (self.root / 'controller/controller-process.json').exists() and not self.reader.locator:
                raise ValueError('retire the former host controller before adopting native storage')
            owner = self.helpers.load_environment([entry['environment_file']])
            self._configure_identity(owner)
            image = self._image(owner)
            point, uid, gid, socket_gid = self._volume(image, owner)
            # Rebuilds may remove the old image while its stopped container remains.
            # This changes only read-only helpers, not the locator's ownership proof.
            self.reader.metadata_image = image
            base = self._base_service(entry['environment_file'])
            if not self.reader.locator:
                self._ensure_container(self._service(base, {'deployments': [entry]}, image, point, uid, gid, socket_gid), point, image, uid, gid)
            manifest = self._manifest()
            converted = deepcopy(entry)
            converted['output_directory'] = str(Path(point) / Path(entry['output_directory']).relative_to(self.root))
            key = self.helpers.enrollment_key(converted)
            retained = [item for item in manifest['deployments'] if self.helpers.enrollment_key(item) != key]
            if any(item['project'] == converted['project'] for item in retained):
                raise ValueError('another enrolled context already owns the Compose project')
            manifest['deployments'] = sorted([*retained, converted], key=self.helpers.enrollment_key)
            minimum = self.helpers.current_revision(converted, read_json=self.reader.read_json)
            self._ensure_container(self._service(base, manifest, image, point, uid, gid, socket_gid), point, image, uid, gid)
            self._publish(manifest)
        deadline = time.monotonic()+timeout
        while time.monotonic()<deadline:
            if self.reader.poll() is not None:
                raise RuntimeError('native controller exited before qualification')
            if self.helpers.enrollment_ready(self.reader.backend_root, converted, minimum, read_json=self.reader.read_json):
                print('Adapter setup Active; controller state is on native persistent Docker storage')
                return
            time.sleep(.25)
        raise RuntimeError('native controller did not qualify the desired enrollment before timeout')

    def unenroll(self, environment_file, invocation_directory, timeout):
        with self.helpers.enrollment_lock(self.root):
            manifest = self._manifest()
            candidates = [item for item in manifest['deployments'] if item['environment_file'] == str(Path(environment_file).resolve())]
            cwd = Path(invocation_directory).resolve()
            try:
                owner = self.helpers.load_environment([environment_file])
            except (OSError, ValueError):
                owner = {}
            native_file = owner.get('COMPOSE_FILE', os.environ.get('COMPOSE_FILE', ''))
            project = cwd
            if native_file:
                separator = owner.get('COMPOSE_PATH_SEPARATOR') or os.environ.get('COMPOSE_PATH_SEPARATOR') or os.pathsep
                if len(separator) != 1:
                    raise ValueError('invalid native Compose file selector')
                first = Path(native_file.split(separator)[0])
                project = (first if first.is_absolute() else cwd / first).resolve().parent
            exact = [item for item in candidates if Path(item['project_directory']) == project]
            scoped = [item for item in candidates if cwd.is_relative_to(Path(item['project_directory']))]
            if len(exact)==1:
                selected=exact[0]
            elif len(scoped)==1:
                selected=scoped[0]
            elif len(candidates)==1:
                selected=candidates[0]
            elif not candidates:
                print('Deployment is not enrolled; unrelated native installations retained')
                return
            else:
                raise ValueError('several enrolled projects use this env; select the exact application directory')
            manifest['deployments']=[item for item in manifest['deployments'] if item != selected]
            locator = self.reader.locator
            uid, gid = (int(value) for value in locator['user'].split(':'))
            point, uid, gid, socket_gid = self._volume(locator['image_id'], {'OPERATOR_UID': str(uid), 'OPERATOR_GID': str(gid)})
            service = self._service(locator['service'], manifest, locator['image_id'], point, uid, gid, socket_gid)
            self._ensure_container(service, point, locator['image_id'], uid, gid)
            self._publish(manifest)
            anchors={Path(selected['output_directory']).parent}
        deadline=time.monotonic()+timeout
        while time.monotonic()<deadline:
            if self.helpers.contexts_retired(self.reader.backend_root, anchors, read_json=self.reader.read_json):
                print('Deployment retired; native state, application data and unrelated MAS retained')
                return
            time.sleep(.25)
        raise RuntimeError('native controller retirement did not complete before timeout')

    def stop(self):
        if not self.reader.locator:
            return
        self.reader._inspect()
        self._docker('stop', '--time', '15', self.name, timeout=30)

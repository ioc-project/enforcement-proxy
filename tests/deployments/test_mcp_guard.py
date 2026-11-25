# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Mcp guard contracts."""
import ctypes
import importlib.util
import json
from pathlib import Path
import shutil
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import os


ROOT = Path(__file__).resolve().parents[2]
RUNTIME = ROOT / "demos/mini-kube/noa/runtime"
sys.path.insert(0, str(RUNTIME))
COMPOSE_RUNTIME = ROOT / 'deployments/compose/enforcement-proxy-runtime'


class McpBoundaryTest(unittest.TestCase):

    def test_guard_does_not_change_ui_image_security_requirements(self):
        import helm_deploy
        def command(*args, **kwargs):
            return subprocess.run([str(x) for x in args], input=kwargs.get('data'), capture_output=True, text=True, check=True).stdout
        for adapter in ('envoy', 'shadi'):
            with self.subTest(adapter=adapter), patch.dict('os.environ', {'DEMO_ADAPTER': adapter}):
                _, objects = helm_deploy.render(command, mas_id='test-mas')
                ui = next(o for o in objects if o['kind'] == 'Deployment' and o['spec']['template']['metadata']['labels'].get('app') == 'noa-ui')
                self.assertNotIn('securityContext', ui['spec']['template']['spec']['containers'][0])




    def test_native_mcp_service_preserves_guarded_envoy_target_and_loopback_backend(self):
        import chart_values
        import helm_deploy
        def command(*args, **kwargs):
            return subprocess.run([str(x) for x in args], input=kwargs.get('data'), capture_output=True, text=True, check=True).stdout
        for adapter in ('envoy','shadi'):
            with self.subTest(adapter=adapter):
                values=chart_values.values(env={'DEMO_ADAPTER':adapter})
                _,objects=helm_deploy.render(command,resolved=values)
                matches=[o for o in objects if o['kind']=='Service' and o['metadata']['name']=='noa-mcp']
                self.assertEqual(len(matches),1)
                self.assertEqual(matches[0]['spec']['ports'],[{'name':'http-mcp','port':8001,'targetPort':8002 if adapter=='envoy' else 8001}])
                self.assertNotIn('envoy',values['workloads'])
                pod=next(o for o in objects if o['kind']=='Deployment' and o['spec']['template']['metadata']['labels'].get('app')=='noa-mcp')['spec']['template']['spec']
                self.assertEqual([c['name'] for c in pod['containers']],['app'])
                backend=pod['containers'][0]
                env={item['name']:item.get('value') for item in backend['env']}
                self.assertEqual(env['MCP_SERVER_HOST'],'127.0.0.1')
                self.assertEqual(env['MCP_SERVER_PORT'],'8001')
                # /proc/net/tcp encodes 127.0.0.1:8001 as a little-endian IPv4 address and hex port.
                self.assertIn('0100007F:1F41', backend['readinessProbe']['exec']['command'][-1])
                self.assertNotIn('socket.create_connection', backend['readinessProbe']['exec']['command'][-1])
                self.assertEqual(backend['readinessProbe']['timeoutSeconds'], 5)
                self.assertEqual(backend['readinessProbe']['exec'], backend['livenessProbe']['exec'])
                self.assertNotIn('tcpSocket',backend['readinessProbe'])
                self.assertFalse(pod.get('hostNetwork',False))
                self.assertFalse(pod['automountServiceAccountToken'])
                if adapter=='envoy':
                    self.assertEqual(env['MCP_INGRESS_PORT'],'8002')
                    guards=pod['initContainers'];self.assertEqual(len(guards),1)
                    guard=guards[0]
                    self.assertEqual(guard['name'],'mcp-ingress-guard')
                    self.assertEqual(set(guard),{'name','image','imagePullPolicy','securityContext','resources'})
                    self.assertEqual(guard['securityContext']['capabilities'],{'drop':['ALL'],'add':['NET_ADMIN','BPF']})
                    self.assertEqual(guard['securityContext']['runAsUser'],0)
                    self.assertFalse(guard['securityContext']['allowPrivilegeEscalation'])
                else:
                    self.assertFalse(pod.get('initContainers'))
                    self.assertEqual(env['SHADI_MCP_HOST_SERVICE'],'noa-mcp-host')
                for name,workload in values['workloads'].items():
                    if name.startswith('noa') and name!='noa-ui':
                        for container in workload['podSpec']['containers']:
                            self.assertEqual(container['securityContext']['capabilities'],{'drop':['ALL']})

    def test_envoy_mcp_probe_requires_exact_owned_listening_socket_without_network_io(self):
        import mcp_guard
        with tempfile.TemporaryDirectory() as directory:
            proc = Path(directory)
            (proc / 'net').mkdir()
            (proc / '1/fd').mkdir(parents=True)
            fd = proc / '1/fd/7'
            fd.symlink_to('socket:[12345]')
            code = mcp_guard.MCP_LISTENER_PROBE.replace("Path('/proc')", 'Path(' + repr(directory) + ')')
            def probe(address='0100007F:1F41', state='0A', uid=None, inode='12345'):
                (proc / 'net/tcp').write_text('header\n 0: ' + address + ' 00000000:0000 ' + state + ' 00000000:00000000 00:00000000 00000000 ' + str(os.geteuid() if uid is None else uid) + ' 0 ' + inode + '\n')
                return subprocess.run([sys.executable, '-c', code], capture_output=True, text=True)
            self.assertEqual(probe().returncode, 0)
            for mutation in ({'address':'00000000:1F41'}, {'address':'0100007F:1F42'}, {'state':'01'},
                             {'uid':os.geteuid()+1}, {'inode':'99999'}):
                with self.subTest(mutation=mutation):
                    self.assertNotEqual(probe(**mutation).returncode, 0)
            fd.unlink()
            self.assertNotEqual(probe().returncode, 0)

    def test_docker_both_adapters_keep_backend_and_receiver_in_single_guarded_namespace(self):
        import yaml
        base=ROOT/'demos/docker-compose/noa/compose'
        common=yaml.safe_load((base/'compose.yaml').read_text())['services']
        self.assertEqual(common['mcp-network']['cap_drop'],['ALL'])
        guard=common['mcp-ingress-guard']
        self.assertEqual(guard['network_mode'],'service:mcp-network')
        self.assertEqual(guard['cap_drop'],['ALL'])
        self.assertEqual(set(guard['cap_add']),{'NET_ADMIN','BPF'})
        for adapter,receiver in (('envoy','envoy'),('shadi','noa-mcp-host')):
            services=yaml.safe_load((base/('compose.'+adapter+'.yaml')).read_text())['services']
            for name in (receiver,'noa-mcp'):
                service=services[name]
                self.assertEqual(service['network_mode'],'service:mcp-network')
                self.assertNotIn('networks',service)
                self.assertNotIn('ports',service)
                self.assertEqual(service['depends_on']['mcp-ingress-guard']['condition'],'service_completed_successfully')
                self.assertEqual(service['cap_drop'],['ALL'])
                self.assertFalse(service.get('cap_add'))
                self.assertFalse(service.get('privileged',False))
            self.assertEqual(services['noa-mcp']['environment']['MCP_SERVER_HOST'],'127.0.0.1')

    def test_packet_policy_blocks_direct_backend_including_fragments_and_ipv6(self):
        source = ROOT / "backend/bpf/mcp_ingress/mcp_ingress.c"
        self.assertTrue(source.is_file(), "missing actual eBPF ingress program")
        with tempfile.TemporaryDirectory() as directory:
            library = Path(directory) / "guard.so"
            subprocess.run([shutil.which("cc"), "-shared", "-fPIC", "-DMCP_GUARD_TEST", str(source), "-o", str(library)], check=True)
            guard = ctypes.CDLL(str(library)).mcp_guard_packet
            guard.argtypes = (ctypes.c_void_p, ctypes.c_size_t)
            guard.restype = ctypes.c_int
            def packet(port=8001, protocol=6, fragment=0):
                frame = bytearray(54)
                frame[12:14] = b"\x08\x00"
                frame[14] = 0x45
                frame[20:22] = fragment.to_bytes(2, "big")
                frame[23] = protocol
                frame[36:38] = port.to_bytes(2, "big")
                return bytes(frame)
            for frame in (packet(), packet(fragment=0x2000), packet(fragment=1), b"\x00" * 12 + b"\x86\xdd" + b"\x00" * 40):
                self.assertEqual(guard(frame, len(frame)), 2)
            for frame in (packet(46357), packet(8444), packet(4318), packet(53, protocol=17)):
                self.assertEqual(guard(frame, len(frame)), 0)
            self.assertEqual(guard(b"short", 5), 2)
            options = bytearray(packet(46357))
            options[14] = 0x46
            self.assertEqual(guard(bytes(options), len(options)), 2)




if __name__ == "__main__":
    unittest.main()

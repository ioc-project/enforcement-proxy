# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Check actual Unix socket access with distinct host/application UIDs."""
import json
import os
from pathlib import Path
import socket
import subprocess
import sys
import tempfile

with tempfile.TemporaryDirectory(prefix='ioc-ipc-') as directory:
    os.chmod(directory, 0o755)
    path = str(Path(directory) / 'host.sock')
    listener = socket.socket(socket.AF_UNIX)
    listener.bind(path)
    os.chown(path, 65532, 65532)
    code = 'import socket,sys;s=socket.socket(socket.AF_UNIX);s.settimeout(.3);s.connect(sys.argv[1])'
    listener.listen(4)
    def allowed(groups):
        return subprocess.run(['setpriv', '--reuid=10001', '--regid=10001',
            '--groups=' + groups if groups else '--clear-groups', '--bounding-set=-all',
            '--no-new-privs', sys.executable, '-c', code, path], capture_output=True).returncode == 0
    os.chmod(path, 0o600)
    assert not allowed('65532'), 'private default granted a different UID'
    os.chmod(path, 0o660)
    assert allowed('65532'), 'designated application group cannot access IPC'
    assert not allowed(''), 'outside application group can access IPC'
    listener.close()
print(json.dumps({'distinct_application_uid': 10001, 'host_uid': 65532,
    'private_denied': True, 'shared_group_allowed': True, 'outside_group_denied': True}))

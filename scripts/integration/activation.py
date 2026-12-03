# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Test-only lease writer for isolated native adapter qualification.

This simulates the controller's public activation record inside a disposable test
boundary. Deployments must use ioc-operator and its physical qualification; never
install this writer beside an application.
"""
from datetime import datetime, timedelta, timezone
import hashlib
import json
import os
from pathlib import Path, PurePosixPath
import secrets
import threading


class ActivationLease:
    def __init__(self, directory, epoch=None, generation=None, filename='control.json'):
        self.directory = Path(directory)
        self.path = self.directory / filename
        self.epoch = epoch or 'integration-' + secrets.token_hex(16)
        self.generation = generation or 'integration-' + secrets.token_hex(16)
        self.revision = 0
        self.stopped = threading.Event()
        self.thread = None
        self.error = None

    def _write(self, revoked=False):
        self.revision += 1
        now = datetime.now(timezone.utc)
        state = {'epoch': self.epoch, 'generation': self.generation,
                 'revision': self.revision, 'revoked': revoked,
                 'expires_at': (now if revoked else now + timedelta(seconds=10)).isoformat()}
        self._publish(state)

    def _publish(self, state):
        temporary = self.path.with_suffix('.pending.json')
        with temporary.open('w') as output:
            json.dump(state, output)
            output.write('\n')
            output.flush()
            os.fsync(output.fileno())
        os.chmod(temporary, 0o644)
        os.replace(temporary, self.path)

    def _renew(self):
        while not self.stopped.wait(1):
            try:
                self._write()
            except OSError as error:
                self.error = error
                self.stopped.set()

    def __enter__(self):
        self.directory.mkdir(parents=True, exist_ok=True)
        self._write()
        self.thread = threading.Thread(target=self._renew, daemon=True)
        self.thread.start()
        return self

    def reference(self, spec_path, mounted_spec=None):
        if mounted_spec is None:
            mounted_spec = str(spec_path)
            local = self.directory / PurePosixPath(mounted_spec).name
        else:
            local = Path(spec_path)
        mounted = PurePosixPath(mounted_spec)
        return {'spec_path': str(mounted),
                'spec_sha256': hashlib.sha256(local.read_bytes()).hexdigest(),
                'activation_file': str(mounted.parent / self.path.name),
                'activation_epoch': self.epoch, 'activation_generation': self.generation}

    def revoke(self):
        self.stopped.set()
        if self.thread is not None:
            self.thread.join()
            self.thread = None
        self._write(revoked=True)

    def __exit__(self, kind, value, traceback):
        self.revoke()
        if kind is None and self.error is not None:
            raise self.error

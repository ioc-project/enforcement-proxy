# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from dataclasses import dataclass
from pathlib import Path

from ioc_proxy_cli.config import Config as BaseConfig, document
from ioc_proxy_cli.errors import SetupError


@dataclass(frozen=True)
class Config(BaseConfig):
    stages: dict | None = None

    @classmethod
    def load(cls, path):
        from .staged import staged
        value = document(path)
        if value.get('version') == 2 and value.get('runtime', {}).get('lifecycle') == 'staged':
            return staged(Path(path).absolute(), value)
        return super().load(path)

    def _validate_services(self):
        value = self.data
        for section, allowed in (
            ('platform', ('external', 'managed')),
            ('ce', ('none', 'existing', 'managed', 'custom')),
        ):
            options = value.get(section)
            if not isinstance(options, dict) or options.get('mode') not in allowed:
                raise SetupError(section + '.mode must be one of ' + '|'.join(allowed))
        for field in ('mutable_values', 'server_side'):
            if field in value['platform'] and (type(value['platform'][field]) is not bool or value['infra'] != 'kubernetes'):
                raise SetupError('platform.' + field + ' requires a boolean in Kubernetes installations')
        if 'readiness_via_compose' in value['ce']:
            if type(value['ce']['readiness_via_compose']) is not bool or value['infra'] != 'docker-compose':
                raise SetupError('ce.readiness_via_compose requires a boolean in Docker Compose installations')
        if 'patches' in value['ce']:
            ce = value['ce']
            if (value['infra'] != 'kubernetes' or ce['mode'] != 'custom' or ce.get('chart') or ce.get('manifests') or
                    not isinstance(ce['patches'], list) or not ce['patches'] or not ce.get('workloads')):
                raise SetupError('ce.patches requires custom Kubernetes workloads and a nonempty patch list without chart or manifests')

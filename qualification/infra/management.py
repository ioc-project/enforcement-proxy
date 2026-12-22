# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

from urllib.parse import quote

from ioc_proxy_cli.errors import SetupError
from ioc_proxy_cli.management import Management, default_workspace, selected_node


def bind_workspace(config, client=None):
    client = client or Management.for_config(config)
    row, node = default_workspace(client), selected_node(config, client)
    if row.get('cfn_id') and row['cfn_id'] != node:
        raise SetupError('default workspace is already bound to a different CFN; explicit owner reconfiguration is required')
    changed = row.get('cfn_id') != node
    if changed:
        client.call('/api/workspaces/' + quote(row['id'], safe=''), 'PUT', {'cfn_id': node})
    return {'workspace_id': row['id'], 'cfn_id': node, 'changed': changed}

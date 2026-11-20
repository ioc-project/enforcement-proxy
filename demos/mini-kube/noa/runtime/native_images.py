# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Node-runtime aware immutable local artifact staging."""
import hashlib
import json
from pathlib import Path
import re
import tarfile
import tempfile


def node_runtime(cluster):
    nodes = json.loads(cluster.kubectl('get', 'nodes', '-o', 'json'))['items']
    runtimes = {node['status']['nodeInfo']['containerRuntimeVersion'].split('://')[0] for node in nodes}
    if len(nodes) != 1 or len(runtimes) != 1 or not runtimes <= {'containerd', 'docker'}:
        raise ValueError('native demo requires one supported containerd or Docker node')
    return next(iter(runtimes))


def pull(cluster, command, image, platform=None):
    args = ['sudo', 'ctr', '-n', 'k8s.io', 'images', 'pull'] if node_runtime(cluster) == 'containerd' else ['docker', 'pull']
    if 'ctr' in args and image.startswith('localhost:5000/'):
        args.append('--plain-http')
    if platform:
        args.extend(['--platform', platform])
    command('minikube', 'ssh', '-p', cluster.context, '--', *args, image)


def tag(cluster, command, image, target):
    raw = command('kubectl', '--context', cluster.context, 'get', 'nodes', '-o', 'json')
    try:
        nodes = json.loads(raw or '{"items": []}')['items']
    except ValueError:
        nodes = json.loads(cluster.kubectl('get', 'nodes', '-o', 'json'))['items']
    containerd = bool(nodes) and all(n['status']['nodeInfo']['containerRuntimeVersion'].startswith('containerd://') for n in nodes)
    args = ['sudo', 'ctr', '-n', 'k8s.io', 'images', 'tag', '--force'] if containerd else ['docker', 'tag']
    command('minikube', 'ssh', '-p', cluster.context, '--', *args, image, target)


def push_local(cluster, command, key, source, registry):
    """Import cached foreign-architecture artifacts explicitly; minikube skips them."""
    meta = json.loads(command('docker', 'image', 'inspect', source))[0]
    platform = meta.get('Os', 'linux') + '/' + meta['Architecture']
    target = registry.removeprefix('http://') + '/' + key + ':demo'
    with tempfile.TemporaryDirectory(prefix='ioc-noa-image-') as directory:
        archive = Path(directory) / 'image.tar'
        command('docker', 'save', '-o', archive, source)
        command('crane', 'push', '--insecure', archive, target)
    digest = command('crane', 'digest', '--insecure', target).strip()
    if not re.fullmatch(r'sha256:[a-f0-9]{64}', digest):
        raise ValueError('local registry returned an invalid immutable image digest')
    reference = 'localhost:5000/' + key + '@' + digest
    pull(cluster, command, reference, platform)
    print('loaded immutable artifact:', key, digest, flush=True)
    return reference


def saved_config_digest(command, image_id, platform):
    # Docker's image ID may name an index. The selected platform's saved config
    # bytes have the same content address as the registry manifest's config.
    with tempfile.TemporaryDirectory(prefix="ioc-noa-proxy-config-") as directory:
        archive = Path(directory) / "image.tar"
        command("docker", "image", "save", "--platform", platform, "-o", archive, image_id)
        try:
            with tarfile.open(archive, "r:") as image:
                with image.extractfile("manifest.json") as manifest_file:
                    manifest = json.load(manifest_file)
                if not isinstance(manifest, list) or len(manifest) != 1:
                    raise ValueError()
                with image.extractfile(manifest[0]["Config"]) as config:
                    return "sha256:" + hashlib.sha256(config.read()).hexdigest()
        except (KeyError, OSError, ValueError, TypeError, tarfile.TarError):
            raise ValueError("proxy qualification requires one saved platform config") from None


def qualification_source(cluster, command, source, loaded, namespace):
    """Bind the ABI process to the immutable artifact selected for the cluster."""
    if not isinstance(loaded, str) or not re.fullmatch(r"[^\s@]+@sha256:[a-f0-9]{64}", loaded):
        raise ValueError("proxy qualification requires an immutable loaded image")
    try:
        metadata = json.loads(command("docker", "image", "inspect", source))
        if not isinstance(metadata, list) or len(metadata) != 1:
            raise ValueError()
        image = metadata[0]
        image_id = image["Id"]
        if not isinstance(image_id, str) or not re.fullmatch(r"sha256:[a-f0-9]{64}", image_id):
            raise ValueError()
        parts = [image["Os"], image["Architecture"]]
        if image.get("Variant"):
            parts.append(image["Variant"])
        if not all(isinstance(part, str) and re.fullmatch(r"[a-z0-9][a-z0-9_.-]*", part) for part in parts):
            raise ValueError()
        platform = "/".join(parts)
    except (ValueError, KeyError, TypeError):
        raise ValueError("proxy qualification requires one immutable source image ID and platform") from None
    source_digest = saved_config_digest(command, image_id, platform)
    manifest_args = ("crane", "manifest", "--platform", platform)
    if loaded.startswith("localhost:5000/"):
        with cluster.forward("demo-registry", 5000, namespace) as registry:
            reference = registry.removeprefix("http://") + "/" + loaded.removeprefix("localhost:5000/")
            raw = command(*manifest_args, "--insecure", reference)
    else:
        raw = command(*manifest_args, loaded)
    try:
        loaded_digest = json.loads(raw)["config"]["digest"]
        if not isinstance(loaded_digest, str) or not re.fullmatch(r"sha256:[a-f0-9]{64}", loaded_digest):
            raise ValueError()
    except (ValueError, KeyError, TypeError):
        raise ValueError("loaded proxy requires an immutable platform manifest") from None
    if loaded_digest != source_digest:
        raise ValueError("loaded proxy differs from the selected source image")
    return image_id, platform


def checksum(cluster, command, image, filename):
    """Measure the selected cached artifact in an isolated node process."""
    import shlex
    import uuid
    if node_runtime(cluster) == 'containerd':
        # ctr creates a fresh network namespace; no CNI or host network is used.
        args = ['sudo', 'ctr', '-n', 'k8s.io', 'run', '--rm', image,
                'ioc-noa-checksum-' + uuid.uuid4().hex, '/bin/sh', '-ec',
                shlex.quote('sha256sum ' + shlex.quote(filename))]
    else:
        args = ['docker', 'run', '--rm', '--network', 'none', '--entrypoint', 'sha256sum', image, filename]
    return command('minikube', 'ssh', '-p', cluster.context, '--', *args)

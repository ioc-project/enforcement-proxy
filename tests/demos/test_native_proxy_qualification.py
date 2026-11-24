# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
"""Proxy ABI evidence must describe the exact loaded image, without live services."""

from contextlib import contextmanager, nullcontext
import hashlib
import importlib
import io
import json
from pathlib import Path
import sys
import tarfile
import tempfile
import unittest
from unittest import mock

ROOT = Path(__file__).resolve().parents[2]
SOURCE_ID = "sha256:" + "a" * 64
LOADED_DIGEST = "sha256:" + "b" * 64
PLATFORM_CONFIG = b'{"architecture":"amd64","os":"linux"}'
PLATFORM_CONFIG_DIGEST = "sha256:" + hashlib.sha256(PLATFORM_CONFIG).hexdigest()


@contextmanager
def native_demo(name):
    directory = ROOT / ("demos/mini-kube/noa/runtime" if name == "noa" else
                        "demos/mini-kube/example-mas/scripts")
    with mock.patch.dict(sys.modules), mock.patch.object(sys, "path", list(sys.path)):
        for source in directory.glob("*.py"):
            sys.modules.pop(source.stem, None)
        sys.path.insert(0, str(directory))
        yield importlib.import_module("run")


class NativeProxyQualificationTest(unittest.TestCase):
    def qualify(self, name, *, manifest=None, metadata=None, image=None):
        scope = native_demo(name)
        driver = scope.__enter__()
        self.addCleanup(scope.__exit__, None, None, None)
        current = driver if name == "noa" else driver.qualification
        directory = tempfile.TemporaryDirectory()
        self.addCleanup(directory.cleanup)
        prefix = "NOA" if name == "noa" else "EXAMPLE"
        env = {
            prefix + "_K8S_LINUX_DIR": directory.name,
            prefix + "_K8S_NODE_GUARD_PUBLIC_KEY": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
            prefix + "_K8S_NODE_GUARD_SIGNING_SECRET": "fixture-seed",
            prefix + "_K8S_NODE_GUARD_CONFLIST": "10-calico.conflist",
        }
        images = {key: "localhost:5000/" + key + "@" + LOADED_DIGEST
                  for key in ("plugin", "wasm", "node-guard", "protected-proxy", "mcp-guard")}
        if image is not None:
            images["protected-proxy"] = image
        payload = b"selected-filter"
        fixture = Path(directory.name) / "qualification/ioc_sidecar_core.so"
        cluster = mock.Mock()
        cluster.forward.return_value = nullcontext("http://127.0.0.1:43210")
        metadata = json.dumps([{"Id": SOURCE_ID, "Os": "linux", "Architecture": "amd64"}]) if metadata is None else metadata
        config_digest = PLATFORM_CONFIG_DIGEST if name == "noa" else SOURCE_ID
        manifest = json.dumps({"schemaVersion": 2, "config": {"digest": config_digest}}) if manifest is None else manifest

        def command(*args):
            if args[:3] == ("docker", "image", "inspect"):
                return metadata
            if args[:3] == ("docker", "image", "save"):
                archive = Path(args[args.index("-o") + 1])
                with tarfile.open(archive, "w") as output:
                    for path, data in (("manifest.json", b'[{"Config":"config.json"}]'),
                                       ("config.json", PLATFORM_CONFIG)):
                        entry = tarfile.TarInfo(path)
                        entry.size = len(data)
                        output.addfile(entry, io.BytesIO(data))
                return ""
            if args[:2] == ("crane", "manifest"):
                return manifest
            if "--envoy-image" in args:
                return "ABI passed"
            raise AssertionError("unexpected external command: " + str(args))

        def prepare(path):
            path.mkdir(parents=True, exist_ok=True)
            fixture.write_bytes(payload)

        def checksum(cluster, command, image, filename):
            digest = hashlib.sha256(payload).hexdigest() if filename.endswith(".so") else "c" * 64
            return digest + "  " + filename

        patches = [mock.patch.object(current, "ENV", env),
                   mock.patch.object(current, "IMAGE_SOURCES", {"protected-proxy": "fixture/proxy:mutable"}),
                   mock.patch.object(current, "command", side_effect=command),
                   mock.patch.object(current, "prepare_qualification", side_effect=prepare),
                   mock.patch.object(current.native_images, "checksum", side_effect=checksum)]
        active = [patch.start() for patch in patches]
        for patch in patches:
            self.addCleanup(patch.stop)
        return current, cluster, images, active[2], active[3]

    def test_retagged_proxy_cannot_publish_qualification_or_start_fixture(self):
        for name in ("noa", "example"):
            with self.subTest(demo=name):
                current, cluster, images, command, prepare = self.qualify(
                    name, manifest=json.dumps({"schemaVersion": 2, "config": {"digest": "sha256:" + "f" * 64}}))
                with self.assertRaisesRegex(ValueError, "loaded proxy.*source image"):
                    current.qualify_release(cluster, images)
                prepare.assert_not_called()
                cluster.apply.assert_not_called()
                self.assertFalse(any("--envoy-image" in call.args for call in command.call_args_list))

    def test_matching_loaded_proxy_runs_immutable_source_id(self):
        for name in ("noa", "example"):
            for registry in ("localhost:5000", "registry.example"):
                with self.subTest(demo=name, registry=registry):
                    image = registry + "/protected-proxy@" + LOADED_DIGEST
                    current, cluster, images, command, _ = self.qualify(name, image=image)
                    current.qualify_release(cluster, images)
                    args = next(call.args for call in command.call_args_list if "--envoy-image" in call.args)
                    self.assertEqual(args[args.index("--envoy-image") + 1], SOURCE_ID)
                    manifest_prefix = ("crane", "manifest")
                    if name == "noa":
                        self.assertEqual(args[args.index("--envoy-platform") + 1], "linux/amd64")
                        saved = next(call.args for call in command.call_args_list
                                     if call.args[:3] == ("docker", "image", "save"))
                        self.assertEqual(saved[saved.index("--platform") + 1], "linux/amd64")
                        self.assertEqual(saved[-1], SOURCE_ID)
                        manifest_prefix += ("--platform", "linux/amd64")
                    bundle = json.loads(cluster.apply.call_args.args[0][0]["data"]["bundle.json"])
                    self.assertEqual(bundle["proxyImage"], image)
                    manifest = next(call.args for call in command.call_args_list if call.args[:2] == ("crane", "manifest"))
                    if registry == "localhost:5000":
                        self.assertEqual(manifest, (*manifest_prefix, "--insecure", "127.0.0.1:43210/protected-proxy@" + LOADED_DIGEST))
                        cluster.forward.assert_called_once_with("demo-registry", 5000, current.OPERATOR_NAMESPACE)
                    else:
                        self.assertEqual(manifest, (*manifest_prefix, image))
                        cluster.forward.assert_not_called()

    def test_missing_or_ambiguous_artifact_identity_cannot_publish_bundle(self):
        cases = [{"metadata": "[]"}, {"metadata": "not-json"},
                 {"metadata": json.dumps([{"Id": SOURCE_ID}, {"Id": SOURCE_ID}])},
                 {"metadata": json.dumps([{"Id": "mutable-tag"}])},
                 {"manifest": "not-json"}, {"manifest": json.dumps({"manifests": []})},
                 {"image": "localhost:5000/protected-proxy:mutable"}]
        for name in ("noa", "example"):
            for case in cases:
                with self.subTest(demo=name, case=case):
                    current, cluster, images, _, prepare = self.qualify(name, **case)
                    with self.assertRaises(ValueError):
                        current.qualify_release(cluster, images)
                    prepare.assert_not_called()
                    cluster.apply.assert_not_called()

    def test_noa_missing_or_invalid_platform_cannot_start_qualification(self):
        cases = ({"Id": SOURCE_ID},
                 {"Id": SOURCE_ID, "Os": "linux"},
                 {"Id": SOURCE_ID, "Architecture": "amd64"},
                 {"Id": SOURCE_ID, "Os": "linux", "Architecture": ""},
                 {"Id": SOURCE_ID, "Os": "linux", "Architecture": None})
        for metadata in cases:
            with self.subTest(metadata=metadata):
                current, cluster, images, command, prepare = self.qualify(
                    "noa", metadata=json.dumps([metadata]))
                with self.assertRaisesRegex(ValueError, "source image ID and platform"):
                    current.qualify_release(cluster, images)
                prepare.assert_not_called()
                cluster.apply.assert_not_called()
                self.assertFalse(any(call.args[:3] == ("docker", "image", "save") or
                                     "--envoy-image" in call.args for call in command.call_args_list))

    def test_legacy_bundle_with_matching_images_is_requalified(self):
        for name in ("noa", "example"):
            with self.subTest(demo=name):
                current, cluster, images, _, _ = self.qualify(name)
                prefix = "noa-qualified-" if name == "noa" else "example-mas-qualified-"
                public = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
                bundle = {
                    "id": prefix + "d" * 20,
                    "istioVersion": current.helm_deploy.ISTIO_VERSION,
                    "envoyVersion": "1.38.3-dev", "abiQualified": True,
                    "proxyImage": images["protected-proxy"],
                    "nodeGuardImage": images["node-guard"], "nodeGuardPublicKey": public,
                    "goImage": images["plugin"], "wasmImage": images["wasm"],
                    "wasmSHA256": "c" * 64,
                }
                state = {"data": {"bundle.json": json.dumps(bundle)}}
                cluster.kubectl.side_effect = lambda *args: json.dumps(state)
                cluster.apply.side_effect = lambda objects: state.update(objects[0])
                with self.assertRaisesRegex(ValueError, "measured qualification"):
                    current.require_release_bundle(cluster, images)
                cluster.apply.assert_not_called()
                qualified = current.ensure_release_bundle(cluster, images)
                self.assertRegex(qualified["id"], "^" + prefix + "v2-[a-f0-9]{20}$")
                self.assertEqual(qualified["proxyImage"], images["protected-proxy"])
                cluster.apply.assert_called_once()

    def test_native_guard_allows_the_selected_immutable_mcp_loader(self):
        for name in ("noa", "example"):
            with self.subTest(demo=name):
                current, _, images, _, _ = self.qualify(name)
                if name == "noa":
                    with mock.patch.object(current, "ADAPTER", "envoy"):
                        values = current.node_guard_values(images)
                else:
                    values = current.settings.node_guard_values(images, current.ENV, "envoy")
                self.assertIn(images["mcp-guard"], values["installerImages"])

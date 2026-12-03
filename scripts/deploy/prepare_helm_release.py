#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Stage a Helm release with immutable GHCR image defaults."""

import argparse
import json
import re
import shutil
import sys
from pathlib import Path


IMAGE_TAG = re.compile(r"^[0-9A-Za-z][0-9A-Za-z._-]*$")
DIGEST = re.compile(r"^sha256:[0-9a-f]{64}$")
IMAGES = ("sidecar", "wasm", "shadi", "operator", "mcp-guard", "node-guard", "envoy-runtime",
          "shadi-host", "slim-mcp-host", "openshell-middleware", "operator-docker")
RUNTIME_IMAGES = {"shadi": "SHADI_VERIFIER_IMAGE", "operator": "OPENSHELL_CLIENT_IMAGE",
                  "node-guard": "IOC_NODE_GUARD_IMAGE", "shadi-host": "SHADI_HOST_IMAGE",
                  "slim-mcp-host": "SHADI_MCP_HOST_IMAGE", "openshell-middleware": "OPENSHELL_MIDDLEWARE_IMAGE"}


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, required=True)
    parser.add_argument("--destination", type=Path, required=True)
    parser.add_argument("--sidecar-image", required=True)
    parser.add_argument("--wasm-image", required=True)
    parser.add_argument("--shadi-image")
    parser.add_argument("--operator-image")
    parser.add_argument("--mcp-guard-image")
    parser.add_argument("--node-guard-image")
    parser.add_argument("--envoy-runtime-image")
    for image in ("shadi-host", "slim-mcp-host", "openshell-middleware", "operator-docker"):
        parser.add_argument(f"--{image}-image")
    for image in IMAGES:
        parser.add_argument(f"--{image}-digest")
    parser.add_argument("--revision", default="")
    parser.add_argument("--tag", required=True)
    parser.add_argument("--chart-version", required=True)
    return parser.parse_args()


def replace_image(values: str, name: str, repository: str, tag: str) -> str:
    # Work against the canonical nested image mapping. The release package
    # must not depend on whether YAML entries happen to use inline formatting.
    import yaml
    document = yaml.safe_load(values)
    image = document.get("operator", {}).get("image") if name == "operator" else document.get("images", {}).get(name)
    if not isinstance(image, dict) or "repository" not in image or "tag" not in image:
        raise ValueError(f"expected exactly one {name} image entry")
    image["repository"], image["tag"] = repository, tag
    return yaml.safe_dump(document, sort_keys=False)


def replace_field(chart: str, field: str, value: str) -> str:
    chart, replaced = re.subn(rf"^{field}: .+$", f'{field}: "{value}"' if field == "appVersion" else f"{field}: {value}", chart, flags=re.MULTILINE)
    if replaced != 1:
        raise ValueError(f"expected exactly one {field} field")
    return chart


def main() -> int:
    args = parse_args()
    if args.tag == "latest" or not IMAGE_TAG.fullmatch(args.tag):
        print("image tag must be immutable and use only alphanumeric, '.', '_' or '-' characters", file=sys.stderr)
        return 2
    if not args.source.is_dir():
        print(f"chart source does not exist: {args.source}", file=sys.stderr)
        return 2
    if args.destination.exists():
        print(f"chart destination already exists: {args.destination}", file=sys.stderr)
        return 2

    images = {}
    for name in IMAGES:
        argument = name.replace("-", "_")
        repository = getattr(args, f"{argument}_image")
        digest = getattr(args, f"{argument}_digest")
        if digest and (not repository or not DIGEST.fullmatch(digest)):
            print(f"invalid {name} digest or missing repository", file=sys.stderr)
            return 2
        if repository and name in ("shadi-host", "slim-mcp-host", "openshell-middleware", "operator-docker") and not digest:
            print(f"{name} requires an immutable digest", file=sys.stderr)
            return 2
        if repository:
            images[name] = (repository, args.tag + (f"@{digest}" if digest else ""))

    shutil.copytree(args.source, args.destination)
    values_path = args.destination / "values.yaml"
    chart_path = args.destination / "Chart.yaml"
    try:
        import yaml
        values = values_path.read_text(encoding="utf-8")
        for name, (repository, tag) in images.items():
            if name in ("shadi-host", "slim-mcp-host", "openshell-middleware", "operator-docker"):
                continue
            values_name = {"mcp-guard": "mcpGuard", "node-guard": "nodeGuard", "envoy-runtime": "envoyRuntime"}.get(name, name)
            values = replace_image(values, values_name, repository, tag)
        document = yaml.safe_load(values)
        for name, key in RUNTIME_IMAGES.items():
            if name in images:
                repository, tag = images[name]
                # Development staging may omit digests; native admission must not.
                if "@" in tag:
                    document["operator"]["runtime"][key] = f"{repository}:{tag}"
        values_path.write_text(yaml.safe_dump(document, sort_keys=False), encoding="utf-8")

        chart = chart_path.read_text(encoding="utf-8")
        chart = replace_field(chart, "version", args.chart_version)
        chart = replace_field(chart, "appVersion", args.tag)
        chart_path.write_text(chart, encoding="utf-8")
        (args.destination / "release.json").write_text(json.dumps({
            "revision": args.revision, "chart_version": args.chart_version,
            "images": {name: f"{repository}:{tag}" for name, (repository, tag) in images.items()},
        }, indent=2) + "\n", encoding="utf-8")
    except ValueError as error:
        shutil.rmtree(args.destination)
        print(error, file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

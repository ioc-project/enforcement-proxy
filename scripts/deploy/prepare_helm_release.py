#!/usr/bin/env python3
"""Stage a Helm release with immutable GHCR image defaults."""

import argparse
import json
import re
import shutil
import sys
from pathlib import Path


IMAGE_TAG = re.compile(r"^[0-9A-Za-z][0-9A-Za-z._-]*$")
DIGEST = re.compile(r"^sha256:[0-9a-f]{64}$")


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, required=True)
    parser.add_argument("--destination", type=Path, required=True)
    parser.add_argument("--mediation-core-image", required=True)
    parser.add_argument("--sidecar-image", required=True)
    parser.add_argument("--wasm-image", required=True)
    parser.add_argument("--frontend-image")
    parser.add_argument("--shadi-image")
    parser.add_argument("--operator-image")
    parser.add_argument("--mcp-guard-image")
    for image in ("mediation-core", "sidecar", "wasm", "frontend", "shadi", "operator", "mcp-guard"):
        parser.add_argument(f"--{image}-digest")
    parser.add_argument("--revision", default="")
    parser.add_argument("--tag", required=True)
    parser.add_argument("--chart-version", required=True)
    return parser.parse_args()


def replace_image(values: str, name: str, repository: str, tag: str) -> str:
    if name == "operator":
        pattern = re.compile(r"(^operator:\n(?:[^\n]*\n)*?  image:\n)    repository: [^\n]+\n    tag: [^\n]+\n", re.MULTILINE)
        values, replaced = pattern.subn(lambda match: match.group(1) +
            f"    repository: {repository}\n    tag: {tag}\n", values)
        if replaced != 1:
            raise ValueError("expected exactly one operator image entry")
        return values
    pattern = re.compile(
        rf"^  {re.escape(name)}: \{{repository: [^,]+, tag: [^,]+, pullPolicy: ([^}}]+)\}}$",
        re.MULTILINE,
    )
    values, replaced = pattern.subn(
        f"  {name}: {{repository: {repository}, tag: {tag}, pullPolicy: \\1}}", values
    )
    if replaced != 1:
        raise ValueError(f"expected exactly one {name} image entry")
    return values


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
    for name in ("mediation-core", "sidecar", "wasm", "frontend", "shadi", "operator", "mcp-guard"):
        argument = name.replace("-", "_")
        repository = getattr(args, f"{argument}_image")
        digest = getattr(args, f"{argument}_digest")
        if digest and (not repository or not DIGEST.fullmatch(digest)):
            print(f"invalid {name} digest or missing repository", file=sys.stderr)
            return 2
        if repository:
            images[name] = (repository, args.tag + (f"@{digest}" if digest else ""))

    shutil.copytree(args.source, args.destination)
    values_path = args.destination / "values.yaml"
    chart_path = args.destination / "Chart.yaml"
    try:
        values = values_path.read_text(encoding="utf-8")
        for name, (repository, tag) in images.items():
            values_name = {"mediation-core": "mediationCore", "mcp-guard": "mcpGuard"}.get(name, name)
            values = replace_image(values, values_name, repository, tag)
        values_path.write_text(values, encoding="utf-8")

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

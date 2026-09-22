#!/usr/bin/env python3
"""Stage a Helm chart release with immutable GHCR image defaults."""

import argparse
import re
import shutil
import sys
from pathlib import Path


IMAGE_TAG = re.compile(r"^[0-9A-Za-z][0-9A-Za-z._-]*$")


def parse_args() -> argparse.Namespace:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source", type=Path, required=True)
    parser.add_argument("--destination", type=Path, required=True)
    parser.add_argument("--controller-image", required=True)
    parser.add_argument("--sidecar-image", required=True)
    parser.add_argument("--wasm-image", required=True)
    parser.add_argument("--tag", required=True)
    parser.add_argument("--chart-version", required=True)
    return parser.parse_args()


def replace_image(values: str, name: str, repository: str, tag: str) -> str:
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

    shutil.copytree(args.source, args.destination)
    values_path = args.destination / "values.yaml"
    chart_path = args.destination / "Chart.yaml"
    try:
        values = values_path.read_text(encoding="utf-8")
        values = replace_image(values, "controller", args.controller_image, args.tag)
        values = replace_image(values, "sidecar", args.sidecar_image, args.tag)
        values = replace_image(values, "wasm", args.wasm_image, args.tag)
        values_path.write_text(values, encoding="utf-8")

        chart = chart_path.read_text(encoding="utf-8")
        chart = replace_field(chart, "version", args.chart_version)
        chart = replace_field(chart, "appVersion", args.tag)
        chart_path.write_text(chart, encoding="utf-8")
    except ValueError as error:
        shutil.rmtree(args.destination)
        print(error, file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

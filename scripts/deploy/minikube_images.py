#!/usr/bin/env python3
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

"""Load selected images and verify they are addressable before Helm deployment.

Docker archive imports lose repository digests. Use the host Docker CLI (and its
credential helper) against Minikube's Docker engine for pinned references instead.
The environment change is confined to those subprocesses; credential files are not copied.
"""
import argparse
import json
import os
import subprocess
import sys


def canonical(reference):
    for registry in ("docker.io/", "index.docker.io/"):
        if reference.startswith(registry):
            reference = reference[len(registry):]
            return ("library/" if "/" not in reference else "") + reference
    first, slash, _ = reference.partition("/")
    if not slash or not ("." in first or ":" in first or first == "localhost"):
        return ("library/" if not slash else "") + reference
    return reference


def output(command, **kwargs):
    return subprocess.check_output(command, text=True, **kwargs)


def load(profile, references, mode, platform):
    tagged = [ref for ref in references if "@" not in ref]
    pinned = [ref for ref in references if "@" in ref]
    if tagged:
        subprocess.run(["minikube", "image", "load", "-p", profile, "--overwrite=true", *tagged], check=True)
        images = json.loads(output(["minikube", "image", "ls", "-p", profile, "--format", "json"]))
        available = {canonical(ref) for image in images for ref in image.get("repoTags", [])}
        missing = [ref for ref in tagged if canonical(ref) not in available]
        if missing:
            raise RuntimeError("image not available after Minikube import: " + ", ".join(missing))
    if not pinned:
        return
    try:
        settings = json.loads(output(["minikube", "docker-env", "-p", profile, "--shell", "none", "--output", "json"]))
        if not isinstance(settings.get("DOCKER_HOST"), str) or not settings["DOCKER_HOST"]:
            raise ValueError("missing DOCKER_HOST")
    except (subprocess.CalledProcessError, ValueError) as error:
        raise RuntimeError("digest imports require an accessible Minikube Docker runtime") from error
    node_env = os.environ.copy()
    node_env.pop("DOCKER_CONTEXT", None)  # A selected context takes precedence over DOCKER_HOST.
    for key in ("DOCKER_HOST", "DOCKER_TLS_VERIFY", "DOCKER_CERT_PATH"):
        node_env.pop(key, None)
        if settings.get(key):
            node_env[key] = settings[key]
    for ref in pinned:
        if mode == "pull":
            subprocess.run(["docker", "pull", "--platform", platform, ref], env=node_env, check=True)
        try:
            image_id = output(["docker", "image", "inspect", "--format", "{{.Id}}", ref], env=node_env).strip()
            if not image_id:
                raise ValueError("empty image ID")
        except (subprocess.CalledProcessError, ValueError) as error:
            raise RuntimeError(f"digest image not available in Minikube: {ref}; use images=pull to acquire it") from error


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--profile", required=True)
    parser.add_argument("--references", type=argparse.FileType("r"), required=True)
    parser.add_argument("--mode", choices=("local", "pull"), required=True)
    parser.add_argument("--platform", required=True)
    args = parser.parse_args()
    images = json.load(args.references)
    load(args.profile, sorted({ref for key, ref in images.items() if not key.startswith("_")}), args.mode, args.platform)


if __name__ == "__main__":
    try:
        main()
    except (RuntimeError, subprocess.CalledProcessError, ValueError) as error:
        sys.exit(str(error))

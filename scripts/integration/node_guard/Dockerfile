# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

FROM python:3.12-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends iptables iproute2 util-linux && rm -rf /var/lib/apt/lists/*

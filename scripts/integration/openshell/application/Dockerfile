# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

FROM python:3.12-slim-bookworm
COPY probe.py /opt/probe.py
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/python3", "/opt/probe.py", "serve"]
HEALTHCHECK --interval=2s --timeout=3s --retries=30 CMD ["/usr/local/bin/python3", "/opt/probe.py", "health"]

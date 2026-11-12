# syntax=docker/dockerfile:1.7
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

# Keep the published application and Observe SDK; add only demo transport and
# execution receipts. Both native adapters use the controller's POSIX fence.
ARG MAS_IMAGE
FROM ${MAS_IMAGE} AS runtime
COPY --chown=user:user . /demo-runtime
ENV PYTHONPATH=/demo-runtime PYTHONDONTWRITEBYTECODE=1
RUN test -x /bin/sh && test -x /bin/sleep
HEALTHCHECK --interval=3s --timeout=3s --start-period=15s --retries=60 \
  CMD ["/app/bin/python", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8000/ready', timeout=2)"]

FROM runtime AS envoy
CMD ["/app/bin/python", "/demo-runtime/noa_demo/execution.py"]

FROM runtime AS shadi
CMD ["/app/bin/python", "-m", "noa_demo.shadi"]

FROM runtime AS openshell
CMD ["/app/bin/python", "-m", "noa_demo.openshell"]
# OpenShell supplies role settings to the managed process, not Docker's health
# process. Each isolated sandbox runs either an agent or the native MCP server.
HEALTHCHECK --interval=3s --timeout=5s --start-period=15s --retries=60 \
  CMD ["/app/bin/python", "-c", "import socket,urllib.request; s=socket.socket(); s.settimeout(2); mcp=s.connect_ex(('127.0.0.1',8001))==0; s.close(); mcp or urllib.request.urlopen('http://127.0.0.1:8000/ready',timeout=2)"]

FROM envoy AS test-envoy
RUN /app/bin/python -m unittest discover -s /demo-runtime/tests -p test_execution.py -v \
    && /app/bin/python -m unittest discover -s /demo-runtime/tests -p test_ingress.py -v

FROM shadi AS test-shadi
RUN /app/bin/python -m unittest discover -s /demo-runtime/tests -v

FROM openshell AS test-openshell
RUN /app/bin/python -m unittest discover -s /demo-runtime/tests -p test_execution.py -v

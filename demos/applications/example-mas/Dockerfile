# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0

FROM python:3.13-slim AS dependencies
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt && pip check

FROM dependencies AS test
RUN pip install --no-cache-dir pytest==9.0.2
COPY example_mas ./example_mas
COPY tests ./tests
RUN python -m pytest -q -s -o faulthandler_timeout=45 tests

FROM dependencies AS runtime
# Native OpenShell validates the OCI workdir with a write probe as this user.
RUN groupadd --gid 65532 app && useradd --create-home --uid 65532 --gid 65532 app \
    && chown app:app /app
ENV HOME=/tmp
COPY --chown=app:app example_mas ./example_mas
USER app
EXPOSE 8000
ENTRYPOINT ["python", "-m", "example_mas"]

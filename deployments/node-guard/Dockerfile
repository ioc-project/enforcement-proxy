# syntax=docker/dockerfile:1.7
# Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
# SPDX-License-Identifier: Apache-2.0
FROM golang:1.25.9-bookworm AS build
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
ENV GOPRIVATE=github.com/cisco-eti/* GONOSUMDB=github.com/cisco-eti/*
RUN --mount=type=secret,id=github_token,required=true \
    export GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=http.https://github.com/.extraheader \
      GIT_CONFIG_VALUE_0="AUTHORIZATION: basic $(printf 'x-access-token:%s' "$(cat /run/secrets/github_token)" | base64 -w0)" && go mod download
COPY backend/ ./
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH GOMAXPROCS=2 go build -trimpath -buildvcs=false -ldflags='-s -w' -o /ioc-node-guard ./cmd/ioc-node-guard
FROM python:3.12-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends iptables && rm -rf /var/lib/apt/lists/*
COPY --from=build /ioc-node-guard /usr/local/bin/ioc-node-guard
COPY deployments/node-guard/install.py /usr/local/libexec/ioc-node-guard-install.py
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
USER 65534:65534
ENTRYPOINT ["/usr/local/bin/ioc-node-guard"]

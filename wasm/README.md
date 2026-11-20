<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Traceparent Wasm extension

A Rust Proxy-Wasm extension used before the IoC Enforcement Proxy Go filter.
The implemented `ioc-traceparent` crate builds to `wasm32-unknown-unknown`.
It supplies header correlation only; it has no CF client, disposition handling,
audit delivery or trace exporter.

## Configuration and composition

- Default/`inject` mode adds a missing `traceparent` only when it can derive a
  valid trace ID from `x-request-id`. It leaves existing carriers unchanged.
  This mode supports the standalone legacy Envoy composition.
- `preserve` mode makes no header changes, including when `traceparent` is absent.
  Controller-generated Compose gateways use this mode with application-owned carriers.
  Operator-managed Istio chains also use this mode, then the native active-span header
  bridge, the Go filter and the router. Go consumes and strips the bridge headers;
  the router propagates the HCM tracer's actual carrier and sampling flags.

Plugin configuration accepts `inject`, `preserve`, or JSON such as
`{"mode":"preserve"}`. Empty configuration selects injection; malformed or unknown
configuration is rejected. Native Observe activity references remain
application-owned and distinct from transport correlation.

CF supplies dispositions, which the Go mediation filter applies. This extension
makes no policy decisions. Full CF tracing remains deferred; see
[architecture](../docs/architecture.md) and the
[Istio bridge regression](../scripts/README.md#istio-active-span-bridge-regression).

## Build

`deployments/docker/Dockerfile.traceparent-wasm` builds the crate and packages
`ioc_traceparent.wasm` in an installer image. Compose and Kubernetes mount the
installed artifact read-only for Envoy. The installation controller owns its
placement and mode in generated filter chains.

The original plugin shape follows `../ioc-proxy/wasm/traceparent_injector`.
This artifact remains Envoy-native; it does not install that repository's
`WasmPlugin` packaging or eBPF components.

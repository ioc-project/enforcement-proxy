<!--
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
-->

# Onboard your agent

Running instrumented Python, LangChain or LangGraph agents in a shared
process? Start with the [one-file Python quickstart](python.md) for cooperative
Envoy. For **experimental OpenShell**, choose the
[one-file guide](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#openshell-with-one-yaml)
for [Docker Compose](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/openshell-compose.yaml)
or [Kubernetes](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/openshell-kubernetes.yaml).
Use one identity per native workload. Keep the authenticated gateway for
Docker or the qualified Agent Sandbox installation for Kubernetes.
Use [one-file onboarding](#one-file-onboarding) for native deployments. The v1 installer remains available for separate input files.

Use the [setup CLI](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md)
to connect an existing MAS to **Envoy** or **experimental OpenShell**. CF setup stays in
the [CF quickstart](https://ioc-project.github.io/cognition-fabric/getting-started/quickstart/).

## Prerequisites

- A reachable CFN enforcement endpoint and a configured CE. Bring complete
  canonical IDs or register a new MAS in a workspace already bound to the CFN.
- Supported HTTP application connections and activity metadata below. Arbitrary
  agents are not automatically compatible; existing instrumentation or a wrapper
  must supply these inputs. The proxy does not publish pre-decision evidence.
- Qualified images and registry access; Docker with Compose, or kubectl and Helm.

| Deployment | Prepare before enrollment |
|---|---|
| Envoy / Docker | Linux images with `/bin/sh`, `/bin/sleep`, `/bin/readlink`, private PID namespaces and an effective healthcheck. HTTP clients must consume the generated TLS settings below. |
| Envoy / Kubernetes | Istio/CNI, enforced NetworkPolicy, telemetry provider and qualified release bundle. **Install and qualify the [node guard](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/node-guard/README.md#installation-inputs)**, including signing Secret, public key, immutable artifacts, CNI and DNS settings. |
| OpenShell / Docker | Compatible sandbox kernel and an **existing authenticated gateway on the same Docker daemon**, trust files and middleware registration. Same Linux tools/readiness requirements; no custom application mounts or shared network/PID namespaces; one replica per MCP server. |
| OpenShell / Kubernetes | Containerd with Strict supplemental-group support, installed Agent Sandbox controller/CRDs and qualified NetworkPolicy enforcement. Supply digest-pinned client/middleware images; the controller provisions gateway trust. See [native prerequisites](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/helm/ioc-enforcement-proxy/operator.md#experimental-native-openshell). |

## Install the CLI

Install [ioc-proxy-cli from PyPI](https://pypi.org/project/ioc-proxy-cli/)
with Python 3.10 or newer on Linux or macOS.

```sh
python3 -m venv .venv
. .venv/bin/activate
python3 -m pip install ioc-proxy-cli
```

## One-file onboarding

Start with the [Compose example](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/ioc.yaml)
or the [portable profiles](https://github.com/ioc-project/enforcement-proxy/blob/main/demos/README.md#other-targets).
Match names to actual services or Deployments. Keep the application's connection
settings and instrumentation described below. Choose one identity mode.

| Mode | YAML | Shell |
| --- | --- | --- |
| Existing MAS | `mas.mode: existing`, `mas.id` and every member ID. Omit `ce`. | Set `IOC_CF_ENFORCEMENT_ADDRESS` to a host and port the proxy can reach. |
| Register a MAS | `mas.mode: register`, member names and either `fabric.cfn_name` or `fabric.cfn_id`. Optional `ce.address` selects an online engine for association. | Also set `IOC_CF_MANAGEMENT_URL` and, if required, `IOC_PROXY_CLI_TOKEN`. |

Once the application and external CF are ready, use the same file for each step.

```sh
ioc-proxy-cli doctor -f ioc.yaml
ioc-proxy-cli compatibility -f ioc.yaml
ioc-proxy-cli plan -f ioc.yaml
ioc-proxy-cli up -f ioc.yaml
ioc-proxy-cli status -f ioc.yaml
```

Inspect a mediated request in the CF audit. Retire with `ioc-proxy-cli down -f ioc.yaml`.
Keep `.ioc-proxy-cli/` for subsequent runs. The CLI leaves CF, SCOPE and CE running.
If you previously used managed services, follow the [migration guide](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/README.md#migrating-an-older-installation)
before upgrading.

## Application environment

Set only the connections your agent uses, in its Compose environment or Kubernetes
workload. The application must read these settings; the controller derives routes
from them, not from arbitrary environment variables or observed traffic.

| Variable | Value |
|---|---|
| `A2A_HTTP_URLS` | JSON map of peer aliases to base URLs, e.g. `{"credit":"http://credit:8082"}`; sends use `/message:send` or `/message:stream`. |
| `MCP_SERVER_URL` | MCP HTTP endpoint, e.g. `http://tools:3000/mcp`. Honor generated `MCP_CONTROL_URL` if the client separates control traffic. |
| `AI_GATEWAY_BASE_URL` or `OPENAI_BASE_URL` | Model API base URL, e.g. `https://models.example/v1`; the selected call is `/chat/completions`. Declare its canonical provider ID in `external_destinations`. |

URLs require a scheme and must not contain credentials, query or fragment. Local
peers must resolve to declared workloads. Envoy Kubernetes needs visible HTTP, not
opaque HTTPS; external HTTPS providers require the explicit
[TLS-origination configuration](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/adapter-setup.md#agent-bypass-boundary).

**Docker Envoy:** the controller supplies `HTTP_CA_FILE`, `HTTP_CERT_FILE` and
`HTTP_KEY_FILE`. Configure your HTTP client to use that CA and client certificate/key;
these are application conventions, not automatically recognized by every library.

**Activity metadata is required, not just HTTP connectivity:**

| Call | Required carrier |
|---|---|
| A2A | `message.metadata.observe.traceparent` (REST), or `params.metadata.observe.traceparent` (supported JSON-RPC shape). |
| MCP `tools/call` | `params._meta.traceparent`. |
| Model HTTP | HTTP `traceparent`; Envoy can also use its qualified Istio transport bridge when absent. |

An HTTP header alone does not replace the A2A/MCP carriers. Application-owned
evidence must be queryable by CF/CE before evaluation; see the
[evidence contract](https://github.com/ioc-project/enforcement-proxy/blob/main/docs/specs/tracing-contract.md#application-scope-evidence-path).

## Proxy configuration

The remaining commands use the **v1 installer**. Skip this step for v2. For v1, run `ioc-proxy-cli --config setup.yaml init` and complete the following inputs.

| File | Configure |
|---|---|
| `setup.yaml` | `adapter: envoy` or `openshell`; `infra: docker-compose` or `kubernetes`; `platform.mode: external`; `platform.cf_address: cfn.example.internal:9003` (reachable from adapters). Select your native Compose files/project or Kubernetes context/namespaces and values file. |
| `identities.yaml` | Canonical MAS, agent, MCP and provider IDs with exact workload references. Select it with `mas.identity_file`. |
| `runtime.env` (Docker) | Proxy environment below; select with `proxy.env_file`. Start from the [runtime sample](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/integration.env.sample). |
| `proxy-values.yaml` (Kubernetes) | Same environment under `operator.runtime`, plus the [adapter installation prerequisites](https://github.com/ioc-project/enforcement-proxy/blob/main/cli/examples/proxy-values.yaml). Select with `proxy.values_file`. |

```dotenv
ENFORCEMENT_FAILURE_POSTURE=fail_closed
CF_ENFORCEMENT_TIMEOUT=2s
CF_ENFORCEMENT_ALLOW_PLAINTEXT=false
MAX_MEDIATED_BODY_BYTES=1048576
AUDIT_CAPTURE_MAX_BYTES=65536
AUDIT_REDACT_PATTERNS=["(?i)token=[^&\\s]+"]
AUDIT_QUEUE_CAPACITY=256
AUDIT_RPC_TIMEOUT=2s
```

These are starter limits; adjust redaction and deadlines for your deployment.
For private CF trust/mTLS, configure `CF_ENFORCEMENT_TLS_CA_FILE`,
`CF_ENFORCEMENT_TLS_CERT_FILE` and `CF_ENFORCEMENT_TLS_KEY_FILE` with files mounted
inside the adapter. See [CF connection settings](../integration.md#connecting-to-cfn).
The CLI sets `CF_ENFORCEMENT_ADDRESS` from **`platform.cf_address`**, overriding the
runtime env/Helm value. It also derives Docker `RUNTIME_ADAPTER` from `adapter`.

### OpenShell Docker additions

Add these to `runtime.env`; the generic installer **does not bootstrap gateway trust**:

| Variable | Value |
|---|---|
| `OPENSHELL_GATEWAY`, `OPENSHELL_GATEWAY_ENDPOINT`, `OPENSHELL_GATEWAY_ID` | Existing gateway alias, reachable HTTPS endpoint and signing issuer ID. |
| `OPENSHELL_CLI_CONFIG_DIRECTORY` | Absolute XDG root containing `openshell/gateways/<gateway>/mtls/{ca.crt,tls.crt,tls.key}`. |
| `OPENSHELL_GATEWAY_PUBLIC_KEY_FILE` | Absolute path to the gateway's Ed25519 public key. |
| `OPENSHELL_MIDDLEWARE_TLS_DIRECTORY` | Absolute directory containing middleware `tls.crt` and `tls.key`. |
| `OPENSHELL_MIDDLEWARE_NAME`, `OPENSHELL_MIDDLEWARE_AUDIENCE` | Match the registration; defaults `ioc-mediation` and `urn:ioc:openshell:mediation`. |
| `OPENSHELL_MIDDLEWARE_IMAGE` | Qualified middleware image. |

The gateway registration must target this middleware's TLS endpoint and require
the authenticated request binding. See the [Docker gateway requirements](https://github.com/ioc-project/enforcement-proxy/blob/main/deployments/compose/enforcement-proxy-runtime/README.md#openshell-docker-profile).

## Start and check

```sh
ioc-proxy-cli --config setup.yaml doctor
ioc-proxy-cli --config setup.yaml compatibility
ioc-proxy-cli --config setup.yaml plan
ioc-proxy-cli --config setup.yaml up
```

For Kubernetes, add `--input-file rendered-application.yaml` to compatibility, or
declare `proxy.application_files`. Inputs are read locally. `blocked` lists changes
required before enrollment; `needs-verification` lists candidate routes and
obligations configuration alone cannot establish. New CLI installations repeat
this check before enrollment and stop on known blockers.

Send an allowed request and a CE-denied request. Check the destination executed only
the allowed request, then inspect CF's audit records. `Active` or a successful
`doctor` is not proof of enforcement; use [adapter qualification](noa.md#qualify-an-adapter)
for the repository's controlled tests.

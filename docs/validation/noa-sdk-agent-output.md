# A2A response authorization qualification

## NOA Compose with the typed CF contract, 2026-12-09

The live run used proxy `2333b883`, CFN `c5bf267d` and a local Demo CE image built
from [CF #201](https://github.com/ioc-project/cognition-fabric/pull/201) at
`3f2aaa5e`. The SDK and application images stayed fixed.

| Moderator → Schedule Agent | Specialist executions | Moderator outcome |
|---|---:|---|
| Request and response allowed | 1 | HTTP 200 with result |
| Request blocked | 0 | HTTP 403 |
| Response blocked | 1 | HTTP 403 with enforcement error only |
| Response allowed after restoring the same CE policy | 1 | HTTP 200 with result |

The blocked session contained a Schedule Agent `topology.node.completed` event with
`agent.output`. The allowed session also contained `a2a.message.completed`. Two
overlapping allowed calls had distinct SDK event IDs and independently linked
request and response audits. The full demo verifier covered three specialists, MCP,
LLM, CFN and SCOPE outages and recovery, and read back 66 CFN audit records.

Local evidence under `integration-results/noa/noa-response-gates-c0f134a7-fc9f-4165-bbe7-25292f264cb3/`
includes `evidence.json`, `sdk-event-counts.json` and `concurrent.json`. A published CE
and a live qualification of that exact image are required before enabling a demo by default.

## Native Envoy barrier

The required Envoy integration suite runs `make integration-response` after the
composition test. Real Envoy holds upstream headers and body while the controlled CF
fixture keeps the response decision pending. Nine checks cover ALLOW, BLOCK, timeout,
upstream informational headers and four overlapping decisions. Each checks for zero
downstream bytes before a decision. The HTTP 103 negative control exercises the same
socket detector against the fixture directly. CI retains `integration-results/noa/noa-response-barrier-*/evidence.json`.

## Historical campaigns

These local artifacts under `integration-results/` describe the specific profile
and revision tested. The November Minikube and Example MAS results predate the typed contract.

| Campaign | Evidence |
|---|---|
| NOA Compose with SDK output, November | `noa/sdk-output-concurrent-8be71c3176dc47d08b45b87ff614015e/` (eight mixed decisions) and `noa/sdk-output-timeout-472e2da124e24fe8ab86eb8b810fc03b/` (100 ms timeout and recovery) |
| NOA Minikube, ADR 0052, both physical hops | `noa-mini-kube-response-gates-d73dc09982cc41ee8fc9ddd19f46cfdd/evidence.json` |
| Example MAS Compose, ADR 0052 | `sample-response-20261127/gates-compose-da4e5161c2db4fe4973b007821be4dc4.json` |
| Example MAS Minikube, ADR 0052 | `sample-response-20261127/gates-minikube-064d5c75e0ba422a8458bab041b7ecf2.json` |

See [ADR 0052](../decisions/0052-envoy-a2a-json-response-delivery.md) for the original
design and [ADR 0053](../decisions/0053-sdk-agent-output-response-authorization.md)
for SDK output authorization.

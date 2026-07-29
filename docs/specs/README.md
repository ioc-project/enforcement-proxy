# Specs

Specifications for the initial behavior of the enforcement proxy. These stay high-level and
describe **what** the proxy must do; byte-level contracts and implementation detail arrive
with the code.

## Index

| Spec | Scope |
|------|-------|
| [`traffic-paths.md`](traffic-paths.md) | What the proxy mediates — L9 conversations and tool calling — the in-scope HTTP paths, and delegated vs. transparent interception. |
| [`enforcement-rules.md`](enforcement-rules.md) | The mediate → submit → `Disposition` → apply loop, and the semantics of `allow` / `block` / `modify` / `inject`. |
| [`request-log.md`](request-log.md) | The structured, auditable record produced for every mediated item, including the submitted and applied forms. |
| [`ce-grpc-contract.md`](ce-grpc-contract.md) | The three Cognition Fabric API tiers and the `ioc.ce.v1` contract beneath the Enforcing tier. |

See also the tracked [decisions](../decisions/README.md) for the rationale behind these.

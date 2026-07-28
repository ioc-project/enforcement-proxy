# Specs

Specifications for the initial behavior of the enforcement proxy. These stay high-level and
describe **what** the proxy must do; byte-level contracts and implementation detail arrive
with the code.

## Index

| Spec | Scope |
|------|-------|
| [`traffic-paths.md`](traffic-paths.md) | The four protected MAS paths and delegated vs. transparent interception. |
| [`request-log.md`](request-log.md) | The structured, auditable record produced for every intercepted request. |
| [`enforcement-rules.md`](enforcement-rules.md) | The initial simple local allow/block rule and denial behavior. |
| [`ce-grpc-contract.md`](ce-grpc-contract.md) | Pointer-spec for the `ioc.ce.v1` Cognition Engine gRPC contract. |

See also the tracked [decisions](../decisions/README.md) for the rationale behind these.

# NVIDIA OpenShell contracts

Unmodified `proto/extension.proto` and `proto/supervisor_middleware.proto` from
NVIDIA/OpenShell v0.1.6, commit
`ac7f615cd12d5cc49cb16eb1f5f10ffeb1e90f47`, Apache-2.0 (see LICENSE).

The local Buf managed configuration supplies Go package options without editing
upstream sources. Run `make openshell-proto-generate` from the repository root.
Generated files are committed; no sibling checkout or upstream source build is
required. Regeneration uses the same pinned tooling as the proxy API.

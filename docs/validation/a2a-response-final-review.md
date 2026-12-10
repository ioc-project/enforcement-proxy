# A2A response authorization review

## Fixes — 2026-12-03

The review identified demo defaults using legacy CE rules and over-decoding of
JSON strings in the Demo CE. The CE now decodes one SDK string wrapper. Response
authorization is opt-in in all four demo templates. Existing owner configurations
retain explicit selections.

The [qualification record](noa-sdk-agent-output.md) covers the typed contract,
the local CE revision, the native Envoy barrier and earlier runs.

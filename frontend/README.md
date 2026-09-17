# frontend/

Unimplemented explorer/admin UI target. The prototype evidence source is the controller's read-only
HTTP audit BFF, not an implemented per-pod admin or operator-aggregator API.

The initial UI should show returned disposition, applied outcome, upstream state, available
identity and bounded/redacted capture. Reasons and deciding-CE identity may be absent because CF
does not currently provide them. Expose journal-loss limitations; do not imply every interaction
has a durable record. Full traces, modification diffs and injection attribution are future surfaces.
A UI on a separate demo branch is not this explorer implementation.

See [request log](../docs/specs/request-log.md) for authoritative fields. No frontend framework
or production UI capability is established by this placeholder.

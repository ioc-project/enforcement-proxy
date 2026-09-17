# backend/bpf/

Retired placeholder inherited from the legacy layout. No source or runtime lives here.
[ADR 0018](../../docs/decisions/0018-the-proxy-is-a-passive-consumer-of-ebpf-signal.md) excludes
shipping a privileged loader/propagator DaemonSet. Optional consumption of externally produced
signals remains deferred. eBPF is not a mediation adapter or a prerequisite to enforcement.

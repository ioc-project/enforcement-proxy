# Native process containment

Rafael approved implementing a node protection component on 2026-11-18.

A chained CNI executable installs private per-netns IPv4 and IPv6 filter chains before
returning ADD. Untrusted application processes cannot administer networks or take the
trusted transport UID. Rules admit only transparent Envoy outbound TCP and pinned DNS,
or no initiated application network at all for SHADi IPC-only mode. Replies to accepted
connections are bounded by conntrack. Inbound traffic admits only the protected proxy
or authenticated transport ports, plus explicit operational health. Loopback is subject
to the application OUTPUT fence; proxy admin, Pod IP, local-node IP, metadata, UDP,
QUIC and non-IP socket capabilities are not alternate exits.

The node signs a receipt binding Pod UID, namespace, configuration generation, netns
inode and exact policy. A trusted init container verifies this signature and its actual
netns before application execution. Missing CNI, unavailable Kubernetes API, invalid
identity/artifact, failed firewall installation or missing/forged/stale receipt block
startup. No app token or signing secret is projected. Controller admission independently
checks the receipt; readiness/config_dump alone are insufficient. Existing kernel rules
remain on proxy/controller loss. Trusted root/node administrators remain outside scope.

The installer only manages an explicitly selected CNI conflist and dedicated host paths;
there is no change to a running cluster during development. Chain ordering, actual UID
separation, namespace reuse and IPv6 must be tested using isolated Linux fixtures.
Kubernetes qualification additionally needs a dedicated live cluster campaign.

SHADi IPC-only containment blocks direct provider calls; adding an HTTP provider mediator
is separate coverage, never inferred from a SLIM allow. The cooperative legacy profile
remains explicitly distinguishable. OpenShell retains its native sandbox enforcement;
expand actual negative probes before making any new live claim.


## Implementation ruling

Ruling: a CNI receipt alone is insufficient while Istio may initially serve router-only
listeners. Keep inbound 15006 and outbound 15001 behind a closed kernel gate. A private
NET_ADMIN helper and supervised proxy instance implement closed ACK before child start,
strict active-config validation before open, and close on control-session loss. A baked-in
Go dispatcher preserves istio-validation before tools/profile mounts exist. Only approved
transport/helper processes see the private socket; app PVC/CSI socket-capable storage is
unsupported. Native platform acceptance remains distinct from kernel fixture checks.

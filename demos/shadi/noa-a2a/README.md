# NOA Internal A2A Delegation

The existing white-box NOA sample governs moderator -> schedule_agent delegation.
Its proposal publisher creates and exposes the exact held A2A activity in OXP.
A private socket sends that item to the trusted noa-moderator host, which uses
upstream SHADi AgentVerifier and sends directly to noa-schedule-agent over SLIM.
The receiver verifies identity/destination and invokes the existing Python
schedule executor through another private socket.

Other itinerary/concierge routes retain their ordinary SLIM routing node and
remain ungoverned. That node is not an enforcement relay. The governed schedule
handler is not registered on it, and schedule sends have no direct fallback.

## Run

Start the real CF/OXP/controller stack with one of the other demos first and
build `ioc-demo-shadi-host:dev` and `ioc-enforcement-shadi-verifier:dev`.
Provide the existing NOA sample source and CF environment:

```sh
export NOA_SAMPLE_SOURCE=/absolute/path/oxp-sample-apps/noa-trip-planner-a2a
export DEMO_CFN_ENV_FILE=/absolute/path/ioc-scale-cf-deployment/.env
# Set these to the running shared Compose project's volume/network names:
export DEMO_STATE_VOLUME=ioc-scale-cf-deployment_demo-state
export DEMO_FABRIC_NETWORK=ioc-scale-cf-deployment_default
make demo-noa-a2a-up
make demo-noa-a2a-test
make demo-noa-a2a-qualify
make demo-noa-a2a-fail-closed
make demo-noa-a2a-down
```

NOA remains at http://localhost:18095. Controller defaults to `controller:8081`
on the shared network; override `DEMO_CONTROLLER_ADDRESS` for an existing stack.
OXP/OTLP internal addresses are configurable with `DEMO_OXP_URL` / `DEMO_OTLP_URL`.
Generated local credentials stay in ignored `.local/credentials`.

## Explicit Limits

No external receiver CF gate. Replies are sender observations. No universal
containment: NOA is the existing white-box process, not a newly sandboxed MAS.
LLM and other tool routes remain outside coverage. The real CF/OXP qualification
checks activity identity, deterministic CE rules and independent schedule
execution counters; OXP failure must prevent submission and CF failure must
prevent execution.

## Verified Local Results - 2026-10-06

The previous relay results are historical, not sender-verifier qualification.
The migrated overlay builds against the real sample and its tests pass; full
real CF/OXP/LLM qualification is still pending.

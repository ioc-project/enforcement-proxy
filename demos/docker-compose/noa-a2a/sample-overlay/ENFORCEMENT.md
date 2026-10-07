# Schedule-only hosted enforcement overlay

The proxy owns this overlay and applies it to the unmodified upstream sample at
build time. See the [profile guide](../README.md) for startup and qualification.

With `A2A_ENFORCE_SCHEDULE=true`, only `schedule_agent` uses the private UDS
source host, hosted SHADi sender/receiver authorization and private schedule callback.
No native schedule listener is registered. Context/host failure never falls back
to the native route. Other specialists retain their existing native transport.

Ingress establishes a valid workflow parent; the host publishes a canonical
child activity with the Python OTel SDK before authorization. Both hook records
carry that activity reference, not proof of execution. The callback preserves it;
the counter increments at actual specialist invocation. NOA and callbacks are
trusted processes, not sandboxed workers. Observe auto-export is disabled in this
profile; proposed message export is explicit and bounded.

`/ask` retains the real moderator/specialists. `/qualification/ask` deterministically
selects the same tool; `/stats` provides independent invocation evidence. Blocks and
unavailable dependencies cause zero protected execution. MCP, other specialists
and LLM networking are outside this protected boundary.

The native compatibility pins remain separate from hosted Rust SLIM 2.3.0.
Synthetic train data and a literal filename deny rule do not qualify production
authorization. Raw proposed content is local-demo evidence only.

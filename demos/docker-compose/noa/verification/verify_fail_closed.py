#!/usr/bin/env python3
"""Inject failures only in this isolated profile; restore it even on failure."""
import json
import os
import subprocess
import time
import uuid
import verify


def compose(override=None):
    adapter = verify.selected_adapter()
    args = verify.compose_command(adapter)
    if override:
        if override not in ("oxp", "cfn"):
            raise ValueError("outage must be oxp or cfn")
        suffix = ".envoy" if override == "cfn" and adapter == "envoy" else ""
        override_file = str(verify.Path(__file__).resolve().parents[1] / "compose" / f"{override}-unavailable{suffix}.yaml")
    env = dict(os.environ)
    env.pop("DEMO_COMPOSE_OVERRIDE", None)
    if override:
        env["DEMO_COMPOSE_OVERRIDE"] = override_file
    subprocess.run(args + ["up", "-d", "--no-deps", "--force-recreate", "noa", verify.enforcement_service(adapter)], cwd=verify.ROOT, env=env, check=True)
    verify.ready()


def main():
    adapter = verify.selected_adapter()
    run = "fail-closed-" + str(uuid.uuid4())
    out = verify.ROOT / "integration-results/noa" / run
    out.mkdir(parents=True)
    evidence = {"run_id": run, "adapter": adapter, "passed": False, "beats": []}
    try:
        for failure in ("oxp", "cfn"):
            compose(failure)
            before = verify.request("/stats")[1]["schedule_agent_executions"]
            known = {r["auditRecordId"] for r in verify.records()}
            query = "Read Celestia schedule Reference " + run + "-" + failure
            start = time.monotonic()
            status, response = verify.request("/qualification/ask", {"question": query})
            delta = verify.request("/stats")[1]["schedule_agent_executions"] - before
            beat = {"failure": failure, "status": status, "response": response, "execution_delta": delta, "elapsed_seconds": time.monotonic()-start}
            evidence["beats"].append(beat)
            assert status == 503 and delta == 0, beat
            if failure == "oxp":
                assert beat["elapsed_seconds"] < 10, beat
                assert not verify.fresh_records(known), "OXP failure produced internal audit evidence"
            else:
                for _ in range(40):
                    found = verify.fresh_decisions(known, adapter)
                    if found:
                        break
                    time.sleep(.25)
                assert len(found) == 1
                beat["audit"] = found[0]
                beat.update(verify.correlate(found[0], "outage"))
                assert found[0].get("degradationReason"), found[0]
            print(f"{failure} unavailable: HTTP {status}; schedule +{delta}", flush=True)
        evidence["passed"] = True
    finally:
        try:
            compose()
        except Exception:
            evidence["passed"] = False
            raise
        finally:
            (out / "evidence.json").write_text(json.dumps(evidence, indent=2)+"\n")
            print("Evidence:", out / "evidence.json", flush=True)


if __name__ == "__main__":
    main()

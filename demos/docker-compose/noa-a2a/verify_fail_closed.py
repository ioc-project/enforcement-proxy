#!/usr/bin/env python3
"""Inject failures only in this isolated profile; restore it even on failure."""
import json
import subprocess
import time
import uuid
import verify


def compose(override=None):
    args = ["docker", "compose", "-f", "demos/docker-compose/noa-a2a/compose.yaml"]
    if override:
        args += ["-f", "demos/docker-compose/noa-a2a/" + override + "-unavailable.yaml"]
    subprocess.run(args + ["up", "-d", "--no-deps", "--force-recreate", "noa", "bridge"], cwd=verify.ROOT, check=True)
    verify.ready()


def main():
    run = "fail-closed-" + str(uuid.uuid4())
    out = verify.ROOT / "integration-results/noa-a2a" / run
    out.mkdir(parents=True)
    evidence = {"run_id": run, "passed": False, "beats": []}
    try:
        for failure in ("oxp", "cfn"):
            compose(failure)
            before = verify.request("/stats")[1]["schedule_agent_executions"]
            query = "Read Celestia schedule Reference " + run + "-" + failure
            start = time.monotonic()
            status, response = verify.request("/qualification/ask", {"question": query})
            delta = verify.request("/stats")[1]["schedule_agent_executions"] - before
            beat = {"failure": failure, "status": status, "response": response, "execution_delta": delta, "elapsed_seconds": time.monotonic()-start}
            evidence["beats"].append(beat)
            assert status == 503 and delta == 0, beat
            if failure == "oxp":
                assert beat["elapsed_seconds"] < 10, beat
                assert not [r for r in verify.records() if query in verify.base64.b64decode(r.get("submittedForm", {}).get("body", "")).decode()]
            else:
                for _ in range(40):
                    found = [r for r in verify.records() if query in verify.base64.b64decode(r.get("submittedForm", {}).get("body", "")).decode()]
                    if found:
                        break
                    time.sleep(.25)
                assert len(found) == 1
                beat["audit"] = found[0]
                assert found[0]["upstreamInvocation"] == "UPSTREAM_INVOCATION_STATE_NOT_CALLED"
            print(f"{failure} unavailable: HTTP {status}; schedule +{delta}", flush=True)
        evidence["passed"] = True
    finally:
        compose()
        (out / "evidence.json").write_text(json.dumps(evidence, indent=2)+"\n")
        print("Evidence:", out / "evidence.json", flush=True)


if __name__ == "__main__":
    main()

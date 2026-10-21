#!/usr/bin/env python3
"""Check the rendered Compose configuration against the demo's contract with the CF stack.

Reads `docker compose config --format json` on stdin and the contract path as the argument. Lists every
violation and exits 2, or prints nothing and exits 0. Standard library only.
"""
import json
import sys


def violations(contract, config):
    services = config.get("services", {})
    problems = []
    for name in contract["services"]:
        if name not in services:
            problems.append("service %s is missing from the CF stack" % name)
    for name, expected in contract["listens"].items():
        service = services.get(name)
        if service is None:
            continue
        # Published or exposed container ports; the demo reaches these over the Compose network.
        known = {int(p["target"]) for p in service.get("ports", [])} | {int(p) for p in service.get("expose", [])}
        for port in expected:
            if port not in known:
                problems.append("%s no longer publishes or exposes container port %d" % (name, port))
    for name, port in contract["host_ports"].items():
        service = services.get(name)
        if service is None:
            continue
        published = {str(p.get("published")) for p in service.get("ports", [])}
        if str(port) not in published:
            problems.append("%s no longer publishes host port %d" % (name, port))
    for name, expected in contract["profiles"].items():
        service = services.get(name)
        if service is not None and not set(expected) <= set(service.get("profiles", [])):
            problems.append("%s is no longer in profile %s" % (name, ",".join(expected)))
    for name, expected in contract["environment"].items():
        service = services.get(name)
        if service is None:
            continue
        env = service.get("environment", {})
        wrong = {k: env.get(k) for k, v in expected.items() if env.get(k) != v}
        if wrong:
            hint = contract.get("environment_hint", {}).get(name, "")
            problems.append("%s environment %s differs from %s%s" % (name, wrong, expected, "; " + hint if hint else ""))
    return problems


def main(argv):
    if len(argv) != 2:
        sys.exit("usage: check_cf_contract.py CONTRACT < compose-config.json")
    with open(argv[1]) as handle:
        contract = json.load(handle)
    rendered = sys.stdin.read()
    if not rendered.strip():
        return 0  # nothing rendered (a stubbed docker in the launcher's tests): nothing to check against
    problems = violations(contract, json.loads(rendered))
    if problems:
        print("The CF stack no longer matches what the demo assumes (%s):" % argv[1], file=sys.stderr)
        for problem in problems:
            print("  - " + problem, file=sys.stderr)
        print("Fix the CF .env or checkout, or update the contract and the demo together.", file=sys.stderr)
        return 2
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))

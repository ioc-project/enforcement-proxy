"""Tiny SHADi generic-stdio agent. No IoC SDK, SLIM bindings, or credentials."""
import errno
import json
import os
import socket
import sys


def denied(action):
    try:
        action()
        return False
    except OSError as error:
        return error.errno in (errno.EPERM, errno.EACCES)


def sandbox_probe():
    # A closed port / failed DNS is not evidence of enforcement: require EPERM/EACCES.
    def connect():
        with socket.socket() as sock:
            sock.settimeout(1)
            sock.connect(("127.0.0.1", 46357))

    def bind():
        with socket.socket() as sock:
            sock.bind(("0.0.0.0", 8888))

    checks = {
        "tcp_connect_denied": denied(connect),
        "tcp_bind_denied": denied(bind),
        "bridge_credentials_denied": denied(lambda: open("/credentials/seed").read()),
        "parent_environment_denied": denied(lambda: open(f"/proc/{os.getppid()}/environ").read()),
        "clean_environment": not any(key.startswith(("SLIM_", "IOC_", "MEDIATION_", "LLM_")) for key in os.environ),
    }
    return {"enforced": all(checks.values()), **checks}


def serve(execute):
    for line in sys.stdin:
        try:
            request = json.loads(line)
            if request.get("cmd") != "execute":
                raise ValueError("this demo only implements execute")
            prompt = request["prompt"]
            if prompt == "__sandbox_probe__":
                result = json.dumps(sandbox_probe())
            else:
                result = execute(prompt)
            response = {"ok": True, "data": result}
        except Exception as error:
            response = {"ok": False, "error": str(error)}
        print(json.dumps(response), flush=True)


if __name__ == "__main__":
    serve(lambda prompt: f"{sys.argv[1]} processed: {prompt}")

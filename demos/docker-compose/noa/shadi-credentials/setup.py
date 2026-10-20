"""Disposable development mTLS/DID identities; never run in an agent sandbox."""
import json
import os
from pathlib import Path
import secrets
import subprocess

ROOT = Path("/output")


def openssl(*args):
    subprocess.run(["openssl", *map(str, args)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def main():
    agents = json.loads(os.environ["DEMO_HOSTS"])
    routes = json.loads(os.environ["DEMO_ROUTES"])
    dns_suffix = os.environ.get("DEMO_HOST_DNS_SUFFIX", "")
    mas = Path("/demo-state/mas-id").read_text().strip()
    ROOT.mkdir(parents=True, exist_ok=True)
    if not (ROOT / "ca.crt").exists():
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "30", "-subj", "/CN=IoC local sender demo", "-keyout", ROOT / "ca.key", "-out", ROOT / "ca.crt")
        (ROOT / "ca.key").chmod(0o600)
    identities = {}
    for name in agents:
        directory = ROOT / name
        directory.mkdir(exist_ok=True)
        seed = directory / "seed"
        if not seed.exists():
            seed.write_text(secrets.token_hex(32))
        seed.chmod(0o600)
        did = subprocess.check_output(["ioc-shadi-host", "identity", name, str(seed)], text=True).strip()
        identities[name] = did
        (directory / "did").write_text(did)
    for name in [*agents, "verifier"]:
        directory = ROOT / name
        directory.mkdir(exist_ok=True)
        dns = "enforcement-shadi-verifier" if name == "verifier" else name + dns_suffix
        certificate = directory / "client.crt"
        matching_dns = certificate.exists() and subprocess.run(
            ["openssl", "verify", "-CAfile", str(ROOT / "ca.crt"), "-verify_hostname", dns, str(certificate)],
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode == 0
        if not matching_dns:
            openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", f"/CN={name}", "-keyout", directory / "client.key", "-out", directory / "request.csr")
            ext = directory / "extensions.cnf"
            ext.write_text(f"subjectAltName=DNS:{dns},URI:spiffe://ioc.demo/host/{name}\nextendedKeyUsage=serverAuth,clientAuth\n")
            openssl("x509", "-req", "-in", directory / "request.csr", "-CA", ROOT / "ca.crt", "-CAkey", ROOT / "ca.key", "-CAcreateserial", "-days", "30", "-extfile", ext, "-out", directory / "client.crt")
        (directory / "ca.crt").write_bytes((ROOT / "ca.crt").read_bytes())
        (directory / "client.key").chmod(0o600)
        if name in agents:
            (directory / "members").write_text(",".join(identities.values()))
            config = {
                "local_agent": name, "slim_name": f"ioc/demo/{name}", "listen": "0.0.0.0:46357",
                "credentials": "/credentials", "authorization_url": "https://enforcement-shadi-verifier:8443/evaluate",
                "preconnect": sorted({destination for source, destination in routes if source == name}),
                "peers": {peer: {"did": did, "slim_name": f"ioc/demo/{peer}", "endpoint": f"https://{peer}{dns_suffix}:46357"} for peer, did in identities.items() if peer != name},
            }
            (directory / "host.json").write_text(json.dumps(config, indent=2))
    config = {
        "hosts": [{"certificate_uri": f"spiffe://ioc.demo/host/{name}", "mas_id": mas, "agent_id": name, "local_agent": name, "did": did, "slim_name": f"ioc/demo/{name}"} for name, did in identities.items()],
        "routes": [{"source": source, "destination": dest} for source, dest in routes],
    }
    verifier = ROOT / "verifier"
    (verifier / "config.json").write_text(json.dumps(config, indent=2))
    # Both trusted hosts and the backend run as nonroot; only setup handles the CA.
    for name in [*agents, "verifier"]:
        for path in (ROOT / name).iterdir():
            os.chown(path, 65532, 65532)
    print(f"Configured {len(agents)} development identities and {len(routes)} sender routes")


if __name__ == "__main__":
    main()

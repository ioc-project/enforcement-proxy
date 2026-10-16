"""Generate local-only development credentials for the Envoy demo, never policy."""
import shutil
import os
import subprocess


def openssl(*args):
    subprocess.run(["openssl", *map(str, args)], check=True, stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def provision_credentials(root, identities, *, server_uri_san="spiffe://local-demo/envoy"):
    """Provision only development certificates, without constructing routes."""
    root.mkdir(parents=True, exist_ok=True)
    if not (root / "ca.crt").exists():
        openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "30", "-subj", "/CN=IoC local demo CA", "-addext", "basicConstraints=critical,CA:TRUE", "-addext", "keyUsage=critical,keyCertSign,cRLSign", "-keyout", root / "ca.key", "-out", root / "ca.crt")
    (root / "ca.key").chmod(0o600)
    for name, uri_san in {**identities, "envoy": server_uri_san}.items():
        directory = root / name
        directory.mkdir(exist_ok=True)
        for kind in (["server"] if name == "envoy" else ["client"]):
            cert = directory / f"{kind}.crt"
            if not cert.exists():
                openssl("req", "-newkey", "rsa:2048", "-nodes", "-subj", f"/CN={name}", "-keyout", directory / f"{kind}.key", "-out", directory / "request.csr")
                extension = directory / "extensions.cnf"
                extension.write_text(f"subjectAltName=DNS:{name},URI:{uri_san}\nextendedKeyUsage={kind}Auth\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature,keyEncipherment\nsubjectKeyIdentifier=hash\nauthorityKeyIdentifier=keyid,issuer\n")
                openssl("x509", "-req", "-in", directory / "request.csr", "-CA", root / "ca.crt", "-CAkey", root / "ca.key", "-CAcreateserial", "-days", "30", "-extfile", extension, "-out", cert)
            openssl("x509", "-checkend", "3600", "-noout", "-in", cert)
        shutil.copyfile(root / "ca.crt", directory / "ca.crt")
        # Each container mounts its own directory only. Parent is private on host.
        for file in directory.iterdir():
            file.chmod(0o600 if file.suffix == ".key" else 0o644)
            os.chown(file, int(os.environ.get("DEMO_CREDENTIAL_UID", "65532")),
                     int(os.environ.get("DEMO_CREDENTIAL_GID", "65532")))

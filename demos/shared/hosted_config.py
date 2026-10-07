"""Operator-owned endpoint identities; this module never selects a policy result."""
import json
from pathlib import Path
import re
import shutil
import subprocess
from urllib.parse import urlsplit


def openssl(*args):
    subprocess.run(["openssl", *map(str, args)], check=True,
                   stdout=subprocess.DEVNULL, stderr=subprocess.PIPE)


def configure_hosted(root: Path, mas: str, identities: list[dict],
                     routes: list[tuple[str, str]], uri_prefix: str) -> None:
    names = [item['name'] for item in identities]
    prefix = urlsplit(uri_prefix)
    if not mas.strip() or not names or len(set(names)) != len(names):
        raise ValueError('Distinct identities and MAS are required')
    if prefix.scheme != 'spiffe' or not prefix.netloc or prefix.query or prefix.fragment or not uri_prefix.endswith('/'):
        raise ValueError('A SPIFFE URI prefix is required')
    for item in identities:
        if not re.fullmatch(r'[a-z][a-z0-9-]*', item['name']) or item['name'] == 'shadi-hooks':
            raise ValueError('Invalid endpoint name')
        if not item['agent_id'].strip() or item['slim_name'] != 'ioc/hooks/' + item['name']:
            raise ValueError('Agent scope and hosted SLIM name are required')
    if not routes or len(set(routes)) != len(routes):
        raise ValueError('Distinct routes are required')
    if any(source not in names or dest not in names or source == dest for source, dest in routes):
        raise ValueError('Routes require distinct registered endpoints')
    root.mkdir(parents=True, exist_ok=True)
    root.chmod(0o700)
    present = [(root / name / 'seed').exists() and (root / name / 'did').exists() for name in names]
    if any(present) and not all(present):
        raise ValueError('Incomplete identity set: do not silently rotate existing DIDs')
    if not all(present):
        subprocess.run(['hooks-host', 'init', *names], check=True)
    dids = [(root / name / 'did').read_text().strip() for name in names]
    if any(not did.startswith('did:key:') for did in dids) or len(set(dids)) != len(dids):
        raise ValueError('Distinct DID identities are required')
    if not (root / 'ca.crt').exists():
        openssl('req', '-x509', '-newkey', 'rsa:2048', '-nodes', '-days', '30', '-subj',
                '/CN=Hosted demo CA', '-keyout', root / 'ca.key', '-out', root / 'ca.crt')
    openssl('x509', '-checkend', '3600', '-noout', '-in', root / 'ca.crt')
    for name in [*names, 'shadi-hooks']:
        directory = root / name
        directory.mkdir(exist_ok=True)
        for kind in ['client', 'server']:
            cert = directory / f'{kind}.crt'
            if not cert.exists():
                openssl('req', '-newkey', 'rsa:2048', '-nodes', '-subj', f'/CN={name}',
                        '-keyout', directory / f'{kind}.key', '-out', directory / 'request.csr')
                extension = directory / 'extensions.cnf'
                extension.write_text(f'subjectAltName=DNS:{name},URI:{uri_prefix}{name}\nextendedKeyUsage={kind}Auth\n')
                openssl('x509', '-req', '-in', directory / 'request.csr', '-CA', root / 'ca.crt',
                        '-CAkey', root / 'ca.key', '-CAcreateserial', '-days', '30',
                        '-extfile', extension, '-out', cert)
            openssl('x509', '-checkend', '3600', '-noout', '-in', cert)
        shutil.copyfile(root / 'ca.crt', directory / 'ca.crt')
        (directory / 'mas-id').write_text(mas)
        # One directory per mounted host. The host parent remains private.
        for file in directory.iterdir():
            file.chmod(0o644)
    configured = [{'source': source, 'destination': dest} for source, dest in routes]
    mapping = {item['name']: item for item in identities}
    for item in identities:
        directory = root / item['name']
        (directory / 'routes.json').write_text(json.dumps(configured))
        (directory / 'scope.json').write_text(json.dumps({
            'source': item['agent_id'], 'destinations': {
                dest: mapping[dest]['agent_id'] for source, dest in routes if source == item['name']}}))
    config = {'bridges': [{'certificate_uri': uri_prefix + item['name'], 'mas_id': mas,
                          'agent_id': item['agent_id'], 'local_agent': item['name'],
                          'did': did, 'slim_name': item['slim_name']}
                         for item, did in zip(identities, dids)], 'routes': configured}
    (root / 'shadi-hooks/hooks.json').write_text(json.dumps(config, indent=2))

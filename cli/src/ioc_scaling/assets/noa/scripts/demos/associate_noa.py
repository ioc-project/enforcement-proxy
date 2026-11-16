#!/usr/bin/env python3
"""Associate an existing canonical MAS; never create registry members."""
import argparse
from pathlib import Path
import sys
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'demos/docker-compose/noa/bootstrap'))
import bootstrap


def main():
    parser = argparse.ArgumentParser()
    for key in ('config', 'mgmt', 'cfn-name', 'mas-file'):
        parser.add_argument('--' + key, required=True)
    args = parser.parse_args()
    config, client = bootstrap.load_config(args.config), bootstrap.Management(args.mgmt)
    mas = Path(args.mas_file).read_text().strip()
    def associate():
        workspace, _ = bootstrap.bind_workspace(client, config, args.cfn_name)
        return bootstrap.associate_ce(client, workspace, mas, config)
    bootstrap.retry(associate, 180)

if __name__ == '__main__':
    main()

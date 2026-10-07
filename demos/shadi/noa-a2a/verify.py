#!/usr/bin/env python3
"""Qualify hosted internal NOA delegation, including the real moderator."""
from pathlib import Path
import sys
import time
import urllib.error

ROOT = Path(__file__).resolve().parents[3]
sys.path.insert(0, str(ROOT / 'demos/shared'))
from hosted_verify import request, run

def ready():
    for _ in range(60):
        try:
            if request('http://127.0.0.1:18095/ready')[0] == 200:
                return
        except (OSError, ValueError):
            pass
        time.sleep(1)
    raise AssertionError('NOA A2A did not become ready')

if __name__ == '__main__':
    ready()
    run('noa-schedule')

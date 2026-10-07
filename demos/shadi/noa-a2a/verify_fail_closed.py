#!/usr/bin/env python3
"""Run the hosted matrix, including CFN/OXP fail-closed and recovery checks."""
import verify
from hosted_verify import run

if __name__ == '__main__':
    verify.ready()
    run('noa-schedule')

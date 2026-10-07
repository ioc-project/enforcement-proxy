"""Live SRE hosted qualification with independent remediation counts."""
from pathlib import Path
import sys
sys.path.insert(0, str(Path(__file__).resolve().parents[2] / 'shared'))
from hosted_verify import run

if __name__ == '__main__':
    run('sre')

# Makes `tests` a package so the CI invocation
# `python3 -m unittest tests/test_beads_github_sync.py` resolves the module
# locally too. Without it, some Python builds fail the path form with
# ModuleNotFoundError while CI passes, which hides local test failures.

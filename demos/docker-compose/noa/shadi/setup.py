"""NOA topology on top of the shared credential generator."""
import os
import runpy

os.environ["DEMO_HOST_DNS_SUFFIX"] = "-host"
runpy.run_path("/opt/shared_setup.py", run_name="__main__")

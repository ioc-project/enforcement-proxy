"""Linux ownership regression for root-generated integration credentials."""
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest.mock import patch
import json


class DemoHostnameTest(unittest.TestCase):
    def test_mcp_identity_is_stable_and_only_given_to_explicit_participants(self):
        source = Path(__file__).parents[1] / "demos/docker-compose/noa/shadi-credentials/setup.py"
        spec = importlib.util.spec_from_file_location("mcp_credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            mas = root / "mas-id"
            mas.write_text("fixture-mas")
            module.ROOT = root / "credentials"
            env = {"DEMO_HOSTS": '["noa-schedule-agent","noa-mcp","noa-caller"]',
                   "DEMO_ROUTES": '[["noa-caller","noa-schedule-agent"]]',
                   "DEMO_HOST_DNS_SUFFIX": "-host", "DEMO_MCP_TOOLS": '{"noa-schedule-agent":["calculate"]}'}
            with patch.dict(os.environ, env), patch.object(module, "Path", return_value=mas), \
                    patch.object(module.os, "chown"), patch.object(module.subprocess, "check_output", side_effect=lambda args, **kw: "did:key:"+args[2]):
                module.main()
                secret = (module.ROOT / "noa-mcp/mcp-secret").read_text()
                module.main()
            self.assertEqual((module.ROOT / "noa-mcp/mcp-secret").read_text(), secret)
            self.assertEqual((module.ROOT / "noa-schedule-agent/mcp-secret").read_text(), secret)
            self.assertFalse((module.ROOT / "noa-caller/mcp-secret").exists())
            config = json.loads((module.ROOT / "verifier/config.json").read_text())
            self.assertIn({"source":"noa-schedule-agent", "destination":"noa-mcp", "protocol":"mcp", "tools":["calculate"]}, config["routes"])

    def test_changing_host_dns_suffix_refreshes_certificate_but_keeps_did_seed(self):
        source = Path(__file__).parents[1] / "demos/docker-compose/noa/shadi-credentials/setup.py"
        spec = importlib.util.spec_from_file_location("demo_credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            mas = root / "mas-id"
            mas.write_text("fixture-mas")
            module.ROOT = root / "credentials"
            env = {"DEMO_HOSTS": '["noa-caller","noa-planner"]',
                   "DEMO_ROUTES": '[["noa-caller","noa-planner"]]', "DEMO_HOST_DNS_SUFFIX": ""}
            with patch.dict(os.environ, env), patch.object(module, "Path", return_value=mas), \
                    patch.object(module.os, "chown"), patch.object(module.subprocess, "check_output", return_value="did:fixture"):
                module.main()
                seed = (module.ROOT / "noa-caller/seed").read_text()
                os.environ["DEMO_HOST_DNS_SUFFIX"] = "-host"
                module.main()
                self.assertEqual((module.ROOT / "noa-caller/seed").read_text(), seed)
                config = json.loads((module.ROOT / "noa-caller/host.json").read_text())
                self.assertEqual(config["peers"]["noa-planner"]["endpoint"], "https://noa-planner-host:46357")
                self.assertEqual(config.get("preconnect", []), ["noa-planner"])
                receiver = json.loads((module.ROOT / "noa-planner/host.json").read_text())
                self.assertEqual(receiver.get("preconnect", []), [])
            result = subprocess.run(["openssl", "verify", "-CAfile", str(module.ROOT / "ca.crt"),
                "-verify_hostname", "noa-planner-host", str(module.ROOT / "noa-planner/client.crt")], capture_output=True)
            self.assertEqual(result.returncode, 0, result.stderr)


@unittest.skipUnless(sys.platform == "linux" and os.geteuid() == 0,
                     "requires a Linux root container to reproduce runner ownership")
class CredentialCleanupTest(unittest.TestCase):
    def test_runner_can_remove_credentials_even_when_setup_fails(self):
        source = Path(__file__).parents[1] / "scripts/integration/credential_setup.py"
        spec = importlib.util.spec_from_file_location("credential_setup", source)
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        for fail in (False, True):
            with self.subTest(fail=fail), tempfile.TemporaryDirectory() as tmp:
                root = Path(tmp)
                root.chmod(0o755)
                os.chown(root, 1001, 1001)
                credentials = root / "credentials"
                credentials.mkdir()
                os.chown(credentials, 1001, 1001)
                setup = root / "setup.py"
                setup.write_text(
                    "import os\nfrom pathlib import Path\n"
                    f"p = Path({str(credentials)!r}) / 'outage'\n"
                    "p.mkdir()\n(p / 'extensions.cnf').write_text('fixture')\n"
                    "key = p / 'client.key'\nkey.write_text('test-key')\n"
                    "key.chmod(0o600)\nos.chown(key, 65532, 65532)\n"
                    + ("raise RuntimeError('setup failed')\n" if fail else "")
                )
                if fail:
                    with self.assertRaisesRegex(RuntimeError, "setup failed"):
                        module.setup_credentials(setup, credentials, 1001, 1001)
                else:
                    module.setup_credentials(setup, credentials, 1001, 1001)
                key = credentials / "outage/client.key"
                self.assertEqual(key.stat().st_uid, 65532)
                self.assertEqual(key.stat().st_mode & 0o777, 0o600)
                result = subprocess.run(
                    [sys.executable, "-c",
                     "import os,shutil,sys; os.setgid(1001); os.setuid(1001); shutil.rmtree(sys.argv[1])",
                     str(credentials)], capture_output=True, text=True,
                )
                self.assertEqual(result.returncode, 0, result.stderr)
                self.assertFalse(credentials.exists())


if __name__ == "__main__":
    unittest.main()

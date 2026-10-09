"""Linux ownership regression for root-generated integration credentials."""
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest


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

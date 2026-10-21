"""Keep the experimental MCP dependency reproducible and honestly documented."""
from pathlib import Path
import tomllib
import unittest


ROOT = Path(__file__).resolve().parents[1]


class MCPDependencyTest(unittest.TestCase):
    def test_fork_revision_matches_the_lockfile_and_dependency_contract(self):
        crate = ROOT / "crates/ioc-slim-mcp-host"
        manifest = tomllib.loads((crate / "Cargo.toml").read_text())
        dependency = manifest["dependencies"]["agntcy-slim-mcp-transport"]
        self.assertEqual(dependency["git"], "https://github.com/copasseron/slim-mcp-rust.git")
        self.assertRegex(dependency["rev"], r"^[0-9a-f]{40}$")
        self.assertNotIn("branch", dependency)
        self.assertFalse(manifest["package"]["publish"])
        lock = tomllib.loads((crate / "Cargo.lock").read_text())
        transport = next(package for package in lock["package"]
                         if package["name"] == "agntcy-slim-mcp-transport")
        self.assertEqual(transport["source"],
                         f'git+{dependency["git"]}?rev={dependency["rev"]}#{dependency["rev"]}')
        contract = (crate / "README.md").read_text()
        self.assertIn(dependency["rev"], contract)
        self.assertIn("https://github.com/agntcy/slim-mcp-rust/pull/48", contract)
        self.assertIn("closed and unmerged", contract)
        self.assertIn("experimental fork", contract)
        self.assertIn("No upstream acceptance or release date is claimed", contract)
        self.assertIn("real CF/OXP", contract)


if __name__ == "__main__":
    unittest.main()

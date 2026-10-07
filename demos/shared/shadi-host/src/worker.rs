use agentbridge::{adapters::generic_stdio::GenericStdioAdapter, CliAdapter};
use anyhow::{Context, Result};
use shadi_sandbox::{SandboxPolicy, SandboxedChild};
use std::{process::{Command, Stdio}, sync::Arc};

pub(crate) struct Worker {
    pub(crate) adapter: Arc<GenericStdioAdapter>,
    child: SandboxedChild,
}
impl Worker {
    pub(crate) fn launch_script(agent: &str, script: &str) -> Result<Self> {
        let mut command = Command::new("/usr/local/bin/python");
        command
            .args(["-u", script, agent])
            .env_clear()
            .env("PATH", "/usr/local/bin:/usr/bin:/bin")
            .env("PYTHONDONTWRITEBYTECODE", "1")
            .current_dir("/agent")
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::inherit());
        let policy = SandboxPolicy::new()
            .use_minimal_platform_profile()
            .allow_read_path("/agent")
            .allow_write_path("/tmp")
            .deny_path("/credentials")
            .block_network(true);
        let mut child = shadi_sandbox::spawn_sandboxed(&mut command, &policy)?;
        let adapter = Arc::new(GenericStdioAdapter::from_streams(
            agent,
            child.take_stdin().context("child stdin")?,
            child.take_stdout().context("child stdout")?,
        ));
        // Real kernel probes run inside the same child before any prompt.
        let proof = adapter.execute_prompt("__sandbox_probe__")?;
        let proof: serde_json::Value = serde_json::from_str(&proof)?;
        if proof["enforced"] != true {
            anyhow::bail!("sandbox probe failed: {proof}");
        }
        println!(
            "{}",
            serde_json::json!({"event":"sandbox.verified","agent":agent,"proof":proof})
        );
        Ok(Self { adapter, child })
    }
}
impl Drop for Worker {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

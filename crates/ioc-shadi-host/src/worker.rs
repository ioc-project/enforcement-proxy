// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Small binding from upstream generic-stdio to an already-sandboxed child.
use agentbridge::adapters::generic_stdio::read_response;
use anyhow::{anyhow, Context, Result};
use serde_json::json;
use shadi_sandbox::{SandboxPolicy, SandboxedChild};
use std::{
    io::{BufReader, Write},
    process::{ChildStdin, ChildStdout, Command, Stdio},
    sync::Mutex,
};

pub struct Worker {
    io: Mutex<(ChildStdin, BufReader<ChildStdout>)>,
    child: SandboxedChild,
}
impl Worker {
    pub fn launch(
        program: &str,
        args: &[String],
        application: &str,
        credentials: &str,
    ) -> Result<Self> {
        let mut command = Command::new(program);
        command
            .args(args)
            .env_clear()
            .env("PATH", "/usr/local/bin:/usr/bin:/bin")
            .env("PYTHONDONTWRITEBYTECODE", "1")
            .current_dir(application)
            .stdin(Stdio::piped())
            .stdout(Stdio::piped())
            .stderr(Stdio::inherit());
        let policy = SandboxPolicy::new()
            .use_minimal_platform_profile()
            .allow_read_path(application)
            .allow_write_path("/tmp")
            .deny_path(credentials)
            .block_network(true);
        let mut child = shadi_sandbox::spawn_sandboxed(&mut command, &policy)?;
        let io = Mutex::new((
            child.take_stdin().context("worker stdin")?,
            BufReader::new(child.take_stdout().context("worker stdout")?),
        ));
        Ok(Self { io, child })
    }
    pub fn execute(&self, prompt: &str) -> Result<String> {
        anyhow::ensure!(prompt.len() <= 1024 * 1024, "worker input too large");
        let mut io = self.io.lock().map_err(|_| anyhow!("worker I/O poisoned"))?;
        writeln!(io.0, "{}", json!({"cmd":"execute","prompt":prompt}))?;
        io.0.flush()?;
        let response = read_response(&mut io.1)?;
        anyhow::ensure!(response.ok, "worker rejected request");
        Ok(match response.data {
            serde_json::Value::String(s) => s,
            other => other.to_string(),
        })
    }
}
impl Drop for Worker {
    fn drop(&mut self) {
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}

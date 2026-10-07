//! Small business adapters over the same sender and verified receiver transport.
use crate::{identity::configure_identity, transport::{dispatch, serve, valid_parent, HttpHook}, worker::Worker};
use agentbridge::{adapters::generic_stdio::GenericStdioAdapter, CliAdapter, CliAdapterError, ContextPacket};
use anyhow::{Context, Result};
use serde_json::{json, Value};
use std::{process::{Command, Stdio}, sync::Arc};

pub(crate) fn validate_envelope(envelope: &Value) -> Result<()> {
    let parent = envelope["activity_traceparent"].as_str().filter(|p| valid_parent(p)).context("activity traceparent")?;
    anyhow::ensure!(envelope["trace_id"].as_str() == parent.split('-').nth(1), "envelope trace mismatch");
    anyhow::ensure!(!envelope["message"].is_null(), "missing message");
    Ok(())
}

struct Receiver { worker: Arc<GenericStdioAdapter> }
impl CliAdapter for Receiver {
    fn agent_id(&self) -> &agentbridge::shadi_mas::AgentId { self.worker.agent_id() }
    fn snapshot_context(&self) -> Result<ContextPacket, CliAdapterError> { self.worker.snapshot_context() }
    fn inject_context(&self, context: &ContextPacket) -> Result<(), CliAdapterError> { self.worker.inject_context(context) }
    fn execute_prompt(&self, prompt: &str) -> Result<String, CliAdapterError> {
        let envelope: Value = serde_json::from_str(prompt).map_err(|e| CliAdapterError::Protocol(e.to_string()))?;
        validate_envelope(&envelope).map_err(|e| CliAdapterError::Protocol(e.to_string()))?;
        eprintln!("{}", json!({"event":"agent.executing","agent":self.agent_id().0,
            "trace_id":envelope["trace_id"], "span_id":envelope["activity_traceparent"].as_str().unwrap().split('-').nth(2)}));
        self.worker.execute_prompt(prompt)
    }
}

pub(crate) fn run(args: &[String], runtime: tokio::runtime::Handle) -> Result<()> {
    configure_identity()?;
    let hook = Arc::new(HttpHook::new(runtime)?);
    let role = args.get(2).context("agent role")?;
    match args[1].as_str() {
        "demo-probe" => {
            let _worker = Worker::launch_script(role, "/agent/remediation_worker.py")?;
            Ok(())
        }
        "demo-send" => {
            let destination = args.get(3).context("destination")?;
            let message: Value = serde_json::from_str(args.get(4).context("message")?)?;
            let parent = args.get(5).context("parent")?;
            let response = dispatch(role, destination, &message, parent, hook)?;
            println!("{}", json!({"event":"request.completed", "trace_id":parent.split('-').nth(1),"response":response}));
            Ok(())
        }
        "demo-serve" => match args.get(3).map(String::as_str) {
            Some("sre") => {
                let worker = Worker::launch_script(role, "/agent/remediation_worker.py")?;
                serve(role, Arc::new(Receiver { worker: worker.adapter.clone() }), hook)
            }
            Some("noa") | Some("noa-schedule") => {
                // Real NOA HTTP belongs to the trusted host, not a contained worker.
                let mut child = Command::new("/usr/local/bin/python")
                    .args(["-u", "/agent/hosted_agent.py"])
                    .env("HOSTED_SCENARIO", args.get(3).unwrap())
                    .current_dir("/agent").stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::inherit()).spawn()?;
                let adapter = Arc::new(GenericStdioAdapter::from_streams(role,
                    child.stdin.take().context("worker stdin")?, child.stdout.take().context("worker stdout")?));
                let result = serve(role, Arc::new(Receiver { worker: adapter }), hook);
                let _ = child.kill();
                let _ = child.wait();
                result
            }
            _ => anyhow::bail!("unknown hosted scenario"),
        },
        _ => anyhow::bail!("unknown hosted mode"),
    }
}

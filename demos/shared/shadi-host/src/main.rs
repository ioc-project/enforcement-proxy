//! Demo orchestration only. The verifier and trusted transport live in crates/.
use anyhow::{Context, Result};
use ioc_shadi_host::{worker::Worker, Host, HostConfig};
use ioc_shadi_verifier::Activity;
use serde_json::{json, Value};
use std::{
    fs,
    io::Write,
    path::Path,
    process::{Command, Stdio},
    sync::Arc,
    time::Duration,
};

mod http_executor;
mod probe;
mod uds_executor;
mod worker_check;

fn propose(host: &Host, destination: &str, body: &str, text: &str) -> Result<Activity> {
    let current = Activity::current();
    let parent = if current.valid() {
        format!("00-{}-{}-01", current.trace_id, current.span_id)
    } else {
        String::new()
    };
    let mut child = Command::new("/usr/local/bin/demo-propose")
        .stdin(Stdio::piped())
        .stdout(Stdio::piped())
        .stderr(Stdio::inherit())
        .spawn()?;
    // Preserve the exact held JSON bytes, not a parsed/re-serialized equivalent.
    let input = format!(
        "{{\"source\":{},\"destination\":{},\"parent\":{},\"text\":{},\"body\":{}}}",
        serde_json::to_string(&host.config.local_agent)?,
        serde_json::to_string(destination)?,
        serde_json::to_string(&parent)?,
        serde_json::to_string(text)?,
        body
    );
    child
        .stdin
        .take()
        .context("publisher stdin")?
        .write_all(input.as_bytes())?;
    let output = child.wait_with_output()?;
    anyhow::ensure!(
        output.status.success(),
        "proposed activity was not published"
    );
    Ok(serde_json::from_slice(&output.stdout)?)
}

fn send(host: &Host, destination: &str, message: &str) -> Result<String> {
    let body = serde_json::to_string(&json!({"message":message}))?;
    let activity = propose(host, destination, &body, message)?;
    let response = host.dispatch(destination, &body, activity)?;
    anyhow::ensure!(
        !response.starts_with("agent error:"),
        "specialist execution failed"
    );
    Ok(response)
}

fn message(body: &str) -> Result<String> {
    let value: Value = serde_json::from_str(body)?;
    if let Some(text) = value["message"].as_str() {
        return Ok(text.into());
    }
    // The public ingress preserves the existing A2A message JSON in OXP.
    let parts = value["parts"].as_array().context("A2A parts")?;
    let text = parts
        .iter()
        .filter_map(|v| v["text"].as_str())
        .collect::<Vec<_>>()
        .join(" ");
    anyhow::ensure!(!text.is_empty(), "A2A text required");
    Ok(text)
}

struct Financial {
    host: Arc<Host>,
    worker: Worker,
    llm: reqwest::blocking::Client,
}
impl ioc_shadi_host::MessageExecutor for Financial {
    fn execute(&self, body: &str) -> Result<String> {
        let message = message(body)?;
        let activity = Activity::current();
        println!(
            "{}",
            json!({"event":"agent.executed","agent":self.host.config.local_agent,"trace_id":activity.trace_id})
        );
        let mut input = json!({"stage":"start","message":message});
        for _ in 0..3 {
            let step: Value = serde_json::from_str(&self.worker.execute(&input.to_string())?)?;
            match step["action"].as_str() {
                Some("specialists") if self.host.config.local_agent == "loan-advisor" => {
                    let parent = tracing::Span::current();
                    let (credit, fraud) = std::thread::scope(|s| {
                        let credit = s.spawn(|| {
                            parent.in_scope(|| send(&self.host, "credit-bureau-agent", &message))
                        });
                        let fraud = s.spawn(|| {
                            parent.in_scope(|| send(&self.host, "fraud-agent", &message))
                        });
                        (credit.join(), fraud.join())
                    });
                    let credit = credit.map_err(|_| anyhow::anyhow!("credit task failed"))??;
                    let fraud = fraud.map_err(|_| anyhow::anyhow!("fraud task failed"))??;
                    input = json!({"stage":"summarize","message":message,"credit":credit,"fraud":fraud});
                }
                Some("llm") => return self.call_llm(&step),
                _ => anyhow::bail!("unsupported financial worker operation"),
            }
        }
        anyhow::bail!("financial workflow exceeded turn limit")
    }
}

impl Financial {
    fn call_llm(&self, step: &Value) -> Result<String> {
        // LLM and the worker's MCP stdio calls are not sender-gated A2A.
        let base = std::env::var("LLM_API_BASE")?;
        let base = base.trim().trim_end_matches('/');
        let base = if base.contains("://") {
            base.to_string()
        } else {
            format!("https://{base}")
        };
        let url = reqwest::Url::parse(&if base.ends_with("/chat/completions") {
            base
        } else {
            format!("{base}/chat/completions")
        })?;
        anyhow::ensure!(
            url.scheme() == "https" && url.username().is_empty() && url.password().is_none(),
            "LLM needs verified HTTPS"
        );
        let response = self.llm.post(url).bearer_auth(std::env::var("LLM_API_KEY")?)
            .header("x-test-id", &self.host.config.local_agent)
            .json(&json!({"model":std::env::var("LLM_MODEL_ID")?,"messages":[{"role":"system","content":step["system"]},{"role":"user","content":step["prompt"]}]}))
            .send()?;
        anyhow::ensure!(
            response.status().is_success(),
            "LLM returned HTTP {}",
            response.status()
        );
        let value: Value = response.json()?;
        Ok(value["choices"][0]["message"]["content"]
            .as_str()
            .filter(|s| !s.is_empty())
            .context("missing LLM text")?
            .into())
    }
}

fn main() -> Result<()> {
    let args: Vec<String> = std::env::args().collect();
    if args.get(1).map(String::as_str) == Some("check-worker") {
        return worker_check::run();
    }
    if args.get(1).map(String::as_str) == Some("probe") {
        return probe::run(args.get(2).context("probe target")?);
    }
    if args.get(1).map(String::as_str) == Some("identity") {
        let agent = args.get(2).context("agent name")?;
        let seed = args.get(3).context("seed path")?;
        let seed = fs::read_to_string(seed)?;
        println!(
            "{}",
            shadi_identity::AgentIdentity::derive(seed.as_bytes(), agent)?.did()
        );
        return Ok(());
    }
    let config: HostConfig = serde_json::from_slice(&fs::read("/credentials/host.json")?)?;
    config.configure_identity()?;
    let _telemetry = ioc_shadi_host::telemetry::init();
    let host = Arc::new(Host::new(config.clone())?);
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()?;
    if std::env::var("DEMO_ROLE").as_deref() == Ok("ingress") {
        fs::write("/tmp/ready", "ready")?;
        return ioc_shadi_host::local::serve(Path::new("/run/host/send.sock"), host);
    }
    if std::env::var("DEMO_ROLE").as_deref() == Ok("http-executor") {
        let executor = http_executor::Executor::new(&std::env::var("DEMO_EXECUTOR_URL")?)?;
        ioc_shadi_host::receiver::serve(&config, Arc::new(executor), runtime.handle().clone())?;
        host.flush_observations();
        return Ok(());
    }
    if std::env::var("DEMO_ROLE").as_deref() == Ok("uds-executor") {
        let executor = uds_executor::Executor(std::env::var("DEMO_EXECUTOR_SOCKET")?);
        ioc_shadi_host::receiver::serve(&config, Arc::new(executor), runtime.handle().clone())?;
        host.flush_observations();
        return Ok(());
    }
    let worker = Worker::launch(
        "/usr/local/bin/python",
        &[
            "-m".into(),
            "app.stdio_worker".into(),
            config.local_agent.clone(),
        ],
        "/app",
        &config.credentials,
    )?;
    let adapter = Financial {
        host: host.clone(),
        worker,
        llm: reqwest::blocking::Client::builder()
            .https_only(true)
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .timeout(Duration::from_secs(90))
            .user_agent("ioc-financial-demo/0.1")
            .build()?,
    };
    ioc_shadi_host::receiver::serve(&config, Arc::new(adapter), runtime.handle().clone())?;
    host.flush_observations();
    Ok(())
}

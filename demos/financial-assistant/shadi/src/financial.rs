//! Demo workflow adapter. Transport, admission and sandboxing stay in SHADi.
use super::*;
use agentbridge::{CliAdapterError, ContextPacket};
use serde_json::{json, Value};

const LOAN: &str = "loan-advisor";
const CREDIT: &str = "credit-bureau-agent";
const FRAUD: &str = "fraud-agent";

fn valid_trace(trace: &str) -> bool {
    trace.len() == 32 && trace.bytes().all(|b| b.is_ascii_hexdigit()) && trace != "0".repeat(32)
}

fn route_allowed(source: &str, destination: &str) -> bool {
    matches!(
        (source, destination),
        ("chat-client", LOAN) | (LOAN, CREDIT) | (LOAN, FRAUD)
    )
}

fn dispatch(
    source: &str,
    destination: &str,
    message: &str,
    trace: &str,
    hook: Arc<HttpHook>,
) -> Result<String> {
    anyhow::ensure!(
        route_allowed(source, destination),
        "route not allowed: {source} -> {destination}"
    );
    anyhow::ensure!(valid_trace(trace), "invalid trace ID");
    let peers: Value = serde_json::from_slice(&fs::read("/credentials/peers.json")?)?;
    let adapter = LiveA2ATaskAdapter::new(
        LiveA2ATaskAdapterConfig {
            endpoint: format!("https://{destination}:46357"),
            agent_id: source.into(),
            local_name: Some(format!(
                "ioc/hooks/{source}-{}",
                uuid::Uuid::new_v4().simple()
            )),
            peer_agent_id: destination.into(),
            destination: Some(format!("ioc/hooks/{destination}")),
            a2a_url: None,
            a2a_binding: None,
            peer_did: Some(
                peers[destination]
                    .as_str()
                    .context("missing peer DID")?
                    .into(),
            ),
        },
        hook.runtime.clone(),
    )
    .with_mediation(hook);
    adapter
        .dispatch(TaskEnvelope {
            task_id: uuid::Uuid::new_v4().to_string(),
            pattern: PatternKind::Development,
            epoch: Epoch(0),
            correlation_id: Some(trace.into()),
            body: serde_json::to_vec(&json!({"message":message,"trace_id":trace}))?,
        })
        .map_err(|e| anyhow!(e))?;
    let response = adapter.dispatches().map_err(|e| anyhow!(e))?[0]
        .response
        .clone();
    anyhow::ensure!(!response.starts_with("agentbridge error:"), "{response}");
    Ok(response)
}

struct FinancialAdapter {
    worker: Arc<GenericStdioAdapter>,
    hook: Arc<HttpHook>,
}

impl FinancialAdapter {
    fn execute(&self, prompt: &str) -> Result<String> {
        let envelope: Value = serde_json::from_str(prompt).context("financial task envelope")?;
        let trace = envelope["trace_id"]
            .as_str()
            .filter(|t| valid_trace(t))
            .context("trace ID")?;
        let message = envelope["message"].as_str().context("message")?;
        println!(
            "{}",
            json!({"event":"agent.executing","agent":self.agent_id().0,"trace_id":trace})
        );
        anyhow::ensure!(message.len() <= 24 * 1024, "message too long");
        let mut input = json!({"stage":"start","message":message});
        // Each stdio exchange is stateless; concurrent requests never share turn state.
        for _ in 0..3 {
            let reply = self.worker.execute_prompt(&input.to_string())?;
            let step: Value = serde_json::from_str(&reply)?;
            match step["action"].as_str() {
                Some("specialists") if self.agent_id().0 == LOAN => {
                    let reports = std::thread::scope(|scope| {
                        let credit = scope
                            .spawn(|| dispatch(LOAN, CREDIT, message, trace, self.hook.clone()));
                        let fraud = scope
                            .spawn(|| dispatch(LOAN, FRAUD, message, trace, self.hook.clone()));
                        [credit.join(), fraud.join()]
                    });
                    let reports: Vec<String> = reports
                        .into_iter()
                        .map(|r| r.map_err(|_| anyhow!("specialist thread failed"))?)
                        .collect::<Result<_>>()?;
                    input = json!({"stage":"summarize","message":message,"credit":reports[0],"fraud":reports[1]});
                }
                Some("mcp") if self.agent_id().0 == CREDIT => {
                    // Trusted-host MCP is outside A2A hook coverage.
                    let output = Command::new("/usr/local/bin/python")
                        .args([
                            "-m",
                            "app.mcp_client",
                            step["application_id"].as_str().context("application ID")?,
                        ])
                        .current_dir("/agent")
                        .output()?;
                    anyhow::ensure!(output.status.success(), "Credit MCP failed");
                    input = json!({"stage":"evidence","message":message,"evidence":String::from_utf8(output.stdout)?});
                }
                Some("llm") => {
                    return self.call_llm(&step);
                }
                _ => anyhow::bail!("unexpected financial agent action"),
            }
        }
        anyhow::bail!("financial workflow exceeded turn limit")
    }

    fn call_llm(&self, step: &Value) -> Result<String> {
        let url = llm_url(&std::env::var("LLM_API_BASE")?)?;
        let key = std::env::var("LLM_API_KEY")?;
        let body = json!({"model":std::env::var("LLM_MODEL_ID")?,"max_tokens":700,"messages":[
            {"role":"system","content":step["system"]}, {"role":"user","content":step["prompt"]}
        ]});
        self.hook.runtime.block_on(async {
            let mut builder = reqwest::Client::builder()
                .user_agent(concat!("ioc-agentbridge-hooks/", env!("CARGO_PKG_VERSION")))
                .https_only(true)
                .no_proxy()
                .redirect(reqwest::redirect::Policy::none())
                .timeout(Duration::from_secs(90));
            if let Ok(path) = std::env::var("LLM_CA_FILE") {
                builder =
                    builder.add_root_certificate(reqwest::Certificate::from_pem(&fs::read(path)?)?);
            }
            let client = builder.build()?;
            let response = client
                .post(url.clone())
                .bearer_auth(key)
                .json(&body)
                .send()
                .await
                .context("LLM connection failed; check the configured endpoint")?;
            let status = response.status().as_u16();
            anyhow::ensure!(response.status().is_success(), "LLM returned HTTP {status}");
            let result: Value = response.json().await?;
            let text = result["choices"][0]["message"]["content"]
                .as_str()
                .filter(|s| !s.is_empty())
                .context("LLM response has no assistant text")?
                .to_string();
            Ok(text)
        })
    }
}

fn llm_url(base: &str) -> Result<reqwest::Url> {
    let base = base.trim().trim_end_matches('/');
    let base = if base.contains("://") {
        base.to_string()
    } else {
        format!("https://{base}")
    };
    let base = if base.ends_with("/chat/completions") {
        base
    } else {
        format!("{base}/chat/completions")
    };
    let url = reqwest::Url::parse(&base)?;
    anyhow::ensure!(
        url.scheme() == "https" && url.username().is_empty() && url.password().is_none(),
        "LLM requires HTTPS without URL credentials"
    );
    Ok(url)
}

impl CliAdapter for FinancialAdapter {
    fn agent_id(&self) -> &agentbridge::shadi_mas::AgentId {
        self.worker.agent_id()
    }
    fn snapshot_context(&self) -> Result<ContextPacket, CliAdapterError> {
        self.worker.snapshot_context()
    }
    fn inject_context(&self, ctx: &ContextPacket) -> Result<(), CliAdapterError> {
        self.worker.inject_context(ctx)
    }
    fn execute_prompt(&self, prompt: &str) -> Result<String, CliAdapterError> {
        self.execute(prompt)
            .map_err(|e| CliAdapterError::Protocol(e.to_string()))
    }
}

pub fn run(args: &[String], runtime: tokio::runtime::Handle) -> Result<()> {
    configure_identity()?;
    let hook = Arc::new(HttpHook::new(runtime)?);
    match args[1].as_str() {
        "financial-send" => {
            let trace = args
                .get(3)
                .cloned()
                .unwrap_or_else(|| uuid::Uuid::new_v4().simple().to_string());
            let response = dispatch(
                "chat-client",
                LOAN,
                args.get(2).context("message")?,
                &trace,
                hook,
            )?;
            println!(
                "{}",
                json!({"event":"request.completed","trace_id":trace,"response":response})
            );
            Ok(())
        }
        "financial-serve" | "financial-probe" => {
            let agent = args.get(2).context("agent role")?;
            anyhow::ensure!(
                [LOAN, CREDIT, FRAUD].contains(&agent.as_str()),
                "unknown agent role"
            );
            let worker = Worker::launch_script(agent, "/agent/financial_agent.py")?;
            if args[1] == "financial-probe" {
                let result = worker.adapter.execute_prompt(
                    &json!({"stage":"start","message":"Assess fictional APP-7741"}).to_string(),
                )?;
                println!(
                    "{}",
                    json!({"event":"financial.probe","agent":agent,"result":serde_json::from_str::<Value>(&result)?})
                );
                return Ok(());
            }
            let adapter = Arc::new(FinancialAdapter {
                worker: worker.adapter.clone(),
                hook: hook.clone(),
            });
            serve(agent, adapter, hook)
        }
        _ => anyhow::bail!("unknown financial mode"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn routes_are_closed_by_default() {
        assert!(route_allowed("chat-client", LOAN));
        assert!(route_allowed(LOAN, CREDIT));
        assert!(!route_allowed(CREDIT, FRAUD));
        assert!(!route_allowed("chat-client", FRAUD));
    }
    #[test]
    fn llm_urls_keep_https_verification() {
        assert_eq!(
            llm_url("example.com/v1/").unwrap().as_str(),
            "https://example.com/v1/chat/completions"
        );
        assert!(llm_url("http://example.com").is_err());
        assert!(llm_url("https://user:secret@example.com").is_err());
    }
    #[test]
    fn trace_validation() {
        assert!(valid_trace("1234567890abcdef1234567890abcdef"));
        assert!(!valid_trace(&"0".repeat(32)));
        assert!(!valid_trace("missing"));
    }
}

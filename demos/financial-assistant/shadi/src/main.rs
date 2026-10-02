use agentbridge::shadi_mas::{
    experiments::{LiveA2ATaskAdapter, LiveA2ATaskAdapterConfig},
    mediation::{MediationDecision, MediationHook, MediationRequest},
    Epoch, PatternKind, TaskAdapter, TaskEnvelope,
};
use agentbridge::{
    adapters::generic_stdio::GenericStdioAdapter, executor::AgentBridgeExecutor, CliAdapter,
};
use anyhow::{anyhow, Context, Result};
use shadi_sandbox::{SandboxPolicy, SandboxedChild};
use slim_bindings::{CaSource, Name, ServerConfig, Service, TlsServerConfig, TlsSource};
use std::{
    fs,
    future::Future,
    pin::Pin,
    process::{Command, Stdio},
    sync::Arc,
    time::Duration,
};

mod financial;

// Only this trusted host can read credentials or contact mediation and SLIM.
struct HttpHook {
    client: reqwest::Client,
    endpoint: String,
    runtime: tokio::runtime::Handle,
}
impl HttpHook {
    fn new(runtime: tokio::runtime::Handle) -> Result<Self> {
        let mut pem = fs::read("/credentials/client.crt")?;
        pem.extend(fs::read("/credentials/client.key")?);
        let client = reqwest::Client::builder()
            .https_only(true)
            .no_proxy()
            .redirect(reqwest::redirect::Policy::none())
            .timeout(Duration::from_secs(5))
            .add_root_certificate(reqwest::Certificate::from_pem(&fs::read(
                "/credentials/ca.crt",
            )?)?)
            .identity(reqwest::Identity::from_pem(&pem)?)
            .build()?;
        Ok(Self {
            client,
            endpoint: std::env::var("SHADI_MEDIATION_URL")?,
            runtime,
        })
    }
}
impl MediationHook for HttpHook {
    fn evaluate<'a>(
        &'a self,
        request: &'a MediationRequest,
    ) -> Pin<Box<dyn Future<Output = Result<MediationDecision, String>> + Send + 'a>> {
        Box::pin(async move {
            let mut response = self
                .client
                .post(&self.endpoint)
                .json(request)
                .send()
                .await
                .map_err(|e| e.to_string())?
                .error_for_status()
                .map_err(|e| e.to_string())?;
            let mut body = Vec::new();
            while let Some(chunk) = response.chunk().await.map_err(|e| e.to_string())? {
                if body.len() + chunk.len() > 16 * 1024 {
                    return Err("oversized mediation response".into());
                }
                body.extend_from_slice(&chunk);
            }
            serde_json::from_slice(&body).map_err(|e| format!("invalid mediation decision: {e}"))
        })
    }
}

struct Worker {
    adapter: Arc<GenericStdioAdapter>,
    child: SandboxedChild,
}
impl Worker {
    fn launch_script(agent: &str, script: &str) -> Result<Self> {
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

fn init() -> Result<()> {
    let args: Vec<String> = std::env::args().skip(2).collect();
    let agents = if args.is_empty() {
        vec!["agent-a".to_string(), "agent-b".to_string()]
    } else {
        args
    };
    let mut members = Vec::new();
    let mut peers = serde_json::Map::new();
    for agent in &agents {
        fs::create_dir_all(format!("/credentials/{agent}"))?;
        let seed = format!("{}{}", uuid::Uuid::new_v4(), uuid::Uuid::new_v4());
        let identity = shadi_identity::AgentIdentity::derive(seed.as_bytes(), agent)?;
        fs::write(format!("/credentials/{agent}/seed"), seed)?;
        fs::write(format!("/credentials/{agent}/did"), identity.did())?;
        members.push(identity.did());
        peers.insert(agent.clone(), identity.did().into());
    }
    for agent in &agents {
        fs::write(format!("/credentials/{agent}/members"), members.join(","))?;
        fs::write(
            format!("/credentials/{agent}/peers.json"),
            serde_json::to_vec(&peers)?,
        )?;
    }
    Ok(())
}

fn main() -> Result<()> {
    tracing_subscriber::fmt()
        .json()
        .with_writer(std::io::stderr)
        .with_env_filter(
            tracing_subscriber::EnvFilter::try_from_default_env().unwrap_or_else(|_| "info".into()),
        )
        .init();
    let args: Vec<String> = std::env::args().collect();
    let mode = args.get(1).map(String::as_str).unwrap_or("serve");
    if mode == "init" {
        return init();
    }
    // One runtime outlives all adapters and pooled hook connections.
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .worker_threads(2)
        .enable_all()
        .build()?;
    if mode.starts_with("financial-") {
        return financial::run(&args, runtime.handle().clone());
    }
    anyhow::bail!("expected financial-serve, financial-send, financial-probe or init");
}

fn configure_identity() -> Result<()> {
    // Configure the existing SHADi DID path only in the trusted host.
    std::env::set_var("SHADI_SLIM_AUTH", "did");
    std::env::set_var("SLIM_HUMAN_SEED", fs::read_to_string("/credentials/seed")?);
    std::env::set_var(
        "SLIM_MEMBER_DIDS",
        fs::read_to_string("/credentials/members")?,
    );
    std::env::set_var("SLIM_TLS_CA", "/credentials/ca.crt");
    std::env::set_var("SLIM_TLS_CERT", "/credentials/client.crt");
    std::env::set_var("SLIM_TLS_KEY", "/credentials/client.key");
    std::env::set_var("SHADI_LIVE_A2A_RETRY_ATTEMPTS", "0");
    Ok(())
}

fn serve(agent: &str, adapter: Arc<dyn CliAdapter>, hook: Arc<HttpHook>) -> Result<()> {
    let runtime = hook.runtime.clone();
    let service = Service::new(format!("hooks-{agent}"));
    // B is the transport endpoint itself, not a client of a separate SLIM router.
    service
        .run_server(ServerConfig {
            endpoint: "0.0.0.0:46357".into(),
            tls: TlsServerConfig {
                insecure: false,
                source: TlsSource::File {
                    cert: "/credentials/server.crt".into(),
                    key: "/credentials/server.key".into(),
                },
                client_ca: CaSource::File {
                    path: "/credentials/ca.crt".into(),
                },
                include_system_ca_certs_pool: Some(false),
                tls_version: Some("tls1.3".into()),
                ..Default::default()
            },
            ..Default::default()
        })
        .map_err(|e| anyhow!("SLIM listener: {e:?}"))?;
    let name = Arc::new(Name::from_string(format!("ioc/hooks/{agent}"))?);
    let auth = shadi_identity::require_did_auth_from_env(agent)?;
    let app = shadi_identity::create_app(&service, name.clone(), &auth)
        .map_err(|e| anyhow!("SLIM identity: {e:?}"))?;
    app.subscribe(name, None)
        .map_err(|e| anyhow!("SLIM subscribe: {e:?}"))?;
    let handler = Arc::new(a2a_server::DefaultRequestHandler::new(
        AgentBridgeExecutor::new(
            adapter,
            Some(fs::read_to_string("/credentials/did")?),
            None,
            false,
        )
        .with_mediation(hook.clone()),
        a2a_server::InMemoryTaskStore::new(),
    ));
    let server = Arc::new(slim_rpc::Server::new_with_shared_rx_and_connection(
        app.inner(),
        app.name().as_slim_name(),
        None,
        app.notification_receiver(),
        Some(slim_bindings::get_runtime()),
    ));
    shadi_a2a::SlimRpcHandler::new(handler).register(server.as_ref());
    runtime.block_on(async {
        let running = server.clone();
        let mut task = tokio::spawn(async move { running.serve().await });
        fs::write("/tmp/ready", "ready")?;
        println!(
            "{}",
            serde_json::json!({"event":"bridge.ready","agent":agent,"transport":"A2A over SLIMRPC",
            "endpoint":format!("https://{agent}:46357"),"topology":"direct"})
        );
        let mut term = tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())?;
        tokio::select! {
            _ = tokio::signal::ctrl_c() => {},
            _ = term.recv() => {},
            result = &mut task => {
                result??;
                anyhow::bail!("SLIM server stopped unexpectedly");
            }
        }
        server.shutdown().await;
        task.await??;
        Ok::<(), anyhow::Error>(())
    })?;
    let _ = service.shutdown();
    Ok(())
}

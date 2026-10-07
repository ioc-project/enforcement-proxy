use agentbridge::shadi_mas::{experiments::{LiveA2ATaskAdapter, LiveA2ATaskAdapterConfig}, mediation::{MediationDecision, MediationHook, MediationRequest}, Epoch, PatternKind, TaskAdapter, TaskEnvelope};
use agentbridge::{executor::AgentBridgeExecutor, CliAdapter};
use anyhow::{anyhow, Context, Result};
use slim_bindings::{CaSource, Name, ServerConfig, Service, TlsServerConfig, TlsSource};
use std::{fs, future::Future, pin::Pin, process::{Command, Stdio}, sync::Arc, time::Duration};
use std::io::Write;
use serde_json::{json, Value};

// Only this trusted host can read credentials or contact mediation and SLIM.
pub(crate) struct HttpHook {
    client: reqwest::Client,
    endpoint: String,
    pub(crate) runtime: tokio::runtime::Handle,
}
impl HttpHook {
    pub(crate) fn new(runtime: tokio::runtime::Handle) -> Result<Self> {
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
            let value: Value = serde_json::from_slice(&body).map_err(|e| format!("invalid mediation decision: {e}"))?;
            let metadata = serde_json::to_value(request).map_err(|e| e.to_string())?;
            eprintln!("{}", json!({"event":"authorization.result", "point":metadata["point"],
                "activity":metadata["correlation_id"], "decision":value["decision"]}));
            serde_json::from_value(value).map_err(|e| format!("invalid mediation decision: {e}"))
        })
    }
}

pub(crate) fn valid_parent(parent: &str) -> bool {
    let parts: Vec<_> = parent.split('-').collect();
    parts.len() == 4 && parts[0] == "00"
        && parts[1].len() == 32 && parts[2].len() == 16 && parts[3].len() == 2
        && parts[1..].iter().all(|p| p.bytes().all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b)))
        && parts[1] != "0".repeat(32) && parts[2] != "0".repeat(16)
}

pub(crate) fn dispatch(
    source: &str,
    destination: &str,
    message: &Value,
    parent: &str,
    hook: Arc<HttpHook>,
) -> Result<String> {
    anyhow::ensure!(
        configured_route(source, destination)?,
        "route not allowed: {source} -> {destination}"
    );
    anyhow::ensure!(valid_parent(parent), "invalid activity parent");
    // Publication belongs to this trusted SHADi host. Go only submits the
    // reference; the CE uses the existing OXP API to resolve the activity.
    let mut publisher = Command::new("/usr/local/bin/python")
        .args(["/agent/hosted_activity.py"]).current_dir("/agent")
        .stdin(Stdio::piped()).stdout(Stdio::piped()).stderr(Stdio::inherit()).spawn()?;
    publisher.stdin.take().context("publisher stdin")?.write_all(
        &serde_json::to_vec(&json!({"source":source,"destination":destination,"message":message,"parent":parent}))?)?;
    let published = publisher.wait_with_output()?;
    anyhow::ensure!(published.status.success(), "proposed activity publication failed");
    let proposal: Value = serde_json::from_slice(&published.stdout)?;
    let activity = proposal["traceparent"].as_str().filter(|p| valid_parent(p)).context("activity reference")?;
    anyhow::ensure!(activity.split('-').nth(1) == parent.split('-').nth(1), "activity changed workflow trace");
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
            correlation_id: Some(activity.into()),
            body: proposal["payload"].as_str().context("published payload")?.as_bytes().to_vec(),
        })
        .map_err(|e| anyhow!(e))?;
    let response = adapter.dispatches().map_err(|e| anyhow!(e))?[0]
        .response
        .clone();
    anyhow::ensure!(!response.starts_with("agentbridge error:"), "{response}");
    Ok(response)
}

pub(crate) fn serve(agent: &str, adapter: Arc<dyn CliAdapter>, hook: Arc<HttpHook>) -> Result<()> {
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

fn configured_route(source: &str, destination: &str) -> Result<bool> {
    let routes: Value = serde_json::from_slice(&fs::read("/credentials/routes.json")?)?;
    let routes = routes.as_array().context("configured routes must be an array")?;
    Ok(routes.iter().any(|r| r["source"] == source && r["destination"] == destination))
}

#[cfg(test)]
mod tests {
    #[test]
    fn receiver_requires_matching_envelope_reference() {
        let body = serde_json::json!({"message":"restart", "trace_id":"11111111111111111111111111111111",
            "activity_traceparent":"00-11111111111111111111111111111111-2222222222222222-01"});
        assert!(crate::hosted::validate_envelope(&body).is_ok());
        let mut wrong = body.clone();
        wrong["trace_id"] = "33333333333333333333333333333333".into();
        assert!(crate::hosted::validate_envelope(&wrong).is_err());
    }
}

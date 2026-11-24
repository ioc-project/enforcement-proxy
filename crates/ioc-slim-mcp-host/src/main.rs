// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Native MCP sender gate. No SHADi fork, relay policy engine or receiver gate.
use agntcy_slim_mcp_transport::{
    IdentityConfig, McpRequestContext, McpVerifier, SlimClientConfig, SlimClientWorker,
    SlimServerListener, VerificationError,
};
use anyhow::{Context, Result, anyhow, ensure};
use async_trait::async_trait;
use ioc_shadi_verifier::{
    Activity, AuthorizationError, AuthorizationReceipt, Metadata, RemoteVerifier, VerifierConfig,
    observation::Reporter,
};
use opentelemetry::trace::{
    Span, SpanContext, SpanId, TraceContextExt, TraceFlags, TraceId, TraceState, Tracer,
};
use rmcp::{
    ErrorData, ServerHandler,
    model::*,
    serve_client, serve_server,
    service::{Peer, RequestContext, RoleClient, RoleServer, ServiceError},
    transport::StreamableHttpClientTransport,
};
use serde::Deserialize;
use slim_config::{
    client::ClientConfig,
    component::id::ID,
    server::ServerConfig,
    tls::{client::TlsClientConfig, server::TlsServerConfig},
};
use slim_datapath::api::ProtoName;
use slim_service::ServiceConfiguration;
use std::{
    fs,
    os::unix::fs::{FileTypeExt, PermissionsExt},
    sync::{Arc, Mutex},
    time::{Duration, Instant},
};
use tokio::sync::Semaphore;
use tokio_util::sync::CancellationToken;

#[derive(Clone, Deserialize)]
#[serde(deny_unknown_fields)]
struct Config {
    activation: ioc_shadi_verifier::ActivationConfig,
    local_agent: String,
    slim_name: String,
    destination: String,
    endpoint: String,
    authorization_url: String,
    credentials: String,
}

struct Gate {
    config: Config,
    remote: Arc<RemoteVerifier>,
    receipt: Mutex<Option<AuthorizationReceipt>>,
    span: Mutex<Option<opentelemetry::global::BoxedSpan>>,
}

fn activity(carrier: &str) -> Result<Activity> {
    let parts: Vec<_> = carrier.split('-').collect();
    ensure!(
        parts.len() == 4
            && parts[0] == "00"
            && parts[3].len() == 2
            && u8::from_str_radix(parts[3], 16).is_ok(),
        "invalid activity carrier"
    );
    let value = Activity {
        trace_id: parts[1].into(),
        span_id: parts[2].into(),
    };
    ensure!(value.valid(), "invalid activity reference");
    Ok(value)
}

fn destination_name(name: &ProtoName) -> Result<String> {
    let n = name
        .str_name
        .as_ref()
        .context("missing logical SLIM name")?;
    Ok(format!(
        "{}/{}/{}",
        n.str_component_0, n.str_component_1, n.str_component_2
    ))
}

#[async_trait]
impl McpVerifier for Gate {
    async fn verify_request(
        &self,
        request: &McpRequestContext<'_>,
    ) -> Result<(), VerificationError> {
        let meta = request.metadata.ok_or(VerificationError::Unavailable)?;
        let reference = meta
            .get("traceparent")
            .and_then(|v| v.as_str())
            .ok_or(VerificationError::Unavailable)?;
        let activity = activity(reference).map_err(|_| VerificationError::Unavailable)?;
        let destination =
            destination_name(request.destination).map_err(|_| VerificationError::Unavailable)?;
        if destination != self.config.destination {
            return Err(VerificationError::Unavailable);
        }
        let parent = SpanContext::new(
            TraceId::from_hex(&activity.trace_id).map_err(|_| VerificationError::Unavailable)?,
            SpanId::from_hex(&activity.span_id).map_err(|_| VerificationError::Unavailable)?,
            TraceFlags::SAMPLED,
            true,
            TraceState::default(),
        );
        let context = opentelemetry::Context::new().with_remote_span_context(parent);
        let span = opentelemetry::global::tracer("ioc.mcp.sender")
            .start_with_context("mcp.tools.call", &context);
        let metadata = Metadata {
            evaluation_id: request.evaluation_id.to_string(),
            message_id: request.request_id.to_string(),
            local_agent: self.config.local_agent.clone(),
            destination_did: String::new(),
            protocol: Some("mcp".into()),
            destination: Some(destination),
            tool_name: Some(request.tool_name.into()),
            point: "sender",
            application_evidence: true,
            trace_id: activity.trace_id,
            span_id: activity.span_id,
            send_trace_id: span.span_context().trace_id().to_string(),
            send_span_id: span.span_context().span_id().to_string(),
            session_id: meta
                .get("session.id")
                .and_then(|v| v.as_str())
                .map(str::to_owned),
            event_id: meta
                .get("event.id")
                .and_then(|v| v.as_str())
                .map(str::to_owned),
            decision_deadline_ms: meta
                .get("ioc.decision_deadline_ms")
                .map(|v| v.as_i64().ok_or(VerificationError::Unavailable))
                .transpose()?,
        };
        *self
            .span
            .lock()
            .map_err(|_| VerificationError::Unavailable)? = Some(span);
        let remote = self.remote.clone();
        let result = tokio::task::spawn_blocking(move || remote.evaluate_metadata(metadata))
            .await
            .map_err(|_| VerificationError::Unavailable)?;
        match result {
            Ok(receipt) => {
                let decision = receipt.check();
                *self
                    .receipt
                    .lock()
                    .map_err(|_| VerificationError::Unavailable)? = Some(receipt);
                match decision {
                    Ok(()) => Ok(()),
                    Err(AuthorizationError::Denied) => Err(VerificationError::Denied),
                    Err(_) => Err(VerificationError::Unavailable),
                }
            }
            Err(AuthorizationError::Denied) => Err(VerificationError::Denied),
            Err(AuthorizationError::Timeout) => Err(VerificationError::Timeout),
            Err(_) => Err(VerificationError::Unavailable),
        }
    }
}

struct Forwarder {
    peer: Peer<RoleClient>,
    gate: Option<Arc<Gate>>,
    reporter: Option<Arc<Reporter>>,
    // A session has one receipt at a time. Independent sockets remain concurrent.
    serial: tokio::sync::Mutex<()>,
    stop: CancellationToken,
}

fn response_error_code(result: &Result<CallToolResult, ServiceError>) -> &'static str {
    match result {
        Err(ServiceError::Cancelled { .. }) => "canceled",
        Err(ServiceError::Timeout { .. }) => "timeout",
        Err(ServiceError::McpError(_)) => "remote_error",
        Err(_) => "transport_error",
        Ok(reply) if reply.is_error.unwrap_or(false) => "remote_error",
        _ => "",
    }
}

fn captured_response(result: &Result<CallToolResult, ServiceError>) -> Result<String> {
    match result {
        Ok(reply) => Ok(serde_json::to_string(reply)?),
        Err(ServiceError::McpError(error)) => Ok(serde_json::to_string(error)?),
        Err(error) => Err(anyhow!(error.to_string())),
    }
}

fn caller_error(error: ServiceError) -> ErrorData {
    match error {
        ServiceError::McpError(error) => error,
        ServiceError::Cancelled { .. } => ErrorData::internal_error("MCP call cancelled", None),
        ServiceError::Timeout { .. } => ErrorData::internal_error("MCP call timed out", None),
        _ => ErrorData::internal_error("MCP transport failed", None),
    }
}

impl Forwarder {
    fn new(
        peer: Peer<RoleClient>,
        gate: Option<Arc<Gate>>,
        reporter: Option<Arc<Reporter>>,
        stop: CancellationToken,
    ) -> Self {
        Self {
            peer,
            gate,
            reporter,
            serial: tokio::sync::Mutex::new(()),
            stop,
        }
    }

    async fn forward(
        &self,
        request: CallToolRequestParams,
        cancellation: &CancellationToken,
    ) -> Result<CallToolResult, ServiceError> {
        tokio::select! {
            biased;
            _ = cancellation.cancelled() => {
                // A queued rmcp send outlives its caller future. Invalidate the
                // session so an in-progress verifier cannot publish a late allow.
                self.stop.cancel();
                Err(ServiceError::Cancelled { reason: Some("caller cancelled".into()) })
            }
            result = tokio::time::timeout(Duration::from_secs(30), self.peer.call_tool(request)) => {
                result.unwrap_or_else(|_| {
                    self.stop.cancel();
                    Err(ServiceError::Timeout { timeout: Duration::from_secs(30) })
                })
            }
        }
    }
}
impl ServerHandler for Forwarder {
    fn supported_protocol_versions(&self) -> std::borrow::Cow<'static, [ProtocolVersion]> {
        // Do not negotiate newer Python cache semantics that this pinned Rust
        // model does not yet preserve when forwarding discovery results.
        std::borrow::Cow::Owned(vec![ProtocolVersion::V_2025_11_25])
    }
    fn get_info(&self) -> ServerInfo {
        ServerInfo::new(ServerCapabilities::builder().enable_tools().build())
            .with_protocol_version(ProtocolVersion::V_2025_11_25)
    }
    async fn list_tools(
        &self,
        request: Option<PaginatedRequestParams>,
        _: RequestContext<RoleServer>,
    ) -> Result<ListToolsResult, ErrorData> {
        self.peer
            .list_tools(request)
            .await
            .map_err(|_| ErrorData::internal_error("MCP discovery unavailable", None))
    }
    async fn call_tool(
        &self,
        mut request: CallToolRequestParams,
        context: RequestContext<RoleServer>,
    ) -> Result<CallToolResponse, ErrorData> {
        let _serial = tokio::select! {
            biased;
            _ = context.ct.cancelled() => return Err(ErrorData::internal_error("MCP call cancelled", None)),
            guard = self.serial.lock() => guard,
        };
        request.meta = Some(context.meta);
        if serde_json::to_vec(&request)
            .map_err(|_| ErrorData::invalid_params("invalid tool call", None))?
            .len()
            > 65536
        {
            return Err(ErrorData::invalid_params(
                "MCP tool call exceeds 64 KiB",
                None,
            ));
        }
        if let Some(gate) = &self.gate {
            *gate
                .receipt
                .lock()
                .map_err(|_| ErrorData::internal_error("gate unavailable", None))? = None;
        }
        let started = time::OffsetDateTime::now_utc();
        let timer = Instant::now();
        if self.gate.is_none() {
            // Independent destination evidence: a denied native call never reaches here.
            let meta = request.meta.as_ref();
            eprintln!(
                "{}",
                serde_json::json!({"event":"mcp.tool.received", "tool":request.name, "traceparent":meta.and_then(|m| m.get("traceparent")), "session":meta.and_then(|m|m.get("session.id"))})
            );
        }
        let result = self.forward(request, &context.ct).await;
        if let (Some(gate), Some(reporter)) = (&self.gate, &self.reporter) {
            if let Some(receipt) = gate.receipt.lock().ok().and_then(|mut r| r.take()) {
                let capture = captured_response(&result);
                reporter.complete_with_error_code(
                    receipt,
                    started,
                    timer.elapsed(),
                    capture.as_deref(),
                    response_error_code(&result),
                );
            }
            if let Some(mut span) = gate.span.lock().ok().and_then(|mut s| s.take()) {
                span.end();
            }
        }
        result.map(Into::into).map_err(caller_error)
    }
}

async fn connect(
    config: &Config,
    remote: Arc<RemoteVerifier>,
    reporter: Arc<Reporter>,
    stream: tokio::net::UnixStream,
) -> Result<()> {
    let tls = TlsClientConfig::default()
        .with_ca_file(&format!("{}/ca.crt", config.credentials))
        .with_cert_and_key_file(
            &format!("{}/client.crt", config.credentials),
            &format!("{}/client.key", config.credentials),
        );
    let client = ClientConfig::with_endpoint(&config.endpoint).with_tls_setting(tls);
    let service = ServiceConfiguration::new()
        .with_dataplane_client(vec![client])
        .build_server(ID::new_with_str("slim/mcp-client")?)?;
    let name = ProtoName::parse_name(&format!(
        "{}-{}",
        config.slim_name,
        uuid::Uuid::new_v4().simple()
    ))?;
    let secret = fs::read_to_string(format!("{}/mcp-secret", config.credentials))?;
    let (provider, verifier) = IdentityConfig::shared_secret("ioc-mcp", secret.trim())
        .into_auth_pair()
        .await?;
    let (app, _) = service.create_app(&name, provider, verifier)?;
    service.run().await?;
    let result = async {
        let connection = service
            .get_connection_id(&config.endpoint)
            .context("MCP connection")?;
        let destination = ProtoName::parse_name(&config.destination)?;
        app.subscribe(&name, Some(connection)).await?;
        app.set_route(&destination, connection).await?;
        let gate = Arc::new(Gate {
            config: config.clone(),
            remote,
            receipt: Mutex::new(None),
            span: Mutex::new(None),
        });
        let transport = SlimClientWorker::new(SlimClientConfig {
            app: Arc::new(app),
            destination,
            session_config: None,
        })
        .with_verifier(gate.clone(), Duration::from_secs(6))
        .into_transport();
        let stop = transport.cancel_token();
        let client =
            tokio::time::timeout(Duration::from_secs(10), serve_client((), transport)).await??;
        let handler = Forwarder::new(
            client.peer().clone(),
            Some(gate),
            Some(reporter),
            stop.clone(),
        );
        let (reader, writer) = stream.into_split();
        let session = tokio::time::timeout(
            Duration::from_secs(10),
            serve_server(handler, (reader, writer)),
        )
        .await??;
        tokio::select! {
            _ = session.waiting() => {},
            _ = stop.cancelled() => {},
        }
        client.cancellation_token().cancel();
        Ok::<_, anyhow::Error>(())
    }
    .await;
    service.shutdown().await?;
    result
}

async fn client(
    config: Config,
    remote: Arc<RemoteVerifier>,
    reporter: Arc<Reporter>,
) -> Result<()> {
    let path = "/run/host/mcp.sock";
    if let Ok(meta) = fs::symlink_metadata(path) {
        ensure!(meta.file_type().is_socket(), "MCP IPC path is not a socket");
        match tokio::net::UnixStream::connect(path).await {
            Err(e) if e.kind() == std::io::ErrorKind::ConnectionRefused => fs::remove_file(path)?,
            _ => anyhow::bail!("MCP socket already owned or inaccessible"),
        }
    }
    let listener = tokio::net::UnixListener::bind(path)?;
    let configured_access = std::env::var("IOC_SHADI_IPC_ACCESS").ok();
    let mode = ipc_socket_mode(configured_access.as_deref()).map_err(anyhow::Error::msg)?;
    fs::set_permissions(path, fs::Permissions::from_mode(mode))?;
    let slots = Arc::new(Semaphore::new(32));
    fs::write("/tmp/ready", "ready")?;
    loop {
        let (stream, _) = listener.accept().await?;
        let Ok(permit) = slots.clone().try_acquire_owned() else {
            continue;
        };
        let (config, remote, reporter) = (config.clone(), remote.clone(), reporter.clone());
        tokio::spawn(async move {
            let _permit = permit;
            if connect(&config, remote, reporter, stream).await.is_err() {
                eprintln!("MCP session ended with an error");
            }
        });
    }
}

async fn server(config: Config) -> Result<()> {
    let tls = TlsServerConfig::default()
        .with_client_ca_file(&format!("{}/ca.crt", config.credentials))
        .with_cert_and_key_file(
            &format!("{}/client.crt", config.credentials),
            &format!("{}/client.key", config.credentials),
        );
    let service = ServiceConfiguration::new()
        .with_dataplane_server(vec![
            ServerConfig::with_endpoint("0.0.0.0:46357").with_tls_settings(tls),
        ])
        .build_server(ID::new_with_str("slim/mcp-server")?)?;
    let name = ProtoName::parse_name(&config.slim_name)?;
    let secret = fs::read_to_string(format!("{}/mcp-secret", config.credentials))?;
    let (provider, verifier) = IdentityConfig::shared_secret("ioc-mcp", secret.trim())
        .into_auth_pair()
        .await?;
    let (app, notifications) = service.create_app(&name, provider, verifier)?;
    app.subscribe(&name, None).await?;
    service.run().await?;
    let mut listener = SlimServerListener::new(Arc::new(app), notifications);
    fs::write("/tmp/ready", "ready")?;
    let slots = Arc::new(Semaphore::new(32));
    while let Some(transport) = listener.accept().await {
        let transport = transport?;
        let Ok(permit) = slots.clone().try_acquire_owned() else {
            continue;
        };
        let endpoint = config.endpoint.clone();
        tokio::spawn(async move {
            let _permit = permit;
            let result = async {
                let upstream = tokio::time::timeout(
                    Duration::from_secs(10),
                    serve_client((), StreamableHttpClientTransport::from_uri(endpoint)),
                )
                .await??;
                let stop = CancellationToken::new();
                let handler = Forwarder::new(upstream.peer().clone(), None, None, stop.clone());
                let session =
                    tokio::time::timeout(Duration::from_secs(10), serve_server(handler, transport))
                        .await??;
                tokio::select! {
                    _ = session.waiting() => {},
                    _ = stop.cancelled() => {},
                }
                upstream.cancellation_token().cancel();
                Ok::<_, anyhow::Error>(())
            }
            .await;
            if result.is_err() {
                eprintln!("MCP upstream session failed");
            }
        });
    }
    service.shutdown().await?;
    Ok(())
}

fn main() -> Result<()> {
    opentelemetry::global::set_tracer_provider(
        opentelemetry_sdk::trace::SdkTracerProvider::builder().build(),
    );
    rustls::crypto::aws_lc_rs::default_provider()
        .install_default()
        .map_err(|_| anyhow!("TLS provider already initialized"))?;
    let config: Config = serde_json::from_slice(&fs::read("/credentials/mcp.json")?)?;
    let role = std::env::var("MCP_ROLE")?;
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()?;
    if role == "server" {
        return runtime.block_on(server(config));
    }
    ensure!(role == "client", "MCP_ROLE must be client or server");
    let ca = fs::read(format!("{}/ca.crt", config.credentials))?;
    let mut identity = fs::read(format!("{}/client.crt", config.credentials))?;
    identity.extend(fs::read(format!("{}/client.key", config.credentials))?);
    let verifier = Arc::new(RemoteVerifier::new(
        VerifierConfig::new(
            &config.authorization_url,
            &config.local_agent,
            ca.clone(),
            identity.clone(),
        )
        .with_activation(config.activation.clone()),
    )?);
    let reporter = Arc::new(Reporter::new(&config.authorization_url, ca, identity)?);
    runtime.block_on(client(config, verifier, reporter))
}

#[cfg(test)]
mod tests;

// Legacy private IPC remains owner-only. Native containment uses a distinct
// application UID and an explicitly shared group on its private IPC volume.
fn ipc_socket_mode(configured: Option<&str>) -> std::result::Result<u32, &'static str> {
    match configured {
        None | Some("private") => Ok(0o600),
        Some("shared-group") => Ok(0o660),
        _ => Err("invalid IOC_SHADI_IPC_ACCESS"),
    }
}

#[cfg(test)]
mod ipc_access_tests {
    use super::ipc_socket_mode;
    #[test]
    fn shared_ipc_group_is_explicit_and_never_world_accessible() {
        assert_eq!(ipc_socket_mode(None).unwrap(), 0o600);
        assert_eq!(ipc_socket_mode(Some("private")).unwrap(), 0o600);
        assert_eq!(ipc_socket_mode(Some("shared-group")).unwrap(), 0o660);
        assert!(ipc_socket_mode(Some("world")).is_err());
    }
}

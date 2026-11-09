// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

use super::*;
use rmcp::service::{PeerRequestOptions, RequestHandle, RunningService};
use std::sync::atomic::{AtomicUsize, Ordering};
use tokio::sync::Notify;

#[test]
fn requires_real_activity_and_logical_destination() {
    assert!(activity("00-0123456789abcdef0123456789abcdef-0123456789abcdef-01").is_ok());
    assert!(activity("00-00000000000000000000000000000000-0123456789abcdef-01").is_err());
    let name = ProtoName::parse_name("ioc/demo/noa-mcp").unwrap();
    assert_eq!(destination_name(&name).unwrap(), "ioc/demo/noa-mcp");
    assert_ne!(name.to_string(), "ioc/demo/noa-mcp");
}

#[derive(Default)]
struct Policy {
    calls: AtomicUsize,
    entered: Notify,
    late: Arc<AtomicUsize>,
}

#[async_trait]
impl McpVerifier for Policy {
    async fn verify_request(
        &self,
        request: &McpRequestContext<'_>,
    ) -> Result<(), VerificationError> {
        self.calls.fetch_add(1, Ordering::SeqCst);
        self.entered.notify_one();
        if request.tool_name == "late" {
            // Model an external authorization operation that outlives its waiter.
            let (send, receive) = tokio::sync::oneshot::channel();
            let late = self.late.clone();
            tokio::spawn(async move {
                tokio::time::sleep(Duration::from_millis(150)).await;
                late.fetch_add(1, Ordering::SeqCst);
                let _ = send.send(());
            });
            let _ = receive.await;
        }
        Ok(())
    }
}

#[derive(Default)]
struct Executions {
    received: AtomicUsize,
    completed: AtomicUsize,
    entered: Notify,
    release: Notify,
}

struct Tools(Arc<Executions>);
impl ServerHandler for Tools {
    fn get_info(&self) -> ServerInfo {
        ServerInfo::new(ServerCapabilities::builder().enable_tools().build())
            .with_protocol_version(ProtocolVersion::V_2025_11_25)
    }

    async fn call_tool(
        &self,
        request: CallToolRequestParams,
        _: RequestContext<RoleServer>,
    ) -> Result<CallToolResponse, ErrorData> {
        self.0.received.fetch_add(1, Ordering::SeqCst);
        self.0.entered.notify_one();
        if request.name == "protocol-error" {
            return Err(protocol_error());
        }
        if request.name == "hold" {
            self.0.release.notified().await;
        }
        self.0.completed.fetch_add(1, Ordering::SeqCst);
        Ok(CallToolResult::success(vec![ContentBlock::text(request.name)]).into())
    }
}

fn protocol_error() -> ErrorData {
    ErrorData::new(
        ErrorCode(-32042),
        "upstream protocol error",
        Some(serde_json::json!({"detail":"preserved"})),
    )
}

#[test]
fn protocol_errors_are_captured_and_preserved_not_classified_as_transport_failures() {
    let error = protocol_error();
    let expected = serde_json::to_value(&error).unwrap();
    let result = Err(ServiceError::McpError(error.clone()));
    assert_eq!(response_error_code(&result), "remote_error");
    assert_eq!(
        serde_json::from_str::<serde_json::Value>(&captured_response(&result).unwrap()).unwrap(),
        expected
    );
    assert_eq!(
        serde_json::to_value(caller_error(ServiceError::McpError(error))).unwrap(),
        expected
    );
    for (error, code) in [
        (ServiceError::TransportClosed, "transport_error"),
        (ServiceError::Cancelled { reason: None }, "canceled"),
        (
            ServiceError::Timeout {
                timeout: Duration::from_secs(1),
            },
            "timeout",
        ),
    ] {
        let result = Err(error);
        assert_eq!(response_error_code(&result), code);
        assert!(captured_response(&result).is_err());
    }
    let tool_error = Ok(CallToolResult::error(vec![ContentBlock::text(
        "tool failed",
    )]));
    assert_eq!(response_error_code(&tool_error), "remote_error");
    assert_eq!(
        serde_json::from_str::<serde_json::Value>(&captured_response(&tool_error).unwrap())
            .unwrap()["isError"],
        true
    );
}

#[tokio::test]
async fn original_json_rpc_error_survives_the_slim_proxy_roundtrip() {
    let fixture = fixture().await;
    let result = fixture
        .client
        .peer()
        .call_tool(CallToolRequestParams::new("protocol-error"))
        .await;
    let Err(ServiceError::McpError(error)) = result else {
        panic!("expected original MCP error: {result:?}")
    };
    assert_eq!(
        serde_json::to_value(error).unwrap(),
        serde_json::to_value(protocol_error()).unwrap()
    );
    assert_eq!(fixture.executions.received.load(Ordering::SeqCst), 1);
    assert_eq!(fixture.policy.calls.load(Ordering::SeqCst), 1);
    assert!(!fixture.stop.is_cancelled());
}

struct Fixture {
    client: RunningService<RoleClient, ()>,
    policy: Arc<Policy>,
    executions: Arc<Executions>,
    stop: CancellationToken,
    tasks: Vec<tokio::task::JoinHandle<()>>,
}

impl Drop for Fixture {
    fn drop(&mut self) {
        for task in &self.tasks {
            task.abort();
        }
    }
}

// Real SLIM sessions and rmcp cancellation notifications, with an independent
// destination execution counter. No CF, TCP/mTLS, sandbox or MLS claim here.
async fn fixture() -> Fixture {
    let service = Arc::new(slim_service::Service::new(
        ID::new_with_str("slim/host-test").unwrap(),
    ));
    let suffix = uuid::Uuid::new_v4().simple().to_string();
    let server_name = ProtoName::parse_name(&format!("ioc/test/server-{suffix}")).unwrap();
    let client_name = ProtoName::parse_name(&format!("ioc/test/client-{suffix}")).unwrap();
    let auth = IdentityConfig::shared_secret("test", "test-shared-secret-value-0123456789abcdef");
    let (provider, verifier) = auth.clone().into_auth_pair().await.unwrap();
    let (server_app, receive) = service
        .create_app(&server_name, provider, verifier)
        .unwrap();
    server_app.subscribe(&server_name, None).await.unwrap();
    let (provider, verifier) = auth.into_auth_pair().await.unwrap();
    let (client_app, _) = service
        .create_app(&client_name, provider, verifier)
        .unwrap();
    client_app.subscribe(&client_name, None).await.unwrap();
    let mut listener = SlimServerListener::new(Arc::new(server_app), receive);
    let policy = Arc::new(Policy::default());
    let transport = SlimClientWorker::new(SlimClientConfig {
        app: Arc::new(client_app),
        destination: server_name,
        session_config: None,
    })
    .with_verifier(policy.clone(), Duration::from_secs(2))
    .into_transport();
    let stop = transport.cancel_token();
    let executions = Arc::new(Executions::default());
    let counter = executions.clone();
    let server = tokio::spawn(async move {
        let _service = service;
        let transport = listener.accept().await.unwrap().unwrap();
        if let Ok(server) = serve_server(Tools(counter), transport).await {
            let _ = server.waiting().await;
        }
    });
    let upstream = tokio::time::timeout(Duration::from_secs(5), serve_client((), transport))
        .await
        .unwrap()
        .unwrap();
    let (agent_io, proxy_io) = tokio::io::duplex(65536);
    let forwarder = Forwarder::new(upstream.peer().clone(), None, None, stop.clone());
    let stopped = stop.clone();
    let proxy = tokio::spawn(async move {
        let proxy = serve_server(forwarder, proxy_io).await.unwrap();
        tokio::select! {
            _ = proxy.waiting() => {},
            _ = stopped.cancelled() => {},
        }
        upstream.cancellation_token().cancel();
    });
    let client = tokio::time::timeout(Duration::from_secs(5), serve_client((), agent_io))
        .await
        .unwrap()
        .unwrap();
    Fixture {
        client,
        policy,
        executions,
        stop,
        tasks: vec![server, proxy],
    }
}

async fn start(fixture: &Fixture, name: &str) -> RequestHandle<RoleClient> {
    fixture
        .client
        .peer()
        .send_cancellable_request(
            ClientRequest::CallToolRequest(CallToolRequest::new(CallToolRequestParams::new(
                name.to_owned(),
            ))),
            PeerRequestOptions::no_options(),
        )
        .await
        .unwrap()
}

#[tokio::test]
async fn queued_cancellation_never_authorizes_and_does_not_cancel_the_active_call() {
    let fixture = fixture().await;
    let first = start(&fixture, "hold").await;
    tokio::time::timeout(
        Duration::from_secs(2),
        fixture.executions.entered.notified(),
    )
    .await
    .unwrap();
    let queued = start(&fixture, "queued").await;
    queued
        .cancel(Some("cancel queued call".into()))
        .await
        .unwrap();
    tokio::time::sleep(Duration::from_millis(30)).await;
    fixture.executions.release.notify_one();
    assert!(
        tokio::time::timeout(Duration::from_secs(2), first.await_response())
            .await
            .unwrap()
            .is_ok()
    );
    assert!(!fixture.stop.is_cancelled());
    assert_eq!(fixture.policy.calls.load(Ordering::SeqCst), 1);
    assert_eq!(fixture.executions.received.load(Ordering::SeqCst), 1);
    assert!(
        fixture
            .client
            .peer()
            .call_tool(CallToolRequestParams::new("next"))
            .await
            .is_ok()
    );
}

#[tokio::test]
async fn cancelled_authorization_cannot_publish_a_late_allow() {
    let fixture = fixture().await;
    let call = start(&fixture, "late").await;
    tokio::time::timeout(Duration::from_secs(2), fixture.policy.entered.notified())
        .await
        .unwrap();
    call.cancel(Some("cancel while authorizing".into()))
        .await
        .unwrap();
    tokio::time::timeout(Duration::from_secs(2), fixture.stop.cancelled())
        .await
        .unwrap();
    tokio::time::sleep(Duration::from_millis(200)).await;
    assert_eq!(fixture.policy.late.load(Ordering::SeqCst), 1);
    assert_eq!(fixture.executions.received.load(Ordering::SeqCst), 0);
    assert_eq!(fixture.executions.completed.load(Ordering::SeqCst), 0);
}

#[tokio::test]
async fn cancellation_after_publication_invalidates_the_session_without_claiming_rollback() {
    let fixture = fixture().await;
    let call = start(&fixture, "hold").await;
    tokio::time::timeout(
        Duration::from_secs(2),
        fixture.executions.entered.notified(),
    )
    .await
    .unwrap();
    call.cancel(Some("cancel already published call".into()))
        .await
        .unwrap();
    tokio::time::timeout(Duration::from_secs(2), fixture.stop.cancelled())
        .await
        .unwrap();
    assert_eq!(fixture.executions.received.load(Ordering::SeqCst), 1);
    fixture.executions.release.notify_one();
}

// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Minimal public A2A executor, not a copy of SHADi's private CLI executor.
//! No receiving-side policy hook or response observation is installed.
use super::*;
use a2a::{event::StreamResponse, A2AError, Message, Part, Role, Task, TaskState, TaskStatus};
use a2a_server::{AgentExecutor, ExecutorContext};
use futures::{stream::BoxStream, StreamExt};
use serde_json::json;
use slim_bindings::{CaSource, Name, ServerConfig, Service, TlsServerConfig, TlsSource};
use tracing::Instrument;

struct Executor {
    adapter: Arc<dyn MessageExecutor>,
    did: String,
    members: Vec<String>,
}

fn verified_prompt(message: &Message, did: &str, members: &[String]) -> Result<String> {
    anyhow::ensure!(
        shadi_a2a::dest_did_from_message(message) == Some(did),
        "wrong destination"
    );
    anyhow::ensure!(message.parts.len() == 1, "expected one signed text part");
    let value = serde_json::to_value(&message.parts[0])?;
    let text = value["text"].as_str().context("signed text required")?;
    let verified = shadi_identity::unwrap_signed_message(text.as_bytes())?;
    anyhow::ensure!(members.contains(&verified.did), "unknown signer");
    let raw = String::from_utf8(verified.payload)?;
    Ok(raw
        .split_once("\nbody:\n")
        .map(|(_, body)| body)
        .context("missing task body")?
        .into())
}

impl AgentExecutor for Executor {
    fn execute(
        &self,
        ctx: ExecutorContext,
    ) -> BoxStream<'static, Result<StreamResponse, A2AError>> {
        let span = tracing::info_span!("ioc.a2a.receive", otel.kind = "server");
        if let Some(message) = &ctx.message {
            shadi_a2a::set_remote_parent(&span, message);
        }
        let prompt = ctx
            .message
            .as_ref()
            .context("message required")
            .and_then(|m| verified_prompt(m, &self.did, &self.members));
        let adapter = self.adapter.clone();
        futures::stream::once(
            async move {
                let (state, text) = match prompt {
                    Err(_) => (
                        TaskState::Rejected,
                        "agent error: identity or destination rejected".into(),
                    ),
                    Ok(prompt) => {
                        let parent = tracing::Span::current();
                        match tokio::task::spawn_blocking(move || {
                            parent.in_scope(|| adapter.execute(&prompt))
                        })
                        .await
                        {
                            Ok(Ok(text)) => (TaskState::Completed, text),
                            Ok(Err(e)) => (TaskState::Failed, format!("agent error: {e}")),
                            Err(_) => (TaskState::Failed, "agent error: worker failed".into()),
                        }
                    }
                };
                Ok(StreamResponse::Task(Task {
                    id: ctx.task_id,
                    context_id: ctx.context_id,
                    status: TaskStatus {
                        state,
                        message: Some(Message::new(Role::Agent, vec![Part::text(text)])),
                        timestamp: None,
                    },
                    artifacts: None,
                    history: None,
                    metadata: None,
                }))
            }
            .instrument(span),
        )
        .boxed()
    }

    fn cancel(
        &self,
        _ctx: ExecutorContext,
    ) -> BoxStream<'static, Result<StreamResponse, A2AError>> {
        futures::stream::empty().boxed()
    }
}

pub fn serve(
    config: &HostConfig,
    adapter: Arc<dyn MessageExecutor>,
    runtime: tokio::runtime::Handle,
) -> Result<()> {
    let _guard = runtime.enter();
    let agent = &config.local_agent;
    let service = Service::new(format!("verifier-{agent}"));
    service
        .run_server(ServerConfig {
            endpoint: config.listen.clone(),
            tls: TlsServerConfig {
                insecure: false,
                source: TlsSource::File {
                    cert: format!("{}/client.crt", config.credentials),
                    key: format!("{}/client.key", config.credentials),
                },
                client_ca: CaSource::File {
                    path: format!("{}/ca.crt", config.credentials),
                },
                include_system_ca_certs_pool: Some(false),
                tls_version: Some("tls1.3".into()),
                ..Default::default()
            },
            ..Default::default()
        })
        .map_err(|e| anyhow!("SLIM listener: {e:?}"))?;
    let name = Arc::new(Name::from_string(config.slim_name.clone())?);
    let auth = shadi_identity::require_did_auth_from_env(agent)?;
    let app = shadi_identity::create_app(&service, name.clone(), &auth)
        .map_err(|e| anyhow!("SLIM identity: {e:?}"))?;
    app.subscribe(name, None)
        .map_err(|e| anyhow!("SLIM subscribe: {e:?}"))?;
    let handler = Arc::new(a2a_server::DefaultRequestHandler::new(
        Executor {
            adapter,
            did: fs::read_to_string(format!("{}/did", config.credentials))?,
            members: fs::read_to_string(format!("{}/members", config.credentials))?
                .split(',')
                .map(str::to_owned)
                .collect(),
        },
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
        println!("{}", json!({"event":"bridge.ready","agent":agent,"transport":"A2A over SLIMRPC","authorization":"sender-only"}));
        let mut term = tokio::signal::unix::signal(tokio::signal::unix::SignalKind::terminate())?;
        tokio::select! {
            _ = tokio::signal::ctrl_c() => {},
            _ = term.recv() => {},
            result = &mut task => { result??; anyhow::bail!("SLIM server stopped unexpectedly"); }
        }
        server.shutdown().await;
        task.await??;
        Ok::<(), anyhow::Error>(())
    })?;
    let _ = service.shutdown();
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn requires_valid_signature_member_and_destination() {
        let sender = shadi_identity::AgentIdentity::derive(b"test-only-seed", "sender").unwrap();
        let proof = shadi_identity::wrap_signed_message(&sender, b"task\nbody:\nhello").unwrap();
        let message = shadi_a2a::insert_dest_did(
            Message::new(
                Role::Agent,
                vec![Part::text(String::from_utf8(proof).unwrap())],
            ),
            "receiver-did",
        );
        let members = vec![sender.did()];
        assert_eq!(
            verified_prompt(&message, "receiver-did", &members).unwrap(),
            "hello"
        );
        assert!(verified_prompt(&message, "wrong-did", &members).is_err());
        assert!(verified_prompt(&message, "receiver-did", &[]).is_err());
        let unsigned = shadi_a2a::insert_dest_did(
            Message::new(Role::Agent, vec![Part::text("task\nbody:\nhello")]),
            "receiver-did",
        );
        assert!(verified_prompt(&unsigned, "receiver-did", &members).is_err());
    }
}

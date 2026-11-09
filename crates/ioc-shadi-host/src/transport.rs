// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Persistent SLIM transport; channels and their authorization gates remain per message.
use crate::{HostConfig, Peer};
use a2a::{Message, Part, Role, SendMessageRequest, SendMessageResponse, TaskState};
use a2a_client::A2AClient;
use anyhow::{anyhow, Context, Result};
use ioc_shadi_verifier::observation::RemoteFailure;
use ioc_shadi_verifier::{AgentVerifier, RequestContext, SecretResult, SessionContext};
use shadi_a2a::{insert_dest_did, A2AChannelBuilder};
use slim_bindings::{
    App, BackoffConfig, CaSource, ClientConfig, ExponentialBackoff, Name, Service, TlsClientConfig,
    TlsSource,
};
use std::{
    collections::BTreeMap,
    sync::{
        atomic::{AtomicBool, Ordering},
        Arc, Mutex,
    },
    time::Duration,
};

#[derive(Default)]
pub(crate) struct Transports(Mutex<BTreeMap<String, Arc<Connection>>>);

impl Transports {
    fn connection(
        &self,
        config: &HostConfig,
        destination: &str,
        peer: &Peer,
    ) -> Result<Arc<Connection>> {
        let mut connections = self
            .0
            .lock()
            .map_err(|_| anyhow!("transport lock poisoned"))?;
        if let Some(connection) = connections.get(destination) {
            return Ok(connection.clone());
        }
        let connection = Arc::new(Connection::new(config, peer)?);
        tracing::info!(local_agent = %config.local_agent, destination, "SHADi sender transport prepared");
        connections.insert(destination.to_owned(), connection.clone());
        Ok(connection)
    }

    pub(crate) fn prepare(&self, config: &HostConfig) -> Result<()> {
        for destination in &config.preconnect {
            let peer = config
                .peers
                .get(destination)
                .context("unregistered preconnect peer")?;
            self.connection(config, destination, peer)?;
        }
        Ok(())
    }

    pub(crate) fn send(
        &self,
        config: &HostConfig,
        destination: &str,
        peer: &Peer,
        body: &str,
        gate: Arc<ioc_shadi_verifier::DispatchVerifier>,
    ) -> Result<String> {
        let prepared = std::time::Instant::now();
        let connection = self.connection(config, destination, peer)?;
        let result = connection.send(config, peer, body, gate.clone(), prepared);
        if result.as_ref().is_err_and(|e| !e.is::<RemoteFailure>())
            && gate.authorization_error().is_none()
        {
            // Never replay this dispatch. A subsequent fresh dispatch can reconnect.
            if let Ok(mut connections) = self.0.lock() {
                if connections
                    .get(destination)
                    .is_some_and(|c| Arc::ptr_eq(c, &connection))
                {
                    connections.remove(destination);
                }
            }
        }
        result
    }
}

struct Connection {
    service: Service,
    app: Arc<App>,
    id: u64,
    name: Arc<Name>,
    did: String,
    runtime: tokio::runtime::Runtime,
}

impl Connection {
    fn new(config: &HostConfig, peer: &Peer) -> Result<Self> {
        let service = Service::new(format!("ioc-sender-{}", uuid::Uuid::new_v4()));
        let result = (|| {
            let client = ClientConfig {
                endpoint: peer.endpoint.clone(),
                connect_timeout: Some(Duration::from_secs(5)),
                backoff: Some(BackoffConfig::Exponential {
                    config: ExponentialBackoff {
                        max_attempts: 1,
                        ..Default::default()
                    },
                }),
                tls: TlsClientConfig {
                    insecure: false,
                    insecure_skip_verify: false,
                    source: TlsSource::File {
                        cert: format!("{}/client.crt", config.credentials),
                        key: format!("{}/client.key", config.credentials),
                    },
                    ca_source: CaSource::File {
                        path: format!("{}/ca.crt", config.credentials),
                    },
                    include_system_ca_certs_pool: false,
                    tls_version: "tls1.3".into(),
                },
                ..Default::default()
            };
            let id = service
                .connect(client)
                .map_err(|e| anyhow!("SLIM connect: {e:?}"))?;
            let name = Arc::new(Name::from_string(format!(
                "{}-{}",
                config.slim_name,
                uuid::Uuid::new_v4().simple()
            ))?);
            let auth = shadi_identity::require_did_auth_from_env(&config.local_agent)?;
            let did = match &auth {
                shadi_identity::SlimAuth::Did { did, .. } => did.clone(),
                _ => anyhow::bail!("sender requires DID authentication"),
            };
            let app = shadi_identity::create_app(&service, name.clone(), &auth)
                .map_err(|e| anyhow!("SLIM application: {e:?}"))?;
            app.subscribe(name.clone(), Some(id))
                .map_err(|e| anyhow!("SLIM subscribe: {e:?}"))?;
            let runtime = tokio::runtime::Builder::new_multi_thread()
                .worker_threads(2)
                .enable_all()
                .build()?;
            Ok((app, id, name, did, runtime))
        })();
        match result {
            Ok((app, id, name, did, runtime)) => Ok(Self {
                service,
                app,
                id,
                name,
                did,
                runtime,
            }),
            Err(error) => {
                let _ = service.shutdown();
                Err(error)
            }
        }
    }

    fn send(
        &self,
        config: &HostConfig,
        peer: &Peer,
        body: &str,
        gate: Arc<dyn AgentVerifier>,
        prepared: std::time::Instant,
    ) -> Result<String> {
        let span =
            tracing::info_span!("shadi.a2a.send", otel.kind = "client", peer.did = %peer.did);
        span.in_scope(|| {
            let task = uuid::Uuid::new_v4();
            let envelope =
                format!("task_id: {task}\npattern: Development\nepoch: 0\nbody:\n{body}");
            let signed =
                shadi_identity::sign_message_from_env(&config.local_agent, envelope.as_bytes())?;
            let message = insert_dest_did(
                Message::new(Role::User, vec![Part::text(String::from_utf8(signed)?)]),
                &peer.did,
            );
            let session = SessionContext::new(&config.local_agent, format!("ioc-task-{task}"))
                .with_proven_did(self.did.clone());
            let verifier = Arc::new(ProofThen::new(gate));
            let channel = {
                let _enter = self.runtime.enter();
                A2AChannelBuilder::new(
                    self.app.clone(),
                    Arc::new(Name::from_string(peer.slim_name.clone())?),
                    verifier.clone(),
                    session,
                )
                .connection_id(self.id)
                .build()
            };
            let client = A2AClient::new(Box::new(channel));
            tracing::debug!(local_agent = %config.local_agent,
                preparation_ms = prepared.elapsed().as_millis() as u64,
                "SHADi sender entering authorization");
            let result = self.runtime.block_on(async {
                send_once(
                    &client,
                    &verifier,
                    &SendMessageRequest {
                        message,
                        configuration: None,
                        metadata: None,
                        tenant: None,
                    },
                )
                .await
            })?;
            reply(result)
        })
    }
}

impl Drop for Connection {
    fn drop(&mut self) {
        let _ = self.app.unsubscribe(self.name.clone(), Some(self.id));
        let _ = self.service.disconnect(self.id);
        let _ = self.service.shutdown();
    }
}

async fn send_once<T: a2a_client::transport::Transport>(
    client: &A2AClient<T>,
    verifier: &ProofThen,
    request: &SendMessageRequest,
) -> Result<SendMessageResponse, a2a::A2AError> {
    let result = client.send_message(request).await;
    // Terminal channel teardown cannot reclassify an effect already forwarded
    // under the original bounded receipt. No further business request is allowed.
    verifier.terminal.store(true, Ordering::Release);
    // Release the per-message channel even when policy refuses the send.
    let _ = client.destroy().await;
    result
}

struct ProofThen {
    policy: Arc<dyn AgentVerifier>,
    terminal: AtomicBool,
}
impl ProofThen {
    fn new(policy: Arc<dyn AgentVerifier>) -> Self {
        Self {
            policy,
            terminal: AtomicBool::new(false),
        }
    }
}
impl AgentVerifier for ProofThen {
    fn verify(&self, session: &SessionContext) -> SecretResult<()> {
        ioc_shadi_verifier::DidProofVerifier.verify(session)?;
        if self.terminal.load(Ordering::Acquire) {
            return Ok(());
        }
        self.policy.verify(session)
    }
    fn verify_request(
        &self,
        session: &SessionContext,
        request: &RequestContext,
    ) -> SecretResult<()> {
        ioc_shadi_verifier::DidProofVerifier.verify_request(session, request)?;
        if self.terminal.load(Ordering::Acquire) {
            return Err(ioc_shadi_verifier::SecretError::NotAuthorized);
        }
        self.policy.verify_request(session, request)
    }
    fn wants_content(&self) -> bool {
        self.policy.wants_content()
    }
}

fn reply(response: SendMessageResponse) -> Result<String> {
    let (message, state) = match response {
        SendMessageResponse::Message(message) => (Some(message), None),
        SendMessageResponse::Task(task) => (task.status.message, Some(task.status.state)),
    };
    let text = message
        .map(|m| {
            m.parts
                .iter()
                .filter_map(Part::as_text)
                .collect::<Vec<_>>()
                .join(" ")
        })
        .unwrap_or_default();
    if let Some(state) = state {
        if state != TaskState::Completed {
            return Err(anyhow::Error::new(RemoteFailure(format!(
                "peer task {state:?}: {text}"
            ))));
        }
    }
    Ok(text)
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::sync::atomic::AtomicUsize;
    struct CountingVerifier(Arc<AtomicUsize>);
    impl AgentVerifier for CountingVerifier {
        fn verify(&self, _: &SessionContext) -> SecretResult<()> {
            self.0.fetch_add(1, Ordering::SeqCst);
            Ok(())
        }
        fn verify_request(&self, _: &SessionContext, _: &RequestContext) -> SecretResult<()> {
            self.0.fetch_add(1, Ordering::SeqCst);
            Ok(())
        }
    }
    #[test]
    fn missing_did_proof_never_reaches_policy() {
        let calls = Arc::new(AtomicUsize::new(0));
        let verifier = ProofThen::new(Arc::new(CountingVerifier(calls.clone())));
        let session = SessionContext::new("source", "session");
        assert!(verifier.verify(&session).is_err());
        assert!(verifier
            .verify_request(&session, &RequestContext::new())
            .is_err());
        assert_eq!(calls.load(Ordering::SeqCst), 0);
    }
    struct BoundedVerifier {
        clock: Arc<AtomicUsize>,
        generation: Arc<AtomicUsize>,
        rejected: Arc<std::sync::atomic::AtomicBool>,
    }
    impl AgentVerifier for BoundedVerifier {
        fn verify(&self, _: &SessionContext) -> SecretResult<()> {
            if self.clock.load(Ordering::SeqCst) >= 30
                || self.generation.load(Ordering::SeqCst) != 1
            {
                self.rejected.store(true, Ordering::SeqCst);
                return Err(ioc_shadi_verifier::SecretError::NotAuthorized);
            }
            Ok(())
        }
        fn verify_request(&self, session: &SessionContext, _: &RequestContext) -> SecretResult<()> {
            self.verify(session)
        }
    }

    #[tokio::test]
    async fn completed_dispatch_survives_original_lease_expiry_during_response() {
        use std::io::{Read, Write};
        let clock = Arc::new(AtomicUsize::new(0));
        let effects = Arc::new(AtomicUsize::new(0));
        let rejected = Arc::new(std::sync::atomic::AtomicBool::new(false));
        let verifier = Arc::new(ProofThen::new(Arc::new(BoundedVerifier {
            clock: clock.clone(),
            generation: Arc::new(AtomicUsize::new(1)),
            rejected: rejected.clone(),
        })));
        let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        listener.set_nonblocking(true).unwrap();
        let address = listener.local_addr().unwrap();
        let server_effects = effects.clone();
        let server = std::thread::spawn(move || {
            let started = std::time::Instant::now();
            let mut stream = loop {
                match listener.accept() {
                    Ok((stream, _)) => break stream,
                    Err(error)
                        if error.kind() == std::io::ErrorKind::WouldBlock
                            && started.elapsed() < Duration::from_secs(5) =>
                    {
                        std::thread::sleep(Duration::from_millis(1))
                    }
                    Err(error) => panic!("upstream connection missing: {error}"),
                }
            };
            stream
                .set_read_timeout(Some(Duration::from_secs(5)))
                .unwrap();
            let mut bytes = Vec::new();
            let mut buffer = [0; 4096];
            let body_offset = loop {
                let size = stream.read(&mut buffer).unwrap();
                assert!(size > 0);
                bytes.extend_from_slice(&buffer[..size]);
                if let Some(offset) = bytes.windows(4).position(|v| v == b"\r\n\r\n") {
                    break offset + 4;
                }
            };
            let headers = std::str::from_utf8(&bytes[..body_offset])
                .unwrap()
                .to_lowercase();
            let length: usize = headers
                .lines()
                .find_map(|line| line.strip_prefix("content-length: "))
                .unwrap()
                .parse()
                .unwrap();
            while bytes.len() < body_offset + length {
                let size = stream.read(&mut buffer).unwrap();
                assert!(size > 0);
                bytes.extend_from_slice(&buffer[..size]);
            }
            let request: serde_json::Value =
                serde_json::from_slice(&bytes[body_offset..body_offset + length]).unwrap();
            assert_eq!(request["method"], "SendMessage");
            server_effects.fetch_add(1, Ordering::SeqCst);
            // Controlled time advances only after the upstream effect, before its response.
            clock.store(31, Ordering::SeqCst);
            let message = Message::new(Role::Agent, vec![Part::text("done")]);
            let body = serde_json::json!({"jsonrpc":"2.0","id":request["id"],"result":SendMessageResponse::Message(message)})
                .to_string();
            write!(stream, "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: {}\r\nConnection: close\r\n\r\n{}", body.len(), body).unwrap();
        });
        let channel = shadi_a2a::A2AChannel::connect(
            shadi_a2a::A2ALocator::new(shadi_a2a::A2ABinding::Jsonrpc, format!("http://{address}")),
            verifier.clone(),
            SessionContext::new("source", "session").with_proven_did("did:key:source"),
        )
        .await
        .unwrap();
        let client = A2AClient::new(Box::new(channel));
        let result = send_once(
            &client,
            &verifier,
            &SendMessageRequest {
                message: Message::new(Role::User, vec![Part::text("request")]),
                configuration: None,
                metadata: None,
                tenant: None,
            },
        )
        .await
        .unwrap();
        server.join().unwrap();
        assert_eq!(reply(result).unwrap(), "done");
        assert_eq!(effects.load(Ordering::SeqCst), 1);
        let session = SessionContext::new("source", "session").with_proven_did("did:key:source");
        assert!(verifier.verify(&session).is_ok());
        assert!(verifier
            .verify_request(&session, &RequestContext::new())
            .is_err());
        assert!(
            !rejected.load(Ordering::SeqCst),
            "cleanup must not invalidate completed work"
        );
    }

    #[tokio::test]
    async fn retired_or_replaced_dispatch_never_reaches_upstream() {
        for (clock, generation) in [(31, 1), (0, 2), (0, 0)] {
            let verifier = Arc::new(ProofThen::new(Arc::new(BoundedVerifier {
                clock: Arc::new(AtomicUsize::new(clock)),
                generation: Arc::new(AtomicUsize::new(generation)),
                rejected: Arc::new(std::sync::atomic::AtomicBool::new(false)),
            })));
            let listener = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
            listener.set_nonblocking(true).unwrap();
            let channel = shadi_a2a::A2AChannel::connect(
                shadi_a2a::A2ALocator::new(
                    shadi_a2a::A2ABinding::Jsonrpc,
                    format!("http://{}", listener.local_addr().unwrap()),
                ),
                verifier.clone(),
                SessionContext::new("source", "session").with_proven_did("did:key:source"),
            )
            .await
            .unwrap();
            let client = A2AClient::new(Box::new(channel));
            assert!(send_once(
                &client,
                &verifier,
                &SendMessageRequest {
                    message: Message::new(Role::User, vec![Part::text("request")]),
                    configuration: None,
                    metadata: None,
                    tenant: None,
                }
            )
            .await
            .is_err());
            assert_eq!(
                listener.accept().unwrap_err().kind(),
                std::io::ErrorKind::WouldBlock
            );
        }
    }
    #[test]
    fn generated_host_config_requires_known_preconnect_peer() {
        let mut config: HostConfig = serde_json::from_value(serde_json::json!({
            "activation":{"path":"/tmp/host-test-control.json","epoch":"test","generation":"test"},
            "local_agent":"source", "slim_name":"ioc/demo/source", "listen":"0.0.0.0:46357",
            "credentials":"/credentials", "authorization_url":"https://verifier/evaluate", "peers":{}
        })).unwrap();
        assert!(config.validate().is_ok());
        config.preconnect.push("unknown".into());
        assert!(config.validate().is_err());
    }
}

#![doc = include_str!("../README.md")]
#![forbid(unsafe_code)]
// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

mod activation;
mod config;
pub use activation::{ActivationConfig, ActivationGate, ActivationProof, KubernetesActivation};
pub mod observation;

pub use agent_secrets::{
    AgentVerifier, DidProofVerifier, RequestContext, SecretError, SecretResult, SessionContext,
};
pub use config::{InitError, VerifierConfig};
use opentelemetry::trace::TraceContextExt;
use reqwest::blocking::Client;
use serde::{Deserialize, Serialize};
use std::io::Read;
use std::sync::mpsc::{self, SyncSender};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};
use tracing_opentelemetry::OpenTelemetrySpanExt;

#[derive(Clone, Debug, Serialize)]
pub struct Metadata {
    pub evaluation_id: String,
    pub message_id: String,
    pub local_agent: String,
    #[serde(skip_serializing_if = "String::is_empty")]
    pub destination_did: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub protocol: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub destination: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub tool_name: Option<String>,
    pub point: &'static str,
    pub application_evidence: bool,
    pub trace_id: String,
    pub span_id: String,
    pub send_trace_id: String,
    pub send_span_id: String,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub decision_deadline_ms: Option<i64>,
    /// Observe session the sender says the activity belongs to: a pointer, never content.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub session_id: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub event_id: Option<String>,
}

#[derive(Default)]
struct ObserveRefs<'a> {
    session_id: Option<&'a str>,
    event_id: Option<&'a str>,
}

/// Reference to the protected activity, not the still-running transport span.
#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Activity {
    pub trace_id: String,
    pub span_id: String,
}

impl Activity {
    pub fn valid(&self) -> bool {
        fn id(s: &str, n: usize) -> bool {
            s.len() == n
                && s.bytes()
                    .all(|b| b.is_ascii_digit() || (b'a'..=b'f').contains(&b))
                && s.bytes().any(|b| b != b'0')
        }
        id(&self.trace_id, 32) && id(&self.span_id, 16)
    }
    pub fn current() -> Self {
        let context = tracing::Span::current().context();
        let span = context.span();
        Self {
            trace_id: span.span_context().trace_id().to_string(),
            span_id: span.span_context().span_id().to_string(),
        }
    }
}

#[derive(Clone, Debug)]
pub struct AuthorizationReceipt {
    pub metadata: Metadata,
    pub authorization_record_id: String,
    pub allowed: bool,
    pub returned_disposition: String,
    pub degradation_reason: String,
    pub activation: Option<ActivationProof>,
    gate: Arc<ActivationGate>,
    activation_deadline: Option<Instant>,
    generation_rejected: Arc<std::sync::atomic::AtomicBool>,
}

impl AuthorizationReceipt {
    pub fn check(&self) -> Result<(), AuthorizationError> {
        if self.allowed {
            let result = (|| {
                if self
                    .activation_deadline
                    .is_none_or(|deadline| Instant::now() >= deadline)
                {
                    return Err(AuthorizationError::InactiveGeneration);
                }
                self.gate.check_receipt(
                    self.activation
                        .as_ref()
                        .ok_or(AuthorizationError::InactiveGeneration)?,
                )
            })();
            if result.is_err() {
                self.generation_rejected
                    .store(true, std::sync::atomic::Ordering::SeqCst);
            }
            result
        } else if self.returned_disposition == "block" && self.degradation_reason.is_empty() {
            Err(AuthorizationError::Denied)
        } else {
            Err(AuthorizationError::HttpStatus(503))
        }
    }
}

#[derive(Clone, Debug, Deserialize, PartialEq, Eq)]
#[serde(rename_all = "snake_case")]
enum Decision {
    Allow,
    Deny,
}

#[derive(Clone, Debug, Deserialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
struct Verdict {
    evaluation_id: String,
    decision: Decision,
    authorization_record_id: String,
    #[serde(default)]
    returned_disposition: String,
    #[serde(default)]
    degradation_reason: String,
    #[serde(default)]
    activation: Option<ActivationProof>,
}

/// Denial and failures have the same fail-closed effect, but remain distinguishable to the host.
#[derive(Clone, Copy, Debug, PartialEq, Eq, thiserror::Error)]
pub enum AuthorizationError {
    #[error("inactive_generation")]
    InactiveGeneration,
    #[error("denied")]
    Denied,
    #[error("invalid_metadata")]
    InvalidMetadata,
    #[error("identity_mismatch")]
    IdentityMismatch,
    #[error("queue_unavailable")]
    QueueUnavailable,
    #[error("timeout")]
    Timeout,
    #[error("connection_error")]
    Connection,
    #[error("http_error")]
    HttpStatus(u16),
    #[error("response_error")]
    Response,
    #[error("response_too_large")]
    ResponseTooLarge,
    #[error("malformed_response")]
    MalformedResponse,
    #[error("correlation_mismatch")]
    CorrelationMismatch,
}

type Outcome = Result<Verdict, AuthorizationError>;

struct Job {
    metadata: Metadata,
    deadline: Instant,
    reply: SyncSender<Outcome>,
}

/// Reusable synchronous SHADi verifier with one persistent HTTP worker.
/// Share through Arc across sends. No agent business logic or transport is owned here.
pub struct RemoteVerifier {
    queue: SyncSender<Job>,
    budget: Duration,
    local_agent: String,
    gate: Arc<ActivationGate>,
}

impl RemoteVerifier {
    /// Validate configuration and construct the mTLS client on its own worker thread.
    pub fn new(mut config: VerifierConfig) -> Result<Self, InitError> {
        let endpoint = config.validate()?;
        let gate = ActivationGate::new(config.activation.take().ok_or(
            InitError::InvalidConfig("controller activation is required"),
        )?)
        .map_err(|_| InitError::InvalidConfig("invalid controller activation"))?;
        let budget = config.timeout;
        let local_agent = config.local_agent.clone();
        let (queue, jobs) = mpsc::sync_channel::<Job>(config.queue_capacity);
        let (ready, started) = mpsc::sync_channel(1);
        // reqwest's blocking client must be constructed, used and dropped outside Tokio.
        // One worker and one client live across sends and caller-runtime lifetimes.
        std::thread::Builder::new()
            .name("authorization-http".into())
            .spawn(move || {
                let client = (|| {
                    Client::builder()
                        .https_only(true)
                        .no_proxy()
                        .redirect(reqwest::redirect::Policy::none())
                        .tls_built_in_root_certs(false)
                        .add_root_certificate(reqwest::Certificate::from_pem(&config.ca_pem)?)
                        .identity(reqwest::Identity::from_pem(&config.identity_pem)?)
                        .timeout(budget)
                        .build()
                })();
                let client = match client {
                    Ok(client) => client,
                    Err(error) => {
                        let _ = ready.send(Err(InitError::Client(error)));
                        return;
                    }
                };
                if ready.send(Ok(())).is_err() {
                    return;
                }
                for job in jobs {
                    let result = evaluate(&client, &endpoint, config.max_response_bytes, &job);
                    // A caller that timed out has dropped its receiver. No late result
                    // can invoke the A2A transport, which only the caller owns.
                    let _ = job.reply.send(result);
                }
            })
            .map_err(InitError::WorkerStart)?;
        started.recv().map_err(|_| InitError::WorkerStopped)??;
        Ok(Self {
            queue,
            budget,
            local_agent,
            gate,
        })
    }

    /// Run the same gate as verify_request, preserving typed failure details for host logging.
    /// Neither the prompt nor the caller's message ID determines local evaluation identity.
    pub fn evaluate_request(
        &self,
        session: &SessionContext,
        request: &RequestContext,
        activity: &Activity,
        send: &Activity,
    ) -> Result<AuthorizationReceipt, AuthorizationError> {
        self.evaluate_request_with_deadline(session, request, activity, send, None)
    }

    pub fn evaluate_request_with_deadline(
        &self,
        session: &SessionContext,
        request: &RequestContext,
        activity: &Activity,
        send: &Activity,
        decision_deadline_ms: Option<i64>,
    ) -> Result<AuthorizationReceipt, AuthorizationError> {
        self.evaluate_request_with_session(
            session,
            request,
            activity,
            send,
            decision_deadline_ms,
            None,
        )
    }

    /// Like `evaluate_request_with_deadline`, carrying the sender's Observe session ID.
    pub fn evaluate_request_with_session(
        &self,
        session: &SessionContext,
        request: &RequestContext,
        activity: &Activity,
        send: &Activity,
        decision_deadline_ms: Option<i64>,
        observe_session_id: Option<&str>,
    ) -> Result<AuthorizationReceipt, AuthorizationError> {
        let receipt = self.evaluate_dispatch(
            session,
            request,
            activity,
            send,
            decision_deadline_ms,
            ObserveRefs {
                session_id: observe_session_id,
                ..Default::default()
            },
        )?;
        receipt.check()?;
        Ok(receipt)
    }

    fn evaluate_dispatch(
        &self,
        session: &SessionContext,
        request: &RequestContext,
        activity: &Activity,
        send: &Activity,
        decision_deadline_ms: Option<i64>,
        observe: ObserveRefs<'_>,
    ) -> Result<AuthorizationReceipt, AuthorizationError> {
        if [observe.session_id, observe.event_id]
            .into_iter()
            .flatten()
            .any(|s| s.is_empty() || s.len() > 256 || s.chars().any(|c| c.is_control()))
        {
            return Err(AuthorizationError::InvalidMetadata);
        }
        if session.agent_id != self.local_agent {
            return Err(AuthorizationError::IdentityMismatch);
        }
        let (Some(message), Some(destination)) = (&request.message_id, &request.destination_did)
        else {
            return Err(AuthorizationError::InvalidMetadata);
        };
        if !activity.valid()
            || !send.valid()
            || activity.trace_id != send.trace_id
            || activity.span_id == send.span_id
            || request.content.is_some()
            || [message, destination].iter().any(|v| {
                v.is_empty()
                    || v.len() > 256
                    || v.chars().any(|c| c.is_whitespace() || c.is_control())
            })
        {
            return Err(AuthorizationError::InvalidMetadata);
        }
        let metadata = Metadata {
            evaluation_id: request.evaluation_id().to_string(),
            message_id: message.clone(),
            local_agent: self.local_agent.clone(),
            destination_did: destination.clone(),
            protocol: None,
            destination: None,
            tool_name: None,
            point: "sender",
            application_evidence: true,
            trace_id: activity.trace_id.clone(),
            span_id: activity.span_id.clone(),
            send_trace_id: send.trace_id.clone(),
            send_span_id: send.span_id.clone(),
            decision_deadline_ms,
            session_id: observe.session_id.map(str::to_owned),
            event_id: observe.event_id.map(str::to_owned),
        };
        self.evaluate_metadata(metadata)
    }

    /// Metadata-only gate shared by A2A and native MCP transports. Source identity
    /// always comes from operator configuration, not the application's payload.
    /// Retains denied receipts for audit; callers must check the receipt before sending.
    pub fn evaluate_metadata(
        &self,
        metadata: Metadata,
    ) -> Result<AuthorizationReceipt, AuthorizationError> {
        if metadata.local_agent != self.local_agent {
            return Err(AuthorizationError::IdentityMismatch);
        }
        let activity = Activity {
            trace_id: metadata.trace_id.clone(),
            span_id: metadata.span_id.clone(),
        };
        let send = Activity {
            trace_id: metadata.send_trace_id.clone(),
            span_id: metadata.send_span_id.clone(),
        };
        if !activity.valid()
            || !send.valid()
            || activity.trace_id != send.trace_id
            || activity.span_id == send.span_id
            || metadata.point != "sender"
            || [&metadata.evaluation_id, &metadata.message_id]
                .iter()
                .any(|s| s.is_empty() || s.len() > 256 || s.chars().any(char::is_control))
            || [&metadata.session_id, &metadata.event_id].iter().any(|id| {
                id.as_ref().is_some_and(|s| {
                    s.is_empty() || s.len() > 256 || s.chars().any(char::is_control)
                })
            })
        {
            return Err(AuthorizationError::InvalidMetadata);
        }
        match metadata.protocol.as_deref() {
            None | Some("a2a")
                if !metadata.destination_did.is_empty()
                    && metadata.destination.is_none()
                    && metadata.tool_name.is_none() => {}
            Some("mcp")
                if metadata.destination_did.is_empty()
                    && metadata.destination.as_ref().is_some_and(|s| !s.is_empty())
                    && metadata.tool_name.as_ref().is_some_and(|s| !s.is_empty()) => {}
            _ => return Err(AuthorizationError::InvalidMetadata),
        }
        self.gate.check()?;
        let verdict = self.authorize(metadata.clone())?;
        let activation_deadline = verdict
            .activation
            .as_ref()
            .and_then(|proof| proof.remaining().ok())
            .and_then(|remaining| Instant::now().checked_add(remaining));
        Ok(AuthorizationReceipt {
            metadata,
            authorization_record_id: verdict.authorization_record_id,
            activation: verdict.activation,
            activation_deadline,
            gate: self.gate.clone(),
            generation_rejected: Arc::new(std::sync::atomic::AtomicBool::new(false)),
            allowed: verdict.decision == Decision::Allow,
            returned_disposition: if verdict.returned_disposition.is_empty()
                && verdict.decision == Decision::Allow
            {
                "allow".into()
            } else {
                verdict.returned_disposition
            },
            degradation_reason: verdict.degradation_reason,
        })
    }

    fn authorize(&self, metadata: Metadata) -> Outcome {
        let deadline = authorization_deadline(self.budget, metadata.decision_deadline_ms)?;
        let (reply, response) = mpsc::sync_channel(1);
        self.queue
            .try_send(Job {
                metadata,
                deadline,
                reply,
            })
            .map_err(|_| AuthorizationError::QueueUnavailable)?;
        let remaining = deadline
            .checked_duration_since(Instant::now())
            .ok_or(AuthorizationError::Timeout)?;
        let result = response
            .recv_timeout(remaining)
            .map_err(|_| AuthorizationError::Timeout)?;
        if Instant::now() >= deadline {
            return Err(AuthorizationError::Timeout);
        }
        result
    }
}

fn authorization_deadline(
    budget: Duration,
    carrier: Option<i64>,
) -> Result<Instant, AuthorizationError> {
    let now = Instant::now();
    let mut deadline = now + budget;
    if let Some(ms) = carrier {
        if ms <= 0 {
            return Err(AuthorizationError::InvalidMetadata);
        }
        let absolute = UNIX_EPOCH
            .checked_add(Duration::from_millis(ms as u64))
            .ok_or(AuthorizationError::InvalidMetadata)?;
        let remaining = absolute
            .duration_since(SystemTime::now())
            .map_err(|_| AuthorizationError::Timeout)?;
        deadline = deadline.min(
            now.checked_add(remaining)
                .ok_or(AuthorizationError::InvalidMetadata)?,
        );
    }
    Ok(deadline)
}

fn evaluate(client: &Client, url: &reqwest::Url, max_response_bytes: usize, job: &Job) -> Outcome {
    let remaining = job
        .deadline
        .checked_duration_since(Instant::now())
        .ok_or(AuthorizationError::Timeout)?;
    let response = client
        .post(url.clone())
        .timeout(remaining)
        .json(&job.metadata)
        .send()
        .map_err(|e| {
            if e.is_timeout() {
                AuthorizationError::Timeout
            } else {
                AuthorizationError::Connection
            }
        })?;
    if response.status() != reqwest::StatusCode::OK
        && response.status() != reqwest::StatusCode::SERVICE_UNAVAILABLE
    {
        return Err(AuthorizationError::HttpStatus(response.status().as_u16()));
    }
    let status = response.status();
    let mut bytes = Vec::new();
    response
        .take(max_response_bytes as u64 + 1)
        .read_to_end(&mut bytes)
        .map_err(|_| AuthorizationError::Response)?;
    if bytes.len() > max_response_bytes {
        return Err(AuthorizationError::ResponseTooLarge);
    }
    let verdict: Verdict =
        serde_json::from_slice(&bytes).map_err(|_| AuthorizationError::MalformedResponse)?;
    if verdict.evaluation_id != job.metadata.evaluation_id {
        return Err(AuthorizationError::CorrelationMismatch);
    }
    if !uuid::Uuid::parse_str(&verdict.authorization_record_id)
        .is_ok_and(|id| id.to_string() == verdict.authorization_record_id && !id.is_nil())
    {
        return Err(AuthorizationError::MalformedResponse);
    }
    if Instant::now() >= job.deadline {
        return Err(AuthorizationError::Timeout);
    }
    if (status != reqwest::StatusCode::OK && verdict.decision == Decision::Allow)
        || (verdict.decision == Decision::Allow
            && (!verdict.degradation_reason.is_empty()
                || (!verdict.returned_disposition.is_empty()
                    && verdict.returned_disposition != "allow")))
        || (verdict.decision == Decision::Deny
            && verdict.returned_disposition == "allow"
            && verdict.degradation_reason.is_empty())
    {
        return Err(AuthorizationError::MalformedResponse);
    }
    Ok(verdict)
}

/// One instance per dispatch. Approval only enables local cleanup for that channel;
/// a second send must obtain its own verifier and evaluation identity.
pub struct DispatchVerifier {
    remote: Arc<RemoteVerifier>,
    activity: Activity,
    decision_deadline_ms: Option<i64>,
    session_id: Option<String>,
    event_id: Option<String>,
    state: Mutex<DispatchState>,
}

#[derive(Default)]
struct DispatchState {
    started: bool,
    authorized: bool,
    receipt: Option<AuthorizationReceipt>,
    error: Option<AuthorizationError>,
}

impl DispatchVerifier {
    pub fn new(remote: Arc<RemoteVerifier>, activity: Activity) -> Self {
        Self::new_with_deadline(remote, activity, None)
    }
    pub fn new_with_deadline(
        remote: Arc<RemoteVerifier>,
        activity: Activity,
        decision_deadline_ms: Option<i64>,
    ) -> Self {
        Self {
            remote,
            activity,
            decision_deadline_ms,
            session_id: None,
            event_id: None,
            state: Mutex::new(DispatchState::default()),
        }
    }
    /// Carries the sender's Observe session ID to the authorization request.
    pub fn with_session_id(mut self, session_id: Option<String>) -> Self {
        self.session_id = session_id;
        self
    }
    /// Carries the sender's Observe `event.id` (the `*.message.sent` event of the send) to the
    /// authorization request.
    pub fn with_event_id(mut self, event_id: Option<String>) -> Self {
        self.event_id = event_id;
        self
    }
    pub fn take_receipt(&self) -> Option<AuthorizationReceipt> {
        self.state.lock().ok().and_then(|mut s| s.receipt.take())
    }
    pub fn authorization_error(&self) -> Option<AuthorizationError> {
        self.state.lock().ok().and_then(|s| s.error)
    }
}

impl AgentVerifier for DispatchVerifier {
    fn verify(&self, session: &SessionContext) -> SecretResult<()> {
        let mut state = self.state.lock().map_err(|_| SecretError::NotAuthorized)?;
        if session.agent_id != self.remote.local_agent || !state.authorized {
            return Err(SecretError::NotAuthorized);
        }
        let result = state
            .receipt
            .as_ref()
            .ok_or(AuthorizationError::InactiveGeneration)
            .and_then(|receipt| receipt.check());
        if let Err(error) = result {
            state.authorized = false;
            state.error = Some(error);
            return Err(SecretError::NotAuthorized);
        }
        Ok(())
    }

    fn verify_request(
        &self,
        session: &SessionContext,
        request: &RequestContext,
    ) -> SecretResult<()> {
        {
            let mut state = self.state.lock().map_err(|_| SecretError::NotAuthorized)?;
            if state.started {
                return Err(SecretError::NotAuthorized);
            }
            state.started = true;
        }
        let send = Activity::current();
        let started = Instant::now();
        let receipt = match self.remote.evaluate_dispatch(
            session,
            request,
            &self.activity,
            &send,
            self.decision_deadline_ms,
            ObserveRefs {
                session_id: self.session_id.as_deref(),
                event_id: self.event_id.as_deref(),
            },
        ) {
            Ok(receipt) => receipt,
            Err(error) => {
                tracing::warn!(error = ?error, local_agent = %self.remote.local_agent,
                    trace_id = %self.activity.trace_id, span_id = %self.activity.span_id,
                    send_trace_id = %send.trace_id, send_span_id = %send.span_id,
                    elapsed_ms = started.elapsed().as_millis() as u64,
                    "SHADi sender authorization failed");
                if let Ok(mut state) = self.state.lock() {
                    state.error = Some(error);
                }
                return Err(SecretError::NotAuthorized);
            }
        };
        let mut state = self.state.lock().map_err(|_| SecretError::NotAuthorized)?;
        let result = receipt.check();
        state.authorized = result.is_ok();
        state.error = result.err();
        state.receipt = Some(receipt);
        result.map_err(|_| SecretError::NotAuthorized)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    fn allowed_verdict(id: String) -> Verdict {
        Verdict {
            evaluation_id: "evaluation".into(),
            decision: Decision::Allow,
            authorization_record_id: id,
            returned_disposition: "allow".into(),
            degradation_reason: String::new(),
            activation: Some(ActivationGate::fixture().check().unwrap()),
        }
    }

    fn activity() -> Activity {
        Activity {
            trace_id: "0123456789abcdef0123456789abcdef".into(),
            span_id: "0123456789abcdef".into(),
        }
    }
    fn send() -> Activity {
        Activity {
            span_id: "fedcba9876543210".into(),
            ..activity()
        }
    }
    fn metadata() -> Metadata {
        Metadata {
            evaluation_id: "evaluation".into(),
            message_id: "caller-id".into(),
            local_agent: "sender".into(),
            destination_did: "did:key:receiver".into(),
            protocol: None,
            destination: None,
            tool_name: None,
            point: "sender",
            application_evidence: true,
            trace_id: activity().trace_id,
            span_id: activity().span_id,
            send_trace_id: send().trace_id,
            send_span_id: send().span_id,
            decision_deadline_ms: None,
            session_id: None,
            event_id: None,
        }
    }
    fn request() -> RequestContext {
        let mut r = RequestContext::new();
        r.message_id = Some("caller-id".into());
        r.destination_did = Some("did:key:receiver".into());
        r
    }
    fn verifier() -> (RemoteVerifier, mpsc::Receiver<Job>) {
        let (queue, jobs) = mpsc::sync_channel(1);
        (
            RemoteVerifier {
                queue,
                budget: Duration::from_secs(1),
                local_agent: "sender".into(),
                gate: ActivationGate::fixture(),
            },
            jobs,
        )
    }

    #[test]
    fn reference_and_send_span_are_distinct_and_content_is_absent() {
        let (remote, jobs) = verifier();
        let record = uuid::Uuid::new_v4().to_string();
        let expected = record.clone();
        let request = request();
        let evaluation = request.evaluation_id().to_owned();
        let worker = std::thread::spawn(move || {
            let job = jobs.recv().unwrap();
            assert_eq!(job.metadata.evaluation_id, evaluation);
            assert_eq!(job.metadata.span_id, activity().span_id);
            assert_eq!(job.metadata.send_span_id, send().span_id);
            assert!(serde_json::to_value(&job.metadata)
                .unwrap()
                .get("content")
                .is_none());
            job.reply.send(Ok(allowed_verdict(record))).unwrap();
        });
        let receipt = remote
            .evaluate_request(
                &SessionContext::new("sender", "session"),
                &request,
                &activity(),
                &send(),
            )
            .unwrap();
        assert_eq!(receipt.authorization_record_id, expected);
        worker.join().unwrap();
    }
    #[test]
    fn explicit_denial_retains_receipt_but_never_allows_transport() {
        let (remote, jobs) = verifier();
        let record = uuid::Uuid::new_v4().to_string();
        let expected = record.clone();
        let worker = std::thread::spawn(move || {
            let job = jobs.recv().unwrap();
            job.reply
                .send(Ok(Verdict {
                    evaluation_id: job.metadata.evaluation_id.clone(),
                    decision: Decision::Deny,
                    authorization_record_id: record,
                    returned_disposition: "block".into(),
                    degradation_reason: String::new(),
                    activation: None,
                }))
                .unwrap();
        });
        let receipt = remote
            .evaluate_dispatch(
                &SessionContext::new("sender", "session"),
                &request(),
                &activity(),
                &send(),
                None,
                ObserveRefs::default(),
            )
            .unwrap();
        assert_eq!(receipt.authorization_record_id, expected);
        assert_eq!(receipt.check(), Err(AuthorizationError::Denied));
        worker.join().unwrap();
    }
    #[test]
    fn native_mcp_uses_the_same_queue_and_keeps_the_sdk_event_reference() {
        let (remote, jobs) = verifier();
        let mut data = metadata();
        data.protocol = Some("mcp".into());
        data.destination_did.clear();
        data.destination = Some("ioc/demo/tools".into());
        data.tool_name = Some("calculate".into());
        data.event_id = Some("event-1".into());
        let worker = std::thread::spawn(move || {
            let job = jobs.recv().unwrap();
            assert_eq!(job.metadata.event_id.as_deref(), Some("event-1"));
            assert!(job.metadata.destination_did.is_empty());
            job.reply
                .send(Ok(allowed_verdict(uuid::Uuid::new_v4().to_string())))
                .unwrap();
        });
        assert!(remote.evaluate_metadata(data).is_ok());
        worker.join().unwrap();
    }

    #[test]
    fn metadata_cannot_mix_protocol_targets_or_malformed_event_references() {
        let (remote, jobs) = verifier();
        let mut mixed = metadata();
        mixed.protocol = Some("mcp".into());
        mixed.destination = Some("ioc/demo/tools".into());
        mixed.tool_name = Some("calculate".into());
        assert!(matches!(
            remote.evaluate_metadata(mixed),
            Err(AuthorizationError::InvalidMetadata)
        ));
        let mut malformed = metadata();
        malformed.event_id = Some("event\n1".into());
        assert!(matches!(
            remote.evaluate_metadata(malformed),
            Err(AuthorizationError::InvalidMetadata)
        ));
        assert!(jobs.try_recv().is_err());
    }
    #[test]
    fn invalid_identity_activity_or_content_never_enters_queue() {
        let (remote, jobs) = verifier();
        let session = SessionContext::new("sender", "session");
        assert!(matches!(
            remote.evaluate_request(
                &SessionContext::new("impostor", "session"),
                &request(),
                &activity(),
                &send()
            ),
            Err(AuthorizationError::IdentityMismatch)
        ));
        let mut content = request();
        content.content = Some("must not leak".into());
        for r in [RequestContext::new(), content] {
            assert!(matches!(
                remote.evaluate_request(&session, &r, &activity(), &send()),
                Err(AuthorizationError::InvalidMetadata)
            ));
        }
        assert!(remote
            .evaluate_request(&session, &request(), &activity(), &activity())
            .is_err());
        assert!(matches!(jobs.try_recv(), Err(mpsc::TryRecvError::Empty)));
    }
    #[test]
    fn saturated_queue_fails_immediately() {
        let (queue, _held) = mpsc::sync_channel(0);
        let remote = RemoteVerifier {
            queue,
            budget: Duration::from_secs(1),
            local_agent: "sender".into(),
            gate: ActivationGate::fixture(),
        };
        assert_eq!(
            remote.authorize(metadata()),
            Err(AuthorizationError::QueueUnavailable)
        );
    }
    #[test]
    fn queue_wait_is_bounded_and_late_approval_is_discarded() {
        let (queue, jobs) = mpsc::sync_channel(1);
        let remote = RemoteVerifier {
            queue,
            budget: Duration::from_millis(20),
            local_agent: "sender".into(),
            gate: ActivationGate::fixture(),
        };
        assert_eq!(
            remote.authorize(metadata()),
            Err(AuthorizationError::Timeout)
        );
        let job = jobs.recv().unwrap();
        assert!(Instant::now() >= job.deadline);
        assert!(job
            .reply
            .send(Ok(allowed_verdict(uuid::Uuid::new_v4().to_string())))
            .is_err());
    }
    #[test]
    fn stopped_worker_and_missing_send_span_fail_closed() {
        let (remote, jobs) = verifier();
        drop(jobs);
        assert_eq!(
            remote.authorize(metadata()),
            Err(AuthorizationError::QueueUnavailable)
        );
        let gate = DispatchVerifier::new(Arc::new(remote), activity());
        assert!(!gate.wants_content());
        assert!(gate
            .verify_request(&SessionContext::new("sender", "s"), &request())
            .is_err());
        assert!(gate.verify(&SessionContext::new("sender", "s")).is_err());
        assert!(gate.take_receipt().is_none());
    }
    #[test]
    fn observe_session_id_is_carried_in_the_authorization_metadata_when_given() {
        for session in [Some("noa-trip-planner-mas_1234"), None] {
            let (remote, jobs) = verifier();
            let ms = std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_millis() as i64
                + 30;
            let _ = remote.evaluate_request_with_session(
                &SessionContext::new("sender", "session"),
                &request(),
                &activity(),
                &send(),
                Some(ms),
                session,
            );
            let job = jobs.recv().unwrap();
            assert_eq!(job.metadata.session_id.as_deref(), session);
            let _ = job
                .reply
                .send(Ok(allowed_verdict(uuid::Uuid::new_v4().to_string())));
        }
    }
    #[test]
    fn sender_event_reference_is_optional_validated_and_never_carries_content() {
        for id in [Some("native-event-123"), None] {
            let (remote, jobs) = verifier();
            let ms = SystemTime::now()
                .duration_since(UNIX_EPOCH)
                .unwrap()
                .as_millis() as i64
                + 20;
            let _ = remote.evaluate_dispatch(
                &SessionContext::new("sender", "session"),
                &request(),
                &activity(),
                &send(),
                Some(ms),
                ObserveRefs {
                    event_id: id,
                    ..Default::default()
                },
            );
            let job = jobs.recv().unwrap();
            assert_eq!(job.metadata.event_id.as_deref(), id);
        }
        for bad in ["".to_owned(), "line\nbreak".to_owned(), "x".repeat(257)] {
            let (remote, jobs) = verifier();
            assert!(matches!(
                remote.evaluate_dispatch(
                    &SessionContext::new("sender", "session"),
                    &request(),
                    &activity(),
                    &send(),
                    None,
                    ObserveRefs {
                        event_id: Some(&bad),
                        ..Default::default()
                    }
                ),
                Err(AuthorizationError::InvalidMetadata)
            ));
            assert!(jobs.try_recv().is_err());
        }
    }
    #[test]
    fn malformed_observe_session_id_never_enters_the_authorization_queue() {
        for bad in ["".to_string(), "a\nb".to_string(), "x".repeat(257)] {
            let (remote, jobs) = verifier();
            assert!(matches!(
                remote.evaluate_request_with_session(
                    &SessionContext::new("sender", "session"),
                    &request(),
                    &activity(),
                    &send(),
                    None,
                    Some(&bad)
                ),
                Err(AuthorizationError::InvalidMetadata)
            ));
            assert!(matches!(jobs.try_recv(), Err(mpsc::TryRecvError::Empty)));
        }
    }
    #[test]
    fn invalid_pem_fails_at_startup() {
        assert!(matches!(
            RemoteVerifier::new(
                VerifierConfig::new("https://policy.test/evaluate", "sender", vec![1], vec![1])
                    .with_activation(ActivationConfig {
                        path: "/tmp/invalid-pem-fixture.json".into(),
                        epoch: "test".into(),
                        generation: "test".into(),
                        kubernetes: None
                    })
            ),
            Err(InitError::Client(_))
        ));
    }
    #[test]
    fn expired_activity_deadline_never_enters_authorization_queue() {
        let (remote, jobs) = verifier();
        let expired = std::time::SystemTime::now()
            .duration_since(std::time::UNIX_EPOCH)
            .unwrap()
            .as_millis() as i64
            - 100;
        assert!(matches!(
            remote.evaluate_request_with_deadline(
                &SessionContext::new("sender", "session"),
                &request(),
                &activity(),
                &send(),
                Some(expired)
            ),
            Err(AuthorizationError::Timeout)
        ));
        assert!(matches!(jobs.try_recv(), Err(mpsc::TryRecvError::Empty)));
    }
    #[test]
    fn activity_deadline_bounds_queue_wait_without_extending_host_budget() {
        for budget in [Duration::from_millis(20), Duration::from_secs(1)] {
            let (mut remote, jobs) = verifier();
            remote.budget = budget;
            let started = Instant::now();
            let ms = std::time::SystemTime::now()
                .duration_since(std::time::UNIX_EPOCH)
                .unwrap()
                .as_millis() as i64
                + 30;
            assert!(matches!(
                remote.evaluate_request_with_deadline(
                    &SessionContext::new("sender", "session"),
                    &request(),
                    &activity(),
                    &send(),
                    Some(ms)
                ),
                Err(AuthorizationError::Timeout)
            ));
            assert!(started.elapsed() < Duration::from_millis(100));
            let job = jobs.recv().unwrap();
            assert!(job.deadline <= started + budget + Duration::from_millis(5));
            assert_eq!(job.metadata.decision_deadline_ms, Some(ms));
            assert!(job
                .reply
                .send(Ok(allowed_verdict(uuid::Uuid::new_v4().to_string())))
                .is_err());
        }
    }
    #[test]
    fn held_allow_is_cancelled_before_effect_on_file_and_kubernetes_gates() {
        for kubernetes in [false, true] {
            let (mut remote, jobs) = verifier();
            remote.gate = ActivationGate::fixture_platform(kubernetes);
            let worker = std::thread::spawn(move || {
                let job = jobs.recv().unwrap();
                job.reply
                    .send(Ok(allowed_verdict(uuid::Uuid::new_v4().to_string())))
                    .unwrap();
            });
            let receipt = remote
                .evaluate_request(
                    &SessionContext::new("sender", "session"),
                    &request(),
                    &activity(),
                    &send(),
                )
                .unwrap();
            worker.join().unwrap();
            assert!(receipt.check().is_ok());
            let gate = remote.gate.clone();
            let (done, revoked) = mpsc::sync_channel(1);
            let cancel = std::thread::spawn(move || {
                gate.revoke_fixture();
                done.send(()).unwrap();
            });
            revoked.recv().unwrap();
            assert_eq!(receipt.check(), Err(AuthorizationError::InactiveGeneration));
            assert!(receipt
                .generation_rejected
                .load(std::sync::atomic::Ordering::SeqCst));
            cancel.join().unwrap();
        }
    }
    #[test]
    fn missing_generation_gate_is_never_a_runtime_compatibility_mode() {
        assert!(matches!(
            RemoteVerifier::new(VerifierConfig::new(
                "https://policy.test/evaluate",
                "sender",
                vec![1],
                vec![1]
            )),
            Err(InitError::InvalidConfig(
                "controller activation is required"
            ))
        ));
    }
}

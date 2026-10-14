//! Trusted sender host, independent of demo business logic. No relay or receiver gate.
use agentbridge::shadi_mas::{
    experiments::{LiveA2ATaskAdapter, LiveA2ATaskAdapterConfig},
    Epoch, PatternKind, TaskAdapter, TaskEnvelope,
};
use anyhow::{anyhow, Context, Result};
use ioc_shadi_verifier::{Activity, DispatchVerifier, RemoteVerifier, VerifierConfig};
use opentelemetry::trace::{SpanContext, SpanId, TraceContextExt, TraceFlags, TraceId, TraceState};
use serde::{Deserialize, Serialize};
use std::{collections::BTreeMap, fs, sync::Arc};
use tracing_opentelemetry::OpenTelemetrySpanExt;

pub mod local;
mod observation;
pub mod receiver;
pub mod telemetry;
pub mod worker;

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct Peer {
    pub did: String,
    pub slim_name: String,
    pub endpoint: String,
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(deny_unknown_fields)]
pub struct HostConfig {
    pub local_agent: String,
    pub slim_name: String,
    pub listen: String,
    pub credentials: String,
    pub authorization_url: String,
    pub peers: BTreeMap<String, Peer>,
}

impl HostConfig {
    pub fn validate(&self) -> Result<()> {
        anyhow::ensure!(
            !self.local_agent.is_empty() && self.local_agent.len() <= 256,
            "invalid local agent"
        );
        slim_bindings::Name::from_string(self.slim_name.clone())
            .map_err(|_| anyhow!("invalid local SLIM name"))?;
        for peer in self.peers.values() {
            anyhow::ensure!(peer.did.starts_with("did:key:"), "expected peer DID");
            slim_bindings::Name::from_string(peer.slim_name.clone())
                .map_err(|_| anyhow!("invalid peer SLIM name"))?;
            let url = reqwest::Url::parse(&peer.endpoint)?;
            anyhow::ensure!(
                url.scheme() == "https" && url.username().is_empty() && url.password().is_none(),
                "peer must use HTTPS without URL credentials"
            );
        }
        Ok(())
    }

    // Upstream SHADi reads these settings. Invoke once before creating runtimes.
    pub fn configure_identity(&self) -> Result<()> {
        self.validate()?;
        std::env::set_var("SHADI_SLIM_AUTH", "did");
        std::env::set_var(
            "SLIM_HUMAN_SEED",
            fs::read_to_string(format!("{}/seed", self.credentials))?,
        );
        std::env::set_var(
            "SLIM_MEMBER_DIDS",
            fs::read_to_string(format!("{}/members", self.credentials))?,
        );
        for (key, file) in [
            ("SLIM_TLS_CA", "ca.crt"),
            ("SLIM_TLS_CERT", "client.crt"),
            ("SLIM_TLS_KEY", "client.key"),
        ] {
            std::env::set_var(key, format!("{}/{file}", self.credentials));
        }
        std::env::set_var("SHADI_LIVE_A2A_RETRY_ATTEMPTS", "0");
        Ok(())
    }
}

pub trait MessageExecutor: Send + Sync + 'static {
    fn execute(&self, body: &str) -> Result<String>;
}
impl<F: Fn(&str) -> Result<String> + Send + Sync + 'static> MessageExecutor for F {
    fn execute(&self, body: &str) -> Result<String> {
        self(body)
    }
}

pub struct Host {
    pub config: HostConfig,
    verifier: Arc<RemoteVerifier>,
    reporter: observation::Reporter,
}

impl Host {
    pub fn new(config: HostConfig) -> Result<Self> {
        config.validate()?;
        let ca = fs::read(format!("{}/ca.crt", config.credentials))?;
        let mut identity = fs::read(format!("{}/client.crt", config.credentials))?;
        identity.extend(fs::read(format!("{}/client.key", config.credentials))?);
        let verifier = RemoteVerifier::new(VerifierConfig::new(
            &config.authorization_url,
            &config.local_agent,
            ca.clone(),
            identity.clone(),
        ))?;
        let reporter = observation::Reporter::new(&config.authorization_url, ca, identity)?;
        Ok(Self {
            config,
            verifier: Arc::new(verifier),
            reporter,
        })
    }

    /// The caller owns proposal publication. No request content is sent to CF here.
    pub fn dispatch(&self, destination: &str, body: &str, activity: Activity) -> Result<String> {
        self.dispatch_with_deadline(destination, body, activity, None, None)
    }

    pub fn dispatch_with_deadline(
        &self,
        destination: &str,
        body: &str,
        activity: Activity,
        decision_deadline_ms: Option<i64>,
        session_id: Option<String>,
    ) -> Result<String> {
        anyhow::ensure!(
            body.len() <= 65536 && activity.valid(),
            "invalid activity or oversized body"
        );
        let peer = self
            .config
            .peers
            .get(destination)
            .context("unregistered peer")?;
        let span = tracing::info_span!("ioc.sender.dispatch");
        let parent = SpanContext::new(
            TraceId::from_hex(&activity.trace_id)?,
            SpanId::from_hex(&activity.span_id)?,
            TraceFlags::SAMPLED,
            true,
            TraceState::default(),
        );
        let _ = span.set_parent(opentelemetry::Context::new().with_remote_span_context(parent));
        span.in_scope(|| {
            let gate = Arc::new(
                DispatchVerifier::new_with_deadline(
                    self.verifier.clone(),
                    activity.clone(),
                    decision_deadline_ms,
                )
                .with_session_id(session_id),
            );
            let adapter = LiveA2ATaskAdapter::new(LiveA2ATaskAdapterConfig {
                endpoint: peer.endpoint.clone(),
                agent_id: self.config.local_agent.clone(),
                local_name: Some(format!(
                    "{}-{}",
                    self.config.slim_name,
                    uuid::Uuid::new_v4().simple()
                )),
                peer_agent_id: destination.into(),
                destination: Some(peer.slim_name.clone()),
                a2a_url: None,
                a2a_binding: None,
                peer_did: Some(peer.did.clone()),
            })
            .with_verifier(gate.clone());
            let started = time::OffsetDateTime::now_utc();
            let timer = std::time::Instant::now();
            let result = adapter
                .dispatch(TaskEnvelope {
                    task_id: uuid::Uuid::new_v4().to_string(),
                    pattern: PatternKind::Development,
                    epoch: Epoch(0),
                    correlation_id: Some(activity.trace_id),
                    body: body.as_bytes().to_vec(),
                })
                .map_err(|e| anyhow!(e))
                .and_then(|()| {
                    adapter
                        .dispatches()
                        .map_err(|e| anyhow!(e))?
                        .into_iter()
                        .next()
                        .map(|r| r.response)
                        .context("dispatch returned no response")
                });
            if let Some(receipt) = gate.take_receipt() {
                self.reporter
                    .complete(receipt, started, timer.elapsed(), result.as_deref());
            }
            if let Some(error) = gate.authorization_error() {
                return Err(error.into());
            }
            result
        })
    }
    pub fn flush_observations(&self) {
        self.reporter.flush()
    }
}

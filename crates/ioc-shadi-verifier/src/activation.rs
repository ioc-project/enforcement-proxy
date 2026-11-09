// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Independent, bounded local generation gates for trusted transport hosts.
use crate::AuthorizationError;
use serde::{Deserialize, Serialize};
use std::{
    fs,
    io::Read,
    path::PathBuf,
    sync::{mpsc, Arc, Mutex},
    thread,
    time::{Duration, Instant, SystemTime, UNIX_EPOCH},
};

const MAX_LEASE: Duration = Duration::from_secs(30);
const MAX_BYTES: u64 = 128 * 1024;

#[derive(Clone, Debug, Deserialize, Serialize, PartialEq, Eq)]
#[serde(deny_unknown_fields)]
pub struct ActivationProof {
    pub epoch: String,
    pub generation: String,
    pub revision: u64,
    pub revoked: bool,
    pub expires_at: String,
}
impl ActivationProof {
    pub(crate) fn remaining(&self) -> Result<Duration, AuthorizationError> {
        let expiry = time::OffsetDateTime::parse(
            &self.expires_at,
            &time::format_description::well_known::Rfc3339,
        )
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
        let nanos = expiry.unix_timestamp_nanos();
        if nanos <= 0 {
            return Err(AuthorizationError::InactiveGeneration);
        }
        let absolute = UNIX_EPOCH
            .checked_add(Duration::from_nanos(
                u64::try_from(nanos).map_err(|_| AuthorizationError::InactiveGeneration)?,
            ))
            .ok_or(AuthorizationError::InactiveGeneration)?;
        absolute
            .duration_since(SystemTime::now())
            .map(|v| v.min(MAX_LEASE))
            .map_err(|_| AuthorizationError::InactiveGeneration)
    }
}

#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct KubernetesActivation {
    pub namespace: String,
    pub binding: String,
    pub binding_uid: String,
    pub epoch: String,
    pub generation: String,
    pub pod_uid_path: String,
    pub token_path: String,
    pub ca_path: String,
    #[serde(default)]
    pub server: String,
}
#[derive(Clone, Debug, Deserialize, Serialize)]
#[serde(deny_unknown_fields)]
pub struct ActivationConfig {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub path: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub epoch: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub generation: String,
    #[serde(default, skip_serializing_if = "Option::is_none")]
    pub kubernetes: Option<KubernetesActivation>,
}

#[derive(Default)]
struct Observation {
    proof: Option<ActivationProof>,
    deadline: Option<Instant>,
    inactive: bool,
    invalidated_revision: u64,
    receipt_revision: u64,
}
impl Observation {
    fn invalidate(&mut self) {
        self.inactive = true;
        // A verifier receipt can be ahead of our independent poll. Once held,
        // it must be fenced along with locally observed grants after any loss.
        self.invalidated_revision = self.invalidated_revision.max(self.receipt_revision);
        if let Some(proof) = &self.proof {
            self.invalidated_revision = self.invalidated_revision.max(proof.revision);
        }
    }
    fn observe(
        &mut self,
        proof: ActivationProof,
        expected: (&str, &str),
    ) -> Result<ActivationProof, AuthorizationError> {
        if let Some(previous) = &self.proof {
            if proof.revision < previous.revision
                || (proof.revision == previous.revision && proof != *previous)
            {
                self.invalidate();
                return Err(AuthorizationError::InactiveGeneration);
            }
        }
        if self
            .proof
            .as_ref()
            .is_none_or(|p| proof.revision > p.revision)
        {
            self.inactive = proof.revoked
                || proof.revision == 0
                || proof.epoch != expected.0
                || proof.generation != expected.1;
            self.deadline = proof
                .remaining()
                .ok()
                .and_then(|duration| Instant::now().checked_add(duration));
            self.proof = Some(proof);
        }
        self.check(expected)
    }
    fn check(&mut self, expected: (&str, &str)) -> Result<ActivationProof, AuthorizationError> {
        let proof = self
            .proof
            .clone()
            .ok_or(AuthorizationError::InactiveGeneration)?;
        if proof.revoked
            || proof.epoch != expected.0
            || proof.generation != expected.1
            || proof.remaining().is_err()
            || self
                .deadline
                .is_none_or(|deadline| Instant::now() >= deadline)
        {
            self.invalidate();
        }
        if self.inactive {
            return Err(AuthorizationError::InactiveGeneration);
        }
        Ok(proof)
    }
}

enum Backend {
    File(PathBuf, Mutex<Observation>),
    Kubernetes {
        observation: Arc<Mutex<Observation>>,
        stop: mpsc::SyncSender<()>,
        worker: Mutex<Option<thread::JoinHandle<()>>>,
    },
    #[cfg(test)]
    Test(Mutex<Observation>),
}

pub struct ActivationGate {
    epoch: String,
    generation: String,
    backend: Backend,
}
impl ActivationGate {
    pub fn new(config: ActivationConfig) -> Result<Arc<Self>, AuthorizationError> {
        if let Some(kube) = config.kubernetes {
            if !config.path.is_empty() || !config.epoch.is_empty() || !config.generation.is_empty()
            {
                return Err(AuthorizationError::InactiveGeneration);
            }
            return Self::kubernetes(kube);
        }
        if !PathBuf::from(&config.path).is_absolute()
            || config.epoch.is_empty()
            || config.generation.is_empty()
        {
            return Err(AuthorizationError::InactiveGeneration);
        }
        Ok(Arc::new(Self {
            epoch: config.epoch,
            generation: config.generation,
            backend: Backend::File(config.path.into(), Mutex::new(Observation::default())),
        }))
    }
    pub fn check(&self) -> Result<ActivationProof, AuthorizationError> {
        match &self.backend {
            Backend::File(path, observation) => {
                let mut observation = observation
                    .lock()
                    .map_err(|_| AuthorizationError::InactiveGeneration)?;
                let proof = read_file(path, 4096).and_then(|raw| {
                    serde_json::from_slice(&raw).map_err(|_| AuthorizationError::InactiveGeneration)
                });
                match proof {
                    Ok(proof) => observation.observe(proof, (&self.epoch, &self.generation)),
                    Err(error) => {
                        observation.invalidate();
                        Err(error)
                    }
                }
            }
            Backend::Kubernetes { observation, .. } => observation
                .lock()
                .map_err(|_| AuthorizationError::InactiveGeneration)?
                .check((&self.epoch, &self.generation)),
            #[cfg(test)]
            Backend::Test(observation) => observation
                .lock()
                .map_err(|_| AuthorizationError::InactiveGeneration)?
                .check((&self.epoch, &self.generation)),
        }
    }
    /// A held allow remains usable only within both independent leases. A newer
    /// renewal cannot extend the already issued receipt's absolute validity.
    /// Independent readers may observe renewals in either order; matching active
    /// generations do not require the host to have polled the receipt's revision.
    pub fn check_receipt(&self, receipt: &ActivationProof) -> Result<(), AuthorizationError> {
        self.check()?;
        let observation = match &self.backend {
            Backend::File(_, observation) => observation,
            Backend::Kubernetes { observation, .. } => observation,
            #[cfg(test)]
            Backend::Test(observation) => observation,
        };
        let mut observation = observation
            .lock()
            .map_err(|_| AuthorizationError::InactiveGeneration)?;
        let current = observation.check((&self.epoch, &self.generation))?;
        if receipt.revoked
            || receipt.revision == 0
            || receipt.revision <= observation.invalidated_revision
            || receipt.epoch != current.epoch
            || receipt.generation != current.generation
            || receipt.remaining()?.is_zero()
        {
            return Err(AuthorizationError::InactiveGeneration);
        }
        observation.receipt_revision = observation.receipt_revision.max(receipt.revision);
        Ok(())
    }
    fn kubernetes(mut config: KubernetesActivation) -> Result<Arc<Self>, AuthorizationError> {
        if !safe_name(&config.namespace)
            || !safe_name(&config.binding)
            || config.binding_uid.is_empty()
            || config.epoch.is_empty()
            || config.generation.is_empty()
            || [&config.pod_uid_path, &config.token_path, &config.ca_path]
                .iter()
                .any(|path| !PathBuf::from(path).is_absolute())
        {
            return Err(AuthorizationError::InactiveGeneration);
        }
        if config.server.is_empty() {
            let host = std::env::var("KUBERNETES_SERVICE_HOST")
                .map_err(|_| AuthorizationError::InactiveGeneration)?;
            let port =
                std::env::var("KUBERNETES_SERVICE_PORT_HTTPS").unwrap_or_else(|_| "443".into());
            config.server = format!(
                "https://{}:{}",
                if host.contains(':') {
                    format!("[{host}]")
                } else {
                    host
                },
                port
            );
        }
        let mut url = reqwest::Url::parse(&config.server)
            .map_err(|_| AuthorizationError::InactiveGeneration)?;
        if url.scheme() != "https"
            || url.host_str().is_none()
            || !url.username().is_empty()
            || url.password().is_some()
            || url.query().is_some()
            || url.fragment().is_some()
            || !matches!(url.path(), "" | "/")
        {
            return Err(AuthorizationError::InactiveGeneration);
        }
        url.set_path(&format!(
            "/apis/ioc.cisco.com/v1alpha1/namespaces/{}/mediationbindings/{}",
            config.namespace, config.binding
        ));
        let observation = Arc::new(Mutex::new(Observation::default()));
        let observed = observation.clone();
        let (stop, stopped) = mpsc::sync_channel(1);
        let (ready, started) = mpsc::sync_channel(1);
        let epoch = config.epoch.clone();
        let generation = config.generation.clone();
        let worker = thread::Builder::new()
            .name("activation-api".into())
            .spawn(move || {
                let client = (|| {
                    let ca = read_file(&PathBuf::from(&config.ca_path), MAX_BYTES)?;
                    reqwest::blocking::Client::builder()
                        .https_only(true)
                        .no_proxy()
                        .tls_built_in_root_certs(false)
                        .add_root_certificate(
                            reqwest::Certificate::from_pem(&ca)
                                .map_err(|_| AuthorizationError::InactiveGeneration)?,
                        )
                        .redirect(reqwest::redirect::Policy::none())
                        .timeout(Duration::from_secs(3))
                        .build()
                        .map_err(|_| AuthorizationError::InactiveGeneration)
                })();
                let client = match client {
                    Ok(c) => c,
                    Err(error) => {
                        let _ = ready.send(Err(error));
                        return;
                    }
                };
                if ready.send(Ok(())).is_err() {
                    return;
                }
                loop {
                    if stopped.recv_timeout(Duration::from_secs(1)).is_ok() {
                        return;
                    }
                    let proof = fetch_kubernetes(&client, &url, &config);
                    if let Ok(mut state) = observed.lock() {
                        match proof {
                            Ok(proof) => {
                                let _ = state.observe(proof, (&config.epoch, &config.generation));
                            }
                            Err(_) => state.invalidate(),
                        }
                    }
                }
            })
            .map_err(|_| AuthorizationError::InactiveGeneration)?;
        started
            .recv()
            .map_err(|_| AuthorizationError::InactiveGeneration)??;
        Ok(Arc::new(Self {
            epoch,
            generation,
            backend: Backend::Kubernetes {
                observation,
                stop,
                worker: Mutex::new(Some(worker)),
            },
        }))
    }
    #[cfg(test)]
    pub(crate) fn fixture() -> Arc<Self> {
        let proof = ActivationProof {
            epoch: "test-epoch".into(),
            generation: "test-generation".into(),
            revision: 1,
            revoked: false,
            expires_at: (time::OffsetDateTime::now_utc() + time::Duration::seconds(20))
                .format(&time::format_description::well_known::Rfc3339)
                .unwrap(),
        };
        let mut state = Observation::default();
        state
            .observe(proof, ("test-epoch", "test-generation"))
            .unwrap();
        Arc::new(Self {
            epoch: "test-epoch".into(),
            generation: "test-generation".into(),
            backend: Backend::Test(Mutex::new(state)),
        })
    }
}
impl Drop for ActivationGate {
    fn drop(&mut self) {
        if let Backend::Kubernetes { stop, worker, .. } = &self.backend {
            let _ = stop.try_send(());
            if let Ok(mut handle) = worker.lock() {
                if let Some(handle) = handle.take() {
                    let _ = handle.join();
                }
            }
        }
    }
}
fn safe_name(name: &str) -> bool {
    !name.is_empty()
        && name.len() <= 253
        && name.split('.').all(|label| {
            !label.is_empty()
                && label.len() <= 63
                && label
                    .as_bytes()
                    .first()
                    .is_some_and(u8::is_ascii_alphanumeric)
                && label
                    .as_bytes()
                    .last()
                    .is_some_and(u8::is_ascii_alphanumeric)
                && label
                    .bytes()
                    .all(|b| b.is_ascii_lowercase() || b.is_ascii_digit() || b == b'-')
        })
}

fn read_file(path: &PathBuf, max: u64) -> Result<Vec<u8>, AuthorizationError> {
    let mut options = fs::OpenOptions::new();
    options.read(true);
    #[cfg(unix)]
    {
        use std::os::unix::fs::OpenOptionsExt;
        options.custom_flags(libc::O_NONBLOCK);
    }
    let file = options
        .open(path)
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
    let metadata = file
        .metadata()
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
    if !metadata.is_file() || metadata.len() > max {
        return Err(AuthorizationError::InactiveGeneration);
    };
    let mut raw = Vec::new();
    file.take(max + 1)
        .read_to_end(&mut raw)
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
    if raw.len() as u64 > max {
        return Err(AuthorizationError::InactiveGeneration);
    };
    Ok(raw)
}
fn fetch_kubernetes(
    client: &reqwest::blocking::Client,
    url: &reqwest::Url,
    config: &KubernetesActivation,
) -> Result<ActivationProof, AuthorizationError> {
    let token = String::from_utf8(read_file(&PathBuf::from(&config.token_path), MAX_BYTES)?)
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
    let pod = String::from_utf8(read_file(&PathBuf::from(&config.pod_uid_path), 4096)?)
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
    let response = client
        .get(url.clone())
        .bearer_auth(token.trim())
        .send()
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
    if response.status() != reqwest::StatusCode::OK {
        return Err(AuthorizationError::InactiveGeneration);
    }
    let mut raw = Vec::new();
    response
        .take(MAX_BYTES + 1)
        .read_to_end(&mut raw)
        .map_err(|_| AuthorizationError::InactiveGeneration)?;
    if raw.len() as u64 > MAX_BYTES {
        return Err(AuthorizationError::InactiveGeneration);
    }
    parse_kubernetes(&raw, config, pod.trim())
}
fn parse_kubernetes(
    raw: &[u8],
    config: &KubernetesActivation,
    pod: &str,
) -> Result<ActivationProof, AuthorizationError> {
    let value: serde_json::Value =
        serde_json::from_slice(raw).map_err(|_| AuthorizationError::InactiveGeneration)?;
    if pod.is_empty()
        || value.pointer("/metadata/uid").and_then(|v| v.as_str())
            != Some(config.binding_uid.as_str())
        || value.pointer("/metadata/name").and_then(|v| v.as_str()) != Some(config.binding.as_str())
        || value
            .pointer("/metadata/namespace")
            .and_then(|v| v.as_str())
            != Some(config.namespace.as_str())
        || value
            .pointer("/metadata/deletionTimestamp")
            .is_some_and(|v| !v.is_null())
    {
        return Err(AuthorizationError::InactiveGeneration);
    }
    let mut grant = value
        .pointer("/status/runtimeGate")
        .cloned()
        .ok_or(AuthorizationError::InactiveGeneration)?;
    let pods = grant
        .get_mut("pods")
        .and_then(|v| v.as_object_mut())
        .ok_or(AuthorizationError::InactiveGeneration)?;
    if !pods
        .get(pod)
        .and_then(|value| value.as_array())
        .is_some_and(|addresses| {
            !addresses.is_empty()
                && addresses.iter().all(|value| {
                    value
                        .as_str()
                        .is_some_and(|address| address.parse::<std::net::IpAddr>().is_ok())
                })
        })
    {
        return Err(AuthorizationError::InactiveGeneration);
    }
    grant
        .as_object_mut()
        .ok_or(AuthorizationError::InactiveGeneration)?
        .remove("pods");
    serde_json::from_value(grant).map_err(|_| AuthorizationError::InactiveGeneration)
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn held_allow_revoked_or_expired_never_releases() {
        for expired in [false, true] {
            let gate = ActivationGate::fixture();
            let receipt = gate.check().unwrap();
            if let Backend::Test(state) = &gate.backend {
                let mut state = state.lock().unwrap();
                let mut next = receipt.clone();
                next.revision += 1;
                if expired {
                    next.expires_at = "2000-01-01T00:00:00Z".into()
                } else {
                    next.revoked = true
                };
                assert!(state
                    .observe(next, (&gate.epoch, &gate.generation))
                    .is_err())
            };
            assert!(gate.check_receipt(&receipt).is_err());
        }
    }
    #[test]
    fn same_revision_cannot_resurrect_expired_or_changed_proof() {
        let gate = ActivationGate::fixture();
        let proof = gate.check().unwrap();
        if let Backend::Test(state) = &gate.backend {
            let mut state = state.lock().unwrap();
            state.deadline = Some(Instant::now());
            assert!(state.check((&gate.epoch, &gate.generation)).is_err());
            assert!(state
                .observe(proof, (&gate.epoch, &gate.generation))
                .is_err())
        }
    }
    #[test]
    fn renewal_never_extends_held_receipt() {
        let gate = ActivationGate::fixture();
        let mut old = gate.check().unwrap();
        old.expires_at = "2000-01-01T00:00:00Z".into();
        assert!(gate.check().is_ok());
        assert!(gate.check_receipt(&old).is_err())
    }
    #[test]
    fn ordinary_renewal_preserves_unexpired_receipt() {
        let gate = ActivationGate::fixture();
        let old = gate.check().unwrap();
        if let Backend::Test(state) = &gate.backend {
            let mut renewed = old.clone();
            renewed.revision += 1;
            state
                .lock()
                .unwrap()
                .observe(renewed, (&gate.epoch, &gate.generation))
                .unwrap();
        }
        gate.check_receipt(&old).unwrap();
    }
    #[test]
    fn independently_polled_host_accepts_newer_receipt_without_renewing_local_lease() {
        for kubernetes in [false, true] {
            let gate = ActivationGate::fixture_platform(kubernetes);
            let local = gate.check().unwrap();
            let mut receipt = local.clone();
            receipt.revision += 1;
            receipt.expires_at = (time::OffsetDateTime::now_utc() + time::Duration::seconds(25))
                .format(&time::format_description::well_known::Rfc3339)
                .unwrap();
            gate.check_receipt(&receipt).unwrap();
            assert_eq!(gate.check().unwrap(), local);

            let state = match &gate.backend {
                Backend::Test(state) => state,
                Backend::Kubernetes { observation, .. } => observation,
                Backend::File(_, _) => unreachable!(),
            };
            state.lock().unwrap().deadline = Some(Instant::now());
            assert!(gate.check_receipt(&receipt).is_err());
        }
    }
    #[test]
    fn newer_receipt_cannot_override_inactive_local_observation() {
        for kubernetes in [false, true] {
            for failure in [
                "revoked",
                "expired",
                "observation_lost",
                "epoch",
                "generation",
            ] {
                let gate = ActivationGate::fixture_platform(kubernetes);
                let local = gate.check().unwrap();
                let mut receipt = local.clone();
                receipt.revision += 2;
                let state = match &gate.backend {
                    Backend::Test(state) => state,
                    Backend::Kubernetes { observation, .. } => observation,
                    Backend::File(_, _) => unreachable!(),
                };
                {
                    let mut state = state.lock().unwrap();
                    if failure == "observation_lost" {
                        // API errors, including rejected physical binding/Pod identity,
                        // invalidate the independent host observation.
                        state.invalidate();
                    } else {
                        let mut next = local.clone();
                        next.revision += 1;
                        match failure {
                            "revoked" => next.revoked = true,
                            "expired" => next.expires_at = "2000-01-01T00:00:00Z".into(),
                            "epoch" => next.epoch = "replacement".into(),
                            "generation" => next.generation = "replacement".into(),
                            _ => unreachable!(),
                        }
                        assert!(state
                            .observe(next, (&gate.epoch, &gate.generation))
                            .is_err());
                    }
                }
                assert!(gate.check_receipt(&receipt).is_err(), "{failure}");
            }
        }
    }
    #[test]
    fn newer_receipt_still_requires_valid_identity_and_lease() {
        let gate = ActivationGate::fixture();
        for failure in [
            "revoked",
            "expired",
            "malformed_expiry",
            "epoch",
            "generation",
        ] {
            let mut receipt = gate.check().unwrap();
            receipt.revision += 1;
            match failure {
                "revoked" => receipt.revoked = true,
                "expired" => receipt.expires_at = "2000-01-01T00:00:00Z".into(),
                "malformed_expiry" => receipt.expires_at = "invalid".into(),
                "epoch" => receipt.epoch = "replacement".into(),
                "generation" => receipt.generation = "replacement".into(),
                _ => unreachable!(),
            }
            assert!(gate.check_receipt(&receipt).is_err(), "{failure}");
        }
    }
    #[test]
    fn resumed_generation_cannot_resurrect_receipt_from_before_revocation() {
        for kubernetes in [false, true] {
            let gate = ActivationGate::fixture_platform(kubernetes);
            let old = gate.check().unwrap();
            gate.revoke_fixture();
            let state = match &gate.backend {
                Backend::Test(state) | Backend::File(_, state) => state,
                Backend::Kubernetes { observation, .. } => observation,
            };
            let mut resumed = old.clone();
            resumed.revision += 2;
            state
                .lock()
                .unwrap()
                .observe(resumed.clone(), (&gate.epoch, &gate.generation))
                .unwrap();
            gate.check_receipt(&resumed).unwrap();
            assert!(gate.check_receipt(&old).is_err());
        }
    }
    #[test]
    fn recovered_host_cannot_resurrect_previously_accepted_newer_receipt() {
        for kubernetes in [false, true] {
            let gate = ActivationGate::fixture_platform(kubernetes);
            let mut receipt = gate.check().unwrap();
            receipt.revision += 1;
            gate.check_receipt(&receipt).unwrap();
            let state = match &gate.backend {
                Backend::Test(state) => state,
                Backend::Kubernetes { observation, .. } => observation,
                Backend::File(_, _) => unreachable!(),
            };
            state.lock().unwrap().invalidate();
            assert!(gate.check_receipt(&receipt).is_err());
            let mut recovered = receipt.clone();
            recovered.revision += 1;
            state
                .lock()
                .unwrap()
                .observe(recovered.clone(), (&gate.epoch, &gate.generation))
                .unwrap();
            gate.check_receipt(&recovered).unwrap();
            assert!(gate.check_receipt(&receipt).is_err());
        }
    }
    #[test]
    fn kubernetes_physical_binding_and_revision_are_exact() {
        let config = KubernetesActivation {
            namespace: "work".into(),
            binding: "binding".into(),
            binding_uid: "uid".into(),
            epoch: "test-epoch".into(),
            generation: "test-generation".into(),
            pod_uid_path: "/pod".into(),
            token_path: "/token".into(),
            ca_path: "/ca".into(),
            server: "https://api.test".into(),
        };
        let proof = ActivationGate::fixture().check().unwrap();
        let mut grant = serde_json::to_value(proof).unwrap();
        grant["pods"] = serde_json::json!({"pod-current":["10.0.0.1"]});
        let value = serde_json::json!({"metadata":{"namespace":"work","name":"binding","uid":"uid"},"status":{"runtimeGate":grant}});
        let raw = serde_json::to_vec(&value).unwrap();
        assert!(parse_kubernetes(&raw, &config, "pod-current").is_ok());
        assert!(parse_kubernetes(&raw, &config, "pod-retired").is_err());
        let mut replaced = config;
        replaced.binding_uid = "replacement".into();
        assert!(parse_kubernetes(&raw, &replaced, "pod-current").is_err())
    }
}

impl std::fmt::Debug for ActivationGate {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.debug_struct("ActivationGate").finish_non_exhaustive()
    }
}

#[cfg(test)]
impl ActivationGate {
    pub(crate) fn fixture_platform(kubernetes: bool) -> Arc<Self> {
        if !kubernetes {
            return Self::fixture();
        }
        let fixture = Self::fixture();
        let proof = fixture.check().unwrap();
        let mut state = Observation::default();
        state
            .observe(proof, (&fixture.epoch, &fixture.generation))
            .unwrap();
        let (stop, stopped) = mpsc::sync_channel(1);
        let worker = thread::spawn(move || {
            let _ = stopped.recv_timeout(Duration::from_secs(30));
        });
        Arc::new(Self {
            epoch: fixture.epoch.clone(),
            generation: fixture.generation.clone(),
            backend: Backend::Kubernetes {
                observation: Arc::new(Mutex::new(state)),
                stop,
                worker: Mutex::new(Some(worker)),
            },
        })
    }
    pub(crate) fn revoke_fixture(&self) {
        let state = match &self.backend {
            Backend::Test(state) | Backend::File(_, state) => state,
            Backend::Kubernetes { observation, .. } => observation,
        };
        let mut state = state.lock().unwrap();
        let mut proof = state.proof.clone().unwrap();
        proof.revision += 1;
        proof.revoked = true;
        assert!(state
            .observe(proof, (&self.epoch, &self.generation))
            .is_err());
    }
}

#[cfg(test)]
mod file_tests {
    use super::*;
    fn file_gate() -> (PathBuf, Arc<ActivationGate>, ActivationProof) {
        let directory =
            std::env::temp_dir().join(format!("ioc-activation-{}", uuid::Uuid::new_v4()));
        fs::create_dir(&directory).unwrap();
        let path = directory.join("control.json");
        let proof = ActivationGate::fixture().check().unwrap();
        fs::write(&path, serde_json::to_vec(&proof).unwrap()).unwrap();
        let gate = ActivationGate::new(ActivationConfig {
            path: path.to_string_lossy().into_owned(),
            epoch: proof.epoch.clone(),
            generation: proof.generation.clone(),
            kubernetes: None,
        })
        .unwrap();
        (directory, gate, proof)
    }
    #[test]
    fn file_lease_revocation_and_replacement_invalidate_held_allow() {
        for replacement in [false, true] {
            let (directory, gate, receipt) = file_gate();
            gate.check_receipt(&receipt).unwrap();
            let mut proof = receipt.clone();
            proof.revision += 1;
            if replacement {
                proof.generation = "replacement".into()
            } else {
                proof.revoked = true
            };
            let stage = directory.join("pending");
            fs::write(&stage, serde_json::to_vec(&proof).unwrap()).unwrap();
            fs::rename(stage, directory.join("control.json")).unwrap();
            assert!(gate.check_receipt(&receipt).is_err());
            if !replacement {
                proof.revision += 1;
                proof.revoked = false;
                fs::write(
                    directory.join("control.json"),
                    serde_json::to_vec(&proof).unwrap(),
                )
                .unwrap();
                gate.check_receipt(&proof).unwrap();
                assert!(gate.check_receipt(&receipt).is_err());
            }
            fs::remove_dir_all(directory).unwrap();
        }
    }
    #[test]
    fn observed_file_loss_permanently_invalidates_held_receipt() {
        for malformed in [false, true] {
            let (directory, gate, mut receipt) = file_gate();
            receipt.revision += 1;
            gate.check_receipt(&receipt).unwrap();
            let path = directory.join("control.json");
            if malformed {
                fs::write(&path, b"invalid control").unwrap();
            } else {
                fs::remove_file(&path).unwrap();
            }
            assert!(gate.check().is_err());
            let mut restored = receipt.clone();
            restored.revision += 1;
            fs::write(&path, serde_json::to_vec(&restored).unwrap()).unwrap();
            gate.check_receipt(&restored).unwrap();
            assert!(gate.check_receipt(&receipt).is_err());
            fs::remove_dir_all(directory).unwrap();
        }
    }
    #[test]
    fn file_expiry_stays_expired_after_same_revision_renewal_attempt() {
        let (directory, gate, mut proof) = file_gate();
        proof.expires_at = (time::OffsetDateTime::now_utc() + time::Duration::milliseconds(20))
            .format(&time::format_description::well_known::Rfc3339)
            .unwrap();
        let path = directory.join("control.json");
        fs::write(&path, serde_json::to_vec(&proof).unwrap()).unwrap();
        gate.check().unwrap();
        thread::sleep(Duration::from_millis(25));
        assert!(gate.check().is_err());
        proof.expires_at = (time::OffsetDateTime::now_utc() + time::Duration::seconds(20))
            .format(&time::format_description::well_known::Rfc3339)
            .unwrap();
        fs::write(path, serde_json::to_vec(&proof).unwrap()).unwrap();
        assert!(gate.check().is_err());
        fs::remove_dir_all(directory).unwrap();
    }
    #[cfg(unix)]
    #[test]
    fn nonregular_control_never_blocks_transport_thread() {
        let (directory, gate, _) = file_gate();
        let path = directory.join("control.json");
        fs::remove_file(&path).unwrap();
        assert!(std::process::Command::new("mkfifo")
            .arg(&path)
            .status()
            .unwrap()
            .success());
        let started = Instant::now();
        assert!(gate.check().is_err());
        assert!(started.elapsed() < Duration::from_millis(100));
        fs::remove_dir_all(directory).unwrap();
    }
}

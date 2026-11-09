// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

use std::time::Duration;

/// Host-owned configuration. PEM bytes are intentionally not Debug/Serialize.
pub struct VerifierConfig {
    pub activation: Option<crate::ActivationConfig>,
    pub endpoint: String,
    /// Stable identity of this trusted host, checked against SessionContext.agent_id.
    pub local_agent: String,
    pub ca_pem: Vec<u8>,
    /// Client certificate chain and private key in PEM format.
    pub identity_pem: Vec<u8>,
    /// Total evaluation budget, including time waiting in the queue.
    pub timeout: Duration,
    pub queue_capacity: usize,
    pub max_response_bytes: usize,
}

#[derive(Debug, thiserror::Error)]
pub enum InitError {
    #[error("invalid verifier configuration: {0}")]
    InvalidConfig(&'static str),
    #[error("cannot initialize mTLS authorization client")]
    Client(#[source] reqwest::Error),
    #[error("cannot start authorization worker")]
    WorkerStart(#[source] std::io::Error),
    #[error("authorization worker stopped during initialization")]
    WorkerStopped,
}

impl VerifierConfig {
    /// Defaults: five seconds, eight queued requests and a 16 KiB response limit.
    /// The host loads certificates and selects the endpoint; the library does no file/env I/O.
    pub fn new(
        endpoint: impl Into<String>,
        local_agent: impl Into<String>,
        ca_pem: Vec<u8>,
        identity_pem: Vec<u8>,
    ) -> Self {
        Self {
            activation: None,
            endpoint: endpoint.into(),
            local_agent: local_agent.into(),
            ca_pem,
            identity_pem,
            timeout: Duration::from_secs(5),
            queue_capacity: 8,
            max_response_bytes: 16 * 1024,
        }
    }

    pub fn with_activation(mut self, activation: crate::ActivationConfig) -> Self {
        self.activation = Some(activation);
        self
    }

    pub(crate) fn validate(&self) -> Result<reqwest::Url, InitError> {
        let endpoint = reqwest::Url::parse(&self.endpoint)
            .map_err(|_| InitError::InvalidConfig("endpoint must be an absolute HTTPS URL"))?;
        if endpoint.scheme() != "https"
            || endpoint.host_str().is_none()
            || !endpoint.username().is_empty()
            || endpoint.password().is_some()
            || endpoint.fragment().is_some()
        {
            return Err(InitError::InvalidConfig(
                "endpoint must use HTTPS without URL credentials or fragment",
            ));
        }
        if self.local_agent.trim().is_empty() || self.local_agent.len() > 256 {
            return Err(InitError::InvalidConfig(
                "local_agent must contain 1..256 bytes",
            ));
        }
        if self.timeout.is_zero() || self.timeout > Duration::from_secs(30) {
            return Err(InitError::InvalidConfig(
                "timeout must be positive and at most 30 seconds",
            ));
        }
        if !(1..=1024).contains(&self.queue_capacity)
            || !(1..=1024 * 1024).contains(&self.max_response_bytes)
        {
            return Err(InitError::InvalidConfig(
                "queue_capacity must be 1..1024 and max_response_bytes 1..1048576",
            ));
        }
        if self.ca_pem.is_empty() || self.identity_pem.is_empty() {
            return Err(InitError::InvalidConfig(
                "CA and client identity PEM are required",
            ));
        }
        Ok(endpoint)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn config() -> VerifierConfig {
        VerifierConfig::new("https://policy.test/evaluate", "host", vec![1], vec![1])
    }

    #[test]
    fn defaults_and_custom_limits_are_valid() {
        let mut c = config();
        assert!(c.validate().is_ok());
        c.timeout = Duration::from_secs(4);
        c.queue_capacity = 2;
        c.max_response_bytes = 2048;
        assert!(c.validate().is_ok());
    }

    #[test]
    fn unsafe_or_invalid_endpoints_are_rejected() {
        for endpoint in [
            "http://policy.test",
            "policy.test",
            "https://user:secret@policy.test",
            "https://policy.test/#fragment",
        ] {
            let mut c = config();
            c.endpoint = endpoint.into();
            assert!(c.validate().is_err());
        }
    }

    #[test]
    fn configuration_rejects_unbounded_or_missing_inputs() {
        for capacity in [0, 1025] {
            let mut c = config();
            c.queue_capacity = capacity;
            assert!(c.validate().is_err());
        }
        for limit in [0, 1024 * 1024 + 1] {
            let mut c = config();
            c.max_response_bytes = limit;
            assert!(c.validate().is_err());
        }
        for timeout in [Duration::ZERO, Duration::from_secs(31)] {
            let mut c = config();
            c.timeout = timeout;
            assert!(c.validate().is_err());
        }
        let mut c = config();
        c.local_agent = " ".into();
        assert!(c.validate().is_err());
        let mut c = config();
        c.ca_pem.clear();
        assert!(c.validate().is_err());
        let mut c = config();
        c.identity_pem.clear();
        assert!(c.validate().is_err());
    }
}

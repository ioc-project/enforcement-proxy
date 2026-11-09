// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Hands an authorized message to an HTTP application: POSTs the body to the endpoint with the activity's `traceparent`
//! and expects JSON `{"response": "<text>"}` back. This is not a receiver policy gate.
use anyhow::{Context, Result};
use ioc_shadi_host::MessageExecutor;
use ioc_shadi_verifier::Activity;
use serde_json::Value;
use std::{io::Read, time::Duration};

pub struct Executor {
    client: reqwest::blocking::Client,
    endpoint: reqwest::Url,
}

impl Executor {
    pub fn new(endpoint: &str) -> Result<Self> {
        let endpoint = reqwest::Url::parse(endpoint)?;
        anyhow::ensure!(
            matches!(endpoint.scheme(), "http" | "https")
                && endpoint.username().is_empty()
                && endpoint.password().is_none(),
            "invalid executor endpoint"
        );
        Ok(Self {
            client: reqwest::blocking::Client::builder()
                .no_proxy()
                .redirect(reqwest::redirect::Policy::none())
                .timeout(Duration::from_secs(160))
                .build()?,
            endpoint,
        })
    }
}

impl MessageExecutor for Executor {
    fn execute(&self, body: &str) -> Result<String> {
        let activity = Activity::current();
        anyhow::ensure!(activity.valid(), "missing receive context");
        let response = self
            .client
            .post(self.endpoint.clone())
            .header("content-type", "application/json")
            .header(
                "traceparent",
                format!("00-{}-{}-01", activity.trace_id, activity.span_id),
            )
            .body(body.to_owned())
            .send()?;
        anyhow::ensure!(
            response.status().is_success(),
            "executor returned HTTP {}",
            response.status()
        );
        let mut bytes = Vec::new();
        response.take(65537).read_to_end(&mut bytes)?;
        anyhow::ensure!(bytes.len() <= 65536, "executor response too large");
        let value: Value = serde_json::from_slice(&bytes)?;
        Ok(value["response"]
            .as_str()
            .context("missing executor response")?
            .into())
    }
}

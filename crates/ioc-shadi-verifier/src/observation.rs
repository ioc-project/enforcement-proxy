// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

use crate::AuthorizationReceipt;
use anyhow::{Context, Result};
use serde_json::{json, Value};
use std::{io::Read, sync::mpsc, time::Duration};

const ERROR_BODY_PREVIEW_BYTES: usize = 1024;

fn error_body_preview(reader: impl Read) -> String {
    let mut bytes = Vec::with_capacity(ERROR_BODY_PREVIEW_BYTES);
    if reader
        .take(ERROR_BODY_PREVIEW_BYTES as u64)
        .read_to_end(&mut bytes)
        .is_err()
    {
        return "<unavailable>".into();
    }
    // Escape control/non-ASCII characters and cap the escaped output as well as the read.
    String::from_utf8_lossy(&bytes)
        .chars()
        .flat_map(char::escape_default)
        .take(ERROR_BODY_PREVIEW_BYTES)
        .collect()
}

enum Job {
    Record(Box<Value>),
    Flush(mpsc::SyncSender<()>),
}
pub struct Reporter(mpsc::SyncSender<Job>);

#[derive(Debug)]
pub struct RemoteFailure(pub String);
impl std::fmt::Display for RemoteFailure {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        f.write_str(&self.0)
    }
}
impl std::error::Error for RemoteFailure {}

impl Reporter {
    pub fn new(evaluate_url: &str, ca: Vec<u8>, identity: Vec<u8>) -> Result<Self> {
        let mut endpoint = reqwest::Url::parse(evaluate_url)?;
        endpoint.set_path("/observations");
        endpoint.set_query(None);
        let (send, receive) = mpsc::sync_channel(64);
        let (ready, started) = mpsc::sync_channel(1);
        std::thread::Builder::new()
            .name("sender-observations".into())
            .spawn(move || {
                let client = (|| {
                    reqwest::blocking::Client::builder()
                        .https_only(true)
                        .no_proxy()
                        .redirect(reqwest::redirect::Policy::none())
                        .tls_built_in_root_certs(false)
                        .add_root_certificate(reqwest::Certificate::from_pem(&ca)?)
                        .identity(reqwest::Identity::from_pem(&identity)?)
                        .timeout(Duration::from_secs(2))
                        .build()
                })();
                let client = match client {
                    Ok(c) => c,
                    Err(e) => {
                        let _ = ready.send(Err(e));
                        return;
                    }
                };
                if ready.send(Ok(())).is_err() {
                    return;
                }
                for job in receive {
                    match job {
                        Job::Record(record) => {
                            match client.post(endpoint.clone()).json(&record).send() {
                                Ok(r) if r.status() == reqwest::StatusCode::ACCEPTED => {}
                                // The status and the handler's error text say which check refused the record.
                                Ok(r) => {
                                    let status = r.status();
                                    let detail = error_body_preview(r);
                                    eprintln!("sender observation delivery failed: status={status} body_preview={detail}");
                                }
                                Err(error) => {
                                    eprintln!("sender observation delivery failed: {error}");
                                }
                            }
                        }
                        Job::Flush(reply) => {
                            let _ = reply.send(());
                        }
                    }
                }
            })?;
        started.recv().context("observation worker stopped")??;
        Ok(Self(send))
    }
    pub fn complete(
        &self,
        receipt: AuthorizationReceipt,
        started: time::OffsetDateTime,
        latency: Duration,
        result: Result<&str, &anyhow::Error>,
    ) {
        let error_code = if result
            .as_ref()
            .is_err_and(|error| error.is::<RemoteFailure>())
            || result.is_ok_and(|text| text.starts_with("agent error:"))
        {
            "remote_error"
        } else if result.is_err() {
            "transport_error"
        } else {
            ""
        };
        self.complete_with_error_code(receipt, started, latency, result, error_code);
    }

    pub fn complete_with_error_code(
        &self,
        mut receipt: AuthorizationReceipt,
        started: time::OffsetDateTime,
        latency: Duration,
        result: Result<&str, &anyhow::Error>,
        error_code: &'static str,
    ) {
        // A call that was not authorized never reached the upstream, so it has no response to report: what a
        // transport captured for it is the local denial, and the audit rejects a block with a response form.
        if receipt
            .generation_rejected
            .load(std::sync::atomic::Ordering::SeqCst)
        {
            receipt.allowed = false;
            receipt.degradation_reason = "activation_expired_or_replaced".into();
        }
        let response = result
            .as_ref()
            .ok()
            .copied()
            .or_else(|| {
                result
                    .as_ref()
                    .err()
                    .and_then(|e| e.downcast_ref::<RemoteFailure>())
                    .map(|e| e.0.as_str())
            })
            .filter(|_| receipt.allowed);
        let text = response.unwrap_or_default();
        let mut end = text.len().min(16 * 1024);
        while !text.is_char_boundary(end) {
            end -= 1;
        }
        let mut record = serde_json::to_value(receipt.metadata).expect("string metadata");
        let format = &time::format_description::well_known::Rfc3339;
        let (outcome, upstream, code) = if !receipt.allowed {
            if receipt.returned_disposition == "block" && receipt.degradation_reason.is_empty() {
                ("blocked", "not_called", "blocked")
            } else if matches!(receipt.returned_disposition.as_str(), "modify" | "inject") {
                ("unsupported", "not_called", "authorization_unavailable")
            } else {
                ("degraded", "not_called", "authorization_unavailable")
            }
        } else if error_code == "remote_error" || result.is_ok() {
            ("allowed", "completed", error_code)
        } else {
            ("allowed", "attempted", error_code)
        };
        let fields = json!({"record_id":uuid::Uuid::new_v4().to_string(),"authorization_record_id":receipt.authorization_record_id,
            "started_at":started.format(format).expect("UTC timestamp"),"completed_at":time::OffsetDateTime::now_utc().format(format).expect("UTC timestamp"),
            "latency_ms":latency.as_millis() as u64,"response":response.map(|s|&s[..end]),"original_response_bytes":text.len(),"response_truncated":end<text.len(),
            "error_code":code,"returned_disposition":receipt.returned_disposition,"degradation_reason":receipt.degradation_reason,"applied_outcome":outcome,"upstream_invocation":upstream});
        record
            .as_object_mut()
            .expect("metadata object")
            .extend(fields.as_object().expect("observation object").clone());
        if self.0.try_send(Job::Record(Box::new(record))).is_err() {
            eprintln!("sender observation queue full");
        }
    }
    pub fn flush(&self) {
        let (send, receive) = mpsc::sync_channel(1);
        if self.0.try_send(Job::Flush(send)).is_ok() {
            let _ = receive.recv_timeout(Duration::from_secs(5));
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn reports_transport_application_without_claiming_business_success() {
        let (send, receive) = mpsc::sync_channel(4);
        let reporter = Reporter(send);
        let metadata = crate::Metadata {
            evaluation_id: "eval".into(),
            message_id: "message".into(),
            local_agent: "sender".into(),
            destination_did: "did:key:receiver".into(),
            protocol: None,
            destination: None,
            tool_name: None,
            point: "sender",
            application_evidence: true,
            trace_id: "0123456789abcdef0123456789abcdef".into(),
            span_id: "0123456789abcdef".into(),
            send_trace_id: "0123456789abcdef0123456789abcdef".into(),
            send_span_id: "fedcba9876543210".into(),
            decision_deadline_ms: None,
            session_id: None,
            event_id: None,
        };
        let receipt = AuthorizationReceipt {
            metadata,
            authorization_record_id: uuid::Uuid::new_v4().to_string(),
            allowed: true,
            activation: Some(crate::ActivationGate::fixture().check().unwrap()),
            gate: crate::ActivationGate::fixture(),
            activation_deadline: Some(std::time::Instant::now() + Duration::from_secs(20)),
            generation_rejected: std::sync::Arc::new(std::sync::atomic::AtomicBool::new(false)),
            returned_disposition: "allow".into(),
            degradation_reason: String::new(),
        };
        reporter.complete(
            receipt.clone(),
            time::OffsetDateTime::now_utc(),
            Duration::from_secs(1),
            Ok("reply"),
        );
        let Job::Record(record) = receive.recv().unwrap() else {
            panic!("not a record")
        };
        assert_eq!(record["applied_outcome"], "allowed");
        assert_eq!(record["upstream_invocation"], "completed");
        // The request was already forwarded under a valid receipt. Its response
        // remains execution evidence after the original admission expires.
        let mut expired = receipt.clone();
        expired.activation_deadline = Some(std::time::Instant::now());
        expired.activation.as_mut().unwrap().expires_at = "2000-01-01T00:00:00Z".into();
        reporter.complete(
            expired,
            time::OffsetDateTime::now_utc(),
            Duration::from_secs(31),
            Ok("late completed reply"),
        );
        let Job::Record(record) = receive.recv().unwrap() else {
            panic!("not a record")
        };
        assert_eq!(record["applied_outcome"], "allowed");
        assert_eq!(record["upstream_invocation"], "completed");
        assert_eq!(record["response"], "late completed reply");
        assert_eq!(record["error_code"], "");
        reporter.complete(
            receipt.clone(),
            time::OffsetDateTime::now_utc(),
            Duration::from_secs(1),
            Err(&anyhow::anyhow!("transport")),
        );
        let Job::Record(record) = receive.recv().unwrap() else {
            panic!("not a record")
        };
        assert_eq!(record["applied_outcome"], "allowed");
        assert_eq!(record["upstream_invocation"], "attempted");
        reporter.complete(
            receipt.clone(),
            time::OffsetDateTime::now_utc(),
            Duration::from_secs(1),
            Err(&anyhow::Error::new(RemoteFailure(
                "peer task failed".into(),
            ))),
        );
        let Job::Record(record) = receive.recv().unwrap() else {
            panic!("not a record")
        };
        assert_eq!(record["upstream_invocation"], "completed");
        assert_eq!(record["error_code"], "remote_error");
        assert_eq!(record["response"], "peer task failed");
        reporter.complete_with_error_code(
            receipt.clone(),
            time::OffsetDateTime::now_utc(),
            Duration::from_secs(1),
            Ok(r#"{"code":-32042,"message":"remote MCP error","data":{"detail":"preserved"}}"#),
            "remote_error",
        );
        let Job::Record(record) = receive.recv().unwrap() else {
            panic!("not a record")
        };
        assert_eq!(record["applied_outcome"], "allowed");
        assert_eq!(record["upstream_invocation"], "completed");
        assert_eq!(record["error_code"], "remote_error");
        assert_eq!(
            serde_json::from_str::<Value>(record["response"].as_str().unwrap()).unwrap()["code"],
            -32042
        );
        let mut denied = receipt;
        denied.allowed = false;
        denied.returned_disposition = "block".into();
        let denied_again = denied.clone();
        reporter.complete(
            denied,
            time::OffsetDateTime::now_utc(),
            Duration::from_secs(1),
            Err(&anyhow::anyhow!("denied")),
        );
        let Job::Record(record) = receive.recv().unwrap() else {
            panic!("not a record")
        };
        assert_eq!(record["applied_outcome"], "blocked");
        assert_eq!(record["upstream_invocation"], "not_called");
        assert!(record["response"].is_null());
        // The native MCP host captures the local denial as an MCP error; it is not a response of the upstream.
        reporter.complete_with_error_code(
            denied_again,
            time::OffsetDateTime::now_utc(),
            Duration::from_secs(1),
            Ok(r#"{"code":-32603,"message":"MCP transport failed"}"#),
            "transport_error",
        );
        let Job::Record(record) = receive.recv().unwrap() else {
            panic!("not a record")
        };
        assert_eq!(record["applied_outcome"], "blocked");
        assert_eq!(record["error_code"], "blocked");
        assert!(record["response"].is_null());
        assert_eq!(record["original_response_bytes"], 0);
    }
}

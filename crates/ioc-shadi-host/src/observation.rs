use anyhow::{Context, Result};
use ioc_shadi_verifier::AuthorizationReceipt;
use serde_json::{json, Value};
use std::{sync::mpsc, time::Duration};

enum Job {
    Record(Box<Value>),
    Flush(mpsc::SyncSender<()>),
}
pub struct Reporter(mpsc::SyncSender<Job>);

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
                            if !client
                                .post(endpoint.clone())
                                .json(&record)
                                .send()
                                .is_ok_and(|r| r.status() == reqwest::StatusCode::ACCEPTED)
                            {
                                eprintln!("sender observation delivery failed");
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
        let text = result.unwrap_or_default();
        let mut end = text.len().min(16 * 1024);
        while !text.is_char_boundary(end) {
            end -= 1;
        }
        let mut record = serde_json::to_value(receipt.metadata).expect("string metadata");
        let format = &time::format_description::well_known::Rfc3339;
        let fields = json!({"record_id":uuid::Uuid::new_v4().to_string(),"authorization_record_id":receipt.authorization_record_id,
            "started_at":started.format(format).expect("UTC timestamp"),"completed_at":time::OffsetDateTime::now_utc().format(format).expect("UTC timestamp"),
            "latency_ms":latency.as_millis() as u64,"response":result.ok().map(|s|&s[..end]),"original_response_bytes":text.len(),"response_truncated":end<text.len(),
            "error_code":if result.is_err(){"transport_error"}else if text.starts_with("agent error:"){"remote_error"}else{""}});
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

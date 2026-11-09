// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

use log::info;
use proxy_wasm::hostcalls::{define_metric, increment_metric};
use proxy_wasm::traits::{Context, HttpContext, RootContext};
use proxy_wasm::types::{Action, ContextType, MetricType};

const TRACEPARENT_HEADER: &str = "traceparent";
const REQUEST_ID_HEADER: &str = "x-request-id";
const INJECTED_COUNTER: &str = "ioc_traceparent.injected";

proxy_wasm::main! {{
    proxy_wasm::set_log_level(proxy_wasm::types::LogLevel::Info);
    proxy_wasm::set_root_context(|_| -> Box<dyn RootContext> {
        Box::new(TraceparentRoot { injected_metric: None, inject_missing: true })
    });
}}

struct TraceparentRoot {
    injected_metric: Option<u32>,
    inject_missing: bool,
}

impl Context for TraceparentRoot {}

impl RootContext for TraceparentRoot {
    fn on_configure(&mut self, _: usize) -> bool {
        let config = self.get_plugin_configuration().unwrap_or_default();
        self.inject_missing = match injection_enabled(&config) {
            Ok(enabled) => enabled,
            Err(_) => return false,
        };
        self.injected_metric = define_metric(MetricType::Counter, INJECTED_COUNTER).ok();
        true
    }

    fn get_type(&self) -> Option<ContextType> {
        Some(ContextType::HttpContext)
    }

    fn create_http_context(&self, context_id: u32) -> Option<Box<dyn HttpContext>> {
        Some(Box::new(TraceparentFilter {
            context_id,
            injected_metric: self.injected_metric,
            inject_missing: self.inject_missing,
        }))
    }
}

struct TraceparentFilter {
    context_id: u32,
    injected_metric: Option<u32>,
    inject_missing: bool,
}

impl Context for TraceparentFilter {}

impl HttpContext for TraceparentFilter {
    fn on_http_request_headers(&mut self, _: usize, _: bool) -> Action {
        if !self.inject_missing {
            return Action::Continue;
        }
        if self.get_http_request_header(TRACEPARENT_HEADER).is_none() {
            let traceparent = generate_traceparent(self.get_http_request_header(REQUEST_ID_HEADER));
            if traceparent.is_empty() {
                info!(
                    "#{} could not derive traceparent from x-request-id",
                    self.context_id
                );
            } else {
                self.add_http_request_header(TRACEPARENT_HEADER, &traceparent);
                if let Some(metric_id) = self.injected_metric {
                    let _ = increment_metric(metric_id, 1);
                }
                info!("#{} injected traceparent", self.context_id);
            }
        }
        Action::Continue
    }

    fn on_http_response_headers(&mut self, _: usize, _: bool) -> Action {
        Action::Continue
    }

    fn on_log(&mut self) {
        info!("#{} completed", self.context_id);
    }
}

// Observe-aware deployments preserve native carriers; legacy deployments can
// retain injection. StringValue configuration avoids another parsing dependency.
fn injection_enabled(config: &[u8]) -> Result<bool, &'static str> {
    match config {
        b"" | b"inject" => Ok(true),
        b"preserve" => Ok(false),
        _ => {
            #[derive(serde::Deserialize)]
            #[serde(deny_unknown_fields)]
            struct Config {
                mode: String,
            }
            let parsed: Config =
                serde_json::from_slice(config).map_err(|_| "invalid traceparent config")?;
            match parsed.mode.as_str() {
                "preserve" => Ok(false),
                "inject" => Ok(true),
                _ => Err("unknown traceparent mode"),
            }
        }
    }
}

fn generate_traceparent(request_id: Option<String>) -> String {
    request_id
        .as_deref()
        .and_then(traceparent_from_request_id)
        .unwrap_or_default()
}

// Envoy generates x-request-id as a UUID for HTTP requests by default. Reusing
// it avoids a Wasm-specific random source while still giving each request a
// valid, stable W3C trace ID. Invalid or absent IDs use the local fallback.
fn traceparent_from_request_id(request_id: &str) -> Option<String> {
    let bytes = request_id.as_bytes();
    if bytes.len() != 36 || [8, 13, 18, 23].iter().any(|&index| bytes[index] != b'-') {
        return None;
    }
    let trace_id: String = bytes
        .iter()
        .enumerate()
        .filter(|(index, _)| ![8, 13, 18, 23].contains(index))
        .map(|(_, byte)| *byte as char)
        .collect();
    if !trace_id.bytes().all(|byte| byte.is_ascii_hexdigit())
        || trace_id.chars().all(|character| character == '0')
    {
        return None;
    }
    let span_id = &trace_id[16..];
    if span_id.chars().all(|character| character == '0') {
        return None;
    }
    Some(format!(
        "00-{}-{}-01",
        trace_id.to_ascii_lowercase(),
        span_id.to_ascii_lowercase()
    ))
}

#[cfg(test)]
mod tests {
    use super::{generate_traceparent, injection_enabled, traceparent_from_request_id};

    #[test]
    fn istio_struct_configuration_disables_synthetic_context() {
        assert_eq!(injection_enabled(br#"{"mode": "preserve"}"#), Ok(false));
        assert!(injection_enabled(br#"{"mode": "unknown"}"#).is_err());
        assert!(injection_enabled(br#"{"mode": "preserve", "foreign": true}"#).is_err());
    }

    #[test]
    fn preserve_configuration_disables_synthetic_context() {
        assert_eq!(injection_enabled(b"preserve"), Ok(false));
        assert_eq!(injection_enabled(b""), Ok(true));
        assert_eq!(injection_enabled(b"inject"), Ok(true));
        assert!(injection_enabled(b"unknown").is_err());
    }

    #[test]
    fn derives_a_w3c_traceparent_from_envoys_uuid_request_id() {
        assert_eq!(
            traceparent_from_request_id("01234567-89ab-cdef-0123-456789abcdef"),
            Some("00-0123456789abcdef0123456789abcdef-0123456789abcdef-01".to_owned())
        );
    }

    #[test]
    fn rejects_non_uuid_request_ids() {
        assert_eq!(traceparent_from_request_id("not-a-uuid"), None);
    }

    #[test]
    fn generation_prefers_the_envoy_request_id() {
        assert_eq!(
            generate_traceparent(Some("01234567-89ab-cdef-0123-456789abcdef".to_owned())),
            "00-0123456789abcdef0123456789abcdef-0123456789abcdef-01"
        );
    }

    #[test]
    fn invalid_request_ids_do_not_use_the_deterministic_fallback() {
        assert_eq!(generate_traceparent(Some("not-a-uuid".to_owned())), "");
    }
}

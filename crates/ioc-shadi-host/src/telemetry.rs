// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! OTel context for upstream SHADi send spans, independent of activity publication.
use opentelemetry::trace::{TraceContextExt, TracerProvider};
use opentelemetry_sdk::trace::SdkTracerProvider;
use tracing_opentelemetry::OpenTelemetrySpanExt;
use tracing_subscriber::{layer::SubscriberExt, util::SubscriberInitExt, Layer};

pub fn init() -> SdkTracerProvider {
    let provider = SdkTracerProvider::builder().build();
    tracing_subscriber::registry()
        .with(tracing_opentelemetry::layer().with_tracer(provider.tracer("ioc-shadi-host")))
        .with(
            tracing_subscriber::fmt::layer()
                .json()
                .with_writer(std::io::stderr)
                .with_filter(
                    tracing_subscriber::EnvFilter::try_from_default_env()
                        .unwrap_or_else(|_| "warn".into()),
                ),
        )
        .init();
    provider
}

#[derive(Clone, Debug, Default, PartialEq, Eq)]
pub struct Correlation {
    pub trace_id: String,
    pub span_id: String,
}

impl Correlation {
    pub fn current() -> Self {
        let context = tracing::Span::current().context();
        let span = context.span();
        let ids = span.span_context();
        if ids.is_valid() {
            Self {
                trace_id: ids.trace_id().to_string(),
                span_id: ids.span_id().to_string(),
            }
        } else {
            // Missing telemetry must not fabricate an ID or authorize a send.
            Self::default()
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use opentelemetry_sdk::trace::InMemorySpanExporter;

    #[test]
    fn captured_ids_are_the_sdk_exported_span_ids() {
        let exporter = InMemorySpanExporter::default();
        let provider = SdkTracerProvider::builder()
            .with_simple_exporter(exporter.clone())
            .build();
        let subscriber = tracing_subscriber::registry()
            .with(tracing_opentelemetry::layer().with_tracer(provider.tracer("test")));
        let (root, send) = tracing::subscriber::with_default(subscriber, || {
            let root = tracing::info_span!("request");
            root.in_scope(|| {
                let root_ids = Correlation::current();
                let send = tracing::info_span!("shadi.a2a.send");
                (root_ids, send.in_scope(Correlation::current))
            })
        });
        assert_eq!(root.trace_id, send.trace_id);
        assert_ne!(root.span_id, send.span_id);
        let spans = exporter.get_finished_spans().unwrap();
        let exported = spans.iter().find(|s| s.name == "shadi.a2a.send").unwrap();
        assert_eq!(send.trace_id, exported.span_context.trace_id().to_string());
        assert_eq!(send.span_id, exported.span_context.span_id().to_string());
        assert_eq!(root.span_id, exported.parent_span_id.to_string());
        assert_eq!(Correlation::current(), Correlation::default());
    }
}

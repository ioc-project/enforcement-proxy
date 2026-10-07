//! Private callback for an existing demo application, not external authorization.
use anyhow::{Context, Result};
use ioc_shadi_host::MessageExecutor;
use ioc_shadi_verifier::Activity;
use serde_json::{json, Value};
use std::{
    io::{Read, Write},
    os::unix::net::UnixStream,
    time::Duration,
};

pub struct Executor(pub String);

impl MessageExecutor for Executor {
    fn execute(&self, body: &str) -> Result<String> {
        let context = Activity::current();
        anyhow::ensure!(context.valid(), "missing receive context");
        let frame = serde_json::to_vec(
            &json!({"body":body,"traceparent":format!("00-{}-{}-01", context.trace_id,context.span_id)}),
        )?;
        anyhow::ensure!(frame.len() <= 128 * 1024, "callback request too large");
        let mut socket = UnixStream::connect(&self.0)?;
        socket.set_read_timeout(Some(Duration::from_secs(160)))?;
        socket.set_write_timeout(Some(Duration::from_secs(5)))?;
        socket.write_all(&(frame.len() as u32).to_be_bytes())?;
        socket.write_all(&frame)?;
        let mut length = [0; 4];
        socket.read_exact(&mut length)?;
        let size = u32::from_be_bytes(length) as usize;
        anyhow::ensure!(size > 0 && size <= 65536, "callback response too large");
        let mut bytes = vec![0; size];
        socket.read_exact(&mut bytes)?;
        let value: Value = serde_json::from_slice(&bytes)?;
        Ok(value["response"]
            .as_str()
            .context("application callback failed")?
            .into())
    }
}

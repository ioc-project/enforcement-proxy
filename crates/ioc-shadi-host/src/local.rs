// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Private operator-owned IPC, never exposed to sandboxed workers or TCP.
use super::*;
use serde_json::json;
use std::{
    io::{Read, Write},
    os::unix::{
        fs::{FileTypeExt, PermissionsExt},
        net::{UnixListener, UnixStream},
    },
    path::Path,
    sync::atomic::{AtomicUsize, Ordering},
    time::Duration,
};

#[derive(Deserialize)]
#[serde(deny_unknown_fields)]
pub struct SendRequest {
    pub destination: String,
    pub body: String,
    pub activity: Activity,
    #[serde(default, deserialize_with = "optional_deadline")]
    pub decision_deadline_ms: Option<i64>,
    /// Observe session the sender says the activity belongs to; optional.
    #[serde(default)]
    pub session_id: Option<String>,
    /// Observe `event.id` of the `*.message.sent` event of the send, as the MCP host reads it from `_meta`.
    #[serde(default)]
    pub event_id: Option<String>,
}

fn optional_deadline<'de, D: serde::Deserializer<'de>>(
    deserializer: D,
) -> std::result::Result<Option<i64>, D::Error> {
    i64::deserialize(deserializer).map(Some)
}

const MAX_FRAME: usize = 128 * 1024;

fn request(stream: &mut UnixStream) -> Result<SendRequest> {
    stream.set_read_timeout(Some(Duration::from_secs(5)))?;
    let mut length = [0; 4];
    stream.read_exact(&mut length)?;
    let length = u32::from_be_bytes(length) as usize;
    anyhow::ensure!(length > 0 && length <= MAX_FRAME, "invalid IPC frame size");
    let mut bytes = vec![0; length];
    stream.read_exact(&mut bytes)?;
    Ok(serde_json::from_slice(&bytes)?)
}

pub fn serve(path: &Path, host: Arc<Host>) -> Result<()> {
    if let Ok(metadata) = fs::symlink_metadata(path) {
        anyhow::ensure!(metadata.file_type().is_socket(), "IPC path is not a socket");
        match UnixStream::connect(path) {
            Err(error) if error.kind() == std::io::ErrorKind::ConnectionRefused => {
                fs::remove_file(path)?
            }
            _ => anyhow::bail!("IPC socket is already owned or inaccessible"),
        }
    }
    let listener = UnixListener::bind(path)?;
    let configured_access = std::env::var("IOC_SHADI_IPC_ACCESS").ok();
    let mode = ipc_socket_mode(configured_access.as_deref()).map_err(anyhow::Error::msg)?;
    fs::set_permissions(path, fs::Permissions::from_mode(mode))?;
    let count = Arc::new(AtomicUsize::new(0));
    for stream in listener.incoming() {
        let mut stream = stream?;
        if count.fetch_add(1, Ordering::AcqRel) >= 32 {
            count.fetch_sub(1, Ordering::AcqRel);
            continue;
        }
        let host = host.clone();
        let count = count.clone();
        std::thread::spawn(move || {
            let result = request(&mut stream).and_then(|r| {
                host.dispatch_with_deadline(
                    &r.destination,
                    &r.body,
                    r.activity,
                    r.decision_deadline_ms,
                    r.session_id,
                    r.event_id,
                )
            });
            let response = match result {
                Ok(text) => json!({"response":text}),
                Err(error) => {
                    let code = match error.downcast_ref::<ioc_shadi_verifier::AuthorizationError>()
                    {
                        Some(ioc_shadi_verifier::AuthorizationError::Denied) => "blocked",
                        Some(_) => "authorization_unavailable",
                        None => "transport_error",
                    };
                    json!({"error":code})
                }
            };
            if let Ok(bytes) = serde_json::to_vec(&response) {
                if bytes.len() <= 1024 * 1024 {
                    let _ = stream.set_write_timeout(Some(Duration::from_secs(5)));
                    let _ = stream.write_all(&(bytes.len() as u32).to_be_bytes());
                    let _ = stream.write_all(&bytes);
                }
            }
            count.fetch_sub(1, Ordering::AcqRel);
        });
    }
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;
    #[test]
    fn rejects_oversized_frame_before_allocating() {
        let (mut client, mut server) = UnixStream::pair().unwrap();
        client.write_all(&u32::MAX.to_be_bytes()).unwrap();
        assert!(request(&mut server).is_err());
    }

    #[test]
    fn optional_deadline_preserves_legacy_activity_and_rejects_malformed_carriers() {
        let legacy = serde_json::json!({"destination":"peer", "body":"{ \"exact\": true }", "activity":{"trace_id":"0123456789abcdef0123456789abcdef", "span_id":"0123456789abcdef"}});
        let request: SendRequest = serde_json::from_value(legacy.clone()).unwrap();
        assert_eq!(request.body, "{ \"exact\": true }");
        assert!(request.decision_deadline_ms.is_none());
        for deadline in [
            serde_json::Value::Null,
            serde_json::json!("123"),
            serde_json::json!(1.5),
        ] {
            let mut input = legacy.clone();
            input["decision_deadline_ms"] = deadline;
            assert!(serde_json::from_value::<SendRequest>(input).is_err());
        }
    }

    #[test]
    fn optional_session_id_is_accepted_and_unknown_fields_are_still_rejected() {
        let activity = serde_json::json!({"trace_id":"0123456789abcdef0123456789abcdef","span_id":"0123456789abcdef"});
        let with = serde_json::json!({"destination":"peer","body":"{}","activity":activity.clone(),"session_id":"app_1"});
        let request: SendRequest = serde_json::from_value(with).unwrap();
        assert_eq!(request.session_id.as_deref(), Some("app_1"));
        let without =
            serde_json::json!({"destination":"peer","body":"{}","activity":activity.clone()});
        assert!(
            serde_json::from_value::<SendRequest>(without)
                .unwrap()
                .session_id
                .is_none()
        );
        let unknown = serde_json::json!({"destination":"peer","body":"{}","activity":activity.clone(),"prompt":"x"});
        assert!(serde_json::from_value::<SendRequest>(unknown).is_err());
    }
}

// Legacy private IPC remains owner-only. Native containment uses a distinct
// application UID and an explicitly shared group on its private IPC volume.
fn ipc_socket_mode(configured: Option<&str>) -> std::result::Result<u32, &'static str> {
    match configured {
        None | Some("private") => Ok(0o600),
        Some("shared-group") => Ok(0o660),
        _ => Err("invalid IOC_SHADI_IPC_ACCESS"),
    }
}

#[cfg(test)]
mod ipc_access_tests {
    use super::ipc_socket_mode;
    #[test]
    fn shared_ipc_group_is_explicit_and_never_world_accessible() {
        assert_eq!(ipc_socket_mode(None).unwrap(), 0o600);
        assert_eq!(ipc_socket_mode(Some("private")).unwrap(), 0o600);
        assert_eq!(ipc_socket_mode(Some("shared-group")).unwrap(), 0o660);
        assert!(ipc_socket_mode(Some("world")).is_err());
    }
}

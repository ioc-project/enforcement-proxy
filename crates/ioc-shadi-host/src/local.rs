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
    fs::set_permissions(path, fs::Permissions::from_mode(0o600))?;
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
            let result = request(&mut stream)
                .and_then(|r| host.dispatch(&r.destination, &r.body, r.activity));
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
}

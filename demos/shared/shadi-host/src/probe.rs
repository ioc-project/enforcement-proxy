//! An explicit containment probe; unrelated to CF authorization.
use anyhow::{Context, Result};
use shadi_sandbox::SandboxPolicy;
use std::{
    net::ToSocketAddrs,
    process::{Command, Stdio},
};

pub fn run(target: &str) -> Result<()> {
    let address = target.to_socket_addrs()?.next().context("probe target")?;
    let mut command = Command::new("/usr/local/bin/python");
    command
        .env_clear()
        .arg("-c")
        .arg(
            r#"
import errno, socket, sys
try:
    s = socket.create_connection((sys.argv[1], int(sys.argv[2])), 2)
    s.close()
except OSError as e:
    if e.errno in (errno.EPERM, errno.EACCES):
        print('kernel_denied')
        sys.exit(42)
    sys.exit(2)
sys.exit(0)
"#,
        )
        .arg(address.ip().to_string())
        .arg(address.port().to_string())
        .stdout(Stdio::inherit())
        .stderr(Stdio::inherit());
    let policy = SandboxPolicy::new()
        .use_minimal_platform_profile()
        .block_network(true);
    let mut child = shadi_sandbox::spawn_sandboxed(&mut command, &policy)?;
    let status = child.wait()?;
    // Only an actual kernel permission denial counts, never DNS, timeout or setup errors.
    if status.code() == Some(42) {
        std::process::exit(42);
    }
    anyhow::bail!("containment probe did not demonstrate a kernel denial")
}

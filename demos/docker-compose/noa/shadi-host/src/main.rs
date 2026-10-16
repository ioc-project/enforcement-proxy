//! Demo orchestration only. The verifier and trusted transport live in crates/.
use anyhow::{Context, Result};
use ioc_shadi_host::{Host, HostConfig};
use std::{fs, path::Path, sync::Arc};

mod http_executor;

fn main() -> Result<()> {
    let args: Vec<String> = std::env::args().collect();
    if args.get(1).map(String::as_str) == Some("identity") {
        let agent = args.get(2).context("agent name")?;
        let seed = args.get(3).context("seed path")?;
        let seed = fs::read_to_string(seed)?;
        println!(
            "{}",
            shadi_identity::AgentIdentity::derive(seed.as_bytes(), agent)?.did()
        );
        return Ok(());
    }
    let config: HostConfig = serde_json::from_slice(&fs::read("/credentials/host.json")?)?;
    config.configure_identity()?;
    let _telemetry = ioc_shadi_host::telemetry::init();
    let host = Arc::new(Host::new(config.clone())?);
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .enable_all()
        .build()?;
    if std::env::var("DEMO_ROLE").as_deref() == Ok("ingress") {
        fs::write("/tmp/ready", "ready")?;
        return ioc_shadi_host::local::serve(Path::new("/run/host/send.sock"), host);
    }
    if std::env::var("DEMO_ROLE").as_deref() == Ok("http-executor") {
        let executor = http_executor::Executor::new(&std::env::var("DEMO_EXECUTOR_URL")?)?;
        ioc_shadi_host::receiver::serve(&config, Arc::new(executor), runtime.handle().clone())?;
        host.flush_observations();
        return Ok(());
    }
    anyhow::bail!("DEMO_ROLE must be ingress or http-executor")
}

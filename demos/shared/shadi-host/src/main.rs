use anyhow::Result;

mod transport;
mod identity;
mod worker;
mod financial;
mod hosted;
use identity::init;

fn main() -> Result<()> {
    tracing_subscriber::fmt()
        .json()
        .with_writer(std::io::stderr)
        .with_env_filter(
            tracing_subscriber::EnvFilter::try_from_default_env().unwrap_or_else(|_| "info".into()),
        )
        .init();
    let args: Vec<String> = std::env::args().collect();
    let mode = args.get(1).map(String::as_str).unwrap_or("serve");
    if mode == "init" {
        return init();
    }
    // One runtime outlives all adapters and pooled hook connections.
    let runtime = tokio::runtime::Builder::new_multi_thread()
        .worker_threads(2)
        .enable_all()
        .build()?;
    if mode.starts_with("financial-") {
        return financial::run(&args, runtime.handle().clone());
    }
    if mode.starts_with("demo-") {
        return hosted::run(&args, runtime.handle().clone());
    }
    anyhow::bail!("expected financial-serve, financial-send, financial-probe or init");
}

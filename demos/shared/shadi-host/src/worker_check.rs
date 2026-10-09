//! Opt-in image qualification, not a second execution or policy path.
use anyhow::Result;
use ioc_shadi_host::worker::Worker;
use serde_json::{json, Value};

pub fn run() -> Result<()> {
    // Exercise the same Worker launcher, policy and generic-stdio codec as the demo.
    let python = r#"
import errno,json,os,socket,sys
for line in sys.stdin:
    json.loads(line)
    denied=False
    try:
        open('/credentials/client.key','rb').read(1)
    except PermissionError:
        denied=True
    net=False
    try:
        socket.create_connection(('1.1.1.1',443),2)
    except OSError as e:
        net=e.errno in (errno.EPERM,errno.EACCES)
    safe=not any(k in os.environ for k in ('LLM_API_KEY','SLIM_HUMAN_SEED','IOC_AGGREGATOR_URL'))
    print(json.dumps({'ok':True,'data':{'credentials_denied':denied,'network_denied':net,'environment_clean':safe}}),flush=True)
"#;
    let probe = Worker::launch(
        "/usr/local/bin/python",
        &["-c".into(), python.into()],
        "/app",
        "/credentials",
    )?;
    let result: Value = serde_json::from_str(&probe.execute("probe")?)?;
    for key in ["credentials_denied", "network_denied", "environment_clean"] {
        anyhow::ensure!(result[key] == true, "worker restriction failed: {key}");
    }
    let worker = Worker::launch(
        "/usr/local/bin/python",
        &[
            "-m".into(),
            "app.stdio_worker".into(),
            "credit-bureau-agent".into(),
        ],
        "/app",
        "/credentials",
    )?;
    let result: Value =
        serde_json::from_str(&worker.execute(
            &json!({"stage":"start","message":"Assess application APP-1001"}).to_string(),
        )?)?;
    anyhow::ensure!(
        result["action"] == "llm"
            && result["prompt"]
                .as_str()
                .is_some_and(|s| s.contains("APP-1001")),
        "credit MCP workflow did not return its evidence prompt"
    );
    println!(
        "SHADi worker: credentials denied; TCP denied; environment clean; real MCP stdio completed"
    );
    Ok(())
}

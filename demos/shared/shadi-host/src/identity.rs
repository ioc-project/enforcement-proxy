use anyhow::Result;
use std::fs;

pub(crate) fn init() -> Result<()> {
    let args: Vec<String> = std::env::args().skip(2).collect();
    let agents = if args.is_empty() {
        vec!["agent-a".to_string(), "agent-b".to_string()]
    } else {
        args
    };
    let mut members = Vec::new();
    let mut peers = serde_json::Map::new();
    for agent in &agents {
        fs::create_dir_all(format!("/credentials/{agent}"))?;
        let seed = format!("{}{}", uuid::Uuid::new_v4(), uuid::Uuid::new_v4());
        let identity = shadi_identity::AgentIdentity::derive(seed.as_bytes(), agent)?;
        fs::write(format!("/credentials/{agent}/seed"), seed)?;
        fs::write(format!("/credentials/{agent}/did"), identity.did())?;
        members.push(identity.did());
        peers.insert(agent.clone(), identity.did().into());
    }
    for agent in &agents {
        fs::write(format!("/credentials/{agent}/members"), members.join(","))?;
        fs::write(
            format!("/credentials/{agent}/peers.json"),
            serde_json::to_vec(&peers)?,
        )?;
    }
    Ok(())
}

pub(crate) fn configure_identity() -> Result<()> {
    // Configure the existing SHADi DID path only in the trusted host.
    std::env::set_var("SHADI_SLIM_AUTH", "did");
    std::env::set_var("SLIM_HUMAN_SEED", fs::read_to_string("/credentials/seed")?);
    std::env::set_var(
        "SLIM_MEMBER_DIDS",
        fs::read_to_string("/credentials/members")?,
    );
    std::env::set_var("SLIM_TLS_CA", "/credentials/ca.crt");
    std::env::set_var("SLIM_TLS_CERT", "/credentials/client.crt");
    std::env::set_var("SLIM_TLS_KEY", "/credentials/client.key");
    std::env::set_var("SHADI_LIVE_A2A_RETRY_ATTEMPTS", "0");
    Ok(())
}

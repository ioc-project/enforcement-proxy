// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//! Derive the pinned SHADi DID without starting a trusted-host transport runtime.
use anyhow::{bail, Context, Result};
use std::fs;

fn main() -> Result<()> {
    let args: Vec<String> = std::env::args().skip(1).collect();
    let [command, agent, seed_path] = args.as_slice() else {
        bail!("usage: ioc-shadi-identity identity <agent> <seed file>");
    };
    if command != "identity" || agent.trim().is_empty() {
        bail!("usage: ioc-shadi-identity identity <agent> <seed file>");
    }
    // Match the host CLI exactly: the UTF-8 file contents are the seed bytes,
    // including any trailing newline, and the agent name is never normalized.
    let seed = fs::read_to_string(seed_path).context("read UTF-8 seed file")?;
    println!(
        "{}",
        shadi_identity::AgentIdentity::derive(seed.as_bytes(), agent)?.did()
    );
    Ok(())
}

// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

use std::{fs, path::PathBuf, process::Command};

struct SeedFile(PathBuf);

impl SeedFile {
    fn new(contents: &[u8]) -> Self {
        let directory = std::env::temp_dir().join(format!(
            "ioc-shadi-identity-test-{}-{:?}",
            std::process::id(),
            std::thread::current().id()
        ));
        fs::create_dir_all(&directory).unwrap();
        let file = directory.join("seed");
        fs::write(&file, contents).unwrap();
        Self(file)
    }
}

impl Drop for SeedFile {
    fn drop(&mut self) {
        fs::remove_dir_all(self.0.parent().unwrap()).unwrap();
    }
}

fn command() -> Command {
    Command::new(env!("CARGO_BIN_EXE_ioc-shadi-identity"))
}

#[test]
fn matches_host_cli_fixed_seed_vectors() {
    let file = SeedFile::new(b"identity-helper-parity-seed");
    // Recorded from the existing ioc-shadi-host identity CLI using this seed.
    for (agent, did) in [
        (
            "planner-host",
            "did:key:z6MkuDr8NMRjvFpF3kN6aGcBdMUicHNeWnjQqChk84KjS4GV",
        ),
        (
            "canonical-agent/uuid:α",
            "did:key:z6Mkks42W59nLgNmfY949SnW18LVoh146CanHYCJUV7Cn4uC",
        ),
    ] {
        let output = command()
            .args(["identity", agent])
            .arg(&file.0)
            .output()
            .unwrap();
        assert!(output.status.success(), "{:?}", output.stderr);
        assert_eq!(
            String::from_utf8(output.stdout).unwrap(),
            format!("{did}\n")
        );
    }
}

#[test]
fn prints_pinned_identity_did_without_normalizing_seed_or_agent() {
    for seed in [
        "identity-helper-parity-seed",
        "identity-helper-parity-seed\n",
    ] {
        let file = SeedFile::new(seed.as_bytes());
        for agent in ["planner-host", "canonical-agent/uuid:α"] {
            let expected = shadi_identity::AgentIdentity::derive(seed.as_bytes(), agent)
                .unwrap()
                .did()
                .to_string();
            let output = command()
                .args(["identity", agent])
                .arg(&file.0)
                .output()
                .unwrap();
            assert!(output.status.success(), "{:?}", output.stderr);
            assert_eq!(String::from_utf8(output.stdout).unwrap(), expected + "\n");
            assert!(output.stderr.is_empty());
        }
    }
}

#[test]
fn rejects_malformed_arguments_without_printing_a_did() {
    for arguments in [
        vec![],
        vec!["identity"],
        vec!["identity", "planner-host"],
        vec!["unknown", "planner-host", "/missing/seed"],
        vec!["identity", "planner-host", "/missing/seed", "extra"],
        vec!["identity", "", "/missing/seed"],
    ] {
        let output = command().args(&arguments).output().unwrap();
        assert!(!output.status.success(), "accepted {arguments:?}");
        assert!(output.stdout.is_empty());
        assert!(!output.stderr.is_empty());
    }
}

#[test]
fn rejects_missing_or_non_utf8_seed_without_printing_secret() {
    let file = SeedFile::new(&[0xff, 0xfe]);
    for path in [&file.0, &file.0.with_extension("missing")] {
        let output = command()
            .args(["identity", "planner-host"])
            .arg(path)
            .output()
            .unwrap();
        assert!(!output.status.success());
        assert!(output.stdout.is_empty());
        assert!(!output.stderr.is_empty());
    }
}

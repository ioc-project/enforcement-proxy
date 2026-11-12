// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan/startup"
)

func replicaPIDProof(hostname, ticks, namespace string) []byte {
	stat := strings.Split(string(replicaProcessOutput(strings.Repeat("a", 64), ticks)), "\n")[1]
	return []byte(hostname + "\n" + stat + "\n" + namespace + "\n00000000-0000-4000-8000-000000000001\n")
}

func TestDockerStartupShellRejectsForeignNamespaceAndOldReceipts(t *testing.T) {
	for _, kind := range []string{"current", "foreign-namespace", "old-receipt", "old-five-field-receipt", "stale-ticks", "wrong-generation", "extra-field", "missing-readlink", "reused-kernel-old-nonce", "missing-uuid"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "executed")
			script, err := startup.Script(startup.Fence{Service: "caller", Epoch: "epoch", Generation: "generation", Argv: []string{"/bin/sh", "-c", "printf released > " + startup.Word(marker)}})
			if err != nil {
				t.Fatal(err)
			}
			proof := strings.Split(string(replicaPIDProof("shared-hostname", "42", "pid:[4026532999]")), "\n")
			hostname, stat, namespace, ready := filepath.Join(dir, "hostname"), filepath.Join(dir, "stat"), filepath.Join(dir, "pidns"), filepath.Join(dir, "ready")
			processDir := filepath.Join(dir, "process")
			if err := os.Mkdir(processDir, 0700); err != nil {
				t.Fatal(err)
			}
			uuid := filepath.Join(dir, "uuid")
			if err := os.WriteFile(uuid, []byte("00000000-0000-4000-8000-000000000001\n"), 0600); err != nil {
				t.Fatal(err)
			}
			for path, value := range map[string]string{hostname: proof[0] + "\n", stat: proof[1] + "\n", namespace: proof[2] + "\n"} {
				if err := os.WriteFile(path, []byte(value), 0600); err != nil {
					t.Fatal(err)
				}
			}
			token := []string{"epoch", "generation", "shared-hostname", "42", strings.Repeat("a", 64), "pid:[4026532999]", "00000000-0000-4000-8000-000000000001"}
			switch kind {
			case "foreign-namespace":
				token[5] = "pid:[4026533000]"
			case "old-receipt":
				token = token[:6]
			case "old-five-field-receipt":
				token = token[:5]
			case "reused-kernel-old-nonce":
				token[4] = strings.Repeat("f", 64)
				token[6] = "00000000-0000-4000-8000-000000000002"
			case "missing-uuid":
				if err := os.Remove(uuid); err != nil {
					t.Fatal(err)
				}
			case "stale-ticks":
				token[3] = "41"
			case "wrong-generation":
				token[1] = "retired"
			case "extra-field":
				token = append(token, "extra")
			}
			if err := os.WriteFile(ready, []byte(strings.Join(token, " ")+"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			// Supply procfs fixtures to the actual generated POSIX shell. Its grant
			// matching and execution release logic run unchanged.
			text := strings.NewReplacer("/proc/sys/kernel/random/uuid", startup.Word(uuid), "/ioc-startup/process", startup.Word(processDir), "/etc/hostname", startup.Word(hostname), "/proc/1/stat", startup.Word(stat), "/bin/readlink /proc/1/ns/pid", "/bin/cat "+startup.Word(namespace), "/etc/ioc/startup/ready", startup.Word(ready), "/bin/sleep 1", "/bin/sleep 0.01").Replace(string(script))
			if kind == "missing-readlink" {
				text = strings.ReplaceAll(text, "/bin/cat "+startup.Word(namespace), "/bin/false")
			}
			duration := 250 * time.Millisecond
			if kind == "current" {
				// Race instrumentation and concurrent image builds may delay
				// process creation; successful release has no timing contract.
				duration = 10 * time.Second
			}
			ctx, cancel := context.WithTimeout(context.Background(), duration)
			defer cancel()
			cmd := exec.CommandContext(ctx, "/bin/sh", "-c", "umask 022\n"+text)
			cmd.WaitDelay = 100 * time.Millisecond
			output, err := cmd.CombinedOutput()
			_, observed := os.Stat(marker)
			if kind == "current" {
				if err != nil || observed != nil {
					t.Fatalf("matching proof did not release: %v %s", err, output)
				}
				grant, err := os.Stat(filepath.Join(processDir, "nonce"))
				if err != nil || grant.Mode().Perm() != 0600 {
					t.Fatal("process nonce was not published privately")
				}
				application, err := os.Stat(marker)
				if err != nil || application.Mode().Perm() != 0644 {
					t.Fatal("nonce publication changed the application umask")
				}
			} else if kind == "missing-readlink" || kind == "missing-uuid" {
				if err == nil || !os.IsNotExist(observed) {
					t.Fatalf("missing readlink escaped fence: %v %s", err, output)
				}
			} else if ctx.Err() == nil || !os.IsNotExist(observed) {
				t.Fatalf("stale/copied grant escaped: %v %s", err, output)
			}
		})
	}
}

func replicaProcessOutput(id, ticks string) []byte {
	fields := make([]string, 20)
	for i := range fields {
		fields[i] = "0"
	}
	fields[0] = "S"
	fields[19] = ticks
	number, _ := strconv.ParseUint(id[len(id)-8:], 16, 64)
	return []byte(id[:12] + "\n1 (sh) " + strings.Join(fields, " ") + fmt.Sprintf("\npid:[%d]\n00000000-0000-4000-8000-%012d\n", number+1, number+1))
}

func TestDockerStartupFenceShellQuotesAndBindsKernelProcessIdentity(t *testing.T) {
	script, err := startup.Script(startup.Fence{Service: "caller", Epoch: "epoch", Generation: "generation", Argv: []string{"/app/real-agent", "argument ' with spaces", "line\nbreak"}})
	if err != nil {
		t.Fatal(err)
	}
	command := exec.Command("/bin/sh", "-n")
	command.Stdin = strings.NewReader(string(script))
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("invalid fixed startup script: %v %s", err, output)
	}
	if strings.Contains(string(script), "$HOSTNAME") || !strings.Contains(string(script), "/etc/hostname") || !strings.Contains(string(script), "/proc/1/stat") || !strings.Contains(string(script), "token_ticks") {
		t.Fatal("startup depends on untrusted app metadata")
	}
}

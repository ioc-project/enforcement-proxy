// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func replicaPIDProof(hostname, ticks, namespace string) []byte {
	stat := strings.Split(string(replicaProcessOutput(strings.Repeat("a", 64), ticks)), "\n")[1]
	return []byte(hostname + "\n" + stat + "\n" + namespace + "\n00000000-0000-4000-8000-000000000001\n")
}

func TestDockerStartupProofAllowsSharedNetworkHostnameWithPrivatePIDNamespace(t *testing.T) {
	id := strings.Repeat("a", 64)
	raw := replicaPIDProof("namespace-anchor", "42", "pid:[4026532999]")
	receipt, err := parseReplicaProcessIdentity(raw, id)
	if err != nil {
		t.Fatalf("private PID namespace rejected an inherited network-owner hostname: %v", err)
	}
	receipt.Epoch, receipt.Generation = "epoch", "generation"
	fields := strings.Fields(replicaReceiptLine(receipt))
	if len(fields) != 7 || fields[2] != "namespace-anchor" || fields[3] != "42" || fields[4] != id || fields[5] != "pid:[4026532999]" || fields[6] != "00000000-0000-4000-8000-000000000001" {
		t.Fatalf("receipt lost physical bindings: %v", fields)
	}
	for _, ns := range []string{"", "pid:[0]", "pid:[-1]", "pid:[0001]", "pid:[1] extra", "net:[42]", "pid:[18446744073709551616]"} {
		if _, err := parseReplicaProcessIdentity(replicaPIDProof("namespace-anchor", "42", ns), id); err == nil {
			t.Fatalf("invalid PID namespace accepted: %q", ns)
		}
	}
	old := strings.Join(strings.Split(string(raw), "\n")[:2], "\n") + "\n"
	if _, err := parseReplicaProcessIdentity([]byte(old), id); err == nil {
		t.Fatal("hostname/ticks-only proof accepted")
	}
}

func TestDockerReplicaPIDNamespaceReplacementCannotRefreshGrant(t *testing.T) {
	runtime, plan, _ := replicaRuntimeFixture(t)
	original := runtime.run
	changed := false
	runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
		raw, err := original(ctx, cmd)
		if cmd.Args[0] == "exec" && cmd.Args[1] == strings.Repeat("0", 63)+"1" {
			ns := "pid:[4026532999]"
			if changed {
				ns = "pid:[4026533000]"
			}
			return replicaPIDProof("namespace-anchor", "12345", ns), err
		}
		return raw, err
	}
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	first := materialSortedNames(plan.Replicas.Startup)[0]
	path := filepath.Join(plan.Replicas.Startup[first].ControlDirectory, "ready")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	changed = true
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("replacement PID namespace reused readiness with unchanged ticks and hostname")
	}
	after, err := os.ReadFile(path)
	if err != nil || string(after) != string(before) {
		t.Fatal("renewal rewrote an old grant")
	}
}

func TestDockerReplicaStartupRejectsSharedPIDModesBeforeRelease(t *testing.T) {
	for _, mode := range []string{"host", "container:" + strings.Repeat("f", 64), "missing"} {
		t.Run(mode, func(t *testing.T) {
			runtime, plan, _ := replicaRuntimeFixture(t)
			original := runtime.run
			executed := false
			runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
				raw, err := original(ctx, cmd)
				if cmd.Args[0] == "container" {
					var out strings.Builder
					for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
						var item map[string]any
						if err := json.Unmarshal([]byte(line), &item); err != nil {
							t.Fatal(err)
						}
						if mode == "missing" {
							delete(item, "pid_mode")
						} else {
							item["pid_mode"] = mode
						}
						encoded, _ := json.Marshal(item)
						out.Write(encoded)
						out.WriteByte('\n')
					}
					return []byte(out.String()), err
				}
				if cmd.Args[0] == "exec" {
					executed = true
				}
				return raw, err
			}
			if err := runtime.StageReplicaFences(context.Background(), plan); err == nil || executed {
				t.Fatal("shared PID namespace reached startup release")
			}
			for _, f := range plan.Replicas.Startup {
				if _, err := os.Stat(filepath.Join(f.ControlDirectory, "ready")); !os.IsNotExist(err) {
					t.Fatal("unsupported PID mode published readiness")
				}
			}
		})
	}
}

func TestDockerStartupShellRejectsForeignNamespaceAndOldReceipts(t *testing.T) {
	for _, kind := range []string{"current", "foreign-namespace", "old-receipt", "old-five-field-receipt", "stale-ticks", "wrong-generation", "extra-field", "missing-readlink", "reused-kernel-old-nonce", "missing-uuid"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			marker := filepath.Join(dir, "executed")
			script, err := dockerStartupScript(DockerStartupFence{Service: "caller", Epoch: "epoch", Generation: "generation", Argv: []string{"/bin/sh", "-c", "printf released > " + shellWord(marker)}})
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
			text := strings.NewReplacer("/proc/sys/kernel/random/uuid", shellWord(uuid), "/ioc-startup/process", shellWord(processDir), "/etc/hostname", shellWord(hostname), "/proc/1/stat", shellWord(stat), "/bin/readlink /proc/1/ns/pid", "/bin/cat "+shellWord(namespace), "/etc/ioc/startup/ready", shellWord(ready), "/bin/sleep 1", "/bin/sleep 0.01").Replace(string(script))
			if kind == "missing-readlink" {
				text = strings.ReplaceAll(text, "/bin/cat "+shellWord(namespace), "/bin/false")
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

func TestDockerReplicaStartupRejectsDuplicatePIDNamespaces(t *testing.T) {
	runtime, plan, _ := replicaRuntimeFixture(t)
	original := runtime.run
	runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
		raw, err := original(ctx, cmd)
		if cmd.Args[0] == "exec" {
			return replicaPIDProof("shared-hostname", "42", "pid:[4026532999]"), err
		}
		return raw, err
	}
	if err := runtime.StageReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("distinct physical members shared one PID namespace")
	}
	for _, f := range plan.Replicas.Startup {
		if _, err := os.Stat(filepath.Join(f.ControlDirectory, "ready")); !os.IsNotExist(err) {
			t.Fatal("ambiguous namespace published readiness")
		}
	}
}

func TestDockerReplicaGrantCannotBeReplayedAcrossMembers(t *testing.T) {
	runtime, plan, _ := replicaRuntimeFixture(t)
	if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
		t.Fatal(err)
	}
	names := materialSortedNames(plan.Replicas.Startup)
	a, b := plan.Replicas.Startup[names[0]], plan.Replicas.Startup[names[1]]
	raw, err := os.ReadFile(filepath.Join(a.ControlDirectory, "ready"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(b.ControlDirectory, "ready"), raw, 0644); err != nil {
		t.Fatal(err)
	}
	if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
		t.Fatal("copied member grant accepted")
	}
}

func TestDockerReplicaStartupRejectsOwnerMountsOverItsProofSources(t *testing.T) {
	for _, target := range []string{"/ioc-startup", "/ioc-startup/process", "/ioc-startup/process/nonce", "/proc", "/proc/sys/kernel/random/uuid", "/proc/1/ns/pid", "/etc/ioc/startup"} {
		for _, kind := range []string{"bind", "volume", "tmpfs"} {
			t.Run(kind+target, func(t *testing.T) {
				ids, model, opts := replicaModelFixture(t)
				caller := model.Services["caller"]
				if kind == "tmpfs" {
					raw, _ := json.Marshal(map[string]any{"tmpfs": []string{target + ":mode=1777"}})
					if err := json.Unmarshal(raw, &caller); err != nil {
						t.Fatal(err)
					}
				} else {
					caller.Volumes = append(caller.Volumes, VolumeMount{Type: kind, Source: "owner-mounted", Target: target})
				}
				model.Services["caller"] = caller
				if _, err := ExpandDockerReplicas(ids, model, opts); err == nil {
					t.Fatal("owner mount can replace protected startup identity source")
				}
			})
		}
	}
}

func TestDockerStartupCompilerRevisionReplacesOldGenerationWithoutOwnerEdit(t *testing.T) {
	controller, platform, ids := controllerFixture(t)
	ctx := context.Background()
	if err := controller.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := controller.state
	owner, err := os.ReadFile(controller.config.IdentityFile)
	if err != nil {
		t.Fatal(err)
	}
	legacyPlan, err := BuildHTTPPlan(ids, platform.model, controller.options())
	if err != nil {
		t.Fatal(err)
	}
	// Persist the exact pre-revision input formula, as a previously active
	// controller would have done. Only the compiler changes across this restart.
	controller.state.Input = shortHash(legacyPlan.InputFingerprint + "|" + platform.digest)
	if err := controller.persist(); err != nil {
		t.Fatal(err)
	}
	platform.beforeApply = func() {
		if !readControl(t, controller).Revoked {
			t.Fatal("compiler upgrade applied before revoking old admission")
		}
	}
	if err := controller.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if platform.applies != 2 || controller.state.Epoch == before.Epoch || controller.state.Generation == before.Generation {
		t.Fatal("new startup compiler reused the old immutable generation")
	}
	after, err := os.ReadFile(controller.config.IdentityFile)
	if err != nil || string(after) != string(owner) {
		t.Fatal("compiler revision required a fake owner identity change")
	}
}

func TestDockerReplicaStartupQualifiesActualTmpfsAndKernelProofSources(t *testing.T) {
	for _, kind := range []string{"wrong-flags", "missing-target", "volume-for-nonce", "second-tmpfs-api", "bind-over-proc", "tmpfs-over-proc", "tmpfs-over-startup", "bind-over-hostname"} {
		t.Run(kind, func(t *testing.T) {
			runtime, plan, _ := replicaRuntimeFixture(t)
			if err := runtime.StageReplicaFences(context.Background(), plan); err != nil {
				t.Fatal(err)
			}
			original := runtime.run
			runtime.run = func(ctx context.Context, cmd dockerRuntimeCommand) ([]byte, error) {
				raw, err := original(ctx, cmd)
				if cmd.Args[0] != "container" {
					return raw, err
				}
				var out strings.Builder
				for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
					var item map[string]any
					if err := json.Unmarshal([]byte(line), &item); err != nil {
						t.Fatal(err)
					}
					switch kind {
					case "wrong-flags":
						item["startup_tmpfs"] = "rw,size=4096,mode=1777"
					case "missing-target":
						item["tmpfs_targets"] = []string{}
					case "volume-for-nonce":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "volume", "source": "shared-persistent", "target": replicaProcessDirectory, "rw": true})
					case "second-tmpfs-api":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "tmpfs", "source": "", "target": replicaProcessDirectory, "rw": true})
					case "bind-over-proc":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "bind", "source": "/fake-uuid", "target": "/proc/sys/kernel/random/uuid", "rw": false})
					case "bind-over-hostname":
						item["mounts"] = append(item["mounts"].([]any), map[string]any{"type": "bind", "source": "/fake-hostname", "target": "/etc/hostname", "rw": false})
					case "tmpfs-over-proc":
						item["tmpfs_targets"] = []string{replicaProcessDirectory, "/proc"}
					case "tmpfs-over-startup":
						item["tmpfs_targets"] = []string{replicaProcessDirectory, "/ioc-startup"}
					}
					encoded, _ := json.Marshal(item)
					out.Write(encoded)
					out.WriteByte('\n')
				}
				return []byte(out.String()), err
			}
			if err := runtime.VerifyReplicaFences(context.Background(), plan); err == nil {
				t.Fatal("tampered process nonce or kernel identity source renewed readiness")
			}
		})
	}
}

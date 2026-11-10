// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package tests

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
)

type executorFunc func(context.Context, docker.Command) ([]byte, error)

func (f executorFunc) Execute(ctx context.Context, operation string, timeout time.Duration, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	raw, err := f(ctx, docker.Command{Args: args})
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return raw, err
}

func (f executorFunc) ExecutePlatform(ctx context.Context, operation string, timeout time.Duration, args ...string) ([]byte, error) {
	return f.Execute(ctx, operation, timeout, args...)
}

func TestOpenShellMalformedCLIAndPrivateEnvironment(t *testing.T) {
	for _, raw := range []string{`{"id":"a","id":"b"}`, `table sandbox UUID`, `{} {}`} {
		var v native.Status
		if native.Decode([]byte(raw), &v) == nil {
			t.Fatal("unstructured/ambiguous CLI data accepted")
		}
	}
	path, _, err := native.ApplicationEnvironment(t.TempDir(), map[string]string{"APP_TOKEN": "private=value"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	info, _ := os.Stat(path)
	if info.Mode().Perm() != 0600 {
		t.Fatal("environment file not private")
	}
	if _, _, err := native.ApplicationEnvironment(t.TempDir(), map[string]string{"TOKEN": "secret\nINJECT=bad"}); err == nil {
		t.Fatal("multiline CLI environment accepted")
	}
}

func TestOpenShellRecoveryStillRejectsInvalidAndOversizedPlans(t *testing.T) {
	for _, invalid := range []string{"unknown-field", "duplicate-key", "trailing-document", "truncated", "oversized"} {
		t.Run(invalid, func(t *testing.T) {
			d, _ := recoveryPlanFixture(t)
			r, err := d.ReadReceipt()
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(d.Scope.OutputDirectory, materializer.OpenShellGenerations, r.Generation, "plan.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			switch invalid {
			case "unknown-field":
				raw = append([]byte(`{"Unknown":true,`), raw[1:]...)
			case "duplicate-key":
				raw = append([]byte(`{"ClientImage":null,`), raw[1:]...)
			case "trailing-document":
				raw = append(raw, []byte(` {}`)...)
			case "truncated":
				raw = raw[:len(raw)-1]
			}
			size := (1 << 20) + len(raw)
			if invalid == "oversized" {
				size = materializer.MaxOpenShellPlanBytes + 1
			}
			raw = append(raw, bytes.Repeat([]byte{' '}, size-len(raw))...)
			if err := os.WriteFile(path, raw, 0600); err != nil {
				t.Fatal(err)
			}
			d.Executor = executorFunc(func(context.Context, docker.Command) ([]byte, error) {
				t.Fatal("invalid plan reached Docker")
				return nil, nil
			})
			if _, err := d.ReadRecoveryPlan(r); err == nil {
				t.Fatal("invalid recovery plan accepted")
			}
			retained, err := d.ReadReceipt()
			if err != nil || retained.ClientID != r.ClientID || retained.SandboxesRetired {
				t.Fatal("rejection lost receipt authority", err)
			}
		})
	}
}

func recoveryPlanFixture(t *testing.T) (*native.Client, native.Receipt) {
	t.Helper()
	directory := t.TempDir()
	gateway := planmodel.OpenShellOptions{Gateway: "test", Endpoint: "https://gateway.example:18820", GatewayID: "gateway-id", Audience: "audience", Middleware: "middleware", ConfigDirectory: directory, PublicKeyFile: filepath.Join(directory, "public.pem"), TLSDirectory: directory}
	r := native.Receipt{Version: 1, Generation: "generation", ClientID: strings.Repeat("b", 64), Gateway: gateway, Sandboxes: map[string]native.Sandbox{}}
	d := &native.Client{Scope: native.Scope{OutputDirectory: directory}}
	path := filepath.Join(directory, materializer.OpenShellGenerations, r.Generation)
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(d.ReceiptPath()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := artifactfs.AtomicJSON(d.ReceiptPath(), r, 0600); err != nil {
		t.Fatal(err)
	}
	plan := planmodel.OpenShellPlan{Options: gateway, ClientImage: "sha256:" + strings.Repeat("a", 64)}
	if err := artifactfs.AtomicJSON(filepath.Join(path, "plan.json"), plan, 0600); err != nil {
		t.Fatal(err)
	}
	return d, r
}

func TestOpenShellImageEnvironment(t *testing.T) {
	for _, test := range []struct {
		name, raw string
		failure   error
		want      map[string]string
	}{
		{name: "defaults", raw: `["IMAGE_PORT=8080","EMPTY=","SECRET=literal$$image=value"]`, want: map[string]string{"IMAGE_PORT": "8080", "EMPTY": "", "SECRET": "literal$$image=value"}},
		{name: "none", raw: `null`, want: map[string]string{}},
		{name: "runtime defaults", raw: `["HOME=/image","USER=root","SHELL=/image/shell","TERM=image","OPENSHELL_SANDBOX_TOKEN=secret","PATH=/image/bin"]`, want: map[string]string{"PATH": "/image/bin"}},
		{name: "invalid json", raw: `{`},
		{name: "invalid entry", raw: `["secret-without-key"]`},
		{name: "empty key", raw: `["=secret"]`},
		{name: "inspect failure", failure: errors.New("image unavailable")},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := &native.Client{}
			d.Executor = executorFunc(func(_ context.Context, command docker.Command) ([]byte, error) {
				if strings.Join(command.Args, " ") != "image inspect --format {{json .Config.Env}} sha256:pinned" {
					t.Fatal("unexpected image environment command")
				}
				return []byte(test.raw), test.failure
			})
			got, err := d.ImageEnvironment(context.Background(), "sha256:pinned")
			if test.want == nil {
				if err == nil || strings.Contains(err.Error(), "secret") {
					t.Fatal("invalid metadata must fail without exposing values")
				}
			} else if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("image defaults changed: %v", err)
			}
		})
	}
}

func TestOpenShellApplicationEnvironmentAliasesPreserveValuesWithoutCLIOverrides(t *testing.T) {
	values := map[string]string{"PATH": "/app/bin", "HOME": "/home/app", "XDG_CONFIG_HOME": "/app/config", "OPENSHELL_GATEWAY_INSECURE": "true", "SSL_CERT_FILE": "/app/ca.crt", "IOC_OPENSHELL_APP_ENV_0": "app-prefix-collision", "API_KEY": "private=value"}
	path, bindings, err := native.ApplicationEnvironment(t.TempDir(), values)
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	aliases := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok || !strings.HasPrefix(key, "IOC_OPENSHELL_APP_ENV_") {
			t.Fatal("unsafe CLI environment key")
		}
		aliases[key] = value
	}
	if len(aliases) != len(values) || len(bindings) != len(values) {
		t.Fatal("lost application environment")
	}
	for _, binding := range bindings {
		key, alias, ok := strings.Cut(binding, "=")
		if !ok || aliases[alias] != values[key] {
			t.Fatal("sandbox environment alias lost original value")
		}
	}
	for _, key := range []string{"PATH", "HOME", "XDG_CONFIG_HOME", "OPENSHELL_GATEWAY_INSECURE", "SSL_CERT_FILE"} {
		if _, exists := aliases[key]; exists {
			t.Fatal("application overrides CLI environment")
		}
	}
	if _, _, err := native.ApplicationEnvironment(t.TempDir(), map[string]string{"BAD=KEY": "value"}); err == nil {
		t.Fatal("invalid application environment key accepted")
	}
}

func openShellPolicyRetryFixture(t *testing.T, run func(context.Context) error) (*native.Client, native.Receipt) {
	t.Helper()
	r := native.Receipt{ClientID: strings.Repeat("b", 64), Gateway: planmodel.OpenShellOptions{Gateway: "test", Endpoint: "https://gateway.example:18820"}}
	d := &native.Client{}
	d.Executor = executorFunc(func(ctx context.Context, command docker.Command) ([]byte, error) {
		t.Helper()
		want := []string{"exec", r.ClientID, "openshell", "--gateway", "test", "--gateway-endpoint", r.Gateway.Endpoint, "--workspace", "default", "--color", "never", "policy", "set", "owned-sandbox", "--policy", "/state/immutable-policy.json"}
		if !slices.Equal(command.Args, want) {
			t.Fatalf("retry changed the scoped policy command: %v", command.Args)
		}
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 10*time.Second {
			t.Fatal("CLI attempt has no bounded ten-second deadline")
		}
		return nil, run(ctx)
	})
	return d, r
}

func TestOpenShellPolicyInstallRetriesTransientFailure(t *testing.T) {
	calls := 0
	var first time.Time
	d, r := openShellPolicyRetryFixture(t, func(ctx context.Context) error {
		calls++
		if calls == 1 {
			first = time.Now()
			return errors.New("middleware channel unavailable")
		}
		if time.Since(first) < 500*time.Millisecond {
			t.Fatal("policy retry did not pause")
		}
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := d.InstallPolicy(ctx, r, "owned-sandbox", "/state/immutable-policy.json"); err != nil || calls != 2 {
		t.Fatalf("transient policy install did not recover: calls=%d err=%v", calls, err)
	}
}

func TestOpenShellPolicyInstallHonorsCancellation(t *testing.T) {
	for _, alreadyCanceled := range []bool{false, true} {
		t.Run(map[bool]string{false: "during-attempt", true: "before-attempt"}[alreadyCanceled], func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			d, r := openShellPolicyRetryFixture(t, func(context.Context) error {
				calls++
				cancel()
				return errors.New("middleware channel unavailable")
			})
			if alreadyCanceled {
				cancel()
			}
			if err := d.InstallPolicy(ctx, r, "owned-sandbox", "/state/immutable-policy.json"); !errors.Is(err, context.Canceled) {
				t.Fatalf("cancellation was not propagated: %v", err)
			}
			wantCalls := 1
			if alreadyCanceled {
				wantCalls = 0
			}
			if calls != wantCalls {
				t.Fatalf("policy retried after cancellation: calls=%d", calls)
			}
		})
	}
}

func TestOpenShellPolicyInstallPersistentFailureExpires(t *testing.T) {
	calls := 0
	d, r := openShellPolicyRetryFixture(t, func(context.Context) error {
		calls++
		return errors.New("middleware remains unavailable")
	})
	ctx, cancel := context.WithTimeout(context.Background(), 900*time.Millisecond)
	defer cancel()
	if err := d.InstallPolicy(ctx, r, "owned-sandbox", "/state/immutable-policy.json"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("persistent policy failure did not expire: %v", err)
	}
	if calls < 1 || calls > 2 {
		t.Fatalf("unexpected retry count before the bounded deadline: %d", calls)
	}
}

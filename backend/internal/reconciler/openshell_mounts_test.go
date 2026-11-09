// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenShellMiddlewareDesktopMountsKeepExactReadOnlyBindings(t *testing.T) {
	for _, test := range []string{"desktop", "linux", "writable", "wrong-source", "unknown-daemon"} {
		t.Run(test, func(t *testing.T) {
			_, _, opts, policy := openShellFixture(t)
			d := &DockerRuntime{Setup: DockerSetup{Adapter: "openshell", Project: "sample", ProjectDirectory: "/app", Files: []string{"/app/compose.yaml"}, OutputDirectory: opts.OutputDirectory, GatewayService: "middleware"}}
			plan := HTTPPlan{Generation: "generation", OpenShell: &OpenShellPlan{Options: policy, MiddlewareImage: "sha256:" + strings.Repeat("a", 64)}}
			mounts := []map[string]any{}
			for target, source := range map[string]string{
				"/run/openshell":                          filepath.Join(opts.OutputDirectory, "openshell", plan.Generation),
				"/etc/ioc/control":                        filepath.Join(opts.OutputDirectory, "control"),
				"/run/openshell-trust/gateway-public.pem": policy.PublicKeyFile,
				"/run/openshell-tls":                      policy.TLSDirectory,
			} {
				mounts = append(mounts, map[string]any{"type": "bind", "source": "/host_mnt" + source, "target": target, "rw": false})
			}
			if test == "writable" {
				mounts[0]["rw"] = true
			}
			if test == "wrong-source" {
				mounts[0]["source"] = "/host_mnt/unrelated"
			}
			healthChecked := false
			d.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
				switch command.Args[0] {
				case "compose":
					return []byte(strings.Repeat("b", 64)), nil
				case "container":
					return json.Marshal(map[string]any{"project": "sample", "service": "middleware", "directory": "/app", "image": plan.OpenShell.MiddlewareImage, "running": true, "mounts": mounts})
				case "info":
					if test == "unknown-daemon" {
						return nil, errors.New("engine unavailable")
					}
					if test == "linux" {
						return []byte("Linux"), nil
					}
					return []byte("Docker Desktop"), nil
				case "exec":
					healthChecked = true
					return nil, nil
				}
				return nil, errors.New("unexpected command")
			}
			err := d.verifyOpenShellMiddleware(context.Background(), plan)
			if test == "desktop" {
				if err != nil || !healthChecked {
					t.Fatal("qualified Desktop bind paths were rejected", err)
				}
			} else if err == nil || healthChecked {
				t.Fatal("invalid or unverifiable bind paths were accepted", err)
			}
		})
	}
}

func TestOpenShellPhysicalProofCanonicalizesMountOrderNotInstanceChanges(t *testing.T) {
	_, model, opts, policy := openShellFixture(t)
	uuid := "11111111-2222-4333-8444-555555555555"
	id := strings.Repeat("d", 64)
	image := model.Services["worker"].ImageID
	d := &DockerRuntime{Setup: DockerSetup{OutputDirectory: opts.OutputDirectory, OpenShell: &policy}}
	observations := 0
	source := "/native/boundary/one"
	d.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
		if command.Args[0] == "info" {
			return []byte("Linux"), nil
		}
		if command.Args[1] == "ls" {
			return []byte(id), nil
		}
		mounts := []map[string]any{
			{"type": "bind", "source": source, "target": "/.openshell/channel", "rw": false},
			{"type": "bind", "source": "/native/boundary/control", "target": "/.openshell/channel/control", "rw": false},
		}
		observations++
		if observations%2 == 0 {
			mounts[0], mounts[1] = mounts[1], mounts[0]
		}
		return json.Marshal(map[string]any{"id": id, "image": image, "running": true, "network": "none", "pid": "", "privileged": false, "sandbox": uuid, "started": "2026-11-04T00:00:00Z", "restarts": 0, "mounts": mounts})
	}
	first, err := d.verifyOpenShellContainer(context.Background(), uuid, image)
	if err != nil {
		t.Fatal(err)
	}
	second, err := d.verifyOpenShellContainer(context.Background(), uuid, image)
	if err != nil || first != second {
		t.Fatal("mount order alone invalidated a qualified instance", err)
	}
	source = "/native/replaced-boundary/one"
	replaced, err := d.verifyOpenShellContainer(context.Background(), uuid, image)
	if err != nil || replaced == first {
		t.Fatal("real mount-source replacement retained the prior proof", err)
	}
}

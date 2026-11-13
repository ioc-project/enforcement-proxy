// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package native

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"

	openshellmiddleware "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/protocolcontext"
)

const OwnerLabel = "ioc.cisco.com/openshell-installation"

const GenerationLabel = "ioc.cisco.com/generation"

const WorkloadLabel = "ioc.cisco.com/service"

const AdapterAnnotation = "ioc.cisco.com/openshell-binding"

const OutputLimit = 8 << 20

var UUID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

var Environment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Only the trusted administrative client receives CLI credentials. No native
// gateway/sandbox UUID is ever inferred from a CFN name or application header.
type CommandTransport interface {
	OpenShellCommand(context.Context, corev1.Pod, []byte, []string) ([]byte, error)
}

type request struct {
	Args        []string          `json:"args"`
	Files       map[string][]byte `json:"files"`
	Environment map[string]string `json:"environment"`
	Timeout     int               `json:"timeout"`
}

const Script = `import base64,json,os,subprocess,sys,tempfile
r=json.load(sys.stdin)
with tempfile.TemporaryDirectory(prefix='ioc-native-') as d:
 for name,data in r['files'].items():
  if name!=os.path.basename(name) or name in ('.','..'): raise SystemExit(2)
  raw=base64.b64decode(data,validate=True)
  fd=os.open(os.path.join(d,name),os.O_WRONLY|os.O_CREAT|os.O_EXCL,0o600)
  with os.fdopen(fd,'wb') as f: f.write(raw)
 args=[os.path.join(d,a[11:]) if a.startswith('ioc-file://') else a for a in r['args']]
 env=dict(os.environ);env.update(r['environment'])
 env['XDG_CONFIG_HOME']='/tmp/openshell-cli';env['HOME']='/tmp'
 p=subprocess.run(['/usr/local/bin/openshell',*args],env=env,stdin=subprocess.DEVNULL,stdout=subprocess.PIPE,stderr=subprocess.DEVNULL,timeout=r['timeout'])
 if len(p.stdout)>8388608: raise SystemExit(2)
 sys.stdout.buffer.write(p.stdout)
 raise SystemExit(p.returncode)
`

type Client struct{ Transport CommandTransport }

func (r *Client) Command(ctx context.Context, pod corev1.Pod, binding string, timeout time.Duration, files map[string][]byte, environment map[string]string, args ...string) ([]byte, error) {
	transport := r.Transport
	if transport == nil {
		return nil, errors.New("OpenShell native administrative transport unavailable")
	}
	if timeout <= 0 || timeout > 240*time.Second {
		return nil, errors.New("invalid native operation deadline")
	}
	if files == nil {
		files = map[string][]byte{}
	}
	if environment == nil {
		environment = map[string]string{}
	}
	for name, data := range files {
		if name == "" || strings.ContainsAny(name, "/\\") || name == "." || name == ".." || len(data) > 1<<20 {
			return nil, errors.New("invalid native input file")
		}
	}
	for key, value := range environment {
		if !Environment.MatchString(key) || len(value) > 8192 || strings.ContainsAny(value, "\x00\r\n") {
			return nil, errors.New("unsupported native application environment")
		}
	}
	nativeArgs := []string{"--gateway", "kubernetes", "--gateway-endpoint", "https://" + binding + "-gateway." + pod.Namespace + ".svc:8080", "--workspace", "default", "--color", "never"}
	nativeArgs = append(nativeArgs, args...)
	raw, err := json.Marshal(request{Args: nativeArgs, Files: files, Environment: environment, Timeout: int(timeout / time.Second)})
	if err != nil || len(raw) > OutputLimit {
		return nil, errors.New("native command exceeds limit")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout+time.Second)
	defer cancel()
	return transport.OpenShellCommand(ctx, pod, raw, []string{"python3", Script})
}

func Decode(raw []byte, value any) error {
	if len(raw) > OutputLimit {
		return errors.New("oversized OpenShell response")
	}
	if _, err := protocolcontext.Object(raw); err != nil {
		return errors.New("invalid structured OpenShell response")
	}
	if json.Unmarshal(raw, value) != nil {
		return errors.New("invalid structured OpenShell response")
	}
	return nil
}

func ValidateKubernetesGateway(raw []byte) error {
	var info struct {
		Status, Version string
		Drivers         []struct {
			Name         string
			Capabilities struct {
				Name    string `json:"driver_name"`
				Version string `json:"driver_version"`
			}
		} `json:"compute_drivers"`
	}
	if Decode(raw, &info) != nil || info.Status != "healthy" || info.Version != openshellmiddleware.Version || len(info.Drivers) != 1 || info.Drivers[0].Name != "kubernetes" || info.Drivers[0].Capabilities.Name != "kubernetes" || info.Drivers[0].Capabilities.Version != openshellmiddleware.Version {
		return errors.New("pinned OpenShell Kubernetes driver is unavailable")
	}
	return nil
}

func (r *Client) Get(ctx context.Context, pod corev1.Pod, binding, name string) (Sandbox, error) {
	var status Sandbox
	raw, err := r.Command(ctx, pod, binding, 5*time.Second, nil, nil, "sandbox", "get", name, "--output", "json")
	if err == nil {
		err = Decode(raw, &status)
	}
	return status, err
}

func (r *Client) Inventory(ctx context.Context, pod corev1.Pod, binding, owner string) ([]Sandbox, error) {
	all := []Sandbox{}
	token := ""
	seen := map[string]bool{}
	for page := 0; page < 256; page++ {
		raw, err := r.Command(ctx, pod, binding, 5*time.Second, nil, nil, "sandbox", "list", "--output", "json", "--selector", OwnerLabel+"="+owner, "--page-size", "100", "--page-token", token)
		if err != nil {
			return nil, err
		}
		var response struct {
			Sandboxes []Sandbox `json:"sandboxes"`
			Next      string    `json:"next_page_token"`
		}
		if Decode(raw, &response) != nil || response.Sandboxes == nil {
			return nil, errors.New("incomplete native sandbox inventory")
		}
		for _, s := range response.Sandboxes {
			if !UUID.MatchString(s.ID) || s.Name == "" || s.Workspace != "default" || s.Labels[OwnerLabel] != owner || seen[s.ID] {
				return nil, errors.New("ambiguous native sandbox inventory")
			}
			seen[s.ID] = true
			all = append(all, s)
		}
		if response.Next == "" {
			return all, nil
		}
		if token == response.Next {
			return nil, errors.New("native inventory pagination failed")
		}
		token = response.Next
	}
	return nil, errors.New("native inventory exceeds limit")
}

package reconciler

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/openshellmiddleware"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

const openShellOwnerLabel = "ioc.cisco.com/openshell-installation"
const openShellGenerationLabel = "ioc.cisco.com/generation"
const openShellServiceLabel = "ioc.cisco.com/service"

var openShellUUID = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
var openShellEnvKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

type openShellSandbox struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Service string `json:"service"`
}
type openShellReceipt struct {
	Version          int                         `json:"version"`
	Generation       string                      `json:"generation"`
	ClientID         string                      `json:"client_id"`
	ClientIP         string                      `json:"client_ip"`
	Gateway          OpenShellOptions            `json:"gateway"`
	Sandboxes        map[string]openShellSandbox `json:"sandboxes"`
	Tunnels          map[string]OpenShellTunnel  `json:"tunnels"`
	Files            map[string]string           `json:"files"`
	SandboxesRetired bool                        `json:"sandboxes_retired,omitempty"`
}
type openShellStatus struct {
	ID                    string            `json:"id"`
	Name                  string            `json:"name"`
	Workspace             string            `json:"workspace"`
	Phase                 string            `json:"phase"`
	Labels                map[string]string `json:"labels"`
	MainProcessInstanceID string            `json:"main_process_instance_id"`
	MainProcessStartedAt  int64             `json:"main_process_started_at_ms"`
	RestartCount          uint64            `json:"restart_count"`
	RestartPolicy         string            `json:"restart_policy"`
	PolicySource          string            `json:"policy_source"`
	Policy                json.RawMessage   `json:"policy"`
	Revision              uint64            `json:"revision"`
	Admission             struct {
		State         string `json:"state"`
		PolicyVersion uint64 `json:"policy_version"`
	} `json:"configuration_admission"`
}

func openShellClientUser() string { return strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()) }
func (d *DockerRuntime) openShellOwner() string {
	return shortHash(d.Setup.Installation + "|" + d.Setup.Project + "|" + d.Setup.OutputDirectory)
}
func (d *DockerRuntime) openShellReceiptPath() string {
	return filepath.Join(d.Setup.OutputDirectory, "openshell", "receipt.json")
}

func openShellTrust(o OpenShellOptions) (OpenShellOptions, error) {
	paths := []string{o.PublicKeyFile, filepath.Join(o.TLSDirectory, "tls.crt"), filepath.Join(o.TLSDirectory, "tls.key"), filepath.Join(o.TLSDirectory, "ca.crt"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "tls.crt"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "tls.key"), filepath.Join(o.ConfigDirectory, "openshell", "gateways", o.Gateway, "mtls", "ca.crt")}
	digests := map[string]string{}
	for _, path := range paths {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
			return o, errors.New("OpenShell installation trust unavailable or unsafe")
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return o, errors.New("OpenShell installation trust unavailable")
		}
		digests[path] = materialDigest(raw)
		if filepath.Base(path) == "tls.crt" {
			block, _ := pem.Decode(raw)
			if block == nil {
				return o, errors.New("OpenShell installation certificate invalid")
			}
			cert, err := x509.ParseCertificate(block.Bytes)
			if err != nil || time.Now().Before(cert.NotBefore) || !time.Now().Before(cert.NotAfter) {
				return o, errors.New("OpenShell installation certificate not valid")
			}
			if o.ExpiresAt.IsZero() || cert.NotAfter.Before(o.ExpiresAt) {
				o.ExpiresAt = cert.NotAfter
			}
		}
	}
	raw, _ := json.Marshal(digests)
	o.TrustDigest = materialDigest(raw)
	return o, nil
}

func (d *DockerRuntime) ResolveOpenShellMetadata(ctx context.Context, ids IdentityConfig, model ComposeModel) (ComposeModel, error) {
	// Reuse immutable image and effective entrypoint/command resolution. Only the
	// packaged CLI is an additional component; no unowned application is started.
	copyModel := model
	copyModel.Services = map[string]ComposeService{}
	for name, service := range model.Services {
		copyModel.Services[name] = service
	}
	gateway := copyModel.Services[d.Setup.GatewayService]
	deps := gateway.DependsOn
	gateway.DependsOn = map[string]ComposeDependency{openShellClient: {Condition: "service_started"}}
	copyModel.Services[d.Setup.GatewayService] = gateway
	resolved, err := d.ResolveReplicaMetadata(ctx, ids, copyModel)
	if err != nil {
		return model, err
	}
	gateway = resolved.Services[d.Setup.GatewayService]
	gateway.DependsOn = deps
	resolved.Services[d.Setup.GatewayService] = gateway
	for _, id := range ids.Workloads {
		name := strings.SplitN(id.Reference, "/service:", 2)[1]
		s := resolved.Services[name]
		if s.Healthcheck == nil || len(s.Healthcheck.Test) == 0 {
			raw, err := d.execute(ctx, "read OpenShell image readiness", dockerReadTimeout, "image", "inspect", "--format", `{{json .Config.Healthcheck.Test}}`, s.ImageID)
			if err != nil {
				return model, err
			}
			var probe []string
			if json.Unmarshal(raw, &probe) != nil {
				return model, errors.New("invalid OpenShell image readiness metadata")
			}
			s.Healthcheck = &ComposeHealthcheck{Test: probe}
		}
		resolved.Services[name] = s
	}
	return resolved, nil
}

func (d *DockerRuntime) openShellCommand(ctx context.Context, r openShellReceipt, timeout time.Duration, extraEnvFile string, detach bool, args ...string) ([]byte, error) {
	if !dockerContainerID.MatchString(r.ClientID) {
		return nil, errors.New("OpenShell client receipt missing")
	}
	command := []string{"exec"}
	if detach {
		command = append(command, "--detach")
	}
	if extraEnvFile != "" {
		command = append(command, "--env-file", extraEnvFile)
	}
	command = append(command, r.ClientID, "openshell", "--gateway", r.Gateway.Gateway, "--gateway-endpoint", r.Gateway.Endpoint, "--workspace", "default", "--color", "never")
	command = append(command, args...)
	return d.executePlatform(ctx, "OpenShell CLI", timeout, command...)
}
func decodeOpenShell(raw []byte, value any) error {
	if len(raw) > maxDockerOutput || uniqueJSONKeys(raw) != nil || json.Unmarshal(raw, value) != nil {
		return errors.New("invalid structured OpenShell CLI response")
	}
	return nil
}
func (d *DockerRuntime) openShellGet(ctx context.Context, r openShellReceipt, name string) (openShellStatus, error) {
	raw, err := d.openShellCommand(ctx, r, dockerReadTimeout, "", false, "sandbox", "get", name, "--output", "json")
	var status openShellStatus
	if err == nil {
		err = decodeOpenShell(raw, &status)
	}
	return status, err
}

func (d *DockerRuntime) openShellInventory(ctx context.Context, r openShellReceipt) ([]openShellStatus, error) {
	var all []openShellStatus
	token := ""
	seen := map[string]bool{}
	for page := 0; page < 256; page++ {
		raw, err := d.openShellCommand(ctx, r, dockerReadTimeout, "", false, "sandbox", "list", "--output", "json", "--selector", openShellOwnerLabel+"="+d.openShellOwner(), "--page-size", "100", "--page-token", token)
		if err != nil {
			return nil, err
		}
		var response struct {
			Sandboxes []openShellStatus `json:"sandboxes"`
			Next      string            `json:"next_page_token"`
		}
		if err := decodeOpenShell(raw, &response); err != nil || response.Sandboxes == nil {
			return nil, errors.New("incomplete OpenShell sandbox inventory")
		}
		for _, status := range response.Sandboxes {
			if !openShellUUID.MatchString(status.ID) || !materialComponent(status.Name) || status.Workspace != "default" || status.Labels[openShellOwnerLabel] != d.openShellOwner() || seen[status.ID] {
				return nil, errors.New("OpenShell inventory ownership mismatch")
			}
			seen[status.ID] = true
			all = append(all, status)
		}
		if response.Next == "" {
			return all, nil
		}
		if response.Next == token {
			return nil, errors.New("OpenShell inventory pagination did not advance")
		}
		token = response.Next
	}
	return nil, errors.New("OpenShell inventory exceeds limit")
}

func (d *DockerRuntime) readOpenShellReceipt() (openShellReceipt, error) {
	var r openShellReceipt
	raw, err := os.ReadFile(d.openShellReceiptPath())
	if err != nil {
		return r, err
	}
	if strictJSON(raw, &r) != nil || r.Version != 1 || !materialComponent(r.Generation) || !dockerContainerID.MatchString(r.ClientID) || r.Gateway.Validate() != nil || r.Sandboxes == nil {
		return r, errors.New("invalid durable OpenShell receipt; recovery required")
	}
	return r, nil
}

// The administrative client is exact Compose-owned state, never selected by a
// caller header or a CFN name. Its process and private tmpfs are reprovisioned on
// every physical generation. A missing client leaves retirement pending.
func (d *DockerRuntime) inspectOpenShellClient(ctx context.Context, expected string) (string, string, error) {
	format := `{"id":{{json .Id}},"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"running":{{json .State.Running}},"ip":{{json (index .NetworkSettings.Networks "bridge").IPAddress}}}`
	raw, err := d.executePlatform(ctx, "inspect OpenShell client", dockerReadTimeout, "container", "inspect", "--format", format, expected)
	var value struct {
		ID, Project, Service, Directory, IP string
		Running                             bool
	}
	if err != nil {
		return "", "", err
	}
	if decodeOpenShell(raw, &value) != nil || !dockerContainerID.MatchString(value.ID) || value.Project != d.Setup.Project || value.Service != openShellClient || value.Directory != d.Setup.ProjectDirectory || !value.Running {
		return "", "", errors.New("OpenShell client ownership/readiness mismatch")
	}
	ip, err := netip.ParseAddr(value.IP)
	if err != nil || !ip.Is4() || ip.IsUnspecified() || ip.IsLoopback() {
		return "", "", errors.New("OpenShell client lacks an isolated Docker bridge endpoint")
	}
	return value.ID, value.IP, nil
}

func (d *DockerRuntime) RetireOpenShell(ctx context.Context) error {
	r, err := d.readOpenShellReceipt()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if r.SandboxesRetired {
		return nil
	}
	if _, _, err := d.inspectOpenShellClient(ctx, r.ClientID); err != nil {
		return err
	}
	items, err := d.openShellInventory(ctx, r)
	if err != nil {
		return err
	}
	for _, status := range items {
		// Recheck immutable UUID immediately before deleting by its verified name.
		current, err := d.openShellGet(ctx, r, status.Name)
		if err != nil || current.ID != status.ID || current.Labels[openShellOwnerLabel] != d.openShellOwner() {
			return errors.New("OpenShell retirement identity changed")
		}
		if _, err := d.openShellCommand(ctx, r, 30*time.Second, "", false, "sandbox", "delete", status.Name); err != nil {
			return err
		}
	}
	remaining, err := d.openShellInventory(ctx, r)
	if err != nil {
		return err
	}
	if len(remaining) > 0 {
		return errors.New("OpenShell sandbox retirement still pending")
	}
	// Persist native retirement before stopping its administrative client. A
	// retry after a partial container stop no longer needs that client running.
	r.SandboxesRetired = true
	return atomicControlFile(d.openShellReceiptPath(), r, 0600)
}

func (d *DockerRuntime) clearRetiredOpenShellReceipt() error {
	r, err := d.readOpenShellReceipt()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && !r.SandboxesRetired {
		return errors.New("OpenShell retirement has no confirmed empty native inventory")
	}
	root, err := os.OpenRoot(filepath.Dir(d.openShellReceiptPath()))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(filepath.Base(d.openShellReceiptPath())); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return materialSyncDirectory(root, ".")
}

func (d *DockerRuntime) removeOpenShellOriginals(ctx context.Context, services []string) error {
	if err := d.stopCompose(ctx, services); err != nil {
		return err
	}
	for _, service := range services {
		raw, err := d.executePlatform(ctx, "list original OpenShell application", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+service, "--format", "{{.ID}}")
		if err != nil {
			return err
		}
		for _, id := range strings.Fields(string(raw)) {
			if !dockerContainerID.MatchString(id) {
				return errors.New("invalid original application container")
			}
			metadata, err := d.executePlatform(ctx, "recheck original OpenShell ownership", dockerReadTimeout, "container", "inspect", "--format", `{"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"oneoff":{{json (index .Config.Labels "com.docker.compose.oneoff")}},"running":{{json .State.Running}}}`, id)
			if err != nil {
				return err
			}
			var owner struct {
				Project, Service, Directory, Oneoff string
				Running                             bool
			}
			if decodeOpenShell(metadata, &owner) != nil || owner.Project != d.Setup.Project || owner.Service != service || owner.Directory != d.Setup.ProjectDirectory || !strings.EqualFold(owner.Oneoff, "false") || owner.Running {
				return errors.New("original application ownership changed before removal")
			}
			// stopCompose checked provenance for every selected original. Do not
			// remove volumes or application data when retiring the unconfined copy.
			if _, err := d.executePlatform(ctx, "remove original OpenShell application", 10*time.Second, "container", "rm", id); err != nil {
				return err
			}
		}
	}
	return nil
}

func (d *DockerRuntime) ApplyOpenShell(ctx context.Context, plan HTTPPlan, override string, retired []string) error {
	if d.Setup.Adapter != "openshell" || plan.OpenShell == nil || override != d.overridePath(plan) {
		return errors.New("invalid scoped OpenShell generation")
	}
	if err := d.RetireOpenShell(ctx); err != nil {
		return err
	}
	services := append(slices.Clone(retired), materialSortedNames(plan.Workloads)...)
	slices.Sort(services)
	services = slices.Compact(services)
	if err := d.removeOpenShellOriginals(ctx, services); err != nil {
		return err
	}
	if err := d.stopCompose(ctx, []string{d.Setup.GatewayService}); err != nil {
		return err
	}
	args, err := d.composeArgs(override)
	if err != nil {
		return err
	}
	if _, err := d.execute(ctx, "start packaged OpenShell client", 30*time.Second, append(slices.Clone(args), "up", "-d", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", openShellClient)...); err != nil {
		return err
	}
	ids, err := d.execute(ctx, "locate OpenShell client", dockerReadTimeout, append(slices.Clone(args), "ps", "--all", "--quiet", "--no-trunc", openShellClient)...)
	if err != nil {
		return err
	}
	clientID, clientIP, err := d.inspectOpenShellClient(ctx, strings.TrimSpace(string(ids)))
	if err != nil {
		return err
	}
	r := openShellReceipt{Version: 1, Generation: plan.Generation, ClientID: clientID, ClientIP: clientIP, Gateway: plan.OpenShell.Options, Sandboxes: map[string]openShellSandbox{}, Tunnels: plan.OpenShell.Tunnels, Files: map[string]string{}}
	base := filepath.Join(d.Setup.OutputDirectory, "openshell")
	if err := os.MkdirAll(base, 0700); err != nil {
		return err
	}
	// Persist the client and generation before creation. A crash after gateway
	// commit but before its response is recovered through label-scoped inventory.
	if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
		return err
	}
	if _, err := d.executePlatform(ctx, "wait for OpenShell client initialization", 10*time.Second, "exec", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--client-healthcheck"); err != nil {
		return err
	}
	version, err := d.executePlatform(ctx, "verify pinned OpenShell CLI", dockerReadTimeout, "exec", clientID, "openshell", "--version")
	if err != nil || strings.TrimSpace(string(version)) != "openshell 0.1.6" {
		return errors.New("pinned OpenShell CLI v0.1.6 required")
	}
	model, _, err := d.Model(ctx)
	if err != nil {
		return err
	}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		w := plan.OpenShell.Sandboxes[key]
		environment := map[string]string{}
		for key, value := range model.Services[w.Service].Environment {
			environment[key] = value
		}
		for key, value := range w.Environment {
			environment[key] = strings.ReplaceAll(value, openShellIngressHost, clientIP)
		}
		path, bindings, err := openShellApplicationEnvironment(base, environment)
		if err != nil {
			return err
		}
		command := []string{"sandbox", "create", "--name", w.Name, "--from", w.Image, "--policy", filepath.Join(d.Setup.OutputDirectory, openShellGenerations, plan.Generation, "deny.json"), "--output", "json", "--detach", "--no-auto-providers", "--restart-policy", "never", "--approval-mode", "manual", "--label", openShellOwnerLabel + "=" + d.openShellOwner(), "--label", openShellGenerationLabel + "=" + plan.Generation, "--label", openShellServiceLabel + "=" + w.Service}
		for _, binding := range bindings {
			command = append(command, "--env-from", binding)
		}
		command = append(command, "--", "/bin/sh", "-c", `while [ ! -f "$1" ]; do /bin/sleep 0.1; done; shift; exec "$@"`, "ioc-startup", "/tmp/ioc-release-"+plan.Generation)
		command = append(command, w.Argv...)
		raw, createErr := d.openShellCommand(ctx, r, 210*time.Second, path, false, command...)
		os.Remove(path)
		if createErr != nil {
			return createErr
		}
		var created openShellStatus
		if decodeOpenShell(raw, &created) != nil || !openShellUUID.MatchString(created.ID) || created.Name != w.Name || created.Labels[openShellOwnerLabel] != d.openShellOwner() || created.Labels[openShellGenerationLabel] != plan.Generation || created.Workspace != "default" {
			return errors.New("OpenShell create did not return an authenticated owned sandbox UUID")
		}
		r.Sandboxes[key] = openShellSandbox{ID: created.ID, Name: w.Name, Service: w.Service}
		if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
			return err
		}
	}
	applied := filepath.Join(base, plan.Generation)
	if err := os.Mkdir(applied, 0755); err != nil {
		return err
	}
	config := openshellmiddleware.Config{GatewayID: r.Gateway.GatewayID, Audience: r.Gateway.Audience, PublicKeyFile: "/run/openshell-trust/gateway-public.pem", Activation: &runtimegate.Reference{Path: "/etc/ioc/control/control.json", Epoch: plan.OpenShell.Epoch, Generation: plan.Generation}}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		w := plan.OpenShell.Sandboxes[key]
		routes := slices.Clone(w.Routes)
		for i := range routes {
			if routes[i].Host == openShellIngressHost {
				routes[i].Host = clientIP
			}
		}
		for _, telemetry := range w.Telemetry {
			for _, route := range routes {
				if telemetry.Host == route.Host {
					return errors.New("telemetry collides with business middleware selector")
				}
			}
		}
		config.Sandboxes = append(config.Sandboxes, openshellmiddleware.Sandbox{ID: r.Sandboxes[key].ID, MASID: plan.OpenShell.MASID, AgentID: w.AgentID, Routes: routes})
		policy := openShellPolicy(routes, w.Telemetry, r.Gateway.Middleware)
		if err := atomicControlFile(filepath.Join(applied, key+".json"), policy, 0644); err != nil {
			return err
		}
	}
	if err := config.Validate(); err != nil {
		return err
	}
	if err := atomicControlFile(filepath.Join(applied, "config.json"), config, 0644); err != nil {
		return err
	}
	for _, name := range append([]string{"config"}, materialSortedNames(plan.OpenShell.Sandboxes)...) {
		raw, err := os.ReadFile(filepath.Join(applied, name+".json"))
		if err != nil {
			return err
		}
		r.Files[name+".json"] = materialDigest(raw)
	}
	if err := atomicControlFile(d.openShellReceiptPath(), r, 0600); err != nil {
		return err
	}
	if _, err := d.execute(ctx, "start UUID-bound OpenShell middleware", 60*time.Second, append(slices.Clone(args), "up", "-d", "--wait", "--wait-timeout", "30", "--no-deps", "--no-build", "--pull", "never", "--force-recreate", d.Setup.GatewayService)...); err != nil {
		return err
	}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		sandbox := r.Sandboxes[key]
		if err := d.installOpenShellPolicy(ctx, r, sandbox.Name, filepath.Join(applied, key+".json")); err != nil {
			return err
		}
	}
	if err := d.waitOpenShellPolicies(ctx, plan, r); err != nil {
		return err
	}
	for _, key := range materialSortedNames(r.Sandboxes) {
		if _, err := d.verifyOpenShellContainer(ctx, r.Sandboxes[key].ID, plan.OpenShell.Sandboxes[key].Image); err != nil {
			return err
		}
	}
	if _, err := d.executePlatform(ctx, "start OpenShell service tunnels", 10*time.Second, "exec", "--detach", clientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", d.openShellReceiptPath()); err != nil {
		return err
	}
	groups, err := openShellStartupGroups(plan.OpenShell.Sandboxes)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(90 * time.Second)
	for _, group := range groups {
		for _, key := range group {
			if _, err := d.openShellCommand(ctx, r, 10*time.Second, "", false, "sandbox", "exec", r.Sandboxes[key].Name, "--no-tty", "--no-login-shell", "--timeout", "5", "--", "/bin/sh", "-c", `: > "$1"`, "ioc-release", "/tmp/ioc-release-"+plan.Generation); err != nil {
				return err
			}
		}
		// A dependent process is never released before every dependency replica
		// is healthy. Failure leaves the business lease inactive.
		for {
			if err := d.checkOpenShellProbeGroup(ctx, plan, r, group); err == nil {
				break
			}
			if !time.Now().Before(deadline) {
				return errors.New("OpenShell application readiness did not qualify")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		}
	}
	return nil
}

func (d *DockerRuntime) installOpenShellPolicy(ctx context.Context, r openShellReceipt, name, path string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		// The gateway's middleware channel may still be backing off after restart.
		// Reinstall only the same immutable policy; qualification remains separate.
		if _, err := d.openShellCommand(ctx, r, 10*time.Second, "", false, "policy", "set", name, "--policy", path); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (d *DockerRuntime) waitOpenShellPolicies(ctx context.Context, plan HTTPPlan, r openShellReceipt) error {
	deadline := time.Now().Add(30 * time.Second)
	for {
		ready := true
		for _, key := range materialSortedNames(r.Sandboxes) {
			bound := r.Sandboxes[key]
			status, err := d.openShellGet(ctx, r, bound.Name)
			if err != nil {
				return err
			}
			if status.ID != bound.ID || status.Labels[openShellOwnerLabel] != d.openShellOwner() || status.Labels[openShellGenerationLabel] != plan.Generation {
				return errors.New("OpenShell sandbox changed before startup release")
			}
			policy, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation, key+".json"))
			if err != nil {
				return err
			}
			if status.Admission.State != "accepted" || status.PolicySource != "sandbox" || status.Revision == 0 || status.Admission.PolicyVersion != status.Revision || !openShellPolicyMatches(policy, status.Policy) {
				ready = false
			}
		}
		if ready {
			return nil
		}
		if !time.Now().Before(deadline) {
			return errors.New("OpenShell policy admission not qualified before startup release")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// Only synthetic keys enter the administrative CLI environment. --env-from
// maps them back to the original sandbox keys without altering CLI trust/PATH.
func openShellApplicationEnvironment(directory string, values map[string]string) (string, []string, error) {
	aliases := map[string]string{}
	bindings := make([]string, 0, len(values))
	for i, key := range materialSortedNames(values) {
		if !openShellEnvKey.MatchString(key) {
			return "", nil, errors.New("unsupported OpenShell environment key")
		}
		alias := fmt.Sprintf("IOC_OPENSHELL_APP_ENV_%d", i)
		aliases[alias] = values[key]
		bindings = append(bindings, key+"="+alias)
	}
	path, err := openShellEnvironmentFile(directory, aliases)
	return path, bindings, err
}

func openShellEnvironmentFile(directory string, values map[string]string) (string, error) {
	f, err := os.CreateTemp(directory, ".environment-")
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		f.Close()
		if !success {
			os.Remove(f.Name())
		}
	}()
	for _, key := range materialSortedNames(values) {
		if !openShellEnvKey.MatchString(key) || strings.ContainsAny(values[key], "\x00\r\n") || len(values[key]) > 8192 {
			return "", errors.New("unsupported OpenShell environment")
		}
		if _, err := fmt.Fprintln(f, key+"="+values[key]); err != nil {
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	success = true
	return f.Name(), nil
}

func (d *DockerRuntime) checkOpenShellProbes(ctx context.Context, plan HTTPPlan, r openShellReceipt) error {
	return d.checkOpenShellProbeGroup(ctx, plan, r, materialSortedNames(plan.OpenShell.Sandboxes))
}

func (d *DockerRuntime) checkOpenShellProbeGroup(ctx context.Context, plan HTTPPlan, r openShellReceipt, keys []string) error {
	for _, key := range keys {
		w := plan.OpenShell.Sandboxes[key]
		command := slices.Clone(w.Healthcheck[1:])
		if w.Healthcheck[0] == "CMD-SHELL" {
			command = []string{"/bin/sh", "-c", strings.Join(w.Healthcheck[1:], " ")}
		}
		args := []string{"sandbox", "exec", r.Sandboxes[key].Name, "--no-tty", "--no-login-shell", "--timeout", "2", "--"}
		if _, err := d.openShellCommand(ctx, r, 3*time.Second, "", false, append(args, command...)...); err != nil {
			return errors.New("OpenShell application readiness failed")
		}
	}
	return nil
}

func (d *DockerRuntime) VerifyOpenShell(ctx context.Context, plan HTTPPlan) (string, error) {
	r, err := d.readOpenShellReceipt()
	if err != nil {
		return "", err
	}
	if r.SandboxesRetired || r.Generation != plan.Generation || !reflect.DeepEqual(r.Gateway, plan.OpenShell.Options) || len(r.Sandboxes) != len(plan.OpenShell.Sandboxes) {
		return "", errors.New("OpenShell applied generation mismatch")
	}
	id, ip, err := d.inspectOpenShellClient(ctx, r.ClientID)
	if err != nil || id != r.ClientID || ip != r.ClientIP {
		return "", errors.New("OpenShell service tunnel instance changed")
	}
	for name, digest := range r.Files {
		raw, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", r.Generation, name))
		if err != nil || materialDigest(raw) != digest {
			return "", errMaterialIntegrity
		}
	}
	if len(r.Files) != len(r.Sandboxes)+1 {
		return "", errMaterialIntegrity
	}
	all, err := d.openShellInventory(ctx, r)
	if err != nil {
		return "", err
	}
	if len(all) != len(r.Sandboxes) {
		return "", errors.New("unexpected owned OpenShell sandbox inventory")
	}
	physical := []any{r.ClientID, r.ClientIP}
	for _, key := range materialSortedNames(plan.OpenShell.Sandboxes) {
		want := plan.OpenShell.Sandboxes[key]
		bound, ok := r.Sandboxes[key]
		if !ok || bound.Name != want.Name || bound.Service != want.Service || !openShellUUID.MatchString(bound.ID) {
			return "", errors.New("invalid OpenShell UUID binding")
		}
		status, err := d.openShellGet(ctx, r, bound.Name)
		if err != nil {
			return "", err
		}
		if status.ID != bound.ID || status.Phase != "Ready" || status.Workspace != "default" || status.Labels[openShellOwnerLabel] != d.openShellOwner() || status.Labels[openShellGenerationLabel] != plan.Generation || status.Labels[openShellServiceLabel] != want.Service || status.MainProcessInstanceID == "" || status.MainProcessStartedAt <= 0 || status.RestartPolicy != "never" || status.PolicySource != "sandbox" || status.Admission.State != "accepted" || status.Revision == 0 || status.Admission.PolicyVersion != status.Revision {
			return "", errors.New("OpenShell sandbox identity, readiness or policy admission mismatch")
		}
		policy, err := os.ReadFile(filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation, key+".json"))
		if err != nil {
			return "", err
		}
		if !openShellPolicyMatches(policy, status.Policy) {
			return "", errors.New("OpenShell active policy differs from generated inspected policy")
		}
		container, err := d.verifyOpenShellContainer(ctx, bound.ID, want.Image)
		if err != nil {
			return "", err
		}
		physical = append(physical, []any{bound.ID, container, status.MainProcessInstanceID, status.MainProcessStartedAt, status.RestartCount, status.Revision})
	}
	for _, service := range materialSortedNames(plan.Workloads) {
		raw, err := d.executePlatform(ctx, "check original OpenShell application absent", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=com.docker.compose.project="+d.Setup.Project, "--filter", "label=com.docker.compose.service="+service, "--format", "{{.ID}}")
		if err != nil {
			return "", err
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			return "", errors.New("unconfined owned original application remains")
		}
	}
	if err := d.checkOpenShellProbes(ctx, plan, r); err != nil {
		return "", err
	}
	if _, err := d.executePlatform(ctx, "qualify OpenShell tunnels", dockerReadTimeout, "exec", r.ClientID, "python3", "/usr/local/libexec/ioc-openshell-tunnels.py", "--healthcheck", d.openShellReceiptPath()); err != nil {
		return "", err
	}
	if err := d.verifyOpenShellMiddleware(ctx, plan); err != nil {
		return "", err
	}
	raw, _ := json.Marshal(physical)
	return materialDigest(raw), nil
}

func (d *DockerRuntime) verifyOpenShellContainer(ctx context.Context, uuid, image string) (string, error) {
	raw, err := d.executePlatform(ctx, "locate OpenShell physical sandbox", dockerReadTimeout, "container", "ls", "--all", "--no-trunc", "--filter", "label=openshell.ai/sandbox-id="+uuid, "--filter", "label=openshell.ai/isolation-role=sandbox", "--format", "{{.ID}}")
	if err != nil {
		return "", err
	}
	ids := strings.Fields(string(raw))
	if len(ids) != 1 || !dockerContainerID.MatchString(ids[0]) {
		return "", errors.New("OpenShell sandbox is not bound to this Docker engine")
	}
	format := `{"id":{{json .Id}},"image":{{json .Image}},"running":{{json .State.Running}},"network":{{json .HostConfig.NetworkMode}},"privileged":{{json .HostConfig.Privileged}},"pid":{{json .HostConfig.PidMode}},"sandbox":{{json (index .Config.Labels "openshell.ai/sandbox-id")}},"started":{{json .State.StartedAt}},"restarts":{{json .RestartCount}},"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}]}`
	raw, err = d.executePlatform(ctx, "qualify OpenShell physical sandbox", dockerReadTimeout, "container", "inspect", "--format", format, ids[0])
	if err != nil {
		return "", err
	}
	var observed struct {
		ID, Image, Network, PID, Sandbox, Started string
		Running, Privileged                       bool
		Restarts                                  uint64
		Mounts                                    []runtimeMount
	}
	if decodeOpenShell(raw, &observed) != nil || observed.ID != ids[0] || observed.Image != image || !observed.Running || observed.Privileged || observed.Network != "none" || observed.PID != "" || observed.Sandbox != uuid || observed.Started == "" || observed.Mounts == nil {
		return "", errors.New("OpenShell Docker isolation/image proof failed")
	}
	if err := d.normalizeOpenShellMounts(ctx, observed.Mounts); err != nil {
		return "", err
	}
	targets := map[string]bool{}
	for _, mount := range observed.Mounts {
		if mount.Source == "" || mount.Target == "" || targets[mount.Target] || mount.RW == nil || strings.HasSuffix(mount.Source, "docker.sock") || strings.HasSuffix(mount.Target, "docker.sock") {
			return "", errors.New("OpenShell sandbox has unsafe administrative mount")
		}
		targets[mount.Target] = true
		for _, protected := range []string{d.Setup.OutputDirectory, d.Setup.OpenShell.ConfigDirectory, d.Setup.OpenShell.TLSDirectory, filepath.Dir(d.Setup.OpenShell.PublicKeyFile)} {
			if runtimePathContains(protected, mount.Source) || runtimePathContains(mount.Source, protected) {
				return "", errors.New("OpenShell sandbox exposes installation trust or control state")
			}
		}
	}
	// Docker builds this array from a map; ordering is not an instance change.
	slices.SortFunc(observed.Mounts, func(a, b runtimeMount) int { return strings.Compare(a.Target, b.Target) })
	canonical, err := json.Marshal(observed)
	if err != nil {
		return "", err
	}
	return materialDigest(canonical), nil
}

func (d *DockerRuntime) verifyOpenShellMiddleware(ctx context.Context, plan HTTPPlan) error {
	args, err := d.composeArgs(d.overridePath(plan))
	if err != nil {
		return err
	}
	raw, err := d.execute(ctx, "locate OpenShell middleware", dockerReadTimeout, append(args, "ps", "--all", "--quiet", "--no-trunc", d.Setup.GatewayService)...)
	if err != nil {
		return err
	}
	id := strings.TrimSpace(string(raw))
	if !dockerContainerID.MatchString(id) {
		return errors.New("OpenShell middleware container absent")
	}
	format := `{"project":{{json (index .Config.Labels "com.docker.compose.project")}},"service":{{json (index .Config.Labels "com.docker.compose.service")}},"directory":{{json (index .Config.Labels "com.docker.compose.project.working_dir")}},"image":{{json .Image}},"running":{{json .State.Running}},"mounts":[{{range $i,$mount := .Mounts}}{{if $i}},{{end}}{"type":{{json $mount.Type}},"source":{{json $mount.Source}},"target":{{json $mount.Destination}},"rw":{{json $mount.RW}}}{{end}}]}`
	raw, err = d.executePlatform(ctx, "qualify OpenShell middleware", dockerReadTimeout, "container", "inspect", "--format", format, id)
	if err != nil {
		return err
	}
	var v struct {
		Project, Service, Directory, Image string
		Running                            bool
		Mounts                             []runtimeMount
	}
	if decodeOpenShell(raw, &v) != nil || v.Project != d.Setup.Project || v.Service != d.Setup.GatewayService || v.Directory != d.Setup.ProjectDirectory || v.Image != plan.OpenShell.MiddlewareImage || !v.Running {
		return errors.New("OpenShell middleware physical ownership mismatch")
	}
	if err := d.normalizeOpenShellMounts(ctx, v.Mounts); err != nil {
		return err
	}
	expected := []VolumeMount{{"bind", filepath.Join(d.Setup.OutputDirectory, "openshell", plan.Generation), "/run/openshell", true}, {"bind", filepath.Join(d.Setup.OutputDirectory, "control"), "/etc/ioc/control", true}, {"bind", plan.OpenShell.Options.PublicKeyFile, "/run/openshell-trust/gateway-public.pem", true}, {"bind", plan.OpenShell.Options.TLSDirectory, "/run/openshell-tls", true}}
	if err := d.verifyMounts(v.Mounts, expected); err != nil {
		return err
	}
	_, err = d.executePlatform(ctx, "probe OpenShell middleware", dockerReadTimeout, "exec", id, "/ioc-openshell-middleware", "--healthcheck")
	return err
}

func (d *DockerRuntime) normalizeOpenShellMounts(ctx context.Context, mounts []runtimeMount) error {
	daemonOS, err := d.executePlatform(ctx, "identify Docker mount namespace", dockerReadTimeout, "info", "--format", "{{.OperatingSystem}}")
	if err != nil {
		return err
	}
	normalizeDesktopMounts(mounts, strings.TrimSpace(string(daemonOS)) == "Docker Desktop")
	return nil
}

// Upstream canonical serialization adds default fields. Compare generated
// values recursively, while forbidding additional network grants/stages/rules.
func openShellPolicyMatches(expected, actual []byte) bool {
	var want, got map[string]any
	if decodeOpenShell(expected, &want) != nil || decodeOpenShell(actual, &got) != nil {
		return false
	}
	var matches func(any, any) bool
	matches = func(a, b any) bool {
		switch x := a.(type) {
		case map[string]any:
			if b == nil && len(x) == 0 {
				return true
			}
			y, ok := b.(map[string]any)
			if !ok {
				return false
			}
			for key, extra := range y {
				if _, exists := x[key]; exists {
					continue
				}
				switch value := extra.(type) {
				case nil:
				case string:
					if value != "" {
						return false
					}
				case bool:
					if value {
						return false
					}
				case float64:
					if value != 0 {
						return false
					}
				case []any:
					if len(value) != 0 {
						return false
					}
				case map[string]any:
					if len(value) != 0 {
						return false
					}
				default:
					return false
				}
			}
			for key, value := range x {
				if !matches(value, y[key]) {
					return false
				}
				if (key == "network_policies" || key == "network_middlewares") && len(value.(map[string]any)) > 0 {
					m, ok := y[key].(map[string]any)
					if !ok || len(m) != len(value.(map[string]any)) {
						return false
					}
				}
			}
			return true
		case []any:
			y, ok := b.([]any)
			if !ok || len(x) != len(y) {
				return false
			}
			for i := range x {
				if !matches(x[i], y[i]) {
					return false
				}
			}
			return true
		default:
			return reflect.DeepEqual(a, b)
		}
	}
	return matches(want, got)
}

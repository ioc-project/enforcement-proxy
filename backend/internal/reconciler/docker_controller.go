// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/declaration"
	native "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/docker/openshell"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/artifactfs"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
	materializer "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/material"
	planmodel "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/plan"
	dockerruntime "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/runtime"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type DockerPlatform interface {
	EngineIdentity(context.Context) (string, error)
	Model(context.Context) (ComposeModel, string, error)
	Apply(context.Context, HTTPPlan, string, []string) error
	Verify(context.Context, HTTPPlan) (string, error)
	Stop(context.Context, []string) error
}
type dockerControlState struct {
	EngineID     string   `json:"engine_id,omitempty"`
	Installation string   `json:"installation"`
	Epoch        string   `json:"epoch"`
	Input        string   `json:"input"`
	Generation   string   `json:"generation"`
	Physical     string   `json:"physical"`
	Phase        string   `json:"phase"`
	Revision     uint64   `json:"revision"`
	Services     []string `json:"services"`
}
type DockerController struct {
	config   DockerSetup
	platform DockerPlatform
	state    dockerControlState
	lock     *os.File
	reapply  bool
}

func OpenDockerController(config DockerSetup, platform DockerPlatform) (*DockerController, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(config.OutputDirectory, 0700); err != nil {
		return nil, err
	}
	info, err := os.Lstat(config.OutputDirectory)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid controller root")
	}
	if err = os.Chmod(config.OutputDirectory, 0700); err != nil {
		return nil, err
	}
	lockPath := filepath.Join(config.OutputDirectory, "controller.lock")
	if info, err := os.Lstat(lockPath); err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid controller lock")
	}
	lock, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, errors.New("another controller owns this installation")
	}
	c := &DockerController{config: config, platform: platform, lock: lock}
	success := false
	defer func() {
		if !success {
			c.Close()
		}
	}()
	raw, err := os.ReadFile(filepath.Join(config.OutputDirectory, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		for _, name := range []string{"generations", materializer.OpenShellGenerations, "openshell", "control"} {
			if _, err := os.Lstat(filepath.Join(config.OutputDirectory, name)); !errors.Is(err, os.ErrNotExist) {
				return nil, errors.New("durable state missing; recover installation before adoption")
			}
		}
		c.state = dockerControlState{Installation: config.Installation, Phase: "Pending", Epoch: newEpoch()}
	} else if err != nil {
		return nil, err
	} else if err = contract.StrictJSON(raw, &c.state); err != nil || c.state.Installation != config.Installation || c.state.Epoch == "" {
		return nil, errors.New("invalid durable installation state")
	}
	control := filepath.Join(config.OutputDirectory, "control")
	if err = os.MkdirAll(control, 0755); err != nil {
		return nil, err
	}
	if info, err := os.Lstat(control); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("invalid control directory")
	}
	if err = os.Chmod(control, 0755); err != nil {
		return nil, err
	}
	// A restarted writer never extends a lease before fresh complete observation.
	// OpenShell also replaces the physical generation on writer restart: a held
	// middleware ALLOW must not survive an unobserved revoke/renew interval.
	if config.Adapter == "openshell" {
		c.reapply = true
	}
	if err = c.publish(true, time.Now()); err != nil {
		return nil, err
	}
	success = true
	return c, nil
}
func newEpoch() string {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(raw[:])
}
func (c *DockerController) Close() {
	if c.lock != nil {
		syscall.Flock(int(c.lock.Fd()), syscall.LOCK_UN)
		c.lock.Close()
		c.lock = nil
	}
}

func (c *DockerController) persist() error {
	return artifactfs.AtomicJSON(filepath.Join(c.config.OutputDirectory, "state.json"), c.state, 0600)
}
func (c *DockerController) publish(revoked bool, expires time.Time) error {
	if c.state.Revision == ^uint64(0) {
		return errors.New("control revision exhausted")
	}
	c.state.Revision++
	if err := c.persist(); err != nil {
		return err
	}
	return artifactfs.AtomicJSON(filepath.Join(c.config.OutputDirectory, "control", "control.json"), runtimegate.State{Epoch: c.state.Epoch, Generation: c.state.Generation, Revision: c.state.Revision, Revoked: revoked, ExpiresAt: expires.UTC()}, 0644)
}
func (c *DockerController) options() EnvoyOptions {
	return EnvoyOptions{Installation: c.config.Installation, Epoch: c.state.Epoch, GatewayService: c.config.GatewayService, GatewayHost: c.config.GatewayHost, ListenerPort: c.config.ListenerPort, OutputDirectory: c.config.OutputDirectory}
}

func (c *DockerController) buildPlan(ctx context.Context, ids IdentityConfig, model ComposeModel) (HTTPPlan, error) {
	if c.config.Adapter == "openshell" {
		canonicalRevision, err := ids.Revision()
		if err != nil {
			return HTTPPlan{}, err
		}
		ids, err = c.config.ProjectIdentity(ids)
		if err != nil {
			return HTTPPlan{}, err
		}
		policy := *c.config.OpenShell
		if runtime, ok := c.platform.(*DockerRuntime); ok {
			var err error
			model, err = runtime.ResolveOpenShellMetadata(ctx, ids, model)
			if err != nil {
				return HTTPPlan{}, err
			}
			policy, err = native.Trust(policy)
			if err != nil {
				return HTTPPlan{}, err
			}
		}
		plan, err := BuildOpenShellPlan(ids, model, c.options(), policy)
		if err != nil {
			return HTTPPlan{}, err
		}
		for key, workload := range plan.OpenShell.Sandboxes {
			for source, target := range c.config.IdentityProjection {
				if target == workload.WorkloadRef {
					workload.WorkloadRef = source
					break
				}
			}
			plan.OpenShell.Sandboxes[key] = workload
		}
		plan.InputFingerprint = contract.ShortHash(plan.InputFingerprint + "|" + canonicalRevision)
		return plan, err
	}
	var expansion *ReplicaExpansion
	if runtime, ok := c.platform.(*DockerRuntime); ok {
		resolved, err := runtime.ResolveReplicaMetadata(ctx, ids, model)
		if err != nil {
			return HTTPPlan{}, err
		}
		expansion, err = ExpandDockerReplicas(ids, resolved, ReplicaOptions{ComposeFiles: resolvedComposeFiles(c.config.ProjectDirectory, c.config.Files), Bootstrap: c.config.Bootstrap, Installation: c.config.Installation, Epoch: c.state.Epoch, OutputDirectory: c.config.OutputDirectory, GatewayService: c.config.GatewayService, EnvoyContainment: c.config.Adapter == "envoy", GatewayHost: c.config.GatewayHost, EnvoyTrustedIngressPeers: c.config.EnvoyTrustedIngressPeers})
		if err != nil {
			return HTTPPlan{}, err
		}
		model = expansion.Model
	}
	var plan HTTPPlan
	var err error
	if c.config.Adapter == "shadi" {
		opts := c.shadiOptions()
		if expansion != nil {
			opts.ReplicaSources = expansion.ReplicaSources
			opts.ReplicaHosts = expansion.HostSources
		}
		plan, err = BuildSHADiPlan(ids, model, opts)
	} else {
		opts := c.options()
		if expansion != nil {
			opts.ReplicaSources = expansion.ReplicaSources
		}
		plan, err = BuildHTTPPlan(ids, model, opts)
	}
	if err != nil {
		return HTTPPlan{}, err
	}
	if expansion != nil {
		// Physical image pins participate in desired input without coupling the
		// stable input fingerprint to the generated controller epoch or PKI paths.
		images := map[string]string{}
		for name, value := range model.Services {
			if value.ImageID != "" {
				images[name] = value.ImageID
			}
		}
		raw, err := json.Marshal(images)
		if err != nil {
			return HTTPPlan{}, err
		}
		plan.InputFingerprint = contract.ShortHash(plan.InputFingerprint + "|" + string(raw))
		plan.EnvoyContainment = expansion.EnvoyContainment
		if plan.EnvoyContainment != nil {
			raw, _ := json.Marshal(plan.EnvoyContainment)
			plan.InputFingerprint = contract.ShortHash(plan.InputFingerprint + "|" + string(raw))
		}
		plan.Replicas = expansion
		plan.ComposeOverride, err = MergeReplicaOverride(plan, expansion, c.config.OutputDirectory)
		if err != nil {
			return HTTPPlan{}, err
		}
	}
	// Compiler protocol changes are desired input changes: Reconcile revokes
	// the prior grant, rotates epoch and chooses fresh immutable artifact paths.
	plan.InputFingerprint = contract.ShortHash(plan.InputFingerprint + "|" + planmodel.DockerStartupIntegrationRevision)

	return plan, nil
}
func (c *DockerController) shadiOptions() SHADiOptions {
	return SHADiOptions{Installation: c.config.Installation, Epoch: c.state.Epoch, OutputDirectory: c.config.OutputDirectory, VerifierService: c.config.GatewayService, VerifierHost: c.config.GatewayHost, ListenerPort: c.config.ListenerPort, IdentityBinary: c.config.IdentityBinary}
}
func (c *DockerController) materialize(plan HTTPPlan) (MaterializedPlan, error) {
	if plan.OpenShell != nil {
		return MaterializeOpenShellPlan(plan, c.options())
	}
	if plan.SHADi != nil {
		return MaterializeSHADiPlan(plan, c.shadiOptions())
	}
	return MaterializeHTTPPlan(plan, c.options())
}

// Reconcile suspends admission before any mutation and renews only after a
// complete identity/model read, immutable artifact validation and runtime proof.
func (c *DockerController) Reconcile(ctx context.Context) (result error) {
	stopOnFailure := slices.Clone(c.state.Services)
	engineQualified := false
	defer func() {
		if result != nil {
			c.state.Phase = "Suspended"
			c.reapply = true
			if err := c.publish(true, time.Now()); err != nil {
				result = errors.Join(result, err)
			}
			if c.config.Adapter == "envoy" && engineQualified {
				stopCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
				defer cancel()
				result = errors.Join(result, c.platform.Stop(stopCtx, stopOnFailure))
			}
		}
	}()
	if err := c.qualifyEngine(ctx); err != nil {
		return err
	}
	engineQualified = true
	ids, err := c.config.ReadIdentity()
	if err != nil {
		return fmt.Errorf("identity configuration: %w", err)
	}
	for _, identity := range ids.Workloads {
		platform, project, parseErr := declaration.ParseWorkloadRef(identity.Reference)
		if parseErr == nil && platform == "docker" && project == c.config.Project {
			_, service, _ := strings.Cut(identity.Reference, "/service:")
			if contract.ServiceName(service) {
				stopOnFailure = append(stopOnFailure, service)
			}
		}
	}
	if len(ids.Workloads) == 0 {
		c.state.Phase = "Retired"
		if err = c.publish(true, time.Now()); err != nil {
			return err
		}
		if err = c.qualifyEngine(ctx); err != nil {
			return err
		}
		if err = c.platform.Stop(ctx, append(slices.Clone(c.state.Services), c.config.GatewayService)); err != nil {
			return err
		}
		c.state.Services = nil
		c.state.Input = ""
		c.state.Physical = ""
		c.reapply = true
		return c.persist()
	}
	model, digest, err := c.platform.Model(ctx)
	if err != nil {
		return err
	}
	if model.Name != c.config.Project {
		return errors.New("Compose model is outside installation project")
	}
	plan, err := c.buildPlan(ctx, ids, model)
	if err != nil {
		return err
	}
	input := contract.ShortHash(plan.InputFingerprint + "|" + digest)
	changed := input != c.state.Input || c.reapply || c.state.Physical == ""
	if !changed {
		material, err := c.materialize(plan)
		if err != nil {
			return err
		}
		// OpenShell credentials are installation-issued. Replacement observes
		// changed trust input; recreating sandboxes cannot renew a short certificate.
		if plan.OpenShell == nil && time.Until(material.ExpiresAt) < 8*time.Hour {
			changed = true
		}
	}
	if changed {
		c.state.Phase = "Updating"
		if err = c.publish(true, time.Now()); err != nil {
			return err
		}
		c.state.Epoch = newEpoch()
		c.state.Input = input
		c.state.Physical = ""
		plan, err = c.buildPlan(ctx, ids, model)
		if err != nil {
			return err
		}
		c.state.Generation = plan.Generation
		if err = c.persist(); err != nil {
			return err
		}
	}
	material, err := c.materialize(plan)
	if err != nil {
		return err
	}
	if plan.EnvoyContainment != nil {
		stopOnFailure = append(stopOnFailure, contract.SortedNames(plan.EnvoyContainment.Applications)...)
	}
	if changed {
		c.state.Phase = "Prepared"
		if err = c.persist(); err != nil {
			return err
		}
		services := make([]string, 0, len(plan.Workloads))
		for service := range plan.Workloads {
			services = append(services, service)
		}
		slices.Sort(services)
		// Remember both prior and candidate services before apply so crash recovery
		// can stop a partially applied or removed workload without deleting data.
		retired := slices.Clone(c.state.Services)
		c.state.Services = append(slices.Clone(retired), services...)
		slices.Sort(c.state.Services)
		c.state.Services = slices.Compact(c.state.Services)
		if err = c.persist(); err != nil {
			return err
		}
		if err = c.qualifyEngine(ctx); err != nil {
			return err
		}
		if err = c.platform.Apply(ctx, plan, material.OverridePath, retired); err != nil {
			return err
		}
		c.state.Services = services
	}
	// Bound validity by the earliest physical observation, not the end of a
	// potentially slow multi-container verification and desired-state reread.
	observedAt := time.Now()
	physical, err := c.platform.Verify(ctx, plan)
	if err != nil {
		return err
	}
	if physical == "" {
		return errors.New("runtime qualification returned no instance identity")
	}
	if !changed && physical != c.state.Physical {
		return errors.New("runtime instances changed; replacement qualification required")
	}
	// Apply can wait for minutes. A healthy candidate is not proof that it is
	// still desired; never activate a revision replaced while it was starting.
	latest, err := c.config.ReadIdentity()
	if err != nil {
		return errors.New("identity configuration invalid after qualification")
	}
	originalRevision, _ := ids.Revision()
	latestRevision, _ := latest.Revision()
	latestModel, latestDigest, err := c.platform.Model(ctx)
	if err != nil {
		return err
	}
	latestPlan, err := c.buildPlan(ctx, latest, latestModel)
	if err != nil {
		return err
	}
	if latestRevision != originalRevision || latestDigest != digest || latestPlan.InputFingerprint != plan.InputFingerprint {
		return errors.New("desired configuration changed during qualification")
	}
	if err = c.qualifyEngine(ctx); err != nil {
		return err
	}
	if !time.Now().Before(observedAt.Add(runtimegate.DefaultMaxLease)) {
		return errors.New("physical qualification expired before activation")
	}
	c.state.Physical = physical
	c.state.Generation = plan.Generation
	c.state.Phase = "Active"
	c.reapply = false
	expires := observedAt.Add(runtimegate.DefaultMaxLease)
	if material.ExpiresAt.Before(expires) {
		expires = material.ExpiresAt
	}
	return c.publish(false, expires)
}

// RunDockerController runs on a host with Docker CLI access. It requires no
// Kubernetes client and makes no CFN registry calls. Status never includes the
// normalized Compose environment, credentials or application payloads.
func RunDockerController(ctx context.Context, config DockerSetup, report func(string, error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	c, err := OpenDockerController(config, &DockerRuntime{Setup: config})
	if err != nil {
		return err
	}
	defer c.Close()
	changes := make(chan struct{}, 1)
	watchDone := make(chan struct{})
	go func() { defer close(watchDone); c.platform.(*DockerRuntime).Watch(ctx, changes) }()
	defer func() { cancel(); <-watchDone }()
	defer func() { c.state.Phase = "Suspended"; _ = c.publish(true, time.Now()) }()
	previous := ""
	for {
		err = c.Reconcile(ctx)
		status := c.state.Phase + ":" + c.state.Generation
		if report != nil && (status != previous || err != nil) {
			report(c.state.Phase, err)
		}
		previous = status
		if !dockerruntime.WaitDockerReconcile(ctx, changes) {
			return nil
		}
	}
}

func (c *DockerController) qualifyEngine(ctx context.Context) error {
	identity, err := c.platform.EngineIdentity(ctx)
	if err != nil || !dockerruntime.ValidDaemonIdentity(identity) {
		return errors.New("Docker daemon identity unavailable or invalid")
	}
	if c.state.EngineID == "" {
		if c.state.Generation != "" || c.state.Physical != "" || len(c.state.Services) > 0 {
			return errors.New("previous physical state has no Docker daemon identity; explicit recovery required")
		}
		c.state.EngineID = identity
		return c.persist()
	}
	if c.state.EngineID != identity {
		return errors.New("Docker daemon identity changed; installation recovery required")
	}
	return nil
}

func resolvedComposeFiles(directory string, files []string) []string {
	result := make([]string, 0, len(files))
	for _, file := range files {
		if !filepath.IsAbs(file) {
			file = filepath.Join(directory, file)
		}
		result = append(result, filepath.Clean(file))
	}
	return result
}

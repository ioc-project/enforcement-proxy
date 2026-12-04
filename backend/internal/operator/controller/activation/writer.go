// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package activation

import (
	"context"
	"encoding/json"
	"reflect"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	envoydiscovery "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/discovery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

// Observation is the canonical input read for one qualification traversal.
// Grant publication checks its identity and version against the authoritative API.
type Observation struct {
	Source      *corev1.ConfigMap
	ObservedAt  time.Time
	Profiles    map[string]string
	Unsupported map[string][]string
}

type Writer struct {
	client.Client
	Config      common.Config
	Observation *Observation
}

func (r *Writer) Write(ctx context.Context, b *unstructured.Unstructured, pods map[string][]string, revoked bool, phase string, credentialExpiry ...time.Time) error {
	if !revoked {
		if b.GetDeletionTimestamp() != nil {
			return common.DiagnosticError("retiring binding cannot be activated")
		}
		if r.Observation == nil || r.Observation.Source == nil || r.Observation.ObservedAt.IsZero() || !time.Now().Before(r.Observation.ObservedAt.Add(runtimegate.DefaultMaxLease)) {
			return common.DiagnosticError("fresh canonical observation is required for activation")
		}
		current := &corev1.ConfigMap{}
		if err := r.Get(ctx, client.ObjectKeyFromObject(r.Observation.Source), current); err != nil {
			return err
		}
		if current.DeletionTimestamp != nil || current.UID != r.Observation.Source.UID || current.ResourceVersion != r.Observation.Source.ResourceVersion {
			return common.DiagnosticError("canonical configuration changed during qualification")
		}
	}
	base := b.DeepCopy()
	raw, _, _ := unstructured.NestedMap(b.Object, "status", "runtimeGate")
	var prior runtimegate.KubernetesGrant
	encoded, _ := json.Marshal(raw)
	_ = json.Unmarshal(encoded, &prior)
	generation, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
	epoch := r.Config.Installation + ":" + string(b.GetUID())
	grant := runtimegate.KubernetesGrant{State: runtimegate.State{Epoch: epoch, Generation: generation, Revision: prior.Revision + 1, Revoked: revoked, ExpiresAt: time.Now().UTC().Add(runtimegate.DefaultMaxLease)}, Pods: pods}
	if r.Observation != nil && !r.Observation.ObservedAt.IsZero() {
		bound := r.Observation.ObservedAt.Add(runtimegate.DefaultMaxLease)
		if bound.Before(grant.ExpiresAt) {
			grant.ExpiresAt = bound.UTC()
		}
	}
	for _, expiry := range credentialExpiry {
		if !expiry.IsZero() && expiry.Before(grant.ExpiresAt) {
			grant.ExpiresAt = expiry.UTC()
		}
	}
	if !revoked && !time.Now().Before(grant.ExpiresAt) {
		return common.DiagnosticError("canonical observation expired during qualification")
	}
	if pods == nil {
		grant.Pods = map[string][]string{}
	}
	if revoked {
		grant.ExpiresAt = time.Now().UTC()
		currentPhase, _, _ := unstructured.NestedString(b.Object, "status", "phase")
		if prior.Revoked && prior.Generation == generation && prior.Epoch == epoch && reflect.DeepEqual(prior.Pods, grant.Pods) && currentPhase == phase {
			return nil
		}
	}
	encoded, _ = json.Marshal(grant)
	var object map[string]interface{}
	_ = json.Unmarshal(encoded, &object)
	_ = unstructured.SetNestedMap(b.Object, object, "status", "runtimeGate")
	if r.Observation != nil && r.Observation.Profiles != nil {
		workload, _, _ := unstructured.NestedString(b.Object, "spec", "workloadName")
		var spec envoy.SidecarSpec
		_ = json.Unmarshal([]byte(r.Observation.Profiles[workload]), &spec)
		mediated := int64(0)
		if spec.Mediation != nil {
			mediated = int64(len(spec.Mediation.Inbound.Routes) + len(spec.Mediation.Outbound.Routes))
		}
		Unsupported := []interface{}{}
		for _, reason := range r.Observation.Unsupported[workload] {
			Unsupported = append(Unsupported, reason)
		}
		_ = unstructured.SetNestedMap(b.Object, map[string]interface{}{"mediated": mediated, "operationalOnly": envoydiscovery.OperationalOnly(spec), "unsupported": Unsupported}, "status", "coverage")
	}
	_ = unstructured.SetNestedField(b.Object, phase, "status", "phase")
	_ = unstructured.SetNestedField(b.Object, generation, "status", "desiredGeneration")
	if !revoked {
		_ = unstructured.SetNestedField(b.Object, generation, "status", "appliedGeneration")
	}
	_ = unstructured.SetNestedField(b.Object, time.Now().UTC().Format(time.RFC3339Nano), "status", "observedAt")
	return r.Status().Patch(ctx, b, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
}

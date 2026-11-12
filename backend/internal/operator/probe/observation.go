// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package probe

import (
	"context"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	common "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
)

type podObservationKey struct {
	uid            types.UID
	version        string
	profileUID     types.UID
	profileVersion string
	release        common.Release
}

type podObservation struct{ auditCFN bool }

// A reconciliation traverses cyclic participant graphs repeatedly. Reuse only
// successful native observations of the same Pod and protected profile versions in that
// single traversal; no result outlives its canonical source observation.
// Reconciliation calls this probe sequentially, never across requests.
type reconciliationProbe struct {
	probe        Probe
	reader       client.Reader
	deadline     time.Time
	now          func() time.Time
	observations map[podObservationKey]podObservation
}

// Observer supplies the authoritative profile reader and clock for a single traversal.
// A nil clock uses wall time.
type Observer struct {
	Reader client.Reader
	Now    func() time.Time
}

func Observe(probe Probe, observedAt time.Time, reader client.Reader) Probe {
	return (Observer{Reader: reader}).Observe(probe, observedAt)
}

func (o Observer) Observe(probe Probe, observedAt time.Time) Probe {
	if probe == nil {
		return nil
	}
	now := o.Now
	if now == nil {
		now = time.Now
	}
	return &reconciliationProbe{probe: probe, reader: o.Reader, now: now, deadline: observedAt.Add(runtimegate.DefaultMaxLease), observations: map[podObservationKey]podObservation{}}
}

func (p *reconciliationProbe) Check(ctx context.Context, pod corev1.Pod, release common.Release) (bool, bool, error) {
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	if !p.now().Before(p.deadline) {
		return false, false, runtimegate.ErrInactive
	}
	key := podObservationKey{uid: pod.UID, version: pod.ResourceVersion, release: release}
	cacheable := pod.UID != "" && pod.ResourceVersion != "" && pod.Labels[kube.OwnerLabel] != "" && p.reader != nil
	if cacheable {
		profile := &corev1.ConfigMap{}
		if err := p.reader.Get(ctx, client.ObjectKey{Namespace: pod.Namespace, Name: pod.Labels[kube.OwnerLabel] + "-profile"}, profile); err != nil {
			return false, false, err
		}
		if profile.DeletionTimestamp != nil {
			return false, false, runtimegate.ErrInactive
		}
		key.profileUID, key.profileVersion = profile.UID, profile.ResourceVersion
		cacheable = profile.UID != "" && profile.ResourceVersion != ""
	}
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	if !p.now().Before(p.deadline) {
		return false, false, runtimegate.ErrInactive
	}
	if prior, ok := p.observations[key]; cacheable && ok {
		return true, prior.auditCFN, nil
	}
	ready, auditCFN, err := p.probe.Check(ctx, pod, release)
	if ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	if !p.now().Before(p.deadline) {
		return false, false, runtimegate.ErrInactive
	}
	if cacheable && ready && err == nil {
		p.observations[key] = podObservation{auditCFN: auditCFN}
	}
	return ready, auditCFN, err
}

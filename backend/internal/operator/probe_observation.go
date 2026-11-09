// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"context"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

type podObservationKey struct {
	uid            types.UID
	version        string
	profileUID     types.UID
	profileVersion string
	release        Release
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
	observations map[podObservationKey]podObservation
}

func observeProbe(probe Probe, observedAt time.Time, reader client.Reader) Probe {
	if probe == nil {
		return nil
	}
	return &reconciliationProbe{probe: probe, reader: reader, deadline: observedAt.Add(runtimegate.DefaultMaxLease), observations: map[podObservationKey]podObservation{}}
}

func (p *reconciliationProbe) Check(ctx context.Context, pod corev1.Pod, release Release) (bool, bool, error) {
	if err := ctx.Err(); err != nil {
		return false, false, err
	}
	if !time.Now().Before(p.deadline) {
		return false, false, runtimegate.ErrInactive
	}
	key := podObservationKey{uid: pod.UID, version: pod.ResourceVersion, release: release}
	cacheable := pod.UID != "" && pod.ResourceVersion != "" && pod.Labels[ownerLabel] != "" && p.reader != nil
	if cacheable {
		profile := &corev1.ConfigMap{}
		if err := p.reader.Get(ctx, client.ObjectKey{Namespace: pod.Namespace, Name: pod.Labels[ownerLabel] + "-profile"}, profile); err != nil {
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
	if !time.Now().Before(p.deadline) {
		return false, false, runtimegate.ErrInactive
	}
	if prior, ok := p.observations[key]; cacheable && ok {
		return true, prior.auditCFN, nil
	}
	ready, auditCFN, err := p.probe.Check(ctx, pod, release)
	if ctx.Err() != nil {
		return false, false, ctx.Err()
	}
	if !time.Now().Before(p.deadline) {
		return false, false, runtimegate.ErrInactive
	}
	if cacheable && ready && err == nil {
		p.observations[key] = podObservation{auditCFN: auditCFN}
	}
	return ready, auditCFN, err
}

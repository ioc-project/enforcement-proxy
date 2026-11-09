// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package operator

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/shadiverifier"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/remotecommand"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// SHADiCredentialInstaller sends bounded credentials to an individually verified
// waiting init container. Keys never occur in command arguments, status, or logs.
type SHADiCredentialInstaller interface {
	InstallSHADiCredentials(context.Context, corev1.Pod, string, map[string][]byte) error
}

const shadiCredentialWait = "from pathlib import Path; import time\nwhile not Path('/credentials/.ready').is_file(): time.sleep(0.1)"
const shadiCredentialInstallScript = `import os,sys,tarfile
from pathlib import Path
allowed={'host.json','mcp.json','seed','did','members','ca.crt','client.crt','client.key','mcp-secret'}
seen=set();root=Path('/credentials')
archive=tarfile.open(fileobj=sys.stdin.buffer,mode='r|*')
for item in archive:
 if item.name not in allowed or item.name in seen or not item.isfile() or item.size>1048576: raise SystemExit(2)
 seen.add(item.name);data=archive.extractfile(item).read(1048577)
 if len(data)!=item.size: raise SystemExit(2)
 target=root/('.pending-'+item.name)
 fd=os.open(target,os.O_WRONLY|os.O_CREAT|os.O_TRUNC|os.O_NOFOLLOW,0o400)
 with os.fdopen(fd,'wb') as output: output.write(data);output.flush();os.fsync(output.fileno())
 os.replace(target,root/item.name)
if not {'seed','did','members','ca.crt','client.crt','client.key'}<=seen or not ({'host.json','mcp.json'}&seen): raise SystemExit(2)
ready=root/'.ready';ready.write_text('ready');print('ready')
`

func (p PodProbe) InstallSHADiCredentials(ctx context.Context, pod corev1.Pod, container string, files map[string][]byte) error {
	if p.Config == nil || p.Client == nil || !strings.HasPrefix(container, "ioc-shadi-init-") {
		return fmt.Errorf("trusted credential installer unavailable")
	}
	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	total := 0
	for _, key := range keys {
		raw := files[key]
		if path.Base(key) != key || !shadiCredentialFile(key) || len(raw) > 1024*1024 {
			return fmt.Errorf("invalid credential directory")
		}
		total += len(raw)
		if total > 4*1024*1024 {
			return fmt.Errorf("credential directory exceeds limit")
		}
		if err := writer.WriteHeader(&tar.Header{Name: key, Mode: 0400, Size: int64(len(raw)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		if _, err := writer.Write(raw); err != nil {
			return err
		}
	}
	if err := writer.Close(); err != nil {
		return err
	}
	request := p.Client.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec").VersionedParams(&corev1.PodExecOptions{Container: container, Command: []string{"python3", "-c", shadiCredentialInstallScript}, Stdin: true, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(p.Config, "POST", request.URL())
	if err != nil {
		return fmt.Errorf("credential installer connection unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output := &boundedBuffer{limit: 32}
	if executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: &archive, Stdout: output, Stderr: io.Discard}) != nil || strings.TrimSpace(output.String()) != "ready" {
		return fmt.Errorf("trusted credential installation failed")
	}
	return nil
}
func shadiCredentialFile(name string) bool {
	switch name {
	case "host.json", "mcp.json", "seed", "did", "members", "ca.crt", "client.crt", "client.key", "mcp-secret":
		return true
	}
	return false
}
func shadiInitName(host string) string { return "ioc-shadi-init-" + hash([]byte(host))[:12] }

// Physical credential receipts survive controller restart. Each immutable Secret
// is controller-namespace-only and binds one Pod UID, owner UID, generation and
// host name; applications never receive API access to these Secrets.
func (r *Reconciler) canonicalSHADiPhysical(ctx context.Context, binding string, plan reconciler.HTTPPlan, opts reconciler.SHADiOptions, deps map[string]*appsv1.Deployment, stable map[string][]byte) ([]shadiverifier.Host, bool, error) {
	installer, ok := r.Probe.(SHADiCredentialInstaller)
	if !ok {
		return nil, false, nil
	}
	signer := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: "ioc-shadi-signer-" + hash([]byte(r.Config.Installation))[:20]}, signer); err != nil {
		return nil, false, err
	}
	registry := []shadiverifier.Host{}
	complete := true
	for depName, dep := range deps {
		pods := &corev1.PodList{}
		if err := r.List(ctx, pods, client.InNamespace(dep.Namespace), client.MatchingLabels(dep.Spec.Selector.MatchLabels)); err != nil {
			return nil, false, err
		}
		desired := int32(1)
		if dep.Spec.Replicas != nil {
			desired = *dep.Spec.Replicas
		}
		observed := int32(0)
		for _, pod := range pods.Items {
			if pod.DeletionTimestamp != nil {
				continue
			}
			if pod.Annotations[hashAnnotation] != plan.Generation || pod.Labels[ownerLabel] != binding || pod.UID == "" || r.validateLocalPodOwner(ctx, pod, dep) != nil {
				complete = false
				continue
			}
			observed++
			for host, h := range plan.SHADi.Hosts {
				if h.Workload != depName {
					continue
				}
				initName := shadiInitName(host)
				var expected, actual *corev1.Container
				for i := range dep.Spec.Template.Spec.InitContainers {
					if dep.Spec.Template.Spec.InitContainers[i].Name == initName {
						expected = &dep.Spec.Template.Spec.InitContainers[i]
					}
				}
				for i := range pod.Spec.InitContainers {
					if pod.Spec.InitContainers[i].Name == initName {
						actual = &pod.Spec.InitContainers[i]
					}
				}
				if expected == nil || actual == nil || actual.Image != expected.Image || !equalSHADiInit(*actual, *expected) {
					return nil, false, fmt.Errorf("admitted trusted initializer differs")
				}
				receiptName := binding + "-physical-" + hash([]byte(plan.Generation + "|" + host + "|" + string(pod.UID)))[:20]
				receipt := &corev1.Secret{}
				err := r.Get(ctx, types.NamespacedName{Namespace: r.Config.Namespace, Name: receiptName}, receipt)
				if apierrors.IsNotFound(err) {
					directory, identity, expiry, e := reconciler.IssueSHADiPhysicalHost(h, stable, opts, signer.Data["ca.crt"], signer.Data["ca.key"], string(pod.UID))
					if e != nil {
						return nil, false, e
					}
					raw, _ := json.Marshal(identity)
					receipt = &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: receiptName, Namespace: r.Config.Namespace, Labels: map[string]string{ownerLabel: binding}, Annotations: map[string]string{"pod-uid": string(pod.UID), "deployment-uid": string(dep.UID), "host": host, "generation": plan.Generation, "identity": string(raw), "expires-at": expiry.UTC().Format(time.RFC3339Nano)}}, Immutable: boolPointer(true), Data: directory}
					if err = r.Create(ctx, receipt); err != nil {
						return nil, false, err
					}
				} else if err != nil {
					return nil, false, err
				}
				if receipt.Labels[ownerLabel] != binding || receipt.Annotations["pod-uid"] != string(pod.UID) || receipt.Annotations["deployment-uid"] != string(dep.UID) || receipt.Annotations["generation"] != plan.Generation || receipt.Annotations["host"] != host {
					return nil, false, fmt.Errorf("physical credential ownership differs")
				}
				expiry, e := time.Parse(time.RFC3339Nano, receipt.Annotations["expires-at"])
				if e != nil || !time.Now().Add(30*time.Second).Before(expiry) {
					return nil, false, fmt.Errorf("physical credential expired")
				}
				var identity shadiverifier.Host
				if json.Unmarshal([]byte(receipt.Annotations["identity"]), &identity) != nil {
					return nil, false, fmt.Errorf("physical identity receipt invalid")
				}
				status := (*corev1.ContainerStatus)(nil)
				for i := range pod.Status.InitContainerStatuses {
					if pod.Status.InitContainerStatuses[i].Name == initName {
						status = &pod.Status.InitContainerStatuses[i]
					}
				}
				if status == nil {
					complete = false
					continue
				}
				if status.State.Running != nil {
					if err := installer.InstallSHADiCredentials(ctx, pod, initName, receipt.Data); err != nil {
						return nil, false, err
					}
					if receipt.Annotations["installed"] != "true" {
						before := receipt.DeepCopy()
						receipt.Annotations["installed"] = "true"
						if err := r.Patch(ctx, receipt, client.MergeFrom(before)); err != nil {
							return nil, false, err
						}
					}
					complete = false
					continue
				}
				if status.State.Terminated != nil && status.State.Terminated.ExitCode == 0 && receipt.Annotations["installed"] != "true" {
					// The ready write can complete before exec returns its acknowledgement.
					// A finished init cannot accept another install. Never infer proof from
					// exit status: revoke admission, then replace only this observed Pod.
					b := Object(BindingGVK, pod.Namespace, binding)
					if err := r.Get(ctx, client.ObjectKeyFromObject(b), b); err != nil {
						return nil, false, err
					}
					generation, _, _ := unstructured.NestedString(b.Object, "spec", "configurationHash")
					if generation != plan.Generation || pod.ResourceVersion == "" {
						return nil, false, fmt.Errorf("unacknowledged physical installation generation changed")
					}
					if err := r.writeCanonicalGrant(ctx, b, nil, true, "Prepared"); err != nil {
						return nil, false, err
					}
					uid, version := pod.UID, pod.ResourceVersion
					if err := r.Delete(ctx, &pod, client.Preconditions{UID: &uid, ResourceVersion: &version}); err != nil && !apierrors.IsNotFound(err) {
						return nil, false, err
					}
					return nil, false, nil
				}
				if status.State.Terminated == nil || status.State.Terminated.ExitCode != 0 || receipt.Annotations["installed"] != "true" {
					complete = false
					continue
				}
				registry = append(registry, identity)
			}
		}
		if observed != desired || desired < 1 {
			complete = false
		}
	}
	sort.Slice(registry, func(i, j int) bool { return registry[i].CertificateURI < registry[j].CertificateURI })
	return registry, complete, nil
}

func equalSHADiInit(actual, expected corev1.Container) bool {
	actual.Resources = corev1.ResourceRequirements{}
	expected.Resources = corev1.ResourceRequirements{}
	a, _ := json.Marshal(actual)
	b, _ := json.Marshal(expected)
	return bytes.Equal(a, b)
}

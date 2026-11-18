// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package install

import (
	"encoding/json"
	"fmt"
	"reflect"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/yaml"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	contract "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/contract"
)

const auditCFNPattern = `.*ioc\.audit_cfn.*`

type ownership struct {
	Before               map[string]*string       `json:"before"`
	Applied              map[string]string        `json:"applied"`
	Containers           []corev1.Container       `json:"containers,omitempty"`
	Init                 []corev1.Container       `json:"init"`
	Volumes              []corev1.Volume          `json:"volumes"`
	UserVolumes          []map[string]interface{} `json:"userVolumes"`
	UserMounts           []map[string]interface{} `json:"userMounts"`
	ProxyMetadataBefore  map[string]*string       `json:"proxyMetadataBefore,omitempty"`
	ProxyMetadataApplied map[string]string        `json:"proxyMetadataApplied,omitempty"`
}

func PatchTemplate(dep *appsv1.Deployment, binding, configHash, cm string, release common.Release, values map[string]string) error {
	if err := contract.ValidateProxyInjectionOwner(dep.Spec.Template.Spec); err != nil {
		return err
	}
	template := &dep.Spec.Template
	helperFound := false
	for _, c := range template.Spec.Containers {
		if c.Name == nodeguard.HelperName {
			if template.Annotations[ownershipAnnotation] == "" {
				return fmt.Errorf("reserved guard helper collision")
			}
			helperFound = true
		}
	}
	if template.Labels == nil {
		template.Labels = map[string]string{}
	}
	if template.Annotations == nil {
		template.Annotations = map[string]string{}
	}
	old := ownership{Before: map[string]*string{}, Applied: map[string]string{}}
	if raw := template.Annotations[ownershipAnnotation]; raw != "" {
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return fmt.Errorf("invalid template ownership ledger")
		}
		if old.Before == nil || old.Applied == nil {
			return fmt.Errorf("incomplete template ownership ledger")
		}
	}
	for _, c := range template.Spec.Containers {
		if c.Name == nodeguard.HelperName && !ownedContainer(old.Containers, c) {
			return fmt.Errorf("owned guard helper changed")
		}
	}
	if owner := template.Labels[ownerLabel]; owner != "" && owner != binding {
		return fmt.Errorf("workload is already managed by another binding")
	}
	volumes := []corev1.Volume{{Name: "ioc-plugins", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}, {Name: "ioc-wasm", VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}}, {Name: "ioc-profile", VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: cm}}}}}
	userVolumes := []map[string]interface{}{{"name": "ioc-plugins", "emptyDir": map[string]interface{}{}}, {"name": "ioc-wasm", "emptyDir": map[string]interface{}{}}, {"name": "ioc-profile", "configMap": map[string]interface{}{"name": cm}}}
	userMounts := []map[string]interface{}{{"name": "ioc-plugins", "mountPath": "/etc/sidecar/plugins", "readOnly": true}, {"name": "ioc-wasm", "mountPath": "/etc/sidecar/wasm", "readOnly": true}, {"name": "ioc-profile", "mountPath": "/etc/sidecar/profile", "readOnly": true}}
	if values["IOC_KUBERNETES_ACTIVATION"] == "true" {
		tokenExpiration := int64(600)
		mode := int32(0444)
		api := corev1.Volume{Name: "ioc-api", VolumeSource: corev1.VolumeSource{Projected: &corev1.ProjectedVolumeSource{DefaultMode: &mode, Sources: []corev1.VolumeProjection{{ServiceAccountToken: &corev1.ServiceAccountTokenProjection{Path: "token", ExpirationSeconds: &tokenExpiration}}, {ConfigMap: &corev1.ConfigMapProjection{LocalObjectReference: corev1.LocalObjectReference{Name: "kube-root-ca.crt"}, Items: []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}}}}}}}}
		volumes = append(volumes, api)
		raw, _ := json.Marshal(api)
		var apiMap map[string]interface{}
		_ = json.Unmarshal(raw, &apiMap)
		userVolumes = append(userVolumes, apiMap)
		userMounts = append(userMounts, map[string]interface{}{"name": "ioc-api", "mountPath": "/etc/sidecar/api", "readOnly": true})
	}
	// Kubelet projects the actual Pod instance; a replacement cannot choose its UID.
	podVolume := contract.IdentityVolume()
	volumes = append(volumes, podVolume)
	podRaw, _ := json.Marshal(podVolume)
	var podMap map[string]interface{}
	_ = json.Unmarshal(podRaw, &podMap)
	userVolumes = append(userVolumes, podMap)
	userMounts = append(userMounts, map[string]interface{}{"name": "ioc-pod", "mountPath": "/etc/sidecar/pod", "readOnly": true})
	mode := int32(0644)
	for i := range volumes {
		if volumes[i].ConfigMap != nil {
			volumes[i].ConfigMap.DefaultMode = &mode
		}
		if volumes[i].DownwardAPI != nil {
			volumes[i].DownwardAPI.DefaultMode = &mode
		}
		if volumes[i].Secret != nil {
			volumes[i].Secret.DefaultMode = &mode
		}
	}
	init := []corev1.Container{{Name: "ioc-go-install", Image: release.GoImage, ImagePullPolicy: corev1.PullIfNotPresent, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-plugins", MountPath: "/etc/sidecar/plugins"}}}, {Name: "ioc-wasm-install", Image: release.WasmImage, ImagePullPolicy: corev1.PullIfNotPresent, VolumeMounts: []corev1.VolumeMount{{Name: "ioc-wasm", MountPath: "/etc/sidecar/wasm"}}}}
	init[1].Command = []string{"/bin/sh", "-ec"}
	init[1].Args = []string{fmt.Sprintf("printf '%%s  %%s\\n' '%s' /ioc_traceparent.wasm | sha256sum -c - >/dev/null; cp /ioc_traceparent.wasm /etc/sidecar/wasm/ioc_traceparent.wasm", release.WasmSHA256)}
	guardHelper, guardInstall, guardVolumes, err := nodeguard.Transport(release.NodeGuardImage, release.NodeGuardPublicKey)
	if err != nil {
		return err
	}
	if helperFound {
		for i := range template.Spec.Containers {
			if template.Spec.Containers[i].Name == nodeguard.HelperName {
				template.Spec.Containers[i] = guardHelper
			}
		}
	} else {
		template.Spec.Containers = append(template.Spec.Containers, guardHelper)
	}
	for _, volume := range guardVolumes {
		volumes = append(volumes, volume)
		raw, _ := json.Marshal(volume)
		var value map[string]interface{}
		_ = json.Unmarshal(raw, &value)
		userVolumes = append(userVolumes, value)
	}
	userMounts = append(userMounts, map[string]interface{}{"name": nodeguard.ToolsVolume, "mountPath": nodeguard.ToolsMount, "readOnly": true}, map[string]interface{}{"name": nodeguard.ControlVolume, "mountPath": nodeguard.ControlMount, "readOnly": true})
	init = append(init, guardInstall)
	guardInit, guardVolume, err := nodeguard.Startup(release.NodeGuardImage, release.NodeGuardPublicKey, "envoy")
	if err != nil {
		return err
	}
	init = append(init, guardInit)
	volumes = append(volumes, guardVolume)
	for i := range init {
		if init[i].Name != nodeguard.InitName && init[i].Name != "ioc-node-guard-install" {
			no, uid := false, int64(0)
			init[i].SecurityContext = &corev1.SecurityContext{RunAsUser: &uid, RunAsNonRoot: &no, AllowPrivilegeEscalation: &no, Capabilities: &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}}}
		}
		init[i].TerminationMessagePath = corev1.TerminationMessagePathDefault
		init[i].TerminationMessagePolicy = corev1.TerminationMessageReadFile
	}
	for _, container := range template.Spec.InitContainers {
		for _, desired := range init {
			if container.Name == desired.Name && !ownedContainer(old.Init, container) {
				return fmt.Errorf("reserved init container collision")
			}
		}
	}
	for _, volume := range template.Spec.Volumes {
		for _, desired := range volumes {
			if volume.Name == desired.Name && !contract.OwnedVolume(old.Volumes, volume) {
				return fmt.Errorf("reserved volume collision")
			}
		}
	}
	next := old
	next.Containers = []corev1.Container{guardHelper}
	next.Init = init
	next.Volumes = volumes
	next.UserVolumes = userVolumes
	next.UserMounts = userMounts
	set := func(key, value string, labels bool) error {
		target := template.Annotations
		ledgerKey := key
		if labels {
			target = template.Labels
			ledgerKey = "label:" + key
		}
		if previous, ok := old.Applied[ledgerKey]; ok && target[key] != previous {
			return fmt.Errorf("owned template field changed by another writer")
		}
		if _, ok := next.Before[ledgerKey]; !ok {
			if value, exists := target[key]; exists {
				copy := value
				next.Before[ledgerKey] = &copy
			} else {
				next.Before[ledgerKey] = nil
			}
		}
		target[key] = value
		next.Applied[ledgerKey] = value
		return nil
	}
	// Creating a ProxyConfig and immediately patching a Deployment races the
	// injector's informer cache. Supply the same validated public runtime on
	// the Pod itself so the first injection never depends on cache propagation.
	proxyConfig := map[string]interface{}{}
	if raw := template.Annotations["proxy.istio.io/config"]; raw != "" {
		if err := yaml.UnmarshalStrict([]byte(raw), &proxyConfig); err != nil || proxyConfig == nil {
			return fmt.Errorf("invalid proxy config annotation")
		}
	}
	if err := restoreProxyConfigFields(proxyConfig, &old); err != nil {
		return err
	}
	valuesCopy := map[string]string{}
	for k, v := range values {
		valuesCopy[k] = v
	}
	valuesCopy["IOC_NODE_GUARD_BINDING"] = binding
	values = valuesCopy
	metadata := map[string]interface{}{}
	if existing, present := proxyConfig["proxyMetadata"]; present {
		var ok bool
		metadata, ok = existing.(map[string]interface{})
		if !ok || metadata == nil {
			return fmt.Errorf("invalid proxy metadata annotation")
		}
	}
	next.ProxyMetadataBefore = map[string]*string{}
	next.ProxyMetadataApplied = map[string]string{}
	for key, value := range values {
		if prior, exists := metadata[key]; exists {
			text, ok := prior.(string)
			if !ok {
				return fmt.Errorf("invalid original proxy metadata value")
			}
			next.ProxyMetadataBefore[key] = &text
		} else {
			next.ProxyMetadataBefore[key] = nil
		}
		next.ProxyMetadataApplied[key] = value
		metadata[key] = value
	}
	proxyConfig["proxyMetadata"] = metadata
	matcher := map[string]interface{}{}
	if existing, present := proxyConfig["proxyStatsMatcher"]; present {
		var ok bool
		matcher, ok = existing.(map[string]interface{})
		if !ok || matcher == nil {
			return fmt.Errorf("invalid proxy stats matcher annotation")
		}
	}
	patterns := []interface{}{}
	if existing, present := matcher["inclusionRegexps"]; present {
		var ok bool
		patterns, ok = existing.([]interface{})
		if !ok {
			return fmt.Errorf("invalid proxy stats patterns annotation")
		}
	}
	found := false
	for _, pattern := range patterns {
		text, ok := pattern.(string)
		if !ok {
			return fmt.Errorf("invalid proxy stats pattern annotation")
		}
		if text == auditCFNPattern {
			found = true
		}
	}
	if !found {
		patterns = append(patterns, auditCFNPattern)
	}
	matcher["inclusionRegexps"] = patterns
	proxyConfig["proxyStatsMatcher"] = matcher
	config, err := json.Marshal(proxyConfig)
	if err != nil {
		return fmt.Errorf("invalid proxy config annotation")
	}
	// Only the metadata keys and added stats entry are owned. The helper
	// checked those fields; unrelated proxy options may change independently.
	if _, exists := old.Applied[contract.ProxyConfigAnnotation]; exists {
		old.Applied[contract.ProxyConfigAnnotation] = template.Annotations[contract.ProxyConfigAnnotation]
	}
	if err := set(contract.ProxyConfigAnnotation, string(config), false); err != nil {
		return err
	}
	for _, item := range []struct {
		key, value string
		label      bool
	}{{nodeguard.ModeAnnotation, "envoy", false}, {"sidecar.istio.io/inject", "true", true}, {ownerLabel, binding, true}, {hashAnnotation, configHash, false}, {"sidecar.istio.io/proxyImage", release.ProxyImage, false}, {"sidecar.istio.io/nativeSidecar", "false", false}} {
		if err := set(item.key, item.value, item.label); err != nil {
			return err
		}
	}
	for _, item := range []struct {
		key               string
		desired, previous []map[string]interface{}
	}{{contract.UserVolume, userVolumes, old.UserVolumes}, {contract.UserMount, userMounts, old.UserMounts}} {
		merged, err := mergeEntries(template.Annotations[item.key], item.previous, item.desired)
		if err != nil {
			return err
		}
		template.Annotations[item.key] = merged
		next.Applied[item.key] = merged
	}
	containers := template.Spec.InitContainers[:0]
	for _, v := range template.Spec.InitContainers {
		if !containsContainerName(old.Init, v.Name) {
			containers = append(containers, v)
		}
	}
	template.Spec.InitContainers = append([]corev1.Container{guardInit}, append(containers, init[:len(init)-1]...)...)
	retained := template.Spec.Volumes[:0]
	for _, v := range template.Spec.Volumes {
		if !containsVolumeName(old.Volumes, v.Name) {
			retained = append(retained, v)
		}
	}
	template.Spec.Volumes = append(retained, volumes...)
	raw, _ := json.Marshal(next)
	template.Annotations[ownershipAnnotation] = string(raw)
	return nil
}

// Restore just our proxy fields into the current config before updating or
// de-adopting. Preserve later edits to unrelated options and metadata keys.
func restoreProxyConfigFields(current map[string]interface{}, old *ownership) error {
	previous, managed := old.Applied[contract.ProxyConfigAnnotation]
	if !managed {
		return nil
	}
	original := map[string]interface{}{}
	if raw := old.Before[contract.ProxyConfigAnnotation]; raw != nil {
		if err := yaml.UnmarshalStrict([]byte(*raw), &original); err != nil {
			return fmt.Errorf("invalid original proxy config ledger")
		}
	}
	originalMetadata, _ := original["proxyMetadata"].(map[string]interface{})
	// Migrate the older whole-annotation ledger using the difference from the
	// original annotation, never claiming unchanged foreign metadata keys.
	if old.ProxyMetadataApplied == nil {
		var applied map[string]interface{}
		if err := yaml.UnmarshalStrict([]byte(previous), &applied); err != nil {
			return fmt.Errorf("invalid applied proxy config ledger")
		}
		old.ProxyMetadataApplied, old.ProxyMetadataBefore = map[string]string{}, map[string]*string{}
		metadata, _ := applied["proxyMetadata"].(map[string]interface{})
		for key, value := range metadata {
			if reflect.DeepEqual(originalMetadata[key], value) {
				continue
			}
			text, ok := value.(string)
			if !ok {
				return fmt.Errorf("invalid applied proxy metadata ledger")
			}
			old.ProxyMetadataApplied[key] = text
			if before, exists := originalMetadata[key]; exists {
				text, ok := before.(string)
				if !ok {
					return fmt.Errorf("invalid original proxy metadata ledger")
				}
				old.ProxyMetadataBefore[key] = &text
			}
		}
	}
	metadata, ok := current["proxyMetadata"].(map[string]interface{})
	if !ok {
		return fmt.Errorf("owned proxy metadata changed")
	}
	for key, value := range old.ProxyMetadataApplied {
		if metadata[key] != value {
			return fmt.Errorf("owned proxy metadata changed: %s", key)
		}
		if before := old.ProxyMetadataBefore[key]; before != nil {
			metadata[key] = *before
		} else {
			delete(metadata, key)
		}
	}
	if len(metadata) == 0 && originalMetadata == nil {
		delete(current, "proxyMetadata")
	}
	matcher, _ := current["proxyStatsMatcher"].(map[string]interface{})
	originalMatcher, _ := original["proxyStatsMatcher"].(map[string]interface{})
	originalPatterns, _ := originalMatcher["inclusionRegexps"].([]interface{})
	for _, value := range originalPatterns {
		if text, ok := value.(string); ok && text == auditCFNPattern {
			return nil
		}
	}
	if matcher != nil {
		patterns, ok := matcher["inclusionRegexps"].([]interface{})
		if !ok {
			return fmt.Errorf("owned proxy stats patterns changed")
		}
		retained := []interface{}{}
		for _, value := range patterns {
			text, ok := value.(string)
			if !ok {
				return fmt.Errorf("invalid proxy stats pattern annotation")
			}
			if text != auditCFNPattern {
				retained = append(retained, text)
			}
		}
		if len(retained) == 0 && originalPatterns == nil {
			delete(matcher, "inclusionRegexps")
		} else {
			matcher["inclusionRegexps"] = retained
		}
		if len(matcher) == 0 && originalMatcher == nil {
			delete(current, "proxyStatsMatcher")
		}
	}
	return nil
}

func ownedContainer(previous []corev1.Container, value corev1.Container) bool {
	for _, v := range previous {
		if v.Name == value.Name {
			return reflect.DeepEqual(v, value)
		}
	}
	return false
}

func containsContainerName(values []corev1.Container, name string) bool {
	for _, v := range values {
		if v.Name == name {
			return true
		}
	}
	return false
}

func containsVolumeName(values []corev1.Volume, name string) bool {
	for _, v := range values {
		if v.Name == name {
			return true
		}
	}
	return false
}

// Merge by name; malformed JSON and colliding foreign entries are errors, never
// permission to replace the entire annotation. Removal preserves foreign edits.
func mergeEntries(raw string, previous, desired []map[string]interface{}) (string, error) {
	values := map[string]map[string]interface{}{}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &values); err != nil {
			return "", fmt.Errorf("invalid Istio volume/mount annotation")
		}
	}
	retained := map[string]map[string]interface{}{}
	withoutName := func(entry map[string]interface{}) map[string]interface{} {
		result := map[string]interface{}{}
		for key, value := range entry {
			if key != "name" {
				result[key] = value
			}
		}
		return result
	}
	for name, entry := range values {
		if name == "" || entry == nil || entry["name"] != nil {
			return "", fmt.Errorf("invalid or duplicate Istio volume name")
		}
		owned := false
		for _, v := range previous {
			if v["name"] == name {
				if !reflect.DeepEqual(withoutName(v), entry) {
					return "", fmt.Errorf("owned Istio volume entry changed")
				}
				owned = true
			}
		}
		if !owned {
			for _, v := range desired {
				if v["name"] == name {
					return "", fmt.Errorf("reserved Istio volume entry collision")
				}
			}
			retained[name] = entry
		}
	}
	for _, entry := range desired {
		name, ok := entry["name"].(string)
		if !ok || name == "" {
			return "", fmt.Errorf("missing owned volume name")
		}
		retained[name] = withoutName(entry)
	}
	encoded, _ := json.Marshal(retained)
	return string(encoded), nil
}

func RemoveTemplate(dep *appsv1.Deployment, binding string) error {
	t := &dep.Spec.Template
	if t.Labels[ownerLabel] != binding {
		return fmt.Errorf("deployment binding ownership changed")
	}
	var old ownership
	if err := json.Unmarshal([]byte(t.Annotations[ownershipAnnotation]), &old); err != nil {
		return fmt.Errorf("missing template ownership ledger")
	}
	if _, exists := old.Applied[contract.ProxyConfigAnnotation]; exists {
		var config map[string]interface{}
		if err := yaml.UnmarshalStrict([]byte(t.Annotations[contract.ProxyConfigAnnotation]), &config); err != nil || config == nil {
			return fmt.Errorf("invalid proxy config annotation")
		}
		if err := restoreProxyConfigFields(config, &old); err != nil {
			return err
		}
		original := map[string]interface{}{}
		before := old.Before[contract.ProxyConfigAnnotation]
		if before != nil {
			if err := yaml.UnmarshalStrict([]byte(*before), &original); err != nil {
				return fmt.Errorf("invalid original proxy config ledger")
			}
		}
		if before != nil && reflect.DeepEqual(config, original) {
			t.Annotations[contract.ProxyConfigAnnotation] = *before
		} else if len(config) == 0 {
			delete(t.Annotations, contract.ProxyConfigAnnotation)
		} else {
			raw, err := json.Marshal(config)
			if err != nil {
				return err
			}
			t.Annotations[contract.ProxyConfigAnnotation] = string(raw)
		}
		delete(old.Applied, contract.ProxyConfigAnnotation)
	}
	for _, key := range []string{contract.UserVolume, contract.UserMount} {
		previous := old.UserVolumes
		if key == contract.UserMount {
			previous = old.UserMounts
		}
		merged, err := mergeEntries(t.Annotations[key], previous, nil)
		if err != nil {
			return err
		}
		if merged == "{}" {
			delete(t.Annotations, key)
		} else {
			t.Annotations[key] = merged
		}
	}
	for key, value := range old.Applied {
		if key == contract.UserVolume || key == contract.UserMount {
			continue
		}
		target := t.Annotations
		if len(key) > 6 && key[:6] == "label:" {
			key = key[6:]
			target = t.Labels
			if target[key] != value {
				continue
			}
			before := old.Before["label:"+key]
			if before == nil {
				delete(target, key)
			} else {
				target[key] = *before
			}
			continue
		}
		if target[key] != value {
			continue
		}
		before := old.Before[key]
		if before == nil {
			delete(target, key)
		} else {
			target[key] = *before
		}
	}
	init := t.Spec.InitContainers[:0]
	for _, v := range t.Spec.InitContainers {
		if containsContainerName(old.Init, v.Name) {
			if !ownedContainer(old.Init, v) {
				return fmt.Errorf("owned init container changed")
			}
		} else {
			init = append(init, v)
		}
	}
	t.Spec.InitContainers = init
	containers := t.Spec.Containers[:0]
	for _, c := range t.Spec.Containers {
		if containsContainerName(old.Containers, c.Name) {
			if !ownedContainer(old.Containers, c) {
				return fmt.Errorf("owned guard helper changed")
			}
		} else {
			containers = append(containers, c)
		}
	}
	t.Spec.Containers = containers
	volumes := t.Spec.Volumes[:0]
	for _, v := range t.Spec.Volumes {
		if containsVolumeName(old.Volumes, v.Name) {
			if !contract.OwnedVolume(old.Volumes, v) {
				return fmt.Errorf("owned volume changed")
			}
		} else {
			volumes = append(volumes, v)
		}
	}
	t.Spec.Volumes = volumes
	delete(t.Annotations, ownershipAnnotation)
	return nil
}

const hashAnnotation = "ioc.cisco.com/configuration-hash"

const ownershipAnnotation = "ioc.cisco.com/owned-template-fields"

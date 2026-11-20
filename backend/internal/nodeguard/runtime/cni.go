// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package runtime

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/nodeguard"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/clientcmd"
)

type CNIConfig struct {
	GuardImage      string          `json:"guardImage"`
	CNIVersion      string          `json:"cniVersion"`
	Name            string          `json:"name"`
	Type            string          `json:"type"`
	Previous        json.RawMessage `json:"prevResult"`
	Kubeconfig      string          `json:"kubeconfig"`
	PrivateKey      string          `json:"privateKey"`
	Namespaces      []string        `json:"namespaces"`
	DNS             []string        `json:"dnsIPs"`
	TransportImages []string        `json:"transportImages"`
	InstallerImages []string        `json:"installerImages"`
}

func runCNI() error {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1024*1024+1))
	if err != nil || len(raw) > 1024*1024 {
		return fmt.Errorf("invalid CNI configuration size")
	}
	var c CNIConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	if !slices.Contains([]string{"0.4.0", "1.0.0", "1.1.0"}, c.CNIVersion) {
		return fmt.Errorf("unsupported CNI version")
	}
	result := func() error {
		if len(c.Previous) == 0 || string(c.Previous) == "null" {
			return fmt.Errorf("node guard must be chained after primary CNI")
		}
		var previous map[string]any
		if err := json.Unmarshal(c.Previous, &previous); err != nil {
			return err
		}
		previous["cniVersion"] = c.CNIVersion
		return json.NewEncoder(os.Stdout).Encode(previous)
	}
	command := os.Getenv("CNI_COMMAND")
	// A dead namespace needs no removal; removing live guard rules on DEL would
	// create a bypass window while sandbox teardown is still in progress.
	if command == "DEL" {
		return nil
	}
	if command == "VERSION" {
		return json.NewEncoder(os.Stdout).Encode(map[string]any{"cniVersion": "1.1.0", "supportedVersions": []string{"0.4.0", "1.0.0", "1.1.0"}})
	}
	// These commands own no disposable allocation: kernel fences survive GC and
	// DEL until the sandbox network namespace is destroyed. STATUS is local;
	// Pod API availability is checked for each selected ADD/CHECK.
	if command == "STATUS" || command == "GC" {
		return nil
	}
	if command != "ADD" && command != "CHECK" {
		return fmt.Errorf("unsupported CNI command")
	}
	args := map[string]string{}
	for _, part := range strings.Split(os.Getenv("CNI_ARGS"), ";") {
		key, value, ok := strings.Cut(part, "=")
		if ok {
			args[key] = value
		}
	}
	namespace := args["K8S_POD_NAMESPACE"]
	if namespace == "" {
		return fmt.Errorf("Kubernetes CNI identity required")
	}
	if !slices.Contains(c.Namespaces, namespace) {
		if command == "CHECK" {
			return nil
		}
		return result()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	rest, err := clientcmd.BuildConfigFromFlags("", c.Kubeconfig)
	if err != nil {
		return err
	}
	rest.Timeout = 10 * time.Second
	client, err := kubernetes.NewForConfig(rest)
	if err != nil {
		return err
	}
	pod, err := client.CoreV1().Pods(namespace).Get(ctx, args["K8S_POD_NAME"], metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("cannot establish guarded Pod identity: %w", err)
	}
	if pod.Annotations[nodeguard.ModeAnnotation] == "" {
		if command == "CHECK" {
			return nil
		}
		return result()
	}
	if args["K8S_POD_UID"] == "" || string(pod.UID) != args["K8S_POD_UID"] {
		return fmt.Errorf("CNI Pod UID mismatch")
	}
	p, err := nodeguard.PodPolicy(*pod, c.DNS, c.TransportImages, c.InstallerImages, c.GuardImage)
	if err != nil {
		return err
	}
	netns := os.Getenv("CNI_NETNS")
	if !filepath.IsAbs(netns) {
		return fmt.Errorf("network namespace must be absolute")
	}
	inode, err := nodeguard.NetNSInode(netns)
	if err != nil {
		return err
	}
	kernel := nodeguard.Kernel{NetNS: netns}
	if command == "CHECK" {
		return kernel.Check(ctx, p)
	}
	if err := kernel.Install(ctx, p); err != nil {
		return err
	}
	// No receipt is emitted until both kernel families and their hook positions
	// are read back successfully. Partial installation cannot release a process.
	key, err := os.ReadFile(c.PrivateKey)
	if err != nil {
		return err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(key)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return fmt.Errorf("invalid node signing seed")
	}
	artifact, err := selfSHA256()
	if err != nil {
		return err
	}
	receipt := nodeguard.Receipt{GuardSHA256: artifact, Version: 1, PodUID: string(pod.UID), Namespace: pod.Namespace, Node: pod.Spec.NodeName, Generation: pod.Annotations[nodeguard.GenerationAnnotation], NetNS: inode, Policy: p}
	token, err := nodeguard.Sign(receipt, ed25519.NewKeyFromSeed(seed))
	if err != nil {
		return err
	}
	patch, _ := json.Marshal(map[string]any{"metadata": map[string]any{"uid": pod.UID, "resourceVersion": pod.ResourceVersion, "annotations": map[string]string{nodeguard.ReceiptAnnotation: token}}})
	if _, err := client.CoreV1().Pods(namespace).Patch(ctx, pod.Name, types.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		return fmt.Errorf("cannot publish node receipt: %w", err)
	}
	return result()
}

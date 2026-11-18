// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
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

type config struct {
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
	var c config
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

func wait() error {
	public, err := base64.StdEncoding.DecodeString(os.Getenv("IOC_NODE_GUARD_PUBLIC_KEY"))
	if err != nil || len(public) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid node public key")
	}
	artifact, err := selfSHA256()
	if err != nil {
		return err
	}
	inode, err := nodeguard.NetNSInode("/proc/self/ns/net")
	if err != nil {
		return err
	}
	for attempts := 0; attempts < 90; attempts++ {
		token, err := os.ReadFile("/run/ioc-node-guard/receipt")
		if err == nil {
			r, err := nodeguard.Decode(strings.TrimSpace(string(token)), public)
			if err == nil && r.GuardSHA256 == artifact && r.PodUID == os.Getenv("POD_UID") && r.Namespace == os.Getenv("POD_NAMESPACE") && r.Node == os.Getenv("POD_NODE") && r.Generation == os.Getenv("POD_GENERATION") && r.NetNS == inode && r.Policy.Mode == os.Getenv("IOC_NODE_GUARD_MODE") {
				return nil
			}
		}
		time.Sleep(time.Second)
	}
	return fmt.Errorf("node containment proof unavailable; application remains stopped")
}
func main() {
	var err error
	if len(os.Args) >= 2 && os.Args[1] == "rules" {
		var p nodeguard.Policy
		err = json.NewDecoder(os.Stdin).Decode(&p)
		if err == nil {
			var rules string
			rules, err = p.Rules(len(os.Args) == 3 && os.Args[2] == "ipv6")
			if err == nil {
				fmt.Print(rules)
			}
		}
	} else if len(os.Args) == 2 && os.Args[1] == "status" {
		err = nodeguard.TransportReady()
	} else if len(os.Args) == 2 && os.Args[1] == "serve" {
		err = serveGuard()
	} else if len(os.Args) >= 3 && os.Args[1] == "supervise" {
		err = supervise(os.Args[2:])
	} else if len(os.Args) == 3 && os.Args[1] == "gate" {
		err = (nodeguard.Kernel{}).SetGate(context.Background(), os.Args[2] == "open")
	} else if len(os.Args) == 2 && os.Args[1] == "wait" {
		err = wait()
	} else {
		err = runCNI()
	}
	if err != nil {
		if os.Getenv("CNI_COMMAND") != "" {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"cniVersion": "1.0.0", "code": 100, "msg": "node containment failed", "details": err.Error()})
		} else {
			fmt.Fprintln(os.Stderr, err)
		}
		os.Exit(1)
	}
}

func selfSHA256() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package native

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"

	kube "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common/kube"
)

func Exec(ctx context.Context, config *rest.Config, kubeClient kubernetes.Interface, pod corev1.Pod, input []byte, args []string) ([]byte, error) {
	if config == nil || kubeClient == nil || pod.UID == "" || pod.Labels[kube.OwnerLabel] == "" || pod.Labels["ioc.cisco.com/openshell-role"] != "client" || len(input) > OutputLimit || len(args) != 2 || args[0] != "python3" || args[1] != Script {
		return nil, errors.New("trusted OpenShell client unavailable")
	}
	command := []string{"python3", "-c", Script}
	request := kubeClient.CoreV1().RESTClient().Post().Resource("pods").Namespace(pod.Namespace).Name(pod.Name).SubResource("exec").VersionedParams(&corev1.PodExecOptions{Container: "ioc-openshell-client", Command: command, Stdin: true, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	executor, err := remotecommand.NewSPDYExecutor(config, "POST", request.URL())
	if err != nil {
		return nil, errors.New("OpenShell administrative connection unavailable")
	}
	output := &boundedBuffer{limit: OutputLimit}
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: bytes.NewReader(input), Stdout: output, Stderr: io.Discard}); err != nil {
		return nil, errors.New("OpenShell native operation failed")
	}
	return output.Bytes(), nil
}

type boundedBuffer struct {
	bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(raw []byte) (int, error) {
	if len(raw) > b.limit-b.Len() {
		return 0, fmt.Errorf("proxy admin response exceeds limit")
	}
	return b.Buffer.Write(raw)
}

// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

// diagnose evaluates production qualification predicates against saved real xDS.
// It does not change a runtime or confer qualification.
package application

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/routing"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/common"
	envoy "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/operator/envoy/qualification"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimegate"
	"sigs.k8s.io/yaml"
)

func Main() {
	if len(os.Args) >= 2 && os.Args[1] == "--live" {
		timeout := time.Second
		if len(os.Args) >= 3 {
			var e error
			timeout, e = time.ParseDuration(os.Args[2])
			if e != nil {
				panic(e)
			}
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		profile, e := os.ReadFile("/etc/sidecar/profile/sidecar-spec.yaml")
		if e != nil {
			panic(e)
		}
		var spec routing.SidecarSpec
		if e = yaml.UnmarshalStrict(profile, &spec); e != nil {
			panic(e)
		}
		activation, e := os.ReadFile("/etc/sidecar/profile/activation-kubernetes.json")
		if e != nil {
			panic(e)
		}
		var gate runtimegate.KubernetesConfig
		if e = json.Unmarshal(activation, &gate); e != nil {
			panic(e)
		}
		generation, e := os.ReadFile("/etc/sidecar/pod/hash")
		if e != nil {
			panic(e)
		}
		namespace, e := os.ReadFile("/etc/sidecar/pod/namespace")
		if e != nil {
			panic(e)
		}
		request, e := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:15000/config_dump", nil)
		if e != nil {
			panic(e)
		}
		client := &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: len(os.Args) < 4}}
		start := time.Now()
		response, e := client.Do(request)
		if e != nil {
			panic(e)
		}
		defer response.Body.Close()
		dump, e := io.ReadAll(io.LimitReader(response.Body, 8*1024*1024+1))
		if e != nil {
			fmt.Printf("readerror=%v status=%d bytes=%d elapsed=%s timeout=%s headers=%v transfer=%v contentLength=%d close=%v\n", e, response.StatusCode, len(dump), time.Since(start), timeout, response.Header, response.TransferEncoding, response.ContentLength, response.Close)
			os.Exit(2)
		}
		binding := os.Getenv("IOC_NODE_GUARD_BINDING")
		fmt.Printf("uid=%d binding=%q generationMatch=%v namespaceMatch=%v bindingMatch=%v uidPresent=%v epochPresent=%v specMediation=%v outbound=%v unmatched=%q status=%d bytes=%d elapsed=%s filters=%v egress=%v runtime=%v\n", os.Getuid(), binding, gate.Generation == string(generation), gate.Namespace == string(namespace), gate.Binding == binding, gate.BindingUID != "", gate.Epoch != "", spec.Mediation != nil, spec.Mediation.Outbound != nil, spec.Mediation.Outbound.UnmatchedAction, response.StatusCode, len(dump), time.Since(start), qualification.ValidFilterChains(dump, binding, envoy.RequiresInboundTLS(spec)), qualification.ValidEgressContainment(dump, binding), qualification.ValidRuntimeGateDump(dump, gate, common.Hash(profile)))
		return
	}

	if len(os.Args) != 5 {
		panic("usage: diagnose DUMP PROFILE ACTIVATION BINDING")
	}
	dump, e := os.ReadFile(os.Args[1])
	if e != nil {
		panic(e)
	}
	profile, e := os.ReadFile(os.Args[2])
	if e != nil {
		panic(e)
	}
	a, e := os.ReadFile(os.Args[3])
	if e != nil {
		panic(e)
	}
	var gate runtimegate.KubernetesConfig
	if e = json.Unmarshal(a, &gate); e != nil {
		panic(e)
	}
	var spec routing.SidecarSpec
	if e = yaml.UnmarshalStrict(profile, &spec); e != nil {
		panic(e)
	}
	fmt.Printf("mediation=%v outbound=%v unmatched=%q\n", spec.Mediation != nil, spec.Mediation != nil && spec.Mediation.Outbound != nil, spec.Mediation.Outbound.UnmatchedAction)
	fmt.Printf("filters=%v egress=%v runtime=%v inboundTLS=%v\n", qualification.ValidFilterChains(dump, os.Args[4], envoy.RequiresInboundTLS(spec)), qualification.ValidEgressContainment(dump, os.Args[4]), qualification.ValidRuntimeGateDump(dump, gate, common.Hash(profile)), envoy.RequiresInboundTLS(spec))
}

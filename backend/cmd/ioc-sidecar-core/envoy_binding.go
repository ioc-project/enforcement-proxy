// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

//go:build envoy

package main

import (
	"context"
	"fmt"
	pluginconfig "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-sidecar-core/config"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/cmd/ioc-sidecar-core/internal/host"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/activity"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/auditdelivery"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/logging"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	envoyapi "github.com/envoyproxy/envoy/contrib/golang/common/go/api"
	envoyhttp "github.com/envoyproxy/envoy/contrib/golang/filters/http/source/go/pkg/http"
	"google.golang.org/protobuf/types/known/anypb"
	"log/slog"
	"os"
)

const pluginName = "ioc_sidecar_core"

func init() {
	envoyhttp.RegisterHttpFilterFactoryAndConfigParser(pluginName, configFactory, &configParser{})
}

// main is required by Go's c-shared build mode; Envoy loads the registration
// symbols from the resulting shared object.
func main() {}

type parsedConfig struct {
	filterConfig envoy.Config
	resources    *host.Resources
	localBinding bool
}

// Destroy releases resources created while parsing this Envoy configuration.
// Envoy calls it when the configuration is removed or replaced.
func (c *parsedConfig) Destroy() {
	if err := c.resources.Close(); err != nil {
		slog.Error("sidecar configuration resource close failed", "error", err)
	}
}

type configParser struct{}

func (configParser) Parse(any *anypb.Any, callbacks envoyapi.ConfigCallbackHandler) (_ interface{}, err error) {
	logger, err := logging.FromEnv(os.Stderr, os.Getenv)
	if err != nil {
		return nil, err
	}
	slog.SetDefault(logger)
	plugin, err := pluginconfig.Parse(any)
	if err != nil {
		return nil, err
	}
	activation, err := host.ActivationGate(plugin)
	if err != nil {
		return nil, err
	}
	var activationCloser interface{ Close() error }
	if closer, ok := activation.(interface{ Close() error }); ok {
		activationCloser = closer
		defer func() {
			if err != nil {
				_ = closer.Close()
			}
		}()
	}
	routes, err := envoy.ReadBoundRouteTable(plugin.SpecPath, plugin.Direction, plugin.SpecSHA256)
	if err != nil {
		return nil, err
	}
	runtime, err := runtimeconfig.FromEnv(os.Getenv)
	if err != nil {
		return nil, err
	}
	for _, route := range routes.Routes {
		if route.SourceMode == "istio_local_workload" && (!plugin.LocalWorkloadBinding || plugin.Direction != "outbound") {
			return nil, fmt.Errorf("local workload routes require protected outbound binding")
		}
	}
	var producer *activity.Producer
	var boundary *mediation.Boundary
	for _, route := range routes.Routes {
		if route.ActivityProfile == "boundary" && runtime.Boundary == nil {
			return nil, fmt.Errorf("boundary route requires BOUNDARY_ACTIVITY_ENABLED and Collector configuration")
		}
	}
	if runtime.Boundary != nil {
		cfg := runtime.Boundary
		producer, err = activity.New(cfg.Publisher)
		if err != nil {
			return nil, err
		}
		defer func() {
			if err != nil {
				_ = producer.Close()
			}
		}()
		boundary, err = mediation.NewBoundary(producer, cfg.HoldBudget, cfg.ExportBudget, cfg.DecisionReserve, cfg.MaxConcurrent)
		if err != nil {
			return nil, err
		}
	}
	var responsePolicy *envoy.ResponsePolicy
	if runtime.A2AResponseEnabled {
		responsePolicy, err = envoy.NewResponsePolicy(runtime.ResponseHoldTimeout, runtime.ResponseMaxConcurrent)
		if err != nil {
			return nil, err
		}
	}
	client, err := cf.Dial(context.Background(), runtime.CF)
	if err != nil {
		slog.Warn("CF unavailable during sidecar startup; mediation will apply the configured failure posture until it recovers", "error", err)
		client = cf.NewRetryingClient(runtime.CF)
	}
	deliveryMetrics := host.NewDeliveryMetricsGate(envoyDeliveryMetrics{dropped: callbacks.DefineCounterMetric("ioc.audit_cfn_dropped_total"), deliveryFailures: callbacks.DefineCounterMetric("ioc.audit_cfn_delivery_failures_total"), queueDepth: callbacks.DefineGaugeMetric("ioc.audit_cfn_queue_depth"), queueCapacity: callbacks.DefineGaugeMetric("ioc.audit_cfn_queue_capacity"), reachable: callbacks.DefineGaugeMetric("ioc.audit_cfn_reachable")})
	delivery, deliveryErr := auditdelivery.New(context.Background(), client.(cf.AuditClient), runtime.AuditQueueCapacity, runtime.AuditRPCTimeout, deliveryMetrics)
	if deliveryErr != nil {
		return nil, deliveryErr
	}
	defer func() {
		if err != nil {
			_ = delivery.Close()
		}
	}()
	return &parsedConfig{
		localBinding: plugin.LocalWorkloadBinding,
		filterConfig: envoy.Config{ResponseEnabled: runtime.A2AResponseEnabled, ResponsePolicy: responsePolicy, ActiveSpanBridge: plugin.ActiveSpanBridge, Routes: routes, MaxBodyBytes: runtime.MaxMediatedBodyBytes, DecisionTimeout: runtime.CF.Timeout, Mediation: mediationService(client, delivery, runtime.Capture, runtime.FailurePosture), Boundary: boundary, ActivationGate: activation},
		resources:    &host.Resources{Activation: activationCloser, Client: client, AuditDelivery: delivery, Publisher: producer, BeforeClose: deliveryMetrics.Disable},
	}, nil
}

type envoyDeliveryMetrics struct {
	dropped          envoyapi.CounterMetric
	deliveryFailures envoyapi.CounterMetric
	queueDepth       envoyapi.GaugeMetric
	queueCapacity    envoyapi.GaugeMetric
	reachable        envoyapi.GaugeMetric
}

func (m envoyDeliveryMetrics) Reachable(value bool) {
	var state uint64
	if value {
		state = 1
	}
	m.reachable.Record(state)
}

func (m envoyDeliveryMetrics) Dropped(n int64) { m.dropped.Increment(n) }

func (m envoyDeliveryMetrics) DeliveryFailure() { m.deliveryFailures.Increment(1) }

func (m envoyDeliveryMetrics) QueueDepth(n int64) {
	if n < 0 {
		n = 0
	}
	m.queueDepth.Record(uint64(n))
}

func (m envoyDeliveryMetrics) QueueCapacity(n int64) {
	if n < 0 {
		n = 0
	}
	m.queueCapacity.Record(uint64(n))
}

func (configParser) Merge(_, child interface{}) interface{} { return child }

func mediationService(client cf.Client, store mediation.Store, capture mediation.CapturePolicy, failurePosture mediation.FailurePosture) mediation.Service {
	return mediation.Service{CF: client, Store: store, Capture: capture, FailurePosture: failurePosture}
}

func configFactory(config interface{}, callbacks envoyapi.FilterCallbackHandler) envoyapi.StreamFilter {
	parsed, ok := config.(*parsedConfig)
	if !ok || parsed == nil {
		return &rejectFilter{callbacks: callbacks}
	}
	return &streamFilter{inner: envoy.NewHTTPFilter(parsed.filterConfig, envoyCallbacks{callbacks: callbacks, localBinding: parsed.localBinding}), callbacks: callbacks}
}

type streamFilter struct {
	inner     *envoy.HTTPFilter
	callbacks envoyapi.FilterCallbackHandler
}

func (f *streamFilter) DecodeHeaders(headers envoyapi.RequestHeaderMap, endStream bool) envoyapi.StatusType {
	// Resolve on the Envoy worker, before launching asynchronous mediation.
	// The supported chain has no routing mutation after this envoy.
	f.callbacks.RefreshRouteCache()
	return envoyStatus(f.inner.DecodeHeaders(requestHeaders{headers}, endStream))
}

func (f *streamFilter) DecodeData(buffer envoyapi.BufferInstance, endStream bool) envoyapi.StatusType {
	return envoyStatus(f.inner.DecodeData([]byte(buffer.String()), endStream))
}

func (f *streamFilter) DecodeTrailers(envoyapi.RequestTrailerMap) envoyapi.StatusType {
	return envoyStatus(f.inner.DecodeTrailers())
}

func (f *streamFilter) EncodeHeaders(headers envoyapi.ResponseHeaderMap, endStream bool) envoyapi.StatusType {
	if endStream {
		f.completeUpstreamResponse()
	}
	return envoyStatus(f.inner.EncodeHeaders(responseHeaders{headers}, endStream))
}

func (f *streamFilter) EncodeData(buffer envoyapi.BufferInstance, endStream bool) envoyapi.StatusType {
	if endStream {
		f.completeUpstreamResponse()
	}
	return envoyStatus(f.inner.EncodeData([]byte(buffer.String()), endStream))
}

func (f *streamFilter) EncodeTrailers(envoyapi.ResponseTrailerMap) envoyapi.StatusType {
	f.completeUpstreamResponse()
	return envoyStatus(f.inner.EncodeTrailers())
}

// completeUpstreamResponse distinguishes a response emitted by an upstream
// peer from a router-generated local response. The router sets via_upstream
// only after receiving upstream response headers; an upstream remote address
// merely proves connection establishment and is also present on resets/timeouts.
// This is checked only at response end-of-stream, so partial responses do not
// establish completion. Missing/unknown provenance conservatively stays attempted.
func (f *streamFilter) completeUpstreamResponse() {
	if details, ok := f.callbacks.StreamInfo().ResponseCodeDetails(); ok && details == "via_upstream" {
		f.inner.CompleteUpstreamResponse()
	}
}

func (*streamFilter) OnLog(envoyapi.RequestHeaderMap, envoyapi.RequestTrailerMap, envoyapi.ResponseHeaderMap, envoyapi.ResponseTrailerMap) {
}

func (*streamFilter) OnLogDownstreamStart(envoyapi.RequestHeaderMap) {}

func (*streamFilter) OnLogDownstreamPeriodic(envoyapi.RequestHeaderMap, envoyapi.RequestTrailerMap, envoyapi.ResponseHeaderMap, envoyapi.ResponseTrailerMap) {
}

func (f *streamFilter) OnStreamComplete() { f.inner.OnStreamComplete() }

func (f *streamFilter) OnDestroy(envoyapi.DestroyReason) { f.inner.OnDestroy() }

type requestHeaders struct{ envoyapi.RequestHeaderMap }

func (h requestHeaders) Get(key string) string { value, _ := h.RequestHeaderMap.Get(key); return value }

func (h requestHeaders) Set(key, value string) { h.RequestHeaderMap.Set(key, value) }

func (h requestHeaders) Del(key string) { h.RequestHeaderMap.Del(key) }

type responseHeaders struct{ envoyapi.ResponseHeaderMap }

func (h responseHeaders) Get(key string) string { v, _ := h.ResponseHeaderMap.Get(key); return v }
func (h responseHeaders) Set(key, value string) { h.ResponseHeaderMap.Set(key, value) }
func (h responseHeaders) Del(key string)        { h.ResponseHeaderMap.Del(key) }

type envoyCallbacks struct {
	localBinding bool
	callbacks    envoyapi.FilterCallbackHandler
}

func (c envoyCallbacks) Continue() {
	decoder := c.callbacks.DecoderFilterCallbacks()
	defer decoder.RecoverPanic()
	decoder.Continue(envoyapi.Continue)
}

func (c envoyCallbacks) ContinueResponse() {
	encoder := c.callbacks.EncoderFilterCallbacks()
	defer encoder.RecoverPanic()
	encoder.Continue(envoyapi.Continue)
}
func (c envoyCallbacks) SendResponseReply(status int, body string) {
	encoder := c.callbacks.EncoderFilterCallbacks()
	defer encoder.RecoverPanic()
	encoder.SendLocalReply(status, body, map[string][]string{"content-type": {"application/json"}}, 0, pluginName+"_response")
}

func (c envoyCallbacks) PeerInfo() envoy.PeerInfo {
	if c.localBinding {
		return host.ReadLocalPeerInfo(c.callbacks, envoy.LocalIdentityReader{BindingPath: "/etc/sidecar/profile/local-workload.json", UIDPath: "/etc/sidecar/pod/uid", NamespacePath: "/etc/sidecar/pod/namespace", HashPath: "/etc/sidecar/pod/hash"})
	}
	return host.ReadPeerInfo(c.callbacks)
}

func (c envoyCallbacks) SendLocalReply(status int, body string) {
	decoder := c.callbacks.DecoderFilterCallbacks()
	defer decoder.RecoverPanic()
	decoder.SendLocalReply(status, body, nil, 0, pluginName)
}

func envoyStatus(status envoy.Status) envoyapi.StatusType {
	switch status {
	case envoy.StopAndBufferWatermark:
		return envoyapi.StopAndBufferWatermark
	case envoy.StopAndBuffer:
		return envoyapi.StopAndBuffer
	case envoy.Running:
		return envoyapi.Running
	default:
		return envoyapi.Continue
	}
}

type rejectFilter struct {
	callbacks envoyapi.FilterCallbackHandler
}

func (f *rejectFilter) DecodeHeaders(_ envoyapi.RequestHeaderMap, _ bool) envoyapi.StatusType {
	f.callbacks.DecoderFilterCallbacks().SendLocalReply(503, "invalid enforcement filter configuration\n", nil, 0, pluginName)
	return envoyapi.Running
}

func (*rejectFilter) DecodeData(envoyapi.BufferInstance, bool) envoyapi.StatusType {
	return envoyapi.Continue
}

func (*rejectFilter) DecodeTrailers(envoyapi.RequestTrailerMap) envoyapi.StatusType {
	return envoyapi.Continue
}

func (*rejectFilter) EncodeHeaders(envoyapi.ResponseHeaderMap, bool) envoyapi.StatusType {
	return envoyapi.Continue
}

func (*rejectFilter) EncodeData(envoyapi.BufferInstance, bool) envoyapi.StatusType {
	return envoyapi.Continue
}

func (*rejectFilter) EncodeTrailers(envoyapi.ResponseTrailerMap) envoyapi.StatusType {
	return envoyapi.Continue
}

func (*rejectFilter) OnLog(envoyapi.RequestHeaderMap, envoyapi.RequestTrailerMap, envoyapi.ResponseHeaderMap, envoyapi.ResponseTrailerMap) {
}

func (*rejectFilter) OnLogDownstreamStart(envoyapi.RequestHeaderMap) {}

func (*rejectFilter) OnLogDownstreamPeriodic(envoyapi.RequestHeaderMap, envoyapi.RequestTrailerMap, envoyapi.ResponseHeaderMap, envoyapi.ResponseTrailerMap) {
}

func (*rejectFilter) OnStreamComplete() {}

func (*rejectFilter) OnDestroy(envoyapi.DestroyReason) {}

// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package envoy

import "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/adapters/envoy/routing"

type PluginReference = routing.PluginReference
type SidecarSpec = routing.SidecarSpec
type MediationSpec = routing.MediationSpec
type DirectionSpec = routing.DirectionSpec
type RouteTable = routing.RouteTable
type Route = routing.Route
type ControlRoute = routing.ControlRoute
type PeerInfo = routing.PeerInfo
type WorkloadIdentity = routing.WorkloadIdentity
type LocalWorkloadBinding = routing.LocalWorkloadBinding
type LocalIdentityReader = routing.LocalIdentityReader

func ParsePluginReference(raw []byte) (PluginReference, error) {
	return routing.ParsePluginReference(raw)
}
func ReadRouteTable(path, direction string) (RouteTable, error) {
	return routing.ReadRouteTable(path, direction)
}
func ReadBoundRouteTable(path, direction, digest string) (RouteTable, error) {
	return routing.ReadBoundRouteTable(path, direction, digest)
}

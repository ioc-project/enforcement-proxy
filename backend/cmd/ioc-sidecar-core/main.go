// Package main is the Envoy Go filter module boundary. The binding remains
// deliberately thin: it delegates mediation to internal/core/mediation so the
// standalone, supervisor and Envoy flavors share exactly one enforcement loop.
package main

import "C"

import "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/filter"

// Keep the shared-library module linked to the transport-neutral Envoy adapter.
// The concrete Envoy ABI binding is supplied by the documented Envoy build
// environment; it must call filter.Filter rather than duplicate mediation.
var _ = filter.Filter{}

func main() {}

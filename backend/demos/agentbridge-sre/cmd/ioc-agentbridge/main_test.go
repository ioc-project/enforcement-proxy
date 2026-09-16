//go:build demo

package main

import "testing"

func TestConfiguredDestinationsKeepPhysicalSLIMName(t *testing.T) {
	values := map[string]string{
		"SLIM_DESTINATION": "acme/prod/remediation",
		"CF_DESTINATION":   "beneficiary-agent",
	}
	slimDestination, policyDestination := configuredDestinations(func(key string) string { return values[key] })
	if slimDestination != "acme/prod/remediation" {
		t.Fatalf("SLIM destination = %q", slimDestination)
	}
	if policyDestination != "beneficiary-agent" {
		t.Fatalf("policy destination = %q", policyDestination)
	}
}

func TestConfiguredDestinationsDefaultPolicyTargetToPhysicalName(t *testing.T) {
	slimDestination, policyDestination := configuredDestinations(func(key string) string {
		if key == "SLIM_DESTINATION" {
			return "acme/prod/remediation"
		}
		return ""
	})
	if policyDestination != slimDestination {
		t.Fatalf("policy destination = %q, want %q", policyDestination, slimDestination)
	}
}

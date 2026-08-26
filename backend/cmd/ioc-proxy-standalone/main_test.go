package main

import "testing"

func TestStandaloneConfigRejectsMissingRequiredValues(t *testing.T) {
	base := map[string]string{
		"CF_ENFORCEMENT_ADDRESS": "cfn:9003",
		"UPSTREAM_URL":           "http://mas:8080",
		"MAS_ID":                 "mas",
		"SOURCE_AGENT_ID":        "source",
		"DESTINATION_AGENT_ID":   "destination",
		"MEDIATED_HTTP_PATHS":    "/message:send",
		"MEDIATION_ITEM_KIND":    "a2a-message",
	}
	for _, missing := range []string{"CF_ENFORCEMENT_ADDRESS", "UPSTREAM_URL", "MAS_ID", "SOURCE_AGENT_ID", "DESTINATION_AGENT_ID", "MEDIATED_HTTP_PATHS", "MEDIATION_ITEM_KIND"} {
		t.Run(missing, func(t *testing.T) {
			values := make(map[string]string, len(base))
			for k, v := range base {
				values[k] = v
			}
			delete(values, missing)
			if _, err := standaloneConfigFrom(func(k string) string { return values[k] }); err == nil {
				t.Fatalf("expected missing %s to fail", missing)
			}
		})
	}
}

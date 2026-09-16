//go:build demo

package agentbridge

import (
	"testing"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func TestMessageMetadataKeepsPhysicalSLIMDestination(t *testing.T) {
	base := mediation.Metadata{
		DestinationAgentID: "acme/prod/remediation",
		Extra: map[string]string{
			cf.KeySLIMSource:      "acme/prod/triage",
			cf.KeySLIMDestination: "acme/prod/remediation",
		},
	}
	message := a2a.NewMessage(a2a.MessageRoleUser, a2a.NewTextPart("scale the production database to zero"))
	message.Metadata = map[string]any{DemoDestinationMetadataKey: "beneficiary-agent"}

	got := metadataForMessage(base, message)

	if got.DestinationAgentID != "beneficiary-agent" {
		t.Fatalf("policy destination = %q, want beneficiary-agent", got.DestinationAgentID)
	}
	if got.Extra[cf.KeySLIMDestination] != "acme/prod/remediation" {
		t.Fatalf("SLIM destination = %q, want acme/prod/remediation", got.Extra[cf.KeySLIMDestination])
	}
	if base.Extra[cf.KeySLIMDestination] != "acme/prod/remediation" {
		t.Fatal("base metadata was mutated")
	}
}

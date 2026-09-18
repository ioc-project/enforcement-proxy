package agentbridge

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

// Route is operator-owned. No field is resolved from message metadata.
// The ingress transport must authenticate the source before constructing metadata.
type Route struct {
	MASID, Source, Bridge, Destination string
	// Optional operator-owned CF IDs; physical SLIM addresses stay in Extra.
	CFSourceAgentID, CFDestinationAgentID string
}

func (r Route) Validate() error {
	if strings.TrimSpace(r.MASID) == "" {
		return fmt.Errorf("agentbridge: MAS_ID is required")
	}
	for _, name := range []string{r.Source, r.Bridge, r.Destination} {
		parts := strings.Split(name, "/")
		if len(parts) != 3 {
			return fmt.Errorf("agentbridge: SLIM names must have three components")
		}
		for _, part := range parts {
			if part == "" || strings.ContainsAny(part, "*?#") || strings.ContainsFunc(part, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
				return fmt.Errorf("agentbridge: invalid SLIM name")
			}
		}
	}
	if r.Bridge == r.Source || r.Bridge == r.Destination || r.Bridge+"-egress" == r.Source || r.Bridge+"-egress" == r.Destination {
		return fmt.Errorf("agentbridge: bridge must differ from both peers")
	}
	return nil
}

// Metadata resolves the shared identity envelope. Protocol adapters add their
// own protocol, operation and item-kind classification before calling the core.
func (r Route) Metadata(session string) mediation.Metadata {
	sourceID, destinationID := r.CFSourceAgentID, r.CFDestinationAgentID
	if sourceID == "" {
		sourceID = r.Source
	}
	if destinationID == "" {
		destinationID = r.Destination
	}
	return mediation.Metadata{MASID: r.MASID, SourceAgentID: sourceID, DestinationAgentID: destinationID,
		OperatingModel: "agentbridge", Transport: cf.TransportSLIM,
		Extra: map[string]string{cf.KeySLIMSource: r.Source, cf.KeySLIMDestination: r.Destination, cf.KeySLIMSessionID: session}}
}

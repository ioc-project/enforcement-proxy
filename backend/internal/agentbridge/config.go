// Package agentbridge adapts A2A submissions to the shared mediation core.
package agentbridge

import (
	"fmt"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/mediation"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/sidecar"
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

func (r Route) metadata(session string) mediation.Metadata {
	sourceID, destinationID := r.CFSourceAgentID, r.CFDestinationAgentID
	if sourceID == "" {
		sourceID = r.Source
	}
	if destinationID == "" {
		destinationID = r.Destination
	}
	return mediation.Metadata{MASID: r.MASID, SourceAgentID: sourceID, DestinationAgentID: destinationID,
		Protocol: "a2a", Route: "SendMessage", ItemKind: "a2a.message", OperatingModel: "agentbridge", Transport: cf.TransportSLIM,
		Extra: map[string]string{cf.KeyItemKind: cf.ItemKindL9Message, cf.KeySLIMSource: r.Source, cf.KeySLIMDestination: r.Destination, cf.KeySLIMSessionID: session}}
}

type Config struct {
	Route                                             Route
	Endpoint, SourceSecretFile, DestinationSecretFile string
	AllowPlaintext, RequireMLS                        bool
	RequestTimeout                                    time.Duration
	Runtime                                           sidecar.RuntimeConfig
}

func ConfigFromEnv(getenv func(string) string) (Config, error) {
	value := func(key string) string { return strings.TrimSpace(getenv(key)) }
	masID, masFile := value("MAS_ID"), value("MAS_ID_FILE")
	if masID != "" && masFile != "" {
		return Config{}, fmt.Errorf("agentbridge: set only one of MAS_ID or MAS_ID_FILE")
	}
	if masFile != "" {
		data, err := os.ReadFile(masFile)
		if err != nil {
			return Config{}, fmt.Errorf("agentbridge: read MAS_ID_FILE: %w", err)
		}
		masID = strings.TrimSpace(string(data))
	}
	c := Config{Route: Route{MASID: masID, CFSourceAgentID: value("CF_SOURCE_AGENT_ID"), CFDestinationAgentID: value("CF_DESTINATION_AGENT_ID"), Source: value("SLIM_SOURCE"), Bridge: value("SLIM_BRIDGE"), Destination: value("SLIM_DESTINATION")}, Endpoint: value("SLIM_URL"), SourceSecretFile: value("SLIM_SOURCE_SECRET_FILE"), DestinationSecretFile: value("SLIM_DESTINATION_SECRET_FILE"), RequestTimeout: 90 * time.Second}
	if err := c.Route.Validate(); err != nil {
		return Config{}, err
	}
	if value("SLIM_SOURCE_BINDING") != "" || value("SLIM_SHARED_SECRET_FILE") != "" {
		return Config{}, fmt.Errorf("agentbridge: deployment binding and shared ingress/egress credentials are unsupported; configure separate source and destination secrets")
	}
	if c.SourceSecretFile == "" || c.DestinationSecretFile == "" || c.SourceSecretFile == c.DestinationSecretFile {
		return Config{}, fmt.Errorf("agentbridge: distinct SLIM_SOURCE_SECRET_FILE and SLIM_DESTINATION_SECRET_FILE are required")
	}
	if raw := value("SLIM_ALLOW_PLAINTEXT"); raw != "" && raw != "true" && raw != "false" {
		return Config{}, fmt.Errorf("agentbridge: invalid SLIM_ALLOW_PLAINTEXT")
	}
	c.AllowPlaintext = value("SLIM_ALLOW_PLAINTEXT") == "true"
	c.RequireMLS = true
	if raw := value("SLIM_REQUIRE_MLS"); raw != "" {
		if raw != "true" && raw != "false" {
			return Config{}, fmt.Errorf("agentbridge: invalid SLIM_REQUIRE_MLS")
		}
		c.RequireMLS = raw == "true"
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "http" && u.Scheme != "https") {
		return Config{}, fmt.Errorf("agentbridge: SLIM_URL must be an HTTP(S) endpoint")
	}
	if u.Scheme == "http" && !c.AllowPlaintext {
		return Config{}, fmt.Errorf("agentbridge: HTTP SLIM requires explicit SLIM_ALLOW_PLAINTEXT=true")
	}
	if raw := value("AGENTBRIDGE_REQUEST_TIMEOUT"); raw != "" {
		c.RequestTimeout, err = time.ParseDuration(raw)
		if err != nil || c.RequestTimeout <= 0 {
			return Config{}, fmt.Errorf("agentbridge: invalid AGENTBRIDGE_REQUEST_TIMEOUT")
		}
	}
	c.Runtime, err = sidecar.RuntimeConfigFromEnv(getenv)
	if err != nil {
		return Config{}, err
	}
	return c, nil
}

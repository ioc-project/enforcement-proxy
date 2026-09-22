// Package agentbridge defines shared relay configuration and operator-owned routes.
package agentbridge

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/runtimeconfig"
)

type Config struct {
	Protocol                                string
	Route                                   Route
	Endpoint                                string
	SourceSecretFile, DestinationSecretFile string
	AllowPlaintext, RequireMLS              bool
	RequestTimeout                          time.Duration
	Runtime                                 runtimeconfig.Config
}

func ConfigFromEnv(getenv func(string) string) (Config, error) {
	value := func(key string) string { return strings.TrimSpace(getenv(key)) }
	protocol := value("AGENTBRIDGE_PROTOCOL")
	if protocol == "" {
		protocol = "a2a"
	}
	if protocol != "a2a" && protocol != "mcp" {
		return Config{}, fmt.Errorf("agentbridge: AGENTBRIDGE_PROTOCOL must be a2a or mcp")
	}
	c := Config{
		Protocol: protocol,
		Route: Route{
			MASID:                value("MAS_ID"),
			CFSourceAgentID:      value("CF_SOURCE_AGENT_ID"),
			CFDestinationAgentID: value("CF_DESTINATION_AGENT_ID"),
			Source:               value("SLIM_SOURCE"),
			Bridge:               value("SLIM_BRIDGE"),
			Destination:          value("SLIM_DESTINATION"),
		},
		SourceSecretFile:      value("SLIM_SOURCE_SECRET_FILE"),
		DestinationSecretFile: value("SLIM_DESTINATION_SECRET_FILE"),
		RequestTimeout:        90 * time.Second,
	}
	if err := c.Route.Validate(); err != nil {
		return Config{}, err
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
	var err error
	c.Endpoint, err = parseSLIMEndpoint("SLIM_URL", value("SLIM_URL"), c.AllowPlaintext)
	if err != nil {
		return Config{}, err
	}
	if raw := value("AGENTBRIDGE_REQUEST_TIMEOUT"); raw != "" {
		c.RequestTimeout, err = time.ParseDuration(raw)
		if err != nil || c.RequestTimeout <= 0 {
			return Config{}, fmt.Errorf("agentbridge: invalid AGENTBRIDGE_REQUEST_TIMEOUT")
		}
	}
	c.Runtime, err = runtimeconfig.FromEnv(getenv)
	if err != nil {
		return Config{}, err
	}
	return c, nil
}

func parseSLIMEndpoint(key, raw string, allowPlaintext bool) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("agentbridge: %s must be an HTTP(S) endpoint", key)
	}
	if u.Scheme == "http" && !allowPlaintext {
		return "", fmt.Errorf("agentbridge: %s requires explicit SLIM_ALLOW_PLAINTEXT=true for HTTP", key)
	}
	return raw, nil
}

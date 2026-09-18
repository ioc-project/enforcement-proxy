package agentbridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

func validEnv() map[string]string {
	return map[string]string{"MAS_ID": "mas", "SLIM_SOURCE": "org/ns/source", "SLIM_BRIDGE": "org/ns/bridge", "SLIM_DESTINATION": "org/ns/destination", "SLIM_INGRESS_URL": "https://slim.example:46357", "SLIM_EGRESS_URL": "https://slim.example:46357", "SLIM_SOURCE_SECRET_FILE": "/run/secrets/source", "SLIM_DESTINATION_SECRET_FILE": "/run/secrets/destination", "CF_ENFORCEMENT_ADDRESS": "localhost:50051", "AUDIT_JOURNAL_ADDRESS": "localhost:50052", "AUDIT_JOURNAL_ALLOW_INSECURE_LOCAL": "true", "MAX_MEDIATED_BODY_BYTES": "1048576", "AUDIT_CAPTURE_MAX_BYTES": "4096", "AUDIT_REDACT_PATTERNS": "[]"}
}

func TestProtocolSelection(t *testing.T) {
	for _, protocol := range []string{"", "a2a", "mcp", "unknown"} {
		env := validEnv()
		env["AGENTBRIDGE_PROTOCOL"] = protocol
		c, err := ConfigFromEnv(func(k string) string { return env[k] })
		if protocol == "unknown" {
			if err == nil {
				t.Fatal("unknown protocol accepted")
			}
			continue
		}
		want := protocol
		if want == "" {
			want = "a2a"
		}
		if err != nil || c.Protocol != want {
			t.Fatalf("protocol=%q config=%+v err=%v", protocol, c, err)
		}
	}
}
func TestConfigRejectsUnsafeOrIncompleteRoutes(t *testing.T) {
	for _, tt := range []struct{ key, value string }{{"MAS_ID", ""}, {"SLIM_SOURCE", ""}, {"SLIM_SOURCE", "org/ns/a\x00b"}, {"SLIM_SOURCE", "org/ns/a\u00a0b"}, {"SLIM_BRIDGE", "org/ns/source"}, {"SLIM_SOURCE", "org/ns/bridge-egress"}, {"SLIM_DESTINATION", "org/ns/bridge-egress"}, {"SLIM_DESTINATION", "org/ns/*"}, {"SLIM_SOURCE_BINDING", "deployment"}, {"SLIM_SHARED_SECRET_FILE", "/legacy"}, {"SLIM_SOURCE_SECRET_FILE", ""}, {"SLIM_DESTINATION_SECRET_FILE", ""}, {"SLIM_DESTINATION_SECRET_FILE", "/run/secrets/source"}, {"SLIM_URL", "https://slim.example:46357"}, {"SLIM_ALLOW_PLAINTEXT", "yes"}, {"SLIM_REQUIRE_MLS", "yes"}, {"AGENTBRIDGE_REQUEST_TIMEOUT", "0s"}} {
		t.Run(tt.key+tt.value, func(t *testing.T) {
			env := validEnv()
			env[tt.key] = tt.value
			if _, err := ConfigFromEnv(func(k string) string { return env[k] }); err == nil {
				t.Fatalf("accepted %s=%q", tt.key, tt.value)
			}
		})
	}
}

func TestConfigRequiresIndependentSLIMEndpoints(t *testing.T) {
	for _, key := range []string{"SLIM_INGRESS_URL", "SLIM_EGRESS_URL"} {
		for _, value := range []string{"", "https://user:password@slim", "https://slim/path", "http://slim:46357"} {
			t.Run(key+value, func(t *testing.T) {
				env := validEnv()
				env[key] = value
				_, err := ConfigFromEnv(func(k string) string { return env[k] })
				if err == nil {
					t.Fatalf("accepted %s=%q", key, value)
				}
				if !strings.Contains(err.Error(), key) {
					t.Fatalf("error %q does not identify %s", err, key)
				}
			})
		}
	}
}

func TestConfigExplicitPlaintextAndDefaults(t *testing.T) {
	env := validEnv()
	env["SLIM_INGRESS_URL"] = "http://localhost:46357"
	env["SLIM_EGRESS_URL"] = "http://localhost:46358"
	env["SLIM_ALLOW_PLAINTEXT"] = "true"
	c, err := ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	if !c.AllowPlaintext || !c.RequireMLS || c.IngressEndpoint != env["SLIM_INGRESS_URL"] || c.EgressEndpoint != env["SLIM_EGRESS_URL"] || c.RequestTimeout <= 0 || c.Runtime.MaxMediatedBodyBytes != 1048576 {
		t.Fatalf("config=%+v", c)
	}
}

func TestConfigAllowsExplicitLocalNonMLSMode(t *testing.T) {
	env := validEnv()
	env["SLIM_REQUIRE_MLS"] = "false"
	c, err := ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil || c.RequireMLS {
		t.Fatalf("config=%+v err=%v", c, err)
	}
}

// Keep the operator sample usable after replacing only deployment-specific values.
func TestEnvSampleContainsRequiredRuntimeSettings(t *testing.T) {
	data, err := os.ReadFile("../../.env.sample")
	if err != nil {
		t.Fatal(err)
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			t.Fatalf("invalid sample line %q", line)
		}
		env[key] = value
	}
	for key, value := range map[string]string{"MAS_ID": "mas", "SLIM_SOURCE": "org/ns/source", "SLIM_BRIDGE": "org/ns/bridge", "SLIM_DESTINATION": "org/ns/destination", "SLIM_INGRESS_URL": "https://slim-ingress:46357", "SLIM_EGRESS_URL": "https://slim-egress:46357", "CF_ENFORCEMENT_ADDRESS": "cfn:50051"} {
		env[key] = value
	}
	cfg, err := ConfigFromEnv(func(key string) string { return env[key] })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AllowPlaintext || cfg.Runtime.CF.AllowPlaintext || cfg.Runtime.AuditJournalAllowInsecureLocal {
		t.Fatal("sample must default to secure transports")
	}
}

func TestMASIDFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "mas-id")
	env := validEnv()
	env["MAS_ID"] = ""
	env["MAS_ID_FILE"] = file
	load := func() (Config, error) { return ConfigFromEnv(func(k string) string { return env[k] }) }
	if _, err := load(); err == nil {
		t.Fatal("missing MAS file accepted")
	}
	if err := os.WriteFile(file, []byte("mas-from-bootstrap\n"), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := load()
	if err != nil || cfg.Route.MASID != "mas-from-bootstrap" {
		t.Fatalf("config=%+v err=%v", cfg, err)
	}
	env["MAS_ID"] = "ambiguous"
	if _, err := load(); err == nil {
		t.Fatal("both MAS inputs accepted")
	}
	env["MAS_ID"] = ""
	if err := os.WriteFile(file, []byte(" \n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(); err == nil {
		t.Fatal("empty MAS file accepted")
	}
}
func TestOperatorCFIdentityDoesNotRewriteSLIMAddress(t *testing.T) {
	env := validEnv()
	env["CF_SOURCE_AGENT_ID"] = "financial-ui"
	env["CF_DESTINATION_AGENT_ID"] = "financial-advisor"
	cfg, err := ConfigFromEnv(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	m := cfg.Route.Metadata("session")
	if m.SourceAgentID != "financial-ui" || m.DestinationAgentID != "financial-advisor" {
		t.Fatalf("logical identity=%+v", m)
	}
	if m.Extra[cf.KeySLIMSource] != env["SLIM_SOURCE"] || m.Extra[cf.KeySLIMDestination] != env["SLIM_DESTINATION"] {
		t.Fatalf("physical identity=%+v", m.Extra)
	}
}

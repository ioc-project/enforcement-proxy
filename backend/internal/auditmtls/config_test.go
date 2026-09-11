package auditmtls

import "testing"

func TestServerConfigRequiresMTLSAndAuthorizedWorkloadByDefault(t *testing.T) {
	env := map[string]string{}
	getenv := func(key string) string { return env[key] }
	if _, err := ServerConfigFromEnv(getenv); err == nil {
		t.Fatal("expected missing mTLS configuration to fail")
	}
	env["BFF_GRPC_ALLOW_INSECURE_LOCAL"] = "true"
	config, err := ServerConfigFromEnv(getenv)
	if err != nil || !config.AllowInsecureLocal {
		t.Fatalf("config=%#v err=%v", config, err)
	}
}

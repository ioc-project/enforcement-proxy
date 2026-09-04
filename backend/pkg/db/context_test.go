package db

import "testing"

func TestNewContextFromEnvRejectsLegacyDSNWithoutDBHost(t *testing.T) {
	t.Setenv("DB_HOST", "")
	t.Setenv("IOC_REQUEST_STORE_DSN", "postgres://legacy")

	if _, err := NewContextFromEnv(); err == nil {
		t.Fatal("expected DB_HOST to be required when only the legacy DSN is configured")
	}
}

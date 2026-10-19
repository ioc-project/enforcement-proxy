package cfenforcement

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
)

func TestPendingAuditClientLogsWithoutExposingCapturedContent(t *testing.T) {
	var output bytes.Buffer
	client := NewPendingAuditClient(slog.New(slog.NewJSONHandler(&output, nil)))
	err := client.AppendAuditRecord(context.Background(), req.Record{ID: "audit-id", SubmittedForm: req.CapturedForm{Body: []byte("captured-secret")}})
	if err != nil {
		t.Fatal(err)
	}
	log := output.String()
	if !strings.Contains(log, "not implemented") || !strings.Contains(log, "audit-id") || strings.Contains(log, "captured-secret") {
		t.Fatalf("unexpected pending audit log: %s", log)
	}
}

package postgres

import (
	"context"
	"testing"
)

func TestOptionsRejectsUnknownColumn(t *testing.T) {
	r := &Repository{}
	_, err := r.options(context.Background(), "malicious_column")
	if err == nil {
		t.Fatal("options: expected error for unknown column, got nil")
	}
}

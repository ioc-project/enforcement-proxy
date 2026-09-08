package sidecar

import (
	"fmt"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request/postgres"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/db"
)

// ConnectAuditStore prepares the local audit table for a sidecar process.
// The foundation currently uses GORM's existing AutoMigrate bootstrap rather
// than a separate migration system.
func ConnectAuditStore(database db.Context) (*postgres.Repository, error) {
	if err := database.Connect(); err != nil {
		return nil, fmt.Errorf("sidecar: connect audit database: %w", err)
	}
	if err := database.AutoMigrate(&postgres.AuditRecord{}); err != nil {
		_ = database.Disconnect()
		return nil, fmt.Errorf("sidecar: migrate audit database: %w", err)
	}
	return postgres.NewRepository(database.Client()), nil
}

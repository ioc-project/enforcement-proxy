package sidecar

import (
	"errors"
	"testing"

	"gorm.io/gorm"
)

type migrationFailingDB struct {
	connected    bool
	disconnected bool
}

func (d *migrationFailingDB) Connect() error         { d.connected = true; return nil }
func (*migrationFailingDB) Client() *gorm.DB         { return nil }
func (*migrationFailingDB) AutoMigrate(...any) error { return errors.New("migration failed") }
func (d *migrationFailingDB) Disconnect() error      { d.disconnected = true; return nil }

func TestConnectAuditStoreFailsWhenMigrationFails(t *testing.T) {
	database := &migrationFailingDB{}

	_, err := ConnectAuditStore(database)

	if err == nil {
		t.Fatal("ConnectAuditStore() error = nil, want migration failure")
	}
	if !database.connected || !database.disconnected {
		t.Fatalf("database lifecycle connected=%t disconnected=%t, want both true", database.connected, database.disconnected)
	}
}

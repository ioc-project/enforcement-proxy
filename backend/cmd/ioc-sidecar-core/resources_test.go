package main

import (
	"errors"
	"testing"
)

type lifecycleClient struct{ closed int }

func (c *lifecycleClient) Close() error { c.closed++; return nil }

type lifecycleDatabase struct{ disconnected int }

func (d *lifecycleDatabase) Disconnect() error { d.disconnected++; return nil }

func TestConfigResourcesCloseClosesCFAndDatabaseOnce(t *testing.T) {
	client := &lifecycleClient{}
	database := &lifecycleDatabase{}
	resources := &configResources{client: client, database: database}

	if err := resources.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := resources.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}

	if client.closed != 1 || database.disconnected != 1 {
		t.Fatalf("closed=%d disconnected=%d, want 1, 1", client.closed, database.disconnected)
	}
}

func TestConfigResourcesCloseReturnsBothErrors(t *testing.T) {
	clientError := errors.New("client close")
	databaseError := errors.New("database close")
	resources := &configResources{client: errorCloser{clientError}, database: errorDisconnecter{databaseError}}

	err := resources.Close()
	if !errors.Is(err, clientError) || !errors.Is(err, databaseError) {
		t.Fatalf("Close() error = %v, want both close errors", err)
	}
}

type errorCloser struct{ err error }

func (c errorCloser) Close() error { return c.err }

type errorDisconnecter struct{ err error }

func (d errorDisconnecter) Disconnect() error { return d.err }

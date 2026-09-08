package main

import (
	"errors"
	"testing"
)

type lifecycleClient struct{ closed int }

func (c *lifecycleClient) Close() error { c.closed++; return nil }

func TestConfigResourcesCloseClosesCFAndJournalOnce(t *testing.T) {
	client := &lifecycleClient{}
	journal := &lifecycleClient{}
	resources := &configResources{client: client, journal: journal}

	if err := resources.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if err := resources.Close(); err != nil {
		t.Fatalf("second Close() error = %v", err)
	}

	if client.closed != 1 || journal.closed != 1 {
		t.Fatalf("client=%d journal=%d, want 1, 1", client.closed, journal.closed)
	}
}

func TestConfigResourcesCloseReturnsBothErrors(t *testing.T) {
	clientError := errors.New("client close")
	journalError := errors.New("journal close")
	resources := &configResources{client: errorCloser{clientError}, journal: errorCloser{journalError}}

	err := resources.Close()
	if !errors.Is(err, clientError) || !errors.Is(err, journalError) {
		t.Fatalf("Close() error = %v, want both close errors", err)
	}
}

type errorCloser struct{ err error }

func (c errorCloser) Close() error { return c.err }

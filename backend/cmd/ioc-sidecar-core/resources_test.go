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

func TestConfigResourcesDisablesJournalMetricsBeforeClosingJournal(t *testing.T) {
	metrics := &recordingJournalMetrics{}
	gate := newJournalMetricsGate(metrics)
	resources := &configResources{
		beforeClose: gate.Disable,
		journal: closerFunc(func() error {
			gate.QueueDepth(0)
			return nil
		}),
	}

	if err := resources.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if metrics.queueDepthCalls != 0 {
		t.Fatalf("QueueDepth calls = %d, want 0 after metric gate is disabled", metrics.queueDepthCalls)
	}
}

func TestJournalMetricsGateReportsMetricsUntilDisabled(t *testing.T) {
	metrics := &recordingJournalMetrics{}
	gate := newJournalMetricsGate(metrics)
	gate.Dropped(2)
	gate.DeliveryFailure()
	gate.QueueDepth(3)
	gate.QueueCapacity(256)
	gate.Disable()
	gate.Dropped(4)
	gate.DeliveryFailure()
	gate.QueueDepth(5)
	gate.QueueCapacity(512)

	if metrics.dropped != 2 || metrics.deliveryFailures != 1 || metrics.queueDepthCalls != 1 || metrics.queueDepth != 3 || metrics.queueCapacityCalls != 1 || metrics.queueCapacity != 256 {
		t.Fatalf("metrics = %#v", metrics)
	}
}

type recordingJournalMetrics struct {
	dropped            int64
	deliveryFailures   int
	queueDepth         int64
	queueDepthCalls    int
	queueCapacity      int64
	queueCapacityCalls int
}

func (m *recordingJournalMetrics) Dropped(n int64)  { m.dropped += n }
func (m *recordingJournalMetrics) DeliveryFailure() { m.deliveryFailures++ }
func (m *recordingJournalMetrics) QueueDepth(n int64) {
	m.queueDepth, m.queueDepthCalls = n, m.queueDepthCalls+1
}
func (m *recordingJournalMetrics) QueueCapacity(n int64) {
	m.queueCapacity, m.queueCapacityCalls = n, m.queueCapacityCalls+1
}

type closerFunc func() error

func (f closerFunc) Close() error { return f() }

type errorCloser struct{ err error }

func (c errorCloser) Close() error { return c.err }

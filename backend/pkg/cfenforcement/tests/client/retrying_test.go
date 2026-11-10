// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package cfenforcement_test

import (
	"context"
	"errors"
	cfenforcement "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func validRequest() cfenforcement.Request {
	return cfenforcement.Request{Extra: map[string]string{cfenforcement.KeyTransport: cfenforcement.TransportHTTP}}
}
func dispositionAsync(c cfenforcement.Client, ctx context.Context) <-chan error {
	result := make(chan error, 1)
	go func() { _, err := c.GetDisposition(ctx, validRequest()); result <- err }()
	return result
}
func awaitError(t *testing.T, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(time.Second):
		t.Fatal("request did not finish promptly")
		return nil
	}
}

func TestRetryingCanceledWaiterDoesNotWaitForDial(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) {
		close(started)
		<-release
		return fakeClient{action: req.ActionAllow}, nil
	})
	first := dispositionAsync(c, context.Background())
	defer func() { close(release); awaitError(t, first); _ = c.Close() }()
	<-started
	ctx, cancel := context.WithCancel(context.Background())
	result := dispositionAsync(c, ctx)
	cancel()
	if err := awaitError(t, result); status.Code(err) != codes.Canceled {
		t.Fatalf("error=%v, want Canceled", err)
	}
}

func TestRetryingInitiatorCancellationDoesNotCancelSharedDial(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var startedOnce sync.Once
	var attempts atomic.Int32
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(ctx context.Context, _ cfenforcement.Config) (cfenforcement.Client, error) {
		attempts.Add(1)
		startedOnce.Do(func() { close(started) })
		select {
		case <-release:
			return fakeClient{action: req.ActionAllow}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	first := dispositionAsync(c, ctx)
	<-started
	second := dispositionAsync(c, context.Background())
	cancel()
	if err := awaitError(t, first); status.Code(err) != codes.Canceled {
		t.Errorf("initiator error=%v", err)
	}
	close(release)
	if err := awaitError(t, second); err != nil {
		t.Fatalf("survivor error=%v", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("initiator cancellation caused %d dials", got)
	}
}

type contextClient struct {
	call   func(context.Context) error
	closed chan struct{}
}

func (c contextClient) GetDisposition(ctx context.Context, _ cfenforcement.Request) (req.Action, error) {
	return req.ActionUnspecified, c.call(ctx)
}
func (c contextClient) Close() error {
	if c.closed != nil {
		close(c.closed)
	}
	return nil
}

func TestRetryingDeadlineCoversDialAndRPC(t *testing.T) {
	const budget = 200 * time.Millisecond
	start := time.Now()
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{Timeout: budget}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) {
		time.Sleep(50 * time.Millisecond)
		return contextClient{call: func(ctx context.Context) error {
			deadline, ok := ctx.Deadline()
			if !ok || deadline.After(start.Add(budget+20*time.Millisecond)) {
				return errors.New("RPC did not receive original total deadline")
			}
			<-ctx.Done()
			return status.FromContextError(ctx.Err()).Err()
		}}, nil
	})
	if _, err := c.GetDisposition(context.Background(), validRequest()); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("error=%v", err)
	}
}

func TestRetryingConcurrentOutageSharesDial(t *testing.T) {
	var attempts atomic.Int32
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{Timeout: 100 * time.Millisecond}, func(ctx context.Context, _ cfenforcement.Config) (cfenforcement.Client, error) {
		attempts.Add(1)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
			return nil, context.DeadlineExceeded
		}
	})
	const count = 16
	results := make([]<-chan error, count)
	for i := range results {
		results[i] = dispositionAsync(c, context.Background())
	}
	for _, result := range results {
		if err := awaitError(t, result); status.Code(err) != codes.DeadlineExceeded {
			t.Errorf("error=%v", err)
		}
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("dials=%d, want one shared attempt", got)
	}
}

func TestRetryingCloseDuringDialClosesLateConnectionAndNeverReopens(t *testing.T) {
	started, release, closed := make(chan struct{}), make(chan struct{}), make(chan struct{})
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) {
		close(started)
		<-release
		return contextClient{closed: closed, call: func(context.Context) error { return nil }}, nil
	})
	result := dispositionAsync(c, context.Background())
	<-started
	closeResult := make(chan error, 1)
	go func() { closeResult <- c.Close() }()
	select {
	case err := <-closeResult:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(100 * time.Millisecond):
		close(release)
		t.Fatal("Close blocked behind dial")
	}
	close(release)
	select {
	case <-closed:
	case <-time.After(time.Second):
		t.Fatal("late connection leaked")
	}
	if err := awaitError(t, result); status.Code(err) != codes.Unavailable {
		t.Fatalf("in-flight error=%v", err)
	}
	if _, err := c.GetDisposition(context.Background(), validRequest()); status.Code(err) != codes.Unavailable {
		t.Fatalf("closed client error=%v", err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestRetryingCallerDeadlineWhileWaitingDoesNotExtendBudget(t *testing.T) {
	started := make(chan struct{})
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{Timeout: time.Second}, func(ctx context.Context, _ cfenforcement.Config) (cfenforcement.Client, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	defer c.Close()
	first := dispositionAsync(c, context.Background())
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := awaitError(t, dispositionAsync(c, ctx)); status.Code(err) != codes.DeadlineExceeded {
		t.Fatalf("waiter error=%v", err)
	}
	c.Close()
	awaitError(t, first)
}

func TestRetryingCloseCancelsActiveDial(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(ctx context.Context, _ cfenforcement.Config) (cfenforcement.Client, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	result := dispositionAsync(c, context.Background())
	<-started
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("Close did not cancel dial")
	}
	if err := awaitError(t, result); status.Code(err) != codes.Unavailable {
		t.Fatalf("closed error=%v", err)
	}
}

func TestRetryingDefaultsToTwoSecondBudget(t *testing.T) {
	started := time.Now()
	check := func(ctx context.Context) error {
		deadline, ok := ctx.Deadline()
		if !ok || deadline.Before(started.Add(1900*time.Millisecond)) || deadline.After(started.Add(2100*time.Millisecond)) {
			return errors.New("missing two-second default deadline")
		}
		return nil
	}
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(ctx context.Context, _ cfenforcement.Config) (cfenforcement.Client, error) {
		if err := check(ctx); err != nil {
			return nil, err
		}
		return contextClient{call: check}, nil
	})
	defer c.Close()
	if _, err := c.GetDisposition(context.Background(), validRequest()); err != nil {
		t.Fatal(err)
	}
}

func TestRetryingCanceledCallerDoesNotDial(t *testing.T) {
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{}, func(context.Context, cfenforcement.Config) (cfenforcement.Client, error) {
		t.Error("canceled caller started dial")
		return fakeClient{}, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.GetDisposition(ctx, validRequest()); status.Code(err) != codes.Canceled {
		t.Fatalf("error=%v", err)
	}
}

func TestRetryingDialRemainsBoundedAfterAllCallersCancel(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	c := cfenforcement.NewRetryingClientWithDialer(cfenforcement.Config{Timeout: 30 * time.Millisecond}, func(ctx context.Context, _ cfenforcement.Config) (cfenforcement.Client, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return nil, ctx.Err()
	})
	defer c.Close()
	ctx, cancel := context.WithCancel(context.Background())
	result := dispositionAsync(c, ctx)
	<-started
	cancel()
	if err := awaitError(t, result); status.Code(err) != codes.Canceled {
		t.Fatalf("error=%v", err)
	}
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("abandoned shared dial outlived its budget")
	}
}

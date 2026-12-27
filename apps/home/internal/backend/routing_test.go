package backend

import (
	"context"
	"testing"
	"time"
)

func TestRoutingReadiness(t *testing.T) {
	calls := 0
	if !routingReady(context.Background(), time.Second, time.Millisecond, func() bool { calls++; return calls == 3 }) {
		t.Fatal("delayed readiness was not detected")
	}
	if routingReady(context.Background(), 5*time.Millisecond, time.Millisecond, func() bool { return false }) {
		t.Fatal("missing prerequisite reported ready")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if routingReady(ctx, time.Hour, time.Second, func() bool { t.Fatal("read after cancellation"); return true }) {
		t.Fatal("cancellation reported ready")
	}
}

func TestNativeWorkRunsDuringPreflightAndCancelsIt(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	running := make(chan struct{})
	waiting := make(chan struct{})
	done := make(chan struct{})
	config := testConfig(t)
	config.WaitThreadRouting = true
	err := run(ctx, ctx, cancel, config, func(ctx context.Context) error {
		close(running)
		<-waiting
		// The UI can exit while the preflight is still waiting.
		return nil
	}, func(ctx context.Context) {
		<-running
		close(waiting)
		<-ctx.Done()
		close(done)
	})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	default:
		t.Fatal("preflight leaked after UI exit")
	}
}

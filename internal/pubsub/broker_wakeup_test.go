package pubsub

import (
	"context"
	"runtime"
	"sync"
	"testing"
	"time"
)

// TestPublishMustDeliverShutdownDoesNotBlockOrDrop verifies that unsubscribing
// or closing a broker while multiple PublishMustDeliver calls are blocked on a
// full subscriber ring wakes all waiters immediately without waiting for
// MustDeliverTimeout, incrementing MustDeliverDropCount, or closing overflow.
func TestPublishMustDeliverShutdownDoesNotBlockOrDrop(t *testing.T) {
	for _, tc := range []struct {
		name  string
		close bool
	}{
		{name: "unsubscribe", close: false},
		{name: "broker_close", close: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBrokerWithBufferSize[int](1)
			defer b.Close()
			b.mustDeliverTimeout = 200 * time.Millisecond

			ch, overflow, unsub := b.SubscribeWithOverflow()
			b.Publish(Event[int]{Type: "fill1", Payload: 1})
			waitForRingCount(t, b, 0)
			b.Publish(Event[int]{Type: "fill2", Payload: 2})

			var wg sync.WaitGroup
			for i := 0; i < 2; i++ {
				wg.Add(1)
				go func(id int) {
					defer wg.Done()
					b.PublishMustDeliver(context.Background(), Event[int]{Type: "must", Payload: 100 + id})
				}(i)
			}

			time.Sleep(10 * time.Millisecond)

			start := time.Now()
			if tc.close {
				b.Close()
			} else {
				unsub()
			}

			done := make(chan struct{})
			go func() {
				wg.Wait()
				close(done)
			}()

			select {
			case <-done:
			case <-time.After(100 * time.Millisecond):
				t.Fatalf("PublishMustDeliver did not wake promptly on %s (blocked >100ms, timeout=%v)", tc.name, b.mustDeliverTimeout)
			}

			if elapsed := time.Since(start); elapsed >= 100*time.Millisecond {
				t.Fatalf("PublishMustDeliver stalled for %v on %s", elapsed, tc.name)
			}
			if got := b.MustDeliverDropCount(); got != 0 {
				t.Fatalf("MustDeliverDropCount = %d after %s, want 0", got, tc.name)
			}
			select {
			case <-overflow:
				t.Fatalf("overflow channel was spuriously closed on %s", tc.name)
			default:
			}
			_ = ch
		})
	}
}

// TestPublishMustDeliverDoesNotStealPumpWakeup verifies that blocked
// deliverMust goroutines never steal the subscriber pump wakeup signal
// (s.wake), which would leave pump permanently asleep with a full ring.
func TestPublishMustDeliverDoesNotStealPumpWakeup(t *testing.T) {
	b := NewBrokerWithBufferSize[int](1)
	defer b.Close()
	b.mustDeliverTimeout = 50 * time.Millisecond

	ch, unsub := b.Subscribe()
	defer unsub()

	// Run multiple concurrent must-deliver + lossy publishers with an active
	// consumer that pauses briefly and resumes. If deliverMust steals s.wake
	// while pump is asleep and the 1-slot ring becomes full, pump hangs forever.
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup

	// 4 must-deliver publishers contending on the 1-slot ring.
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for n := 0; ctx.Err() == nil; n++ {
				b.PublishMustDeliver(ctx, Event[int]{Type: "must", Payload: id*100000 + n})
			}
		}(i)
	}
	// 2 lossy publishers generating signalWake transitions.
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for n := 0; ctx.Err() == nil; n++ {
				b.Publish(Event[int]{Type: "lossy", Payload: 1000000 + id*100000 + n})
				runtime.Gosched()
			}
		}(i)
	}

	// Drain in bursts for 200ms, then stop publishers and verify pump is not wedged.
	end := time.Now().Add(200 * time.Millisecond)
	for time.Now().Before(end) {
		select {
		case <-ch:
		case <-time.After(10 * time.Millisecond):
		}
	}
	cancel()
	wg.Wait()

	// Drain all remaining buffered events. If pump missed a wakeup with a full
	// ring, s.count() stays > 0 forever and ch stops receiving.
	drainDeadline := time.Now().Add(200 * time.Millisecond)
	for {
		select {
		case <-ch:
			continue
		default:
		}
		b.mu.Lock()
		var count uint64
		for s := range b.subs {
			count = s.count()
		}
		b.mu.Unlock()
		if count == 0 {
			break
		}
		if time.Now().After(drainDeadline) {
			t.Fatalf("subscriber pump wedged with %d queued event(s) in ring (lost wakeup stolen by deliverMust)", count)
		}
		select {
		case <-ch:
		case <-time.After(5 * time.Millisecond):
		}
	}

	// Prove a fresh event is delivered promptly.
	b.Publish(Event[int]{Type: "sentinel", Payload: -1})
	select {
	case ev := <-ch:
		if ev.Payload != -1 {
			t.Fatalf("got payload %d, want sentinel -1", ev.Payload)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("subscriber pump wedged; sentinel event never delivered")
	}
}

func waitForRingCount[T any](t *testing.T, b *Broker[T], want uint64) {
	t.Helper()
	deadline := time.Now().Add(time.Second)
	for {
		b.mu.Lock()
		var got uint64
		for s := range b.subs {
			got = s.count()
		}
		b.mu.Unlock()
		if got == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("ring count stayed %d, want %d", got, want)
		}
		runtime.Gosched()
	}
}

package ops

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestLocksValidationAndIdentity(t *testing.T) {
	if _, err := (*Locks)(nil).Acquire(context.Background(), "a"); err == nil {
		t.Fatal("nil locks acquired")
	}
	locks := NewLocks()
	if _, err := locks.Acquire(nil, "a"); err == nil {
		t.Fatal("nil context acquired")
	}
	if _, err := locks.Acquire(context.Background(), ""); err == nil {
		t.Fatal("empty key acquired")
	}
	release, err := locks.Acquire(context.Background(), "a", "a")
	if err != nil {
		t.Fatalf("deduplicated acquire = %v", err)
	}
	release()
	release()
	zero := &Locks{}
	release, err = zero.Acquire(context.Background(), "b")
	if err != nil {
		t.Fatalf("zero locks acquire = %v", err)
	}
	release()
	noop, err := locks.Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	noop()
}

func TestLocksContentionCancellationAndOrdering(t *testing.T) {
	locks := NewLocks()
	held, err := locks.Acquire(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := locks.Acquire(ctx, "a"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("blocked acquire = %v", err)
	}
	held()

	holdB, err := locks.Acquire(context.Background(), "b")
	if err != nil {
		t.Fatal(err)
	}
	waitResult := make(chan error, 1)
	waitCtx, cancelWait := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelWait()
	go func() {
		_, err := locks.Acquire(waitCtx, "a", "b")
		waitResult <- err
	}()
	time.Sleep(10 * time.Millisecond)
	if err := <-waitResult; !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("partial acquire cancellation = %v", err)
	}
	checkCtx, cancelCheck := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancelCheck()
	check, err := locks.Acquire(checkCtx, "a")
	if err != nil {
		t.Fatalf("acquired key was not released after cancellation: %v", err)
	}
	check()
	holdB()

	for _, keys := range [][]string{{"a", "b"}, {"b", "a"}} {
		keys := keys
		done := make(chan error, 1)
		orderCtx, cancelOrder := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancelOrder()
		go func() {
			release, err := locks.Acquire(orderCtx, keys...)
			if err == nil {
				time.Sleep(time.Millisecond)
				release()
			}
			done <- err
		}()
		if err := <-done; err != nil {
			t.Fatalf("ordered acquire %v failed: %v", keys, err)
		}
	}
}

package queue

import (
	"context"
	"errors"
	"testing"
	"time"
)

var errDone = errors.New("done")

func TestFIFO(t *testing.T) {
	q := New[int](3)
	for i := range 3 {
		q.Push(i)
	}
	for want := range 3 {
		got, err := q.Next(t.Context())
		if err != nil || got != want {
			t.Fatalf("Next = %d, %v; want %d", got, err, want)
		}
	}
}

func TestDropsOldest(t *testing.T) {
	q := New[int](3)
	for i := range 10 {
		q.Push(i)
	}
	if d := q.Dropped(); d != 7 {
		t.Errorf("Dropped = %d, want 7", d)
	}
	for _, want := range []int{7, 8, 9} {
		if got, _ := q.Next(t.Context()); got != want {
			t.Errorf("Next = %d, want %d", got, want)
		}
	}
}

func TestCloseDrainsThenErrors(t *testing.T) {
	q := New[int](3)
	q.Push(1)
	q.Close(errDone, false)
	q.Close(errors.New("ignored"), false)
	q.Push(2)
	if got, err := q.Next(t.Context()); err != nil || got != 1 {
		t.Fatalf("Next = %d, %v; want 1", got, err)
	}
	if _, err := q.Next(t.Context()); !errors.Is(err, errDone) {
		t.Fatalf("Next err = %v, want %v", err, errDone)
	}
}

func TestCloseDiscard(t *testing.T) {
	q := New[int](3)
	q.Push(1)
	q.Close(errDone, true)
	if _, err := q.Next(t.Context()); !errors.Is(err, errDone) {
		t.Fatalf("Next err = %v, want %v", err, errDone)
	}
}

func TestNextBlocksUntilPush(t *testing.T) {
	q := New[int](1)
	go func() {
		time.Sleep(10 * time.Millisecond)
		q.Push(42)
	}()
	if got, err := q.Next(t.Context()); err != nil || got != 42 {
		t.Fatalf("Next = %d, %v; want 42", got, err)
	}
}

func TestNextContext(t *testing.T) {
	q := New[int](1)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if _, err := q.Next(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Next err = %v, want deadline exceeded", err)
	}
}

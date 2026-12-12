// Package queue provides a bounded FIFO that overwrites its oldest entry when full.
package queue

import (
	"context"
	"sync"
)

// Queue is a bounded FIFO safe for concurrent use. Push never blocks; when the queue is full the
// oldest entry is dropped. After Close, Next returns the remaining entries and then the close error.
type Queue[T any] struct {
	mu      sync.Mutex
	buf     []T
	head    int
	n       int
	dropped uint64
	err     error
	notify  chan struct{} // closed and replaced whenever an entry is pushed or the queue is closed
}

// New returns a queue that holds up to size entries. size must be positive.
func New[T any](size int) *Queue[T] {
	return &Queue[T]{
		buf:    make([]T, size),
		notify: make(chan struct{}),
	}
}

// Push appends v, dropping the oldest entry if the queue is full. It is a no-op after Close.
func (q *Queue[T]) Push(v T) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		return
	}
	if q.n == len(q.buf) {
		var zero T
		q.buf[q.head] = zero
		q.head = (q.head + 1) % len(q.buf)
		q.n--
		q.dropped++
	}
	q.buf[(q.head+q.n)%len(q.buf)] = v
	q.n++
	q.wake()
}

// Close stops the queue with err, which must be non-nil. If discard is set, buffered entries are
// dropped and Next returns err immediately. Only the first call has an effect.
func (q *Queue[T]) Close(err error, discard bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.err != nil {
		return
	}
	q.err = err
	if discard {
		clear(q.buf)
		q.n = 0
	}
	q.wake()
}

func (q *Queue[T]) wake() {
	close(q.notify)
	q.notify = make(chan struct{})
}

// Next blocks until an entry is available, the queue is closed and empty, or ctx is done.
func (q *Queue[T]) Next(ctx context.Context) (T, error) {
	for {
		q.mu.Lock()
		if q.n > 0 {
			v := q.buf[q.head]
			var zero T
			q.buf[q.head] = zero
			q.head = (q.head + 1) % len(q.buf)
			q.n--
			q.mu.Unlock()
			return v, nil
		}
		if err := q.err; err != nil {
			q.mu.Unlock()
			var zero T
			return zero, err
		}
		notify := q.notify
		q.mu.Unlock()

		select {
		case <-notify:
		case <-ctx.Done():
			var zero T
			return zero, ctx.Err()
		}
	}
}

// Dropped returns the number of entries overwritten because the queue was full.
func (q *Queue[T]) Dropped() uint64 {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.dropped
}

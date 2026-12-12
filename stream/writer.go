package stream

import (
	"context"
	"io"
	"sync"
	"time"
)

// Writer serializes frames to a connection so that frames written from several goroutines are
// never interleaved.
type Writer struct {
	mu sync.Mutex
	w  io.Writer
}

// NewWriter returns a Writer that writes to w.
func NewWriter(w io.Writer) *Writer {
	return &Writer{w: w}
}

type writeDeadliner interface {
	SetWriteDeadline(time.Time) error
}

// Write writes one complete frame. If the connection supports write deadlines (serial ports and
// network connections do), ctx's deadline and cancellation interrupt a blocked write.
func (w *Writer) Write(ctx context.Context, frame []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()

	if d, ok := w.w.(writeDeadliner); ok {
		deadline, _ := ctx.Deadline() // zero means no deadline
		if err := d.SetWriteDeadline(deadline); err != nil {
			return err
		}
		stop := context.AfterFunc(ctx, func() {
			_ = d.SetWriteDeadline(time.Unix(1, 0)) // An error means the connection is closed.
		})
		defer stop()
	}
	for len(frame) > 0 {
		n, err := w.w.Write(frame)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		frame = frame[n:]
	}
	return nil
}

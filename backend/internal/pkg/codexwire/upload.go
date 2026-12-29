package codexwire

import (
	"context"
	"sync/atomic"
	"time"
)

type uploadTraceKey struct{}

type uploadTrace struct {
	owners  atomic.Int32
	record  func(int64, time.Duration)
	release func()
}

// WithUploadTrace gives the caller and each native writer a reference to the
// upload buffer reservation. A peer can return headers before H2 finishes DATA.
// Releasing the caller must neither wait for nor invalidate the pending writer.
func WithUploadTrace(ctx context.Context, record func(int64, time.Duration), release func()) (context.Context, func()) {
	t := &uploadTrace{record: record, release: release}
	t.owners.Store(1)
	return context.WithValue(ctx, uploadTraceKey{}, t), t.drop
}

func (t *uploadTrace) drop() {
	if t.owners.Add(-1) == 0 {
		if t.release != nil {
			t.release()
		}
		t.release, t.record = nil, nil
	}
}

// Acquire before launching any asynchronous writer, never inside it.
func beginUpload(ctx context.Context) func(int) {
	t, _ := ctx.Value(uploadTraceKey{}).(*uploadTrace)
	if t == nil {
		return nil
	}
	t.owners.Add(1)
	started := time.Now()
	return func(n int) {
		defer t.drop()
		t.record(int64(n), time.Since(started))
	}
}

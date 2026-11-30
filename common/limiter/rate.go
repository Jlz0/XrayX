package limiter

import (
	"context"
	"fmt"
	"sync"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"golang.org/x/time/rate"
)

// Writer is a buf.Writer that throttles writes to a configured byte rate.
type Writer struct {
	writer    buf.Writer
	limiter   *rate.Limiter
	closeOnce sync.Once
	closeErr  error
}

// RateWriter wraps writer with the given rate limiter.
func (l *Limiter) RateWriter(writer buf.Writer, limiter *rate.Limiter) buf.Writer {
	return &Writer{
		writer:  writer,
		limiter: limiter,
	}
}

// Close closes the underlying writer exactly once.
func (w *Writer) Close() error {
	w.closeOnce.Do(func() {
		w.closeErr = common.Close(w.writer)
	})
	return w.closeErr
}

// WriteMultiBuffer waits for the quota and then forwards the buffer.
func (w *Writer) WriteMultiBuffer(mb buf.MultiBuffer) error {
	if mb.IsEmpty() {
		return w.writer.WriteMultiBuffer(mb)
	}
	if err := w.waitN(int(mb.Len())); err != nil {
		buf.ReleaseMulti(mb)
		return fmt.Errorf("limiter: rate limit wait for %d bytes: %w", mb.Len(), err)
	}
	return w.writer.WriteMultiBuffer(mb)
}

// waitN waits until n bytes of quota are available.
//
// rate.Limiter.WaitN refuses any request larger than the configured burst, so a
// single buffer bigger than the burst would escape the limit entirely. The
// request is therefore split into burst-sized chunks.
func (w *Writer) waitN(n int) error {
	if w.limiter == nil || n <= 0 {
		return nil
	}
	burst := w.limiter.Burst()
	if burst <= 0 {
		// No usable rate configured: do not block the connection.
		return nil
	}
	ctx := context.Background()
	for n > 0 {
		chunk := n
		if chunk > burst {
			chunk = burst
		}
		if err := w.limiter.WaitN(ctx, chunk); err != nil {
			return err
		}
		n -= chunk
	}
	return nil
}

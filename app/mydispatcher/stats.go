package mydispatcher

import (
	"sync"

	"github.com/xtls/xray-core/common"
	"github.com/xtls/xray-core/common/buf"
	"github.com/xtls/xray-core/features/stats"
)

// SizeStatWriter counts the bytes written through it.
type SizeStatWriter struct {
	Counter stats.Counter
	Writer  buf.Writer

	closeOnce sync.Once
	closeErr  error
}

// WriteMultiBuffer counts the buffer and forwards it.
func (w *SizeStatWriter) WriteMultiBuffer(mb buf.MultiBuffer) error {
	w.Counter.Add(int64(mb.Len()))
	return w.Writer.WriteMultiBuffer(mb)
}

// Close closes the underlying writer exactly once.
func (w *SizeStatWriter) Close() error {
	w.closeOnce.Do(func() {
		w.closeErr = common.Close(w.Writer)
	})
	return w.closeErr
}

// Interrupt interrupts the underlying writer.
func (w *SizeStatWriter) Interrupt() {
	common.Interrupt(w.Writer)
}

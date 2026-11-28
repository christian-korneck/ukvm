package hid

import (
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// Writer sends reports to a /dev/hidgN device from its own goroutine, so a
// host that stops polling (asleep, unplugged) never blocks the input loop.
// When the queue is full the oldest report is dropped; reports carry
// complete state, so the newest report always wins.
type Writer struct {
	Name string
	f    *os.File
	ch   chan []byte
	done chan struct{}
	log  func(format string, args ...any)

	mu      sync.Mutex
	pending int
	lastErr string
	closed  bool
}

const queueLen = 64

// OpenWriter opens a hidg device for writing (and reading, for LED output
// reports of the keyboard).
func OpenWriter(name, path string, logf func(string, ...any)) (*Writer, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, err
	}
	w := &Writer{Name: name, f: f, ch: make(chan []byte, queueLen), done: make(chan struct{}), log: logf}
	go w.loop()
	return w, nil
}

// Send queues a report.
func (w *Writer) Send(r []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return
	}
	w.pending++
	for {
		select {
		case w.ch <- r:
			return
		default:
		}
		select {
		case <-w.ch: // drop the oldest
			w.pending--
		default:
		}
	}
}

// stallTimeout is how long a report may wait for the host before ukvm
// warns that the host is not reading reports.
const stallTimeout = 2 * time.Second

func (w *Writer) loop() {
	defer close(w.done)
	var stalled atomic.Bool
	for r := range w.ch {
		// The host polls interrupt endpoints every few ms; a write that
		// blocks for seconds means the host is not using the device.
		t := time.AfterFunc(stallTimeout, func() {
			stalled.Store(true)
			if w.log != nil {
				w.log("%s: the host is not reading reports (is the device blocked or not set up on the host?)", w.Name)
			}
		})
		_, err := w.f.Write(r)
		t.Stop()
		if stalled.Swap(false) && err == nil && w.log != nil {
			w.log("%s: the host is reading reports again", w.Name)
		}
		w.mu.Lock()
		w.pending--
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		changed := msg != w.lastErr
		w.lastErr = msg
		w.mu.Unlock()
		if changed && w.log != nil {
			switch {
			case err == nil:
				w.log("%s: writing reports again", w.Name)
			case errors.Is(err, syscall.ESHUTDOWN):
				w.log("%s: host is not connected, dropping reports", w.Name)
			case errors.Is(err, os.ErrClosed):
				return
			default:
				w.log("%s: write failed: %v", w.Name, err)
			}
		}
	}
}

// Flush waits until all queued reports were written or the timeout expired.
func (w *Writer) Flush(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		w.mu.Lock()
		p := w.pending
		w.mu.Unlock()
		if p <= 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// ReadLoop calls fn for every output report the host sends (for the
// keyboard: the LED state). It returns when the device is closed.
func (w *Writer) ReadLoop(fn func([]byte)) {
	buf := make([]byte, 64)
	for {
		n, err := w.f.Read(buf)
		if err != nil {
			if errors.Is(err, os.ErrClosed) {
				return
			}
			if errors.Is(err, syscall.ESHUTDOWN) || errors.Is(err, syscall.EAGAIN) || errors.Is(err, syscall.EINTR) {
				time.Sleep(100 * time.Millisecond)
				continue
			}
			time.Sleep(100 * time.Millisecond)
			continue
		}
		if n > 0 {
			fn(append([]byte(nil), buf[:n]...))
		}
	}
}

// Close stops the writer. Queued but unwritten reports are discarded.
func (w *Writer) Close() error {
	w.mu.Lock()
	if w.closed {
		w.mu.Unlock()
		return nil
	}
	w.closed = true
	close(w.ch)
	w.mu.Unlock()
	err := w.f.Close() // unblocks a pending write or read
	select {
	case <-w.done:
	case <-time.After(time.Second):
	}
	return err
}

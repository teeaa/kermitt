package logger

import (
	"io"
	"log/slog"
	"os"
	"strings"
	"sync"
)

// RingBuffer is a thread-safe circular buffer that stores up to a fixed capacity of log lines.
type RingBuffer struct {
	mu       sync.RWMutex
	capacity int
	entries  []string
	start    int
	size     int
}

// NewRingBuffer initializes a new RingBuffer with the given maximum capacity.
func NewRingBuffer(capacity int) *RingBuffer {
	if capacity <= 0 {
		capacity = 1000
	}
	return &RingBuffer{
		capacity: capacity,
		entries:  make([]string, capacity),
	}
}

// Add appends a new line to the ring buffer, overwriting the oldest entry if capacity is reached.
func (r *RingBuffer) Add(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.size < r.capacity {
		r.entries[r.size] = line
		r.size++
	} else {
		r.entries[r.start] = line
		r.start = (r.start + 1) % r.capacity
	}
}

// GetAll returns a slice of all stored log lines in chronological order.
func (r *RingBuffer) GetAll() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()

	result := make([]string, r.size)
	if r.size < r.capacity {
		copy(result, r.entries[:r.size])
	} else {
		firstPart := r.capacity - r.start
		copy(result[:firstPart], r.entries[r.start:])
		copy(result[firstPart:], r.entries[:r.start])
	}
	return result
}

// Clear removes all stored log lines from the buffer.
func (r *RingBuffer) Clear() {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.entries = make([]string, r.capacity)
	r.start = 0
	r.size = 0
}

// Len returns the current count of stored entries.
func (r *RingBuffer) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.size
}

// EventEntry is the name of the event that tells the windows about a new line.
const EventEntry = "app:log:entry"

// BroadcastWriter is an io.Writer that writes to a destination (e.g. os.Stdout),
// stores lines into an in-memory RingBuffer, and passes each of them to a listener.
type BroadcastWriter struct {
	out      io.Writer
	buffer   *RingBuffer
	mu       sync.RWMutex
	listener func(line string)
}

// NewBroadcastWriter creates a new BroadcastWriter.
func NewBroadcastWriter(out io.Writer, buffer *RingBuffer) *BroadcastWriter {
	if out == nil {
		out = os.Stdout
	}
	if buffer == nil {
		buffer = NewRingBuffer(1000)
	}
	return &BroadcastWriter{
		out:    out,
		buffer: buffer,
	}
}

// Listen sets what is called with every new line. It must not log.
func (w *BroadcastWriter) Listen(fn func(line string)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.listener = fn
}

// Write writes to the underlying writer, appends to the ring buffer, and tells the listener.
func (w *BroadcastWriter) Write(p []byte) (n int, err error) {
	if w.out != nil {
		n, err = w.out.Write(p)
	} else {
		n = len(p)
	}

	line := strings.TrimRight(string(p), "\r\n")
	if line != "" {
		w.buffer.Add(line)

		w.mu.RLock()
		listener := w.listener
		w.mu.RUnlock()
		if listener != nil {
			listener(line)
		}
	}

	return n, err
}

var (
	defaultBuffer = NewRingBuffer(1000)
	defaultWriter = NewBroadcastWriter(os.Stdout, defaultBuffer)
)

// Listen sets what is called with every line that the default logger writes. It must not log.
func Listen(fn func(line string)) {
	defaultWriter.Listen(fn)
}

// GetLogs returns all log entries currently stored in the default application buffer.
func GetLogs() []string {
	return defaultBuffer.GetAll()
}

// ClearLogs empties the default application buffer.
func ClearLogs() {
	defaultBuffer.Clear()
}

// InitDefaultLogger configures log/slog with a TextHandler writing to the default BroadcastWriter
// at LevelDebug, setting it as the global slog default logger and returning it.
func InitDefaultLogger() *slog.Logger {
	logger := slog.New(slog.NewTextHandler(defaultWriter, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))
	slog.SetDefault(logger)
	return logger
}

package ipc

import (
	"sync"
	"time"
)

const (
	logBatchInterval = 50 * time.Millisecond
	logBatchMaxBytes = 256 * 1024
)

// logBatcher groups log lines into one event per interval, because every event goes to every window.
type logBatcher struct {
	send func([]LogPayload)

	mu    sync.Mutex
	lines []LogPayload
	bytes int
}

func (l *logBatcher) add(line LogPayload) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.lines) == 0 {
		time.AfterFunc(logBatchInterval, l.flush)
	}
	l.lines = append(l.lines, line)
	l.bytes += len(line.Line) + 200 // roughly what the other fields take
	if l.bytes >= logBatchMaxBytes {
		l.flushLocked()
	}
}

// flush sends the waiting lines now.
func (l *logBatcher) flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.flushLocked()
}

// flushLocked sends while holding the lock, which keeps batches in order.
func (l *logBatcher) flushLocked() {
	if len(l.lines) == 0 {
		return
	}
	l.send(l.lines)
	l.lines, l.bytes = nil, 0
}

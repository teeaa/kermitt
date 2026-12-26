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
	send    func([]LogPayload)
	sending sync.Mutex // held while sending, which keeps batches in order; taken before mu

	mu    sync.Mutex
	lines []LogPayload
	bytes int
	timer *time.Timer // sends the waiting lines
}

func (l *logBatcher) add(line LogPayload) {
	l.mu.Lock()
	if len(l.lines) == 0 {
		l.timer = time.AfterFunc(logBatchInterval, l.flush)
	}
	l.lines = append(l.lines, line)
	l.bytes += len(line.Line) + 200 // roughly what the other fields take
	full := l.bytes >= logBatchMaxBytes
	l.mu.Unlock()
	if full {
		l.flush()
	}
}

// flush sends the waiting lines now. When it returns, all lines added before have been sent.
func (l *logBatcher) flush() {
	l.sending.Lock()
	defer l.sending.Unlock()
	l.mu.Lock()
	lines := l.lines
	if len(lines) > 0 {
		l.timer.Stop()
		l.lines, l.bytes = nil, 0
	}
	l.mu.Unlock()
	if len(lines) > 0 {
		l.send(lines)
	}
}

package kube

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"sync"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
)

// LogStreamOptions specifies parameters for retrieving container logs from Kubernetes.
type LogStreamOptions struct {
	Namespace     string
	PodName       string
	ContainerName string
	TailLines     *int64
	Follow        bool
	Timestamps    bool
	Previous      bool
	SinceSeconds  *int64
	AllLines      bool

	// Reconnect gives the client to go on with when a followed stream ends before its container has finished.
	// An error means to try again later. Without it, or without Timestamps, the stream ends there.
	Reconnect func() (kubernetes.Interface, error)
	// OnStatus is told when the stream is interrupted and goes on, in order with the lines.
	OnStatus func(status string)
}

// streamEntry identifies one run of a stream. Cancelling it also ends a read that is waiting for the server.
type streamEntry struct {
	cancel context.CancelFunc
}

// LogStreamManager manages active Kubernetes log stream goroutines and their cancellation tokens.
type LogStreamManager struct {
	mu            sync.RWMutex
	activeStreams map[string]*streamEntry
}

// NewLogStreamManager initializes a new LogStreamManager instance.
func NewLogStreamManager() *LogStreamManager {
	return &LogStreamManager{
		activeStreams: make(map[string]*streamEntry),
	}
}

// StartStream begins streaming container logs from client-go line-by-line in a background goroutine.
// ctx only limits how long connecting may take; StopStream ends the stream.
func (m *LogStreamManager) StartStream(
	ctx context.Context,
	clientset kubernetes.Interface,
	streamID string,
	opts LogStreamOptions,
	onLine func(line string),
	onEnd func(reason string),
	onError func(err error),
) error {
	if clientset == nil {
		return fmt.Errorf("kubernetes clientset is nil")
	}
	if opts.PodName == "" {
		return fmt.Errorf("podName is required")
	}
	if opts.Namespace == "" {
		return fmt.Errorf("namespace is required")
	}
	if streamID == "" {
		return fmt.Errorf("streamID is required")
	}

	var tailLines *int64
	if opts.TailLines != nil && *opts.TailLines > 0 {
		tailLines = opts.TailLines
	} else if !opts.AllLines && (opts.SinceSeconds == nil || *opts.SinceSeconds <= 0) {
		defaultTail := int64(500)
		tailLines = &defaultTail
	}

	follow := opts.Follow
	if opts.Previous {
		follow = false // Previous logs cannot be followed; stream until EOF
	}

	podLogOpts := corev1.PodLogOptions{
		Follow:     follow,
		TailLines:  tailLines,
		Previous:   opts.Previous,
		Timestamps: opts.Timestamps,
	}
	if opts.ContainerName != "" {
		podLogOpts.Container = opts.ContainerName
	}
	if opts.SinceSeconds != nil && *opts.SinceSeconds > 0 {
		podLogOpts.SinceSeconds = opts.SinceSeconds
	}

	// Safely terminate any previous stream registered under the exact same streamID
	m.mu.Lock()
	if oldEntry, exists := m.activeStreams[streamID]; exists {
		oldEntry.cancel()
		delete(m.activeStreams, streamID)
	}

	// Create cancellable stream context decoupled from caller request context
	streamCtx, cancel := context.WithCancel(context.Background())
	entry := &streamEntry{cancel: cancel}
	m.activeStreams[streamID] = entry
	m.mu.Unlock()

	req := clientset.CoreV1().Pods(opts.Namespace).GetLogs(opts.PodName, &podLogOpts)
	stopWaiting := context.AfterFunc(ctx, cancel)
	stream, err := req.Stream(streamCtx)
	if !stopWaiting() && (err == nil || errors.Is(err, context.Canceled)) { // ctx ended, which cancels the stream
		if stream != nil {
			_ = stream.Close()
		}
		err = ctx.Err()
	}
	if err != nil {
		m.mu.Lock()
		if current, ok := m.activeStreams[streamID]; ok && current == entry {
			delete(m.activeStreams, streamID)
		}
		m.mu.Unlock()
		cancel()
		slog.Warn("[LOGS] Failed to open log stream",
			"streamId", streamID,
			"namespace", opts.Namespace,
			"pod", opts.PodName,
			"container", opts.ContainerName,
			"previous", opts.Previous,
			"error", err,
		)
		return fmt.Errorf("failed to open log stream for pod %s/%s (container=%q): %w", opts.Namespace, opts.PodName, opts.ContainerName, err)
	}

	m.mu.Lock()
	// Ensure stream was not stopped while req.Stream was connecting
	stopped := m.activeStreams[streamID] != entry
	m.mu.Unlock()
	if stopped {
		_ = stream.Close()
		cancel()
		return fmt.Errorf("stream %q was cancelled during initialization", streamID)
	}

	slog.Info("[LOGS] Started log stream session", "streamId", streamID, "pod", opts.PodName, "container", opts.ContainerName, "previous", opts.Previous)

	go func() {
		defer func() {
			if r := recover(); r != nil {
				slog.Error("[LOGS] Panic recovered in log stream reader", "streamId", streamID, "panic", r)
			}
		}()
		defer func() {
			m.mu.Lock()
			if current, ok := m.activeStreams[streamID]; ok && current == entry {
				delete(m.activeStreams, streamID)
			}
			m.mu.Unlock()
			cancel()
		}()

		var follower *logFollower
		if follow && opts.Timestamps && opts.Reconnect != nil {
			follower = newLogFollower(opts, podLogOpts)
		}
		var readErr error
		for {
			readErr = readLog(streamCtx, stream, follower, onLine)
			_ = stream.Close()
			if follower == nil || streamCtx.Err() != nil {
				break
			}
			if stream = follower.reopen(streamCtx, errors.Is(readErr, io.EOF)); stream == nil {
				readErr = io.EOF
				break
			}
		}

		if streamCtx.Err() == nil && !errors.Is(readErr, io.EOF) {
			slog.Warn("[LOGS] Stream reader encountered error", "streamId", streamID, "error", readErr)
			if onError != nil {
				onError(readErr)
			}
		}

		if onEnd != nil {
			if streamCtx.Err() != nil {
				onEnd("stopped")
			} else {
				onEnd("eof")
			}
		}
		slog.Debug("[LOGS] Stream session concluded", "streamId", streamID)
	}()

	return nil
}

func newLogReader(stream io.Reader) *bufio.Reader { return bufio.NewReaderSize(stream, 64*1024) }

// readLog gives the lines of a stream to onLine until it ends, without those that follower has had before.
func readLog(ctx context.Context, stream io.Reader, follower *logFollower, onLine func(line string)) error {
	reader := newLogReader(stream)
	for {
		line, err := readLogLine(reader)
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			return err
		}
		if onLine != nil && (follower == nil || follower.isNew(line)) {
			onLine(line)
		}
	}
}

const (
	maxLogLineBytes  = 1024 * 1024
	truncatedLogNote = " … [line cut off at 1 MB]"
)

// readLogLine returns the next line without its line ending. The part of a line beyond
// maxLogLineBytes is skipped, so one huge line can't end the stream or fill the memory.
func readLogLine(r *bufio.Reader) (string, error) {
	var line []byte
	truncated := false
	for {
		part, more, err := r.ReadLine()
		if err != nil {
			return "", err
		}
		if room := maxLogLineBytes - len(line); len(part) > room {
			part = part[:room]
			truncated = true
		}
		line = append(line, part...)
		if !more {
			break
		}
	}
	if truncated {
		return string(line[:completeUTF8Len(line)]) + truncatedLogNote, nil
	}
	return string(line), nil
}

// StopStream cancels the context for an active log stream and releases resources.
// It is idempotent: if the stream has already finished, concluded, or does not exist,
// it only logs that at debug level.
func (m *LogStreamManager) StopStream(streamID string) {
	m.mu.Lock()
	entry, exists := m.activeStreams[streamID]
	if exists {
		delete(m.activeStreams, streamID)
	}
	m.mu.Unlock()

	if !exists {
		slog.Debug("StopLogStream called on inactive or concluded stream", "streamId", streamID)
		return
	}

	entry.cancel()
	slog.Info("[LOGS] Stopped log stream session", "streamId", streamID)
}

// StopAll cancels and closes all active log streams immediately.
func (m *LogStreamManager) StopAll() {
	m.mu.Lock()
	entries := make([]*streamEntry, 0, len(m.activeStreams))
	for id, entry := range m.activeStreams {
		entries = append(entries, entry)
		delete(m.activeStreams, id)
	}
	m.mu.Unlock()

	for _, entry := range entries {
		entry.cancel()
	}
	slog.Info("[LOGS] Stopped all active log stream sessions", "count", len(entries))
}

// ActiveStreamCount returns the count of ongoing log streaming sessions.
func (m *LogStreamManager) ActiveStreamCount() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.activeStreams)
}

// HasStream checks if a stream session is currently active.
func (m *LogStreamManager) HasStream(streamID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	_, exists := m.activeStreams[streamID]
	return exists
}

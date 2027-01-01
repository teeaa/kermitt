package kube

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

// terminalSizeQueue implements remotecommand.TerminalSizeQueue to dynamically
// transmit PTY dimension resize events from xterm.js to client-go SPDY stream.
type terminalSizeQueue struct {
	sizeChan chan *remotecommand.TerminalSize
	last     atomic.Pointer[remotecommand.TerminalSize]
	done     chan struct{}
}

func newTerminalSizeQueue() *terminalSizeQueue {
	return &terminalSizeQueue{
		sizeChan: make(chan *remotecommand.TerminalSize, 16),
		done:     make(chan struct{}),
	}
}

// Next blocks until a new terminal size is pushed, or returns nil when closed.
func (q *terminalSizeQueue) Next() *remotecommand.TerminalSize {
	select {
	case size := <-q.sizeChan:
		return size
	case <-q.done:
		return nil
	}
}

// close releases the stream waiting in Next. Call it once, when that stream has ended.
func (q *terminalSizeQueue) close() {
	close(q.done)
}

// resize pushes new columns and rows dimensions. It never blocks.
func (q *terminalSizeQueue) resize(cols, rows uint16) {
	if cols == 0 || rows == 0 {
		return
	}
	size := &remotecommand.TerminalSize{Width: cols, Height: rows}
	q.last.Store(size)
	select {
	case q.sizeChan <- size:
	default:
		// Drain older size if queue is full, then push the newest dimensions
		select {
		case <-q.sizeChan:
		default:
		}
		select {
		case q.sizeChan <- size:
		default:
		}
	}
}

// chunkWriter routes shell output to an event callback as text. A character split over two writes is
// held back until it is complete.
type chunkWriter struct {
	onChunk func(text string)
	partial []byte
}

func (w *chunkWriter) Write(p []byte) (n int, err error) {
	data := slices.Concat(w.partial, p)
	end := completeUTF8Len(data)
	if end > 0 {
		w.onChunk(string(data[:end]))
	}
	w.partial = append([]byte(nil), data[end:]...)
	return len(p), nil
}

// completeUTF8Len returns the length of b without a character that is cut off at its end.
func completeUTF8Len(b []byte) int {
	for i := len(b) - 1; i >= 0 && i >= len(b)-utf8.UTFMax; i-- {
		if utf8.RuneStart(b[i]) {
			if !utf8.FullRune(b[i:]) {
				return i
			}
			break
		}
	}
	return len(b)
}

// shellMissing reports whether an exec attempt failed because the container lacks that shell. A shell
// that sent output did start, so whatever it exited with came from the user's last command. Docker is
// the exception: it sends its own "cannot start" message as output.
func shellMissing(err error, firstOutput *string, duration time.Duration) bool {
	if err == nil {
		return false
	}
	if firstOutput != nil {
		return strings.HasPrefix(*firstOutput, "OCI runtime exec failed")
	}
	if exitErr, ok := err.(interface{ ExitStatus() int }); ok && (exitErr.ExitStatus() == 127 || exitErr.ExitStatus() == 126) {
		return true
	}
	msg := strings.ToLower(err.Error())
	// client-go gives only text for what fails before the container runtime is asked to start the shell, such as
	// a missing permission, a paused login or a container that is not running
	if strings.HasPrefix(msg, "error sending request") || strings.HasPrefix(msg, "unable to upgrade connection") {
		return false
	}
	for _, hint := range []string{"not found", "executable", "no such file", "exit code 126", "exit code 127", "exit status 126", "exit status 127"} {
		if strings.Contains(msg, hint) {
			return true
		}
	}
	return duration < 1500*time.Millisecond
}

// ExecSession tracks the active state of an interactive PTY session.
type ExecSession struct {
	sessionID   string
	namespace   string
	podName     string
	container   string
	stdinWriter io.WriteCloser
	sizeQueue   *terminalSizeQueue
	cancel      context.CancelFunc
	closed      atomic.Bool
}

// ExecSessionManager orchestrates concurrent interactive Pod Exec sessions in a thread-safe manner.
type ExecSessionManager struct {
	mu       sync.RWMutex
	sessions map[string]*ExecSession
	sequence atomic.Uint64
}

// NewExecSessionManager initializes an ExecSessionManager instance.
func NewExecSessionManager() *ExecSessionManager {
	return &ExecSessionManager{
		sessions: make(map[string]*ExecSession),
	}
}

// StartSession initiates an interactive PTY shell session via client-go SPDY executor.
func (m *ExecSessionManager) StartSession(
	ctx context.Context,
	namespace string,
	podName string,
	containerName string,
	command []string,
	cols uint16,
	rows uint16,
	clientset kubernetes.Interface,
	restConfig *rest.Config,
	onStdout func(sessionID string, chunk string),
	onExit func(sessionID string, exitCode int, err error),
) (string, error) {
	if clientset == nil {
		return "", fmt.Errorf("kubernetes clientset is nil")
	}
	if restConfig == nil {
		return "", fmt.Errorf("kubernetes rest.Config is nil")
	}
	if namespace == "" {
		return "", fmt.Errorf("namespace is required")
	}
	if podName == "" {
		return "", fmt.Errorf("podName is required")
	}

	// Auto-resolve the default container if not explicitly specified
	if containerName == "" {
		pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, podName, metav1.GetOptions{})
		if err == nil {
			containerName = DefaultContainer(pod)
		}
	}

	sessionID := fmt.Sprintf("exec-%d-%s", m.sequence.Add(1), podName)

	stdinReader, stdinWriter := io.Pipe()
	sizeQueue := newTerminalSizeQueue()
	if cols > 0 && rows > 0 {
		sizeQueue.resize(cols, rows)
	}

	sessionCtx, cancel := context.WithCancel(context.Background())

	session := &ExecSession{
		sessionID:   sessionID,
		namespace:   namespace,
		podName:     podName,
		container:   containerName,
		stdinWriter: stdinWriter,
		sizeQueue:   sizeQueue,
		cancel:      cancel,
	}

	m.mu.Lock()
	m.sessions[sessionID] = session
	m.mu.Unlock()

	slog.Info("Starting pod exec session",
		"sessionID", sessionID,
		"pod", podName,
		"namespace", namespace,
		"container", containerName,
	)

	// Launch background SPDY streaming executor
	go func() {
		defer func() {
			_ = m.StopSession(sessionID)
		}()

		// Copy rest.Config and zero out timeout for long-lived interactive terminal stream
		streamConfig := rest.CopyConfig(restConfig)
		streamConfig.Timeout = 0

		commandsToTry := [][]string{
			{"/bin/bash"},
			{"/bin/sh"},
		}
		if len(command) > 0 {
			commandsToTry = [][]string{command}
		}

		var finalErr error
		var finalExitCode int

		for i, cmd := range commandsToTry {
			if finalErr = sessionCtx.Err(); finalErr != nil {
				finalExitCode = 1
				break
			}

			slog.Debug("Executing shell command attempt",
				"sessionID", sessionID,
				"command", cmd,
				"attempt", i+1,
			)

			req := clientset.CoreV1().RESTClient().Post().
				Resource("pods").
				Namespace(namespace).
				Name(podName).
				SubResource("exec").
				VersionedParams(&corev1.PodExecOptions{
					Container: containerName,
					Command:   cmd,
					Stdin:     true,
					Stdout:    true,
					TTY:       true, // which has no separate stderr
				}, scheme.ParameterCodec)

			executor, err := remotecommand.NewSPDYExecutor(streamConfig, "POST", req.URL())
			if err != nil {
				slog.Warn("Failed to create SPDY executor", "error", err, "command", cmd)
				finalErr = err
				finalExitCode = 1
				break // another shell would fail the same way
			}

			var firstOutput atomic.Pointer[string]
			stdoutWriter := &chunkWriter{
				onChunk: func(text string) {
					firstOutput.CompareAndSwap(nil, &text)
					if onStdout != nil {
						onStdout(sessionID, text)
					}
				},
			}

			streamStart := time.Now()
			streamErr := executor.StreamWithContext(sessionCtx, remotecommand.StreamOptions{
				Stdin:             stdinReader,
				Stdout:            stdoutWriter,
				Tty:               true,
				TerminalSizeQueue: sizeQueue,
			})

			sizeQueue.close()

			isMissingBinary := sessionCtx.Err() == nil && shellMissing(streamErr, firstOutput.Load(), time.Since(streamStart))

			if isMissingBinary && i < len(commandsToTry)-1 {
				slog.Info("Exec attempt failed, falling back to next shell",
					"sessionID", sessionID,
					"failedCmd", cmd,
					"nextCmd", commandsToTry[i+1],
					"error", streamErr,
				)
				// Give the next shell its own stdin pipe and size queue, starting at the current size
				_ = stdinWriter.Close()
				stdinReader, stdinWriter = io.Pipe()
				m.mu.Lock()
				size := sizeQueue.last.Load()
				sizeQueue = newTerminalSizeQueue()
				if size != nil {
					sizeQueue.resize(size.Width, size.Height)
				}
				if curr, ok := m.sessions[sessionID]; ok {
					curr.stdinWriter = stdinWriter
					curr.sizeQueue = sizeQueue
				}
				m.mu.Unlock()
				continue
			}

			if isMissingBinary && len(commandsToTry) > 1 && i == len(commandsToTry)-1 {
				// All fallback shells failed (distroless or scratch container)
				slog.Warn("No compatible shell found in container",
					"sessionID", sessionID,
					"pod", podName,
					"container", containerName,
					"error", streamErr,
				)
				if onStdout != nil {
					onStdout(sessionID,
						"\r\n\x1b[31m[EXEC ERROR] No compatible shell (/bin/bash, /bin/sh) found in container '"+containerName+"'.\x1b[0m\r\n"+
							"\x1b[33mNote: Distroless or scratch-based images (such as etcd) do not include shell binaries.\x1b[0m\r\n")
				}
				finalExitCode = 127
				finalErr = fmt.Errorf("no compatible shell (/bin/bash, /bin/sh) found in container %s", containerName)
				break
			}

			finalErr = streamErr
			if streamErr != nil {
				if exitErr, ok := streamErr.(interface{ ExitStatus() int }); ok {
					finalExitCode = exitErr.ExitStatus()
					finalErr = nil // the shell ran, and this is what its last command left
				} else {
					finalExitCode = 1
				}
			} else {
				finalExitCode = 0
			}
			break
		}

		slog.Info("Pod exec session terminated",
			"sessionID", sessionID,
			"exitCode", finalExitCode,
			"error", finalErr,
		)

		if onExit != nil {
			onExit(sessionID, finalExitCode, finalErr)
		}
	}()

	return sessionID, nil
}

// Write transmits keystrokes or data from the UI directly into the remote stdin pipe.
func (m *ExecSessionManager) Write(sessionID string, data string) error {
	m.mu.RLock()
	session, exists := m.sessions[sessionID]
	var stdin io.WriteCloser
	if session != nil {
		stdin = session.stdinWriter // replaced when the session falls back to another shell
	}
	m.mu.RUnlock()

	if !exists || session == nil {
		return fmt.Errorf("exec session %q not found", sessionID)
	}
	if session.closed.Load() {
		return fmt.Errorf("exec session %q is closed", sessionID)
	}

	if stdin == nil {
		return fmt.Errorf("exec session %q has no stdin writer", sessionID)
	}

	_, err := stdin.Write([]byte(data))
	return err
}

// Resize pushes new columns and rows dimensions to the active terminal size queue.
func (m *ExecSessionManager) Resize(sessionID string, cols, rows uint16) error {
	// Held throughout, so a resize cannot land on a size queue that is just being replaced
	m.mu.RLock()
	defer m.mu.RUnlock()
	session, exists := m.sessions[sessionID]

	if !exists || session == nil {
		return fmt.Errorf("exec session %q not found", sessionID)
	}
	if session.closed.Load() {
		return nil
	}

	session.sizeQueue.resize(cols, rows)
	return nil
}

// StopSession closes an active exec session by its sessionID.
func (m *ExecSessionManager) StopSession(sessionID string) error {
	m.mu.Lock()
	session, exists := m.sessions[sessionID]
	delete(m.sessions, sessionID)
	m.mu.Unlock()

	if !exists || session == nil {
		return nil // Idempotent termination
	}

	if session.closed.CompareAndSwap(false, true) {
		if session.cancel != nil {
			session.cancel()
		}
		if session.stdinWriter != nil {
			_ = session.stdinWriter.Close()
		}
	}
	return nil
}

// StopAll terminates all running exec sessions and frees active resources.
func (m *ExecSessionManager) StopAll() {
	m.mu.Lock()
	sessions := make([]*ExecSession, 0, len(m.sessions))
	for _, s := range m.sessions {
		sessions = append(sessions, s)
	}
	m.sessions = make(map[string]*ExecSession)
	m.mu.Unlock()

	for _, s := range sessions {
		if s.closed.CompareAndSwap(false, true) {
			if s.cancel != nil {
				s.cancel()
			}
			if s.stdinWriter != nil {
				_ = s.stdinWriter.Close()
			}
		}
	}
}

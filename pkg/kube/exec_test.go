package kube

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/remotecommand"
	"k8s.io/streaming/pkg/httpstream"
)

func TestTerminalSizeQueue_Resize(t *testing.T) {
	q := newTerminalSizeQueue()

	q.resize(80, 24)
	size := q.Next()
	if size == nil {
		t.Fatal("expected non-nil terminal size")
	}
	if size.Width != 80 || size.Height != 24 {
		t.Fatalf("expected 80x24, got %dx%d", size.Width, size.Height)
	}

	// Zero dimensions should be ignored
	q.resize(0, 0)
	select {
	case <-q.sizeChan:
		t.Fatal("expected zero dimensions to be ignored")
	default:
	}
}

func TestExecSessionManager_Validation(t *testing.T) {
	mgr := NewExecSessionManager()
	ctx := context.Background()

	// Missing clientset
	_, err := mgr.StartSession(ctx, "default", "pod-1", "c-1", nil, 80, 24, nil, nil, nil, nil)
	if err == nil {
		t.Fatal("expected error with nil clientset")
	}
}

func TestExecSessionManager_LifecycleAndConcurrency(t *testing.T) {
	mgr := NewExecSessionManager()

	// Stop non-existent session should be idempotent
	if err := mgr.StopSession("non-existent"); err != nil {
		t.Fatalf("expected nil error stopping nonexistent session, got %v", err)
	}

	// Write to non-existent session
	if err := mgr.Write("non-existent", "ls\n"); err == nil {
		t.Fatal("expected error writing to non-existent session")
	}

	// Resize non-existent session
	if err := mgr.Resize("non-existent", 100, 40); err == nil {
		t.Fatal("expected error resizing non-existent session")
	}

	// Concurrent StopSession and StopAll
	const numGoroutines = 30
	var wg sync.WaitGroup
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		sessionID := fmt.Sprintf("session-%d", i)
		go func(id string) {
			defer wg.Done()
			_ = mgr.StopSession(id)
			_ = mgr.Write(id, "data")
			_ = mgr.Resize(id, 80, 24)
		}(sessionID)
	}
	wg.Wait()

	mgr.StopAll()
}

func TestExecSessionManager_WriteAndResizeClosed(t *testing.T) {
	mgr := NewExecSessionManager()
	sessionID := "test-session-1"

	mgr.mu.Lock()
	sessionCtx, cancel := context.WithCancel(context.Background())
	mgr.sessions[sessionID] = &ExecSession{
		sessionID: sessionID,
		sizeQueue: newTerminalSizeQueue(),
		ctx:       sessionCtx,
		cancel:    cancel,
	}
	mgr.mu.Unlock()

	// Resize active
	if err := mgr.Resize(sessionID, 120, 30); err != nil {
		t.Fatalf("expected resize to succeed, got %v", err)
	}

	// Stop session
	if err := mgr.StopSession(sessionID); err != nil {
		t.Fatalf("expected stop to succeed, got %v", err)
	}

	// Write after stop should return error
	if err := mgr.Write(sessionID, "test"); err == nil {
		t.Fatal("expected write to return error on closed session")
	}
}

func TestTerminalSizeQueue_CloseReleasesWaiter(t *testing.T) {
	q := newTerminalSizeQueue()
	released := make(chan *remotecommand.TerminalSize)
	go func() { released <- q.Next() }()
	q.close()
	select {
	case size := <-released:
		if size != nil {
			t.Errorf("expected nil from a closed queue, got %+v", size)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Next still waits after close")
	}
}

func TestStartSession_FallsBackOnlyWhenBashIsMissing(t *testing.T) {
	tests := map[string]struct {
		bashOutput string
		bashExit   int
		want       []string
	}{
		"typo before exit":        {"$ gti status\r\nbash: gti: command not found\r\n", 127, []string{"/bin/bash"}},
		"no bash":                 {"", 126, []string{"/bin/bash", "/bin/sh"}},
		"no bash, Docker runtime": {"OCI runtime exec failed: exec failed: \"/bin/bash\": no such file", 126, []string{"/bin/bash", "/bin/sh"}},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var shells []string
			sizes := map[string]remotecommand.TerminalSize{}
			// error, stdin, stdout and resize
			clientset, cfg := newExecStreamServer(t, 4, func(cmd []string, streams map[string]httpstream.Stream) int {
				var size remotecommand.TerminalSize
				resize := streams[corev1.StreamTypeResize]
				timeout := time.AfterFunc(5*time.Second, func() { _ = resize.Reset() })
				_ = json.NewDecoder(resize).Decode(&size)
				timeout.Stop()
				mu.Lock()
				shells = append(shells, cmd[0])
				sizes[cmd[0]] = size
				mu.Unlock()
				if cmd[0] == "/bin/bash" {
					_, _ = io.WriteString(streams[corev1.StreamTypeStdout], tc.bashOutput)
					return tc.bashExit
				}
				return 0
			})

			exited := make(chan int, 1)
			_, err := NewExecSessionManager().StartSession(context.Background(), "default", "p", "c", nil, 100, 40, clientset, cfg,
				func(string, string) {}, func(_ string, code int, _ error) { exited <- code })
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-exited:
			case <-time.After(20 * time.Second):
				t.Fatal("session did not end")
			}

			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(shells, tc.want) {
				t.Errorf("started %v, want %v", shells, tc.want)
			}
			for shell, size := range sizes {
				if size.Width != 100 || size.Height != 40 {
					t.Errorf("%s started at %dx%d, want 100x40", shell, size.Width, size.Height)
				}
			}
		})
	}
}

func TestChunkWriter_KeepsSplitCharactersWhole(t *testing.T) {
	text := "pää €5 🐸!"
	for size := 1; size <= 4; size++ {
		var chunks []string
		w := &chunkWriter{onChunk: func(s string) { chunks = append(chunks, s) }}
		for part := range slices.Chunk([]byte(text), size) {
			if n, err := w.Write(part); n != len(part) || err != nil {
				t.Fatalf("Write returned %d, %v", n, err)
			}
		}
		for _, c := range chunks {
			if !utf8.ValidString(c) {
				t.Errorf("size %d: broken chunk %q", size, c)
			}
		}
		if got := strings.Join(chunks, ""); got != text {
			t.Errorf("size %d: got %q, want %q", size, got, text)
		}
	}

	// Output that isn't UTF-8 at all must still come through at once
	var got string
	w := &chunkWriter{onChunk: func(s string) { got += s }}
	_, _ = w.Write([]byte("\xff\xff$ "))
	if got != "\xff\xff$ " {
		t.Errorf("got %q", got)
	}
}

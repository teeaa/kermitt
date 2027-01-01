package kube

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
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
	_, cancel := context.WithCancel(context.Background())
	mgr.sessions[sessionID] = &ExecSession{
		sessionID: sessionID,
		sizeQueue: newTerminalSizeQueue(),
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

func TestStartSession_AnExitCodeIsNoError(t *testing.T) {
	for _, want := range []int{3, 127} {
		clientset, cfg := newExecStreamServer(t, 4, func(_ []string, streams map[string]httpstream.Stream) int {
			_, _ = io.WriteString(streams[corev1.StreamTypeStdout], "$ ")
			return want
		})
		exited := make(chan struct{})
		_, err := NewExecSessionManager().StartSession(context.Background(), "default", "p", "c", nil, 100, 40, clientset, cfg, nil,
			func(_ string, code int, err error) {
				if code != want || err != nil {
					t.Errorf("exited with %d: %v, want %d and no error", code, err, want)
				}
				close(exited)
			})
		if err != nil {
			t.Fatal(err)
		}
		select {
		case <-exited:
		case <-time.After(10 * time.Second):
			t.Fatal("the session did not end")
		}
	}
}

func TestStartSession_ReportsWhatPreventedTheShell(t *testing.T) {
	refuse := func(code int, message string) http.HandlerFunc {
		return func(w http.ResponseWriter, _ *http.Request) { http.Error(w, message, code) }
	}
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		want    string
	}{
		"no permission":     {refuse(http.StatusForbidden, `pods "p" is forbidden`), "is forbidden"},
		"no container":      {refuse(http.StatusNotFound, `container not found ("c")`), "container not found"},
		"connection is cut": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, "error sending request"},
	} {
		t.Run(name, func(t *testing.T) {
			asked := make(chan struct{}, 2)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked <- struct{}{}
				tc.handler(w, r)
			}))
			defer srv.Close()
			cfg := &rest.Config{Host: srv.URL}
			clientset, err := kubernetes.NewForConfig(cfg)
			if err != nil {
				t.Fatal(err)
			}
			mgr := NewExecSessionManager()
			defer mgr.StopAll()
			exited := make(chan error, 1)
			_, err = mgr.StartSession(context.Background(), "default", "p", "c", nil, 100, 40, clientset, cfg,
				func(_, chunk string) { t.Errorf("unexpected output %q", chunk) },
				func(_ string, _ int, err error) { exited <- err })
			if err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-exited:
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("got %v, want %q", err, tc.want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the session did not end")
			}
			if len(asked) != 1 {
				t.Error("tried another shell")
			}
		})
	}
}

func TestStartSession_FailsWithoutAnExecutor(t *testing.T) {
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: "http://cluster"})
	if err != nil {
		t.Fatal(err)
	}
	cfg := &rest.Config{Host: "https://cluster", TLSClientConfig: rest.TLSClientConfig{CAFile: filepath.Join(t.TempDir(), "missing")}}
	exited := make(chan struct{})
	_, err = NewExecSessionManager().StartSession(context.Background(), "default", "p", "c", nil, 100, 40, clientset, cfg, nil,
		func(_ string, code int, err error) {
			if code != 1 || err == nil {
				t.Errorf("exited with %d: %v", code, err)
			}
			close(exited)
		})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("the session did not end")
	}
}

func TestStopSession_ReportsTheExit(t *testing.T) {
	started, release := make(chan struct{}, 2), make(chan struct{})
	defer close(release)
	clientset, cfg := newExecStreamServer(t, 4, func([]string, map[string]httpstream.Stream) int {
		started <- struct{}{}
		<-release
		return 0
	})
	mgr := NewExecSessionManager()
	exited := make(chan error, 1)
	id, err := mgr.StartSession(context.Background(), "default", "p", "c", nil, 100, 40, clientset, cfg,
		func(_, chunk string) { t.Errorf("unexpected output %q", chunk) },
		func(_ string, _ int, err error) { exited <- err })
	if err != nil {
		t.Fatal(err)
	}
	<-started
	_ = mgr.StopSession(id)
	select {
	case err := <-exited:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the end of the session was not reported")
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

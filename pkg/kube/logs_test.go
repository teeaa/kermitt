package kube

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func TestLogStreamManager_Lifecycle(t *testing.T) {
	mgr := NewLogStreamManager()

	if count := mgr.ActiveStreamCount(); count != 0 {
		t.Fatalf("expected 0 active streams, got %d", count)
	}

	mgr.StopStream("nonexistent") // does nothing

	if mgr.HasStream("test-stream") {
		t.Fatal("expected HasStream to return false")
	}
}

func TestLogStreamManager_ConcurrentSafety(t *testing.T) {
	mgr := NewLogStreamManager()

	const numGoroutines = 50
	var wg sync.WaitGroup

	// Concurrently test HasStream, ActiveStreamCount, and StopStream
	for i := 0; i < numGoroutines; i++ {
		wg.Add(1)
		streamID := fmt.Sprintf("stream-%d", i)
		go func(id string) {
			defer wg.Done()
			_ = mgr.HasStream(id)
			_ = mgr.ActiveStreamCount()
			mgr.StopStream(id)
		}(streamID)
	}

	wg.Wait()
	mgr.StopAll()

	if count := mgr.ActiveStreamCount(); count != 0 {
		t.Fatalf("expected 0 active streams after StopAll, got %d", count)
	}
}

func TestReadLogLine_LongLineDoesNotEndTheStream(t *testing.T) {
	exact := strings.Repeat("x", maxLogLineBytes)
	r := bufio.NewReaderSize(strings.NewReader("first\r\n"+exact+"\n"+exact+"yyy\n\nlast"), 4096)
	for i, want := range []string{"first", exact, exact + truncatedLogNote, "", "last"} {
		got, err := readLogLine(r)
		if err != nil || got != want {
			t.Fatalf("line %d: got %d bytes (%v), want %d", i, len(got), err, len(want))
		}
	}
	if _, err := readLogLine(r); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestStopStreamClosesAReconnectedConnection(t *testing.T) {
	const pod = `{"kind":"Pod","apiVersion":"v1","spec":{"containers":[{"name":"app"}]},"status":{"phase":"Running","containerStatuses":[{"name":"app","state":{"running":{}}}]}}`
	var mu sync.Mutex
	opened := 0
	reconnected, closed := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/log") {
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, pod)
			return
		}
		mu.Lock()
		opened++
		first := opened == 1
		mu.Unlock()
		if first {
			_, _ = io.WriteString(w, "2026-01-01T00:00:00Z a\n")
			return
		}
		w.(http.Flusher).Flush()
		close(reconnected)
		<-r.Context().Done()
		close(closed)
	}))
	defer srv.Close()
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewLogStreamManager()
	defer mgr.StopAll()
	ended := make(chan string, 1)
	err = mgr.StartStream(context.Background(), clientset, "s", LogStreamOptions{
		Namespace: "ns", PodName: "api", ContainerName: "app", Follow: true, Timestamps: true,
		Reconnect: func() (kubernetes.Interface, error) { return clientset, nil },
	}, nil, func(reason string) { ended <- reason }, nil)
	if err != nil {
		t.Fatal(err)
	}
	timeout := time.After(20 * time.Second)
	select {
	case <-reconnected:
	case <-timeout:
		t.Fatal("the stream did not reconnect")
	}
	mgr.StopStream("s")
	select {
	case <-closed:
	case <-timeout:
		t.Fatal("the connection is still open")
	}
	if reason := <-ended; reason != "stopped" {
		t.Errorf("ended with %q", reason)
	}
}

func TestStartStream_StopsConnectingWithItsContext(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer srv.Close()
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	mgr := NewLogStreamManager()
	defer mgr.StopAll()
	failed := make(chan error, 1)
	go func() {
		failed <- mgr.StartStream(ctx, clientset, "s", LogStreamOptions{Namespace: "ns", PodName: "api"}, nil, nil, nil)
	}()
	select {
	case err := <-failed:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("got %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("still connecting")
	}
}

func TestStartStream_FailsWhenItsContextEndsAsItConnects(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: "http://cluster", Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		cancel()
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader("a\n"))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	mgr := NewLogStreamManager()
	defer mgr.StopAll()
	err = mgr.StartStream(ctx, clientset, "s", LogStreamOptions{Namespace: "ns", PodName: "api"}, nil, nil, nil)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("got %v", err)
	}
	if mgr.HasStream("s") {
		t.Error("the stream is still registered")
	}
}

// BenchmarkReadLog reads a followed stream and splits off the times, as is done for every line of every open log.
func BenchmarkReadLog(b *testing.B) {
	const lines = 1000
	var log strings.Builder
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for i := range lines {
		fmt.Fprintf(&log, "%s GET /api/v1/orders/%d 200 12.5ms\n", at.Add(time.Duration(i)*time.Millisecond).Format(time.RFC3339Nano), i)
	}
	b.SetBytes(int64(log.Len()))
	b.ReportAllocs()
	for b.Loop() {
		read := 0
		follower := newLogFollower(LogStreamOptions{}, corev1.PodLogOptions{})
		err := readLog(context.Background(), strings.NewReader(log.String()), follower, func(line string) {
			SplitLogTime(line)
			read++
		})
		if read != lines || !errors.Is(err, io.EOF) {
			b.Fatalf("read %d lines: %v", read, err)
		}
	}
}

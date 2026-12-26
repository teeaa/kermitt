package ipc

import (
	"strings"
	"testing"
	"time"
)

func TestLogBatcher(t *testing.T) {
	batches := make(chan []LogPayload, 10)
	b := &logBatcher{send: func(lines []LogPayload) { batches <- lines }}

	b.add(LogPayload{Line: "1"})
	b.add(LogPayload{Line: "2"})
	select {
	case got := <-batches:
		if len(got) != 2 || got[0].Line != "1" || got[1].Line != "2" {
			t.Fatalf("expected both lines in order, got %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("lines were never sent")
	}

	b.add(LogPayload{Line: "3"})
	b.flush()
	if len(batches) != 1 {
		t.Fatal("expected flush to send at once")
	}
	<-batches

	b.add(LogPayload{Line: strings.Repeat("x", logBatchMaxBytes)})
	if len(batches) != 1 {
		t.Fatal("expected a full batch to be sent at once")
	}
	if b.timer.Stop() {
		t.Error("the timer of a batch that was sent is still running")
	}
}

func TestLogBatcherSlowSend(t *testing.T) {
	sending, release := make(chan string), make(chan struct{})
	b := &logBatcher{send: func(lines []LogPayload) {
		sending <- lines[0].Line
		<-release
	}}
	b.add(LogPayload{Line: "1"})
	go b.flush()
	<-sending

	added := make(chan struct{})
	go func() {
		b.add(LogPayload{Line: "2"})
		close(added)
	}()
	select {
	case <-added:
	case <-time.After(5 * time.Second):
		t.Fatal("adding a line waits for the lines before it to be sent")
	}
	flushed := make(chan struct{})
	go func() {
		b.flush()
		close(flushed)
	}()
	select {
	case line := <-sending:
		t.Fatalf("%q was sent before the lines in front of it", line)
	case <-flushed:
		t.Fatal("flush returned before the lines were sent")
	case <-time.After(3 * logBatchInterval):
	}
	release <- struct{}{}
	if line := <-sending; line != "2" {
		t.Errorf("got %q", line)
	}
	close(release)
	<-flushed
}

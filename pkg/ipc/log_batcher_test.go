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
}

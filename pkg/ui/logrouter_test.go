package ui

import (
	"errors"
	"slices"
	"testing"

	"github.com/teeaa/kermitt/pkg/ipc"
)

func TestLogRouterKeepsLinesThatComeBeforeTheStreamID(t *testing.T) {
	var r logRouter
	var got []string
	h := logHandler{
		line:   func(l ipc.LogPayload) { got = append(got, l.Line) },
		status: func(status string) { got = append(got, status) },
		end:    func(reason string) { got = append(got, "end:"+reason) },
		fail:   func(string) { got = append(got, "fail") },
	}
	id, err := r.start(func() (string, error) {
		r.event([]ipc.LogPayload{{StreamID: "a", Line: "1"}, {StreamID: "other", Line: "x"}})
		return "a", nil
	}, h)
	if id != "a" || err != nil {
		t.Fatalf("start() = %q, %v", id, err)
	}
	r.event([]ipc.LogPayload{{StreamID: "a", Line: "2"}, {StreamID: "b", Line: "not ours"}})
	r.event(ipc.StreamStatusPayload{StreamID: "a", Status: ipc.StreamRestarted})
	r.event(ipc.StreamErrorPayload{StreamID: "a"})
	r.event(ipc.StreamEndPayload{StreamID: "a", Reason: "eof"})
	r.event([]ipc.LogPayload{{StreamID: "a", Line: "after the end"}})
	if want := []string{"1", "2", "restarted", "fail", "end:eof"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
	if len(r.early) != 0 || len(r.active) != 0 {
		t.Errorf("kept early %v and active %v", r.early, r.active)
	}

	// A stream that ended before its ID was known is not left behind
	_, _ = r.start(func() (string, error) { r.event(ipc.StreamEndPayload{StreamID: "c"}); return "c", nil }, h)
	_, err = r.start(func() (string, error) { return "", errors.New("no") }, h)
	if err == nil || len(r.active) != 0 {
		t.Errorf("err %v, active %v", err, r.active)
	}
	if r.event(ipc.KubeContext{}) {
		t.Error("took an event that is not about logs")
	}
}

func TestLogRouterIsFreeWhileAViewReadsALine(t *testing.T) {
	var r logRouter
	var got []string
	h := logHandler{line: func(l ipc.LogPayload) {
		got = append(got, l.Line)
		r.stop("other") // would hang if the router were locked
		if l.Line == "1" {
			r.event([]ipc.LogPayload{{StreamID: "a", Line: "3"}}) // must wait for the second line
		}
	}}
	_, _ = r.start(func() (string, error) {
		r.event([]ipc.LogPayload{{StreamID: "a", Line: "1"}, {StreamID: "a", Line: "2"}})
		return "a", nil
	}, h)
	r.event([]ipc.LogPayload{{StreamID: "a", Line: "4"}})
	if want := []string{"1", "2", "3", "4"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestLogRouterKeepsNoMoreThanAViewShows(t *testing.T) {
	var r logRouter
	_, _ = r.start(func() (string, error) {
		for range maxLogLines + 5 {
			r.event([]ipc.LogPayload{{StreamID: "stale"}})
		}
		r.event(ipc.StreamEndPayload{StreamID: "stale"})
		if kept := r.early["stale"]; len(kept) != maxLogLines || kept[len(kept)-1] != any(ipc.StreamEndPayload{StreamID: "stale"}) {
			t.Errorf("kept %d events", len(kept))
		}
		return "a", nil
	}, logHandler{})
}

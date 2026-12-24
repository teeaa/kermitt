package ui

import (
	"testing"
)

func TestLogStreamTitles(t *testing.T) {
	s := func(pod, container string) *podStream {
		return &podStream{LogStream: LogStream{"web", pod, container}}
	}
	for _, tt := range []struct {
		streams []*podStream
		want    string
	}{
		{nil, "No pods"},
		{[]*podStream{s("a", "x")}, "a"},
		{[]*podStream{s("a", "x"), s("a", "y")}, "a (2 containers)"},
		{[]*podStream{s("a", "x"), s("b", "x")}, "Combined (2 pods)"},
	} {
		if got := streamsTitle(tt.streams); got != tt.want {
			t.Errorf("streamsTitle() = %q, want %q", got, tt.want)
		}
	}
	if got := podCount(30); got != "25 of 30 pods" {
		t.Errorf("podCount(30) = %q", got)
	}
}

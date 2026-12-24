package main

import (
	"testing"

	"github.com/teeaa/kermitt/pkg/ui"
)

func TestOpenLogWindowNeedsStreams(t *testing.T) {
	if err := NewApp().OpenLogWindow(ui.LogTarget{Title: "Combined (0 pods)"}); err == nil {
		t.Fatal("expected an error without streams")
	}
}

package main

import (
	"encoding/json"
	"net/url"
	"slices"
	"testing"
)

func TestGetAppVersion(t *testing.T) {
	app := NewApp()
	v := app.GetAppVersion()
	if v == "" {
		t.Fatal("expected non-empty version string")
	}
	if v != version {
		t.Fatalf("expected version %q, got %q", version, v)
	}

	// Test overridden version
	originalVersion := version
	defer func() { version = originalVersion }()

	version = "v1.2.3"
	if got := app.GetAppVersion(); got != "v1.2.3" {
		t.Fatalf("expected overridden version 'v1.2.3', got %q", got)
	}
}

func TestLogWindowURLKeepsAllStreams(t *testing.T) {
	want := []LogWindowStream{{"shop", "web-1", "app"}, {"shop & co", "web-2", ""}}
	address, err := logWindowURL("staging/eu", "Combined (2 pods)", want, true)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	q := parsed.Query()
	var got []LogWindowStream
	if err := json.Unmarshal([]byte(q.Get("streams")), &got); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, want) || q.Get("window") != "log" || q.Get("context") != "staging/eu" || q.Get("title") != "Combined (2 pods)" || q.Get("previous") != "true" {
		t.Fatalf("unexpected window address %q", address)
	}
}

package ui

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestLogGridWidths(t *testing.T) {
	for s, want := range map[string]int{"": 0, "abc": 3, "a\tb": 6, "日本": 4, "é": 1, "e\u0301x": 2, "ok 👍 done": 10} {
		if got := cellsIn(s); got != want {
			t.Errorf("cellsIn(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestLogGridFindsTheByteAtAColumn(t *testing.T) {
	const s = "aé日b"
	for col, want := range []int{0, 1, 3, 3, 6, 7, 7} { // the wide character covers two columns
		if got := offsetAt(s, col); got != want {
			t.Errorf("offsetAt(%d) = %d, want %d", col, got, want)
		}
	}
	const accent = "abe\u0301d" // the accent has no column of its own
	for col, want := range []int{0, 1, 2, 5, 6, 6} {
		if got := offsetAt(accent, col); got != want {
			t.Errorf("offsetAt(%d) with an accent = %d, want %d", col, got, want)
		}
	}
}

// A line of 1 MB is the longest there is. It is wrapped again for every frame.
func TestLogGridWrapsALongLineInTime(t *testing.T) {
	for name, s := range map[string]string{
		"ascii":        strings.Repeat("x", 1<<20) + " … cut off",
		"a few others": strings.Repeat("é"+strings.Repeat("x", 1000), 1<<10),
	} {
		start := time.Now()
		lines := len(wrap(s, 100))
		took := time.Since(start)
		t.Logf("%s: %d lines in %v", name, lines, took)
		if want := (cellsIn(s) + 99) / 100; lines != want || took > time.Second {
			t.Errorf("%s: %d lines in %v, want %d", name, lines, took, want)
		}
	}
}

func TestLogGridWraps(t *testing.T) {
	tests := []struct {
		text string
		cols int
		want []string
	}{
		{"", 5, []string{""}},
		{"abcde", 5, []string{"abcde"}},
		{"abcdefg", 5, []string{"abcde", "fg"}},
		{"abcdefg", 0, []string{"abcdefg"}},
		{"ab\ncdefgh\n", 4, []string{"ab", "cdef", "gh", ""}},
		{"日本語", 5, []string{"日本", "語"}},
		{"日本", 1, []string{"日", "本"}},
	}
	for _, tt := range tests {
		var got []string
		for _, r := range wrap(tt.text, tt.cols) {
			got = append(got, tt.text[r.start:r.end])
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", tt.text, tt.cols, got, tt.want)
		}
	}
}

func TestLogGridWord(t *testing.T) {
	const s = `path="/api/v1/größe" ok`
	start, end := wordAt(s, strings.Index(s, "v1"))
	if s[start:end] != "/api/v1/größe" {
		t.Errorf("word = %q", s[start:end])
	}
}

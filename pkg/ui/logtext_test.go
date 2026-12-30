package ui

import (
	"fmt"
	"slices"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// Appending works out only what is new, and must come to the same as laying out and searching all lines.
func TestAppendingEqualsReplacingTheLines(t *testing.T) {
	texts := []string{"INFO ready", `got {"a":{"b":[1,2]}} ready`, "wide 日本語 ready", "", "a line that is a good deal wider than the others are, so that dropping it makes the text narrower", "two\nlines"}
	w := newWin(fakeApp(t, &fakeBridge{}))
	for _, wrapped := range []bool{false, true} {
		for _, following := range []bool{false, true} {
			fast, slow := newLogText(w), newLogText(w)
			for _, text := range []*logText{fast, slow} {
				text.wrapped, text.following, text.prefixes, text.timestamps = wrapped, following, true, true
				text.Layout(fluidui.ElementSize{Width: 400, Height: 200})
				text.search("ready")
			}
			var lines []*logLine
			n := 0
			for step, gone := range []int{0, 0, 3, 7, 1, 0, 24} {
				shown := len(lines)
				for range 8 {
					l := newLogLine(logLine{pod: "api-1", container: "app", timestamp: "10:00:00", text: texts[n*n%len(texts)]})
					l.banner = n%11 == 5
					lines = append(lines, l)
					n++
				}
				fast.appendLines(lines[shown:], gone)
				lines = lines[gone:]
				slow.setLines(lines)
				where := fmt.Sprintf("wrapped %v, following %v, step %d", wrapped, following, step)
				same := func(a, b logRow) bool {
					return a.logLine == b.logLine && a.text == b.text && a.open == b.open && a.first == b.first && a.lines == b.lines
				}
				if !slices.EqualFunc(fast.rows, slow.rows, same) || fast.total != slow.total || fast.widest != slow.widest {
					t.Fatalf("%s: laid out as %d lines of %d columns, want %d of %d", where, fast.total, fast.widest, slow.total, slow.widest)
				}
				if !slices.Equal(fast.matches, slow.matches) {
					t.Fatalf("%s: matches %v, want %v", where, fast.matches, slow.matches)
				}
				if fast.y != slow.y || fast.x != slow.x || fast.from != slow.from || fast.to != slow.to {
					t.Fatalf("%s: at %v with %v-%v selected, want %v with %v-%v", where, fast.y, fast.from, fast.to, slow.y, slow.from, slow.to)
				}
				for _, text := range []*logText{fast, slow} { // for the next step
					text.marksOf(text.rows[0], w.pal)
					i := slices.IndexFunc(text.rows, func(r logRow) bool { return r.hasJSON && !r.banner && !r.open })
					if i >= 0 {
						text.toggleJSON(i)
					}
					text.from, text.to = logPos{4, 0}, logPos{6, 0}
					if !following {
						text.y.ScrollTo(5 * text.lineH())
					}
				}
			}
			if len(fast.marks) > len(fast.rows) || len(fast.open) > len(fast.rows) {
				t.Errorf("keeps the marks of %d lines and %d open ones, for %d rows", len(fast.marks), len(fast.open), len(fast.rows))
			}
		}
	}
}

func TestAppendingKeepsTheCurrentMatch(t *testing.T) {
	text := newLogText(newWin(fakeApp(t, &fakeBridge{})))
	text.Layout(fluidui.ElementSize{Width: 400, Height: 200})
	line := func() *logLine { return newLogLine(logLine{text: "ready"}) }
	text.appendLines([]*logLine{line(), line(), line()}, 0)
	text.search("ready")
	text.moveMatch(2)
	for _, want := range []string{"2 of 3", "1 of 3", "1 of 3"} {
		text.appendLines([]*logLine{line()}, 1)
		if got := text.status(); got != want {
			t.Errorf("at match %s, want %s", got, want)
		}
	}
}

func TestLinesFromBeforeTheTextHadASizeAreLaidOut(t *testing.T) {
	text := newLogText(newWin(fakeApp(t, &fakeBridge{})))
	size := fluidui.ElementSize{Width: 400, Height: 200}
	text.Layout(size)
	text.Layout(fluidui.ElementSize{})
	text.appendLines([]*logLine{newLogLine(logLine{text: "one"}), newLogLine(logLine{text: "two"})}, 0)
	text.Layout(size)
	if text.total != 2 || text.rows[1].first != 1 {
		t.Errorf("%d lines, the second at %d", text.total, text.rows[1].first)
	}
}

func TestAFullLogDropsItsOldestLines(t *testing.T) {
	p := newLogPane(newWin(fakeApp(t, &fakeBridge{})), "Pod", "default", "api-1", "api-1")
	p.setRules(logRules{filters: []filterRule{{ID: "f", Type: "exclude", Pattern: "drop", Active: true}}})
	batch := func(n int) []*logLine {
		lines := make([]*logLine, n)
		for i := range lines {
			lines[i] = newLogLine(logLine{text: []string{"keep", "drop"}[i%2]})
		}
		return lines
	}
	for _, n := range []int{maxLogLines - 1, 3, 100, maxLogLines + 50} {
		last := batch(n)
		p.append(last)
		if len(p.lines) > maxLogLines || p.lines[len(p.lines)-1] != last[n-1] || p.lines[0] == nil {
			t.Fatalf("%d lines after adding %d", len(p.lines), n)
		}
		want := slices.DeleteFunc(slices.Clone(p.lines), func(l *logLine) bool { return l.text == "drop" })
		if !slices.Equal(p.visible, want) || !slices.EqualFunc(p.text.rows, want, func(r logRow, l *logLine) bool { return r.logLine == l }) {
			t.Fatalf("%d lines and %d rows are visible, want %d", len(p.visible), len(p.text.rows), len(want))
		}
	}
	clear(p.w.dirty)
	p.counted, p.showing = p.counts(), p.bodyState()
	p.append(batch(2))
	if len(p.w.dirty) > 0 {
		t.Errorf("redraws %v, which say the same as before", p.w.dirty)
	}
}

package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// These measure what the UI thread does as lines stream in, as the user types, and when pods are listed again.

var benchStart = time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)

// benchLines are n lines, each with its text a number of times.
func benchLines(n, times int) []*logLine {
	lines := make([]*logLine, n)
	for i := range lines {
		lines[i] = newLogLine(logLine{pod: "api-1", container: "app", timestamp: benchStart.Format(time.RFC3339Nano), text: strings.Repeat(fakeLines[i%len(fakeLines)], times)})
	}
	return lines
}

// benchPane is a log pane that is full and hides health checks.
func benchPane(b *testing.B, lines []*logLine) *logPane {
	p := newLogPane(newWin(fakeApp(b, &fakeBridge{})), "Combined", "default", "", "")
	p.text.Layout(fluidui.ElementSize{Width: 1000, Height: 600})
	p.setRules(logRules{filters: starterBundles[0].filters, highlights: quickHighlights})
	p.append(lines)
	if len(p.lines) != maxLogLines || len(p.visible) == 0 || len(p.visible) == len(p.lines) {
		b.Fatalf("%d of %d lines are shown", len(p.visible), len(p.lines))
	}
	return p
}

func BenchmarkNewLogLine(b *testing.B) {
	for _, tc := range []struct{ name, text string }{
		{"plain", fakeLines[0]}, {"json", fakeLines[1]}, {"logfmt", fakeLines[2]}, {"wide", fakeLines[5]},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				newLogLine(logLine{text: tc.text})
			}
		})
	}
}

// Every drain of a busy stream does this. Lines of several pods often come out of order, which sorts them all.
func BenchmarkLogAppend(b *testing.B) {
	const batch = 100
	for _, name := range []string{"in order", "out of order"} {
		b.Run(name, func(b *testing.B) {
			lines := benchLines(maxLogLines+batch, 1) // so that a batch comes back only after the pane has dropped it
			p := benchPane(b, lines[:maxLogLines])
			next, at := maxLogLines, benchStart
			b.ReportAllocs()
			for b.Loop() {
				fresh := lines[next : next+batch]
				next = (next + batch) % len(lines)
				at = at.Add(time.Second)
				stamp := at.Format(time.RFC3339Nano)
				for _, l := range fresh {
					l.timestamp = stamp
				}
				if name == "out of order" {
					fresh[0].timestamp = at.Add(time.Millisecond).Format(time.RFC3339Nano)
				}
				p.append(fresh)
			}
		})
	}
}

// Every change of a filter does this.
func BenchmarkLogRefilter(b *testing.B) {
	p := benchPane(b, benchLines(maxLogLines, 1))
	b.ReportAllocs()
	for b.Loop() {
		p.refilter()
	}
}

// Every key in the search field does this.
func BenchmarkLogSearch(b *testing.B) {
	p := benchPane(b, benchLines(maxLogLines, 1))
	b.ReportAllocs()
	for b.Loop() {
		p.text.search("payments")
	}
	if len(p.text.matches) == 0 {
		b.Fatal("nothing was found")
	}
}

// Every step of resizing a window does this while lines wrap.
func BenchmarkLogRewrap(b *testing.B) {
	p := benchPane(b, benchLines(maxLogLines, 5))
	p.text.wrapped = true
	width := 400.0
	b.ReportAllocs()
	for b.Loop() {
		width = 900 - width // a line remembers how it wraps at one width
		p.text.Layout(fluidui.ElementSize{Width: width, Height: 600})
	}
	if p.text.total <= len(p.text.rows) {
		b.Fatal("no line wraps")
	}
}

// Every line that scrolls into view does this once.
func BenchmarkLogMarks(b *testing.B) {
	p := benchPane(b, benchLines(maxLogLines, 1))
	row := logRow{logLine: newLogLine(logLine{text: fakeLines[1]}), text: fakeLines[1]}
	b.ReportAllocs()
	for b.Loop() {
		clear(p.text.marks)
		p.text.marksOf(row, p.w.pal)
	}
}

// Every pod list that is loaded does this, and every key in the search field.
func BenchmarkPodList(b *testing.B) {
	pods := make([]ipc.PodSummary, 5000)
	for i := range pods {
		pods[i] = fakePods()[i%5]
		pods[i].Name = fmt.Sprintf("%s-%04d", pods[i].Name, i*7919%len(pods))
		pods[i].CPUUsage = fmt.Sprintf("%dm", i*7919%997)
	}
	for _, tc := range []struct{ name, sort, search string }{
		{"unsorted", "", ""}, {"by name", "name", ""}, {"by cpu", "cpu", ""}, {"search", "", "worker"},
	} {
		b.Run(tc.name, func(b *testing.B) {
			v := newMainWindow(newWin(fakeApp(b, &fakeBridge{}))).pods
			v.cols.sortKey = tc.sort
			v.query.Set(tc.search)
			b.ReportAllocs()
			for b.Loop() {
				v.setPods(pods)
			}
			if len(v.items) == 0 {
				b.Fatal("no pods are shown")
			}
		})
	}
}

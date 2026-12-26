package ui

import (
	"encoding/json"
	"testing"
	"time"
)

func timedLine(text, timestamp string) *logLine {
	return newLogLine(logLine{namespace: "default", pod: "api-0", container: "app", text: text, timestamp: timestamp})
}

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestFormatLogs(t *testing.T) {
	lines := []*logLine{timedLine("INFO one <&>", "2026-01-01T10:00:00Z"), timedLine(`{"level":"warn","n":2}`, "")}
	if got, _ := formatLogs(lines, "log", true, true); got != "[api-0/app] 2026-01-01T10:00:00Z INFO one <&>\n[api-0/app] {\"level\":\"warn\",\"n\":2}\n" {
		t.Errorf("log = %q", got)
	}
	if got, _ := formatLogs(lines, "txt", false, false); got != "INFO one <&>\n{\"level\":\"warn\",\"n\":2}\n" {
		t.Errorf("txt = %q", got)
	}
	if got, _ := formatLogs(nil, "log", true, true); got != "" {
		t.Errorf("no lines = %q", got)
	}

	out, err := formatLogs(lines, "json", false, false)
	var records []map[string]any
	if err != nil || json.Unmarshal([]byte(out), &records) != nil || len(records) != 2 {
		t.Fatalf("json = %q, %v", out, err)
	}
	if _, ok := records[0]["parsed"]; ok || records[0]["pod"] != "api-0" || records[0]["level"] != "INFO" || records[0]["line"] != "INFO one <&>" {
		t.Errorf("first record %v", records[0])
	}
	if parsed, _ := records[1]["parsed"].(map[string]any); parsed["n"] != 2.0 || records[1]["timestamp"] != nil {
		t.Errorf("second record %v", records[1])
	}
}

func TestExportFilename(t *testing.T) {
	now := at(t, "2026-01-02T03:04:05Z")
	for _, tc := range [][3]string{
		{"../prod/api: web", "log", "..-prod-api-web-2026-01-02T03-04-05.log"},
		{"///", "json", "logs-2026-01-02T03-04-05.json"},
	} {
		if got := exportFilename(tc[0], tc[1], now); got != tc[2] {
			t.Errorf("got %q, want %q", got, tc[2])
		}
	}
}

func TestParseJumpTime(t *testing.T) {
	newYork, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	old := time.Local
	time.Local = newYork
	defer func() { time.Local = old }()

	now := at(t, "2026-03-01T12:00:00Z")
	lines := []*logLine{timedLine("no timestamp", ""), timedLine("first", "2026-01-15T14:00:00Z"), timedLine("last", "2026-01-15T15:00:00Z")}
	for input, want := range map[string]string{
		"-5m":    "2026-01-15T14:55:00Z",
		"-1h30m": "2026-01-15T13:30:00Z",
		"-45s":   "2026-01-15T14:59:15Z",
		// New York is at UTC-5 in January: both name the same moment, inside the log
		"14:30":                "2026-01-15T14:30:00Z",
		"09:30":                "2026-01-15T14:30:00Z",
		"09:30:05.5Z":          "2026-01-15T09:30:05.5Z",
		"2026-01-15T14:10:00Z": "2026-01-15T14:10:00Z",
		"2026-01-15 09:10:00":  "2026-01-15T14:10:00Z",
		"2026-01-15":           "2026-01-15T05:00:00Z",
	} {
		if got, ok := parseJumpTime(input, lines, now); !ok || !got.Equal(at(t, want)) {
			t.Errorf("parseJumpTime(%q) = %v, %v, want %s", input, got.UTC(), ok, want)
		}
	}
	for _, input := range []string{"", "   ", "25:00", "12:60", "-", "yesterday"} {
		if got, ok := parseJumpTime(input, lines, now); ok {
			t.Errorf("parseJumpTime(%q) = %v, want none", input, got)
		}
	}
	if got, ok := parseJumpTime("-1h", lines[:1], now); !ok || !got.Equal(at(t, "2026-03-01T11:00:00Z")) {
		t.Errorf("without timed lines: %v, %v", got, ok)
	}

	for _, tc := range []struct{ oldest, newest, input, want string }{
		// Midnight in UTC, and in New York
		{"2026-01-15T23:55:00Z", "2026-01-16T00:05:00Z", "23:58", "2026-01-15T23:58:00Z"},
		{"2026-01-15T23:55:00Z", "2026-01-16T00:05:00Z", "23:58Z", "2026-01-15T23:58:00Z"},
		{"2026-01-15T23:55:00Z", "2026-01-16T00:05:00Z", "00:02", "2026-01-16T00:02:00Z"},
		{"2026-01-16T04:55:00Z", "2026-01-16T05:05:00Z", "23:58", "2026-01-16T04:58:00Z"},
		// Just outside the log
		{"2026-01-15T23:55:00Z", "2026-01-16T00:05:00Z", "23:50", "2026-01-15T23:50:00Z"},
		{"2026-01-15T23:55:00Z", "2026-01-16T00:05:00Z", "00:10", "2026-01-16T00:10:00Z"},
		// A log of days has the time more than once: the last one counts
		{"2026-01-13T08:00:00Z", "2026-01-16T20:00:00Z", "18:00Z", "2026-01-16T18:00:00Z"},
		{"2026-01-13T08:00:00Z", "2026-01-16T20:00:00Z", "21:00Z", "2026-01-15T21:00:00Z"},
	} {
		lines := []*logLine{timedLine("first", tc.oldest), timedLine("last", tc.newest)}
		if got, ok := parseJumpTime(tc.input, lines, now); !ok || !got.Equal(at(t, tc.want)) {
			t.Errorf("parseJumpTime(%q) from %s to %s = %v, %v, want %s", tc.input, tc.oldest, tc.newest, got.UTC(), ok, tc.want)
		}
	}
}

func TestNearestRow(t *testing.T) {
	lines := []*logLine{timedLine("a", "2026-01-15T14:00:00Z"), timedLine("untimed", ""), timedLine("b", "2026-01-15T14:10:00Z")}
	for target, want := range map[string]int{"2026-01-15T14:01:00Z": 2, "2026-01-15T13:00:00Z": 0, "2026-01-15T20:00:00Z": 2} {
		if got := nearestRow(lines, at(t, target)); got != want {
			t.Errorf("nearestRow(%s) = %d, want %d", target, got, want)
		}
	}
	if got := nearestRow(lines[1:2], time.Now()); got != -1 {
		t.Errorf("no timed lines gave %d", got)
	}
}

// exportingBridge keeps what is exported.
type exportingBridge struct {
	*fakeBridge
	exported chan string
}

func (b exportingBridge) ExportLogsToFile(_, _, content string) (string, error) {
	b.exported <- content
	return "", nil
}

func TestExportKeepsLinesThatNewOnesPushOut(t *testing.T) {
	b := exportingBridge{&fakeBridge{}, make(chan string, 1)}
	m := openMain(t, b)
	b.emit = m.Emit
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openPod(fakePods()[0], false)
	p := m.drawer.active.pane
	m.until(t, "the lines", func() bool { return len(p.visible) == len(fakeLines) })
	p.text.prefixes = true // the export looks like the screen
	want, _ := formatLogs(p.visible, "log", true, p.text.timestamps)
	fresh := make([]*logLine, maxLogLines)
	for i := range fresh {
		fresh[i] = newLogLine(logLine{namespace: p.streams[0].Namespace, pod: p.streams[0].Pod, text: "new"})
	}
	p.export("log")
	p.append(fresh)
	if got := <-b.exported; got != want {
		t.Errorf("exported %d bytes, want the %d of the lines on screen", len(got), len(want))
	}
}

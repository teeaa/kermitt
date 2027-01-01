package ui

import (
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type timeRange struct {
	label        string
	sinceSeconds int64
	allLines     bool
}

// timeRanges are the parts of a log that can be loaded; the first is the default.
var timeRanges = []timeRange{
	{label: "Last 500 lines"},
	{label: "Last 5m", sinceSeconds: 300},
	{label: "Last 15m", sinceSeconds: 900},
	{label: "Last 1h", sinceSeconds: 3600},
	{label: "Since restart", allLines: true},
}

type exportRecord struct {
	Timestamp *string         `json:"timestamp"`
	Namespace string          `json:"namespace"`
	Pod       string          `json:"pod"`
	Container string          `json:"container"`
	Level     logLevel        `json:"level"`
	IsStderr  bool            `json:"isStderr"`
	Line      string          `json:"line"`
	Parsed    json.RawMessage `json:"parsed,omitempty"`
}

// formatLogs writes lines as "json" records or, for any other format, as text with the columns of the screen.
func formatLogs(lines []*logLine, format string, prefixes, timestamps bool) (string, error) {
	if format == "json" {
		records := make([]exportRecord, len(lines))
		for i, l := range lines {
			records[i] = exportRecord{Namespace: l.namespace, Pod: l.pod, Container: l.container, Level: l.level, IsStderr: l.isStderr, Line: l.text}
			if l.timestamp != "" {
				records[i].Timestamp = &l.timestamp
			}
			if l.hasJSON {
				records[i].Parsed = json.RawMessage(l.payload.json)
			}
		}
		var out strings.Builder
		encoder := json.NewEncoder(&out)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		err := encoder.Encode(records)
		return out.String(), err
	}
	var out strings.Builder
	for _, l := range lines {
		if prefixes && l.pod != "" {
			out.WriteString(l.prefix() + " ")
		}
		if timestamps && l.timestamp != "" {
			out.WriteString(l.timestamp + " ")
		}
		out.WriteString(l.text + "\n")
	}
	return out.String(), nil
}

// prefix names the pod and container a line comes from.
func (l *logLine) prefix() string {
	if l.container == "" {
		return "[" + l.pod + "]"
	}
	return "[" + l.pod + "/" + l.container + "]"
}

// prefixLen is the length of prefix, which is needed for every line and not only for those in view.
func (l *logLine) prefixLen() int {
	if l.container == "" {
		return len(l.pod) + 2
	}
	return len(l.pod) + len(l.container) + 3
}

var unsafeFileCharsRe = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

func exportFilename(target, format string, now time.Time) string {
	name := strings.Trim(unsafeFileCharsRe.ReplaceAllString(target, "-"), "-")
	if len(name) > 64 {
		name = name[:64]
	}
	if name == "" {
		name = "logs"
	}
	return name + "-" + now.UTC().Format("2006-01-02T15-04-05") + "." + format
}

// time is when a container wrote the line. Banners have none: theirs is from the clock of this computer.
func (l *logLine) time() (time.Time, bool) {
	if l.timestamp == "" || l.banner {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, l.timestamp)
	return t, err == nil
}

var (
	relativeTimeRe = regexp.MustCompile(`(?i)^-\s*(?:(\d+)h)?\s*(?:(\d+)m)?\s*(?:(\d+)s)?$`)
	timeOfDayRe    = regexp.MustCompile(`(?i)^(\d{1,2}):(\d{2})(?::(\d{2})(?:\.(\d{1,3}))?)?(Z)?$`)
)

// parseJumpTime reads what was typed in the "go to time" field: an offset from the newest line (-5m), a
// time of day in UTC or local time, whichever is nearer to the log on screen, or a date with or without a time.
func parseJumpTime(input string, lines []*logLine, now time.Time) (time.Time, bool) {
	input = strings.TrimSpace(input)
	oldest, newest := now, now
	for _, l := range lines {
		if t, ok := l.time(); ok {
			oldest = t
			break
		}
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if t, ok := lines[i].time(); ok {
			newest = t
			break
		}
	}
	number := func(s string) int { n, _ := strconv.Atoi(s); return n }

	if m := relativeTimeRe.FindStringSubmatch(input); m != nil && m[1]+m[2]+m[3] != "" {
		seconds := number(m[1])*3600 + number(m[2])*60 + number(m[3])
		return newest.Add(-time.Duration(seconds) * time.Second), true
	}
	if m := timeOfDayRe.FindStringSubmatch(input); m != nil {
		hour, minute, second := number(m[1]), number(m[2]), number(m[3])
		if hour > 23 || minute > 59 || second > 59 {
			return time.Time{}, false
		}
		nanos := 0
		if m[4] != "" {
			nanos = number((m[4] + "00")[:3]) * int(time.Millisecond)
		}
		middle := oldest.Add(newest.Sub(oldest) / 2)
		on := func(loc *time.Location) time.Time {
			y, mo, d := newest.In(loc).Date()
			t := time.Date(y, mo, d, hour, minute, second, nanos, loc)
			// The log may have started before midnight.
			if before := t.AddDate(0, 0, -1); t.After(newest) && middle.Sub(before).Abs() < t.Sub(middle) {
				return before
			}
			return t
		}
		utc, local := on(time.UTC), on(time.Local)
		if m[5] != "" || utc.Sub(middle).Abs() <= local.Sub(middle).Abs() {
			return utc, true
		}
		return local, true
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02 15:04:05Z07:00"} {
		if t, err := time.Parse(layout, input); err == nil {
			return t, true
		}
	}
	for _, layout := range []string{"2006-01-02T15:04:05", "2006-01-02 15:04:05", "2006-01-02T15:04", "2006-01-02 15:04", time.DateOnly} {
		if t, err := time.ParseInLocation(layout, input, time.Local); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// nearestRow is the first line at or after target, or else the one closest to it; -1 if no line has a time.
func nearestRow(lines []*logLine, target time.Time) int {
	closest, distance := -1, time.Duration(math.MaxInt64)
	for i, l := range lines {
		t, ok := l.time()
		if !ok {
			continue
		}
		if !t.Before(target) {
			return i
		}
		if d := target.Sub(t); d < distance {
			closest, distance = i, d
		}
	}
	return closest
}

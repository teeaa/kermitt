package ui

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/logger"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

const (
	appLogID    = "app-log"
	maxAppLines = 1000
)

var (
	slogTimeRe   = regexp.MustCompile(`\btime=(\S+)`)
	slogLevelRe  = regexp.MustCompile(`(?i)\blevel=([a-z]+)`)
	plainLevelRe = regexp.MustCompile(`(?i)\b(DEBUG|INFO|WARN(?:ING)?|ERROR)\b`)
	slogQuotedRe = regexp.MustCompile(`\bmsg=("(?:[^"\\]|\\.)*")`)
	slogBareRe   = regexp.MustCompile(`\bmsg=(\S+)`)
)

// parseAppLine splits a line of Kermitt's own log, as slog writes it.
func parseAppLine(raw string) (clock string, level logLevel, message, attributes string) {
	message, level = raw, levelInfo
	if m := slogTimeRe.FindStringSubmatch(raw); m != nil {
		if at, err := time.Parse(time.RFC3339Nano, strings.Trim(m[1], `"`)); err == nil {
			clock = at.Local().Format(time.TimeOnly)
		}
	}
	m := slogLevelRe.FindStringSubmatch(raw)
	if m == nil {
		m = plainLevelRe.FindStringSubmatch(raw)
	}
	if m != nil {
		if named, ok := namedLevel(m[1]); ok {
			level = named
		}
	}
	at := slogQuotedRe.FindStringSubmatchIndex(raw)
	if at == nil {
		at = slogBareRe.FindStringSubmatchIndex(raw)
	}
	if at != nil {
		message, attributes = raw[at[2]:at[3]], strings.TrimSpace(raw[at[1]:])
		if decoded, err := strconv.Unquote(message); err == nil {
			message = decoded
		}
	}
	return clock, level, message, attributes
}

var levelNames = map[logLevel]string{levelDebug: "DEBUG", levelInfo: "INFO ", levelWarn: "WARN ", levelError: "ERROR"}

func appLogLine(raw string) *logLine {
	clock, level, message, attributes := parseAppLine(raw)
	shown := levelNames[level] + "  " + strings.ReplaceAll(message, "\n", " ")
	if attributes != "" {
		shown += "  " + attributes
	}
	l := newLogLine(logLine{raw: raw, timestamp: clock, text: shown})
	l.level = level // not the one that newLogLine finds, which can be a word in the message
	return l
}

// appLog shows what Kermitt itself logged.
type appLog struct {
	m       *mainWindow
	text    *logText
	lines   []*logLine
	queue   []string // logged since the lines were last drawn
	loaded  bool     // until then, new lines wait in queue
	showing string   // the message in place of the lines, if any
	query   string
	failure string
}

func (m *mainWindow) toggleAppLogs() {
	if m.isOpen(appLogID) {
		m.close(appLogID)
		return
	}
	d := &appLog{m: m, text: newLogText(m.win)}
	d.text.id, d.text.timestamps, d.text.wrapped = "app-log-text", true, true
	d.text.followed = func() { m.redraw("app-log-footer") }
	m.appLog = d
	m.open(dialog{id: appLogID, title: "Application logs", width: 900, height: max(420, m.ui.Viewport.H*.8), footer: "app-log-footer", closed: func() { m.appLog = nil }},
		row(
			fluidui.NewInput(fluidui.InputProps{Placeholder: "Search application logs", OnChange: func(s string) {
				d.query = s
				d.show()
			}}).ID("app-log-search").Width(fluidui.Px(260)).Height(fluidui.Px(controlH)).AccessibleName("Search application logs"),
			spacer(),
			button("Clear logs", fluidui.Ghost, noIcon, d.clear),
		),
		m.region("app-log-body", d.body).Grow(1).MinHeight(fluidui.Px(0)),
		m.region("app-log-footer", d.footer))
	async(m.win, m.Bridge.GetApplicationLogs, func(lines []string, err error) {
		if err != nil {
			d.failure = "Could not load the logs: " + errorText(err)
		}
		// The first of the lines that arrived since the dialog opened can be the last of the loaded ones.
		both := min(len(lines), len(d.queue))
		for !slices.Equal(lines[len(lines)-both:], d.queue[:both]) {
			both--
		}
		lines = append(lines, d.queue[both:]...)
		d.loaded, d.queue = true, nil
		d.add(lines...)
	})
}

func (d *appLog) add(raw ...string) {
	for _, r := range raw {
		d.lines = append(d.lines, appLogLine(r))
	}
	d.lines = slices.Delete(d.lines, 0, max(0, len(d.lines)-maxAppLines))
	d.show()
}

func (d *appLog) show() {
	if d.m.appLog != d { // closed while something loaded
		return
	}
	q := strings.ToLower(strings.TrimSpace(d.query))
	var found []*logLine
	for _, l := range d.lines {
		if strings.Contains(l.lower, q) || strings.Contains(l.timestamp, q) {
			found = append(found, l)
		}
	}
	d.text.setLines(found)
	if d.message() != d.showing {
		d.m.redraw("app-log-body")
	}
	d.m.redraw("app-log-footer")
}

// message is what to say when there are no lines, or else "".
func (d *appLog) message() string {
	q := strings.TrimSpace(d.query)
	switch {
	case len(d.text.rows) > 0:
		return ""
	case d.failure != "":
		return d.failure
	case q != "":
		return "Nothing matches " + strconv.Quote(q)
	}
	return "Nothing logged yet"
}

func (d *appLog) body() fluidui.Element {
	c := d.m.pal
	inside := d.text.element()
	if d.showing = d.message(); d.showing != "" {
		inside = row(text(d.showing, textBody, c.muted)).Justify(fluidui.JustifyCenter).Padding(32)
	}
	return stack(inside).Fill().Background(fluidui.Solid(c.terminal)).Radius(8)
}

func (d *appLog) footer() fluidui.Element {
	copyAll := func() {
		var all []string
		for _, r := range d.text.rows {
			all = append(all, r.raw)
		}
		d.m.copy(strings.Join(all, "\n"), "Copied logs to clipboard")
	}
	parts := []fluidui.Element{button("Copy logs", fluidui.Outline, lucide.Copy, copyAll).Disabled(len(d.text.rows) == 0), spacer()}
	if !d.text.following {
		parts = append(parts, button("Jump to latest", fluidui.Outline, lucide.ArrowDown, func() {
			d.text.following = true
			d.text.layout()
			d.m.redraw("app-log-footer")
		}))
	}
	return row(append(parts, button("Close", fluidui.Outline, noIcon, func() { d.m.close(appLogID) }))...).Gap(8)
}

func (d *appLog) clear() {
	d.lines, d.queue, d.failure = nil, nil, "" // now, to keep what is logged before the answer arrives
	d.show()
	async(d.m.win, func() (struct{}, error) { return struct{}{}, d.m.Bridge.ClearApplicationLogs() }, func(_ struct{}, err error) {
		if err != nil {
			d.failure = errorText(err)
			d.show()
		}
	})
}

// event adds a line as it is logged. Lines are collected for a moment, as in logPane.
func (d *appLog) event(name string, data any) {
	line, ok := data.(string)
	if !ok || name != logger.EventEntry || d == nil {
		return
	}
	if d.queue = append(d.queue, line); len(d.queue) == 1 {
		time.AfterFunc(drainEvery, func() { d.m.post(d.drain) })
	}
}

func (d *appLog) drain() {
	if !d.loaded {
		return
	}
	fresh := d.queue
	d.queue = nil
	if len(fresh) > 0 {
		d.add(fresh...)
	}
}

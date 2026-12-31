package ui

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/settings"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// What an AI agent can ask of the windows, through the server in pkg/agent. The JSON names are what it reads.

const (
	answerTime  = 10 * time.Second // for a window to answer
	clusterTime = 45 * time.Second // for the user to, as many agents give up after a minute
	switchTime  = 45 * time.Second
	loadTime    = 20 * time.Second

	maxShownRows  = 100
	maxShownLines = 200
	agentRule     = "agent-" // how the IDs of its rules start
	askClusterID  = "agent-cluster"
)

// Screen is what the user sees.
type Screen struct {
	Now        string     `json:"now"`
	TimeZone   string     `json:"time_zone"`
	InFront    string     `json:"in_front" jsonschema:"the window that the user used last"`
	Main       *MainState `json:"main_window,omitempty"`
	Log        *LogState  `json:"log,omitempty" jsonschema:"the log in front, in the window in front"`
	LogWindows []string   `json:"log_windows,omitempty" jsonschema:"logs that are open in windows of their own"`
}

// MainState is what the main window shows.
type MainState struct {
	Context      string     `json:"context"`
	Environment  string     `json:"environment,omitempty"`
	Namespace    string     `json:"namespace"`
	List         ListState  `json:"list"`
	Dialogs      []string   `json:"open_dialogs,omitempty"`
	Errors       []string   `json:"errors,omitempty"`
	Tabs         []TabState `json:"tabs,omitempty" jsonschema:"the logs and shells in the lower part of the window"`
	PortForwards []string   `json:"port_forwards,omitempty"`
}

// ListState is a list of resources.
type ListState struct {
	Title    string   `json:"title"`
	Search   string   `json:"search,omitempty"`
	Status   string   `json:"status_filter,omitempty"`
	Loading  bool     `json:"loading,omitempty"`
	Total    int      `json:"total"`
	Shown    int      `json:"shown" jsonschema:"how many the search and the filter leave"`
	FirstRow int      `json:"first_row,omitempty" jsonschema:"the number of the first of rows, if they are not all here"`
	Rows     []string `json:"rows,omitempty"`
	Selected []string `json:"selected,omitempty"`
	Focused  string   `json:"focused_row,omitempty"`
}

// TabState is a tab of the drawer.
type TabState struct {
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	InFront bool   `json:"in_front,omitempty"`
}

// LogState is a log view.
type LogState struct {
	Title       string     `json:"title"`
	Context     string     `json:"context"`
	Kind        string     `json:"kind"`
	Namespace   string     `json:"namespace"`
	Name        string     `json:"name"`
	State       string     `json:"state"`
	TimeRange   string     `json:"time_range"`
	Following   bool       `json:"following_new_lines,omitempty"`
	Problem     string     `json:"problem,omitempty"`
	Pods        []PodState `json:"pods"`
	Filters     []string   `json:"filters,omitempty"`
	Highlights  []string   `json:"highlights,omitempty"`
	Search      string     `json:"search,omitempty"`
	Matches     string     `json:"search_matches,omitempty"`
	Lines       int        `json:"lines_loaded"`
	ShownLines  int        `json:"lines_not_filtered_out"`
	Selected    string     `json:"selected_text,omitempty"`
	LinesBefore []string   `json:"lines_before,omitempty"`
	OnScreen    []string   `json:"lines_on_screen,omitempty"`
	LinesAfter  []string   `json:"lines_after,omitempty"`
}

// PodState is a pod in a log view.
type PodState struct {
	Pod       string `json:"pod"`
	Namespace string `json:"namespace"`
	Container string `json:"container,omitempty"`
	State     string `json:"state"`
	Hidden    bool   `json:"hidden,omitempty"`
}

// LogsRequest says which logs to open. Pods are those of the resource. Without a time they are the live logs.
type LogsRequest struct {
	Context, Kind, Namespace, Name, Container string
	Pods                                      []ipc.PodSummary
	At                                        time.Time
	Around                                    time.Duration
}

// Marks are what an agent wants to show in the log in front.
type Marks struct {
	ShowOnly, Hide, Highlight []string
	Regex                     bool
	Search                    string
	At                        time.Time
}

var errNoWindow = errors.New("the main window of Kermitt is not open")

// ask runs fn on the UI thread of a window and waits until it gives an answer.
func ask[T any](ctx context.Context, w *win, limit time.Duration, fn func(answer func(T, error))) (T, error) {
	type reply struct {
		value T
		err   error
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	replies := make(chan reply, 1)
	w.post(func() {
		fn(func(v T, err error) {
			select {
			case replies <- reply{v, err}:
			default: // only the first counts
			}
		})
	})
	select {
	case r := <-replies:
		return r.value, r.err
	case <-ctx.Done():
		var none T
		return none, fmt.Errorf("the window of Kermitt did not answer: %w", ctx.Err())
	}
}

// ---- Letting agents connect ----

const (
	agentsKey     = "kermitt:agents"
	agentTokenKey = "kermitt:agent-token"
)

func (p *prefs) agentsAllowed() bool { return p.choice(agentsKey, "false", "true") == "true" }

// agentToken is what an agent has to know to connect. It is made when it is first needed.
func (p *prefs) agentToken() string {
	if p.get(agentTokenKey) == "" {
		p.set(agentTokenKey, rand.Text())
	}
	return p.get(agentTokenKey)
}

// RunAgentServer starts or stops the server for agents, as the user chose in the settings.
func (a *App) RunAgentServer() {
	token := ""
	if a.prefs.agentsAllowed() {
		token = a.prefs.agentToken()
	}
	err := a.Agents(token)
	if err != nil {
		slog.Error("[AGENT] Agents can't connect", "error", err)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.agentProblem = err
}

// SavedAgentToken reads the token from the settings file of the app, which may be running. It is empty if the user does
// not let agents connect. It does not use the settings store, as that moves a damaged file away.
func SavedAgentToken(path string) (string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	var saved settings.AppSettings
	if err == nil {
		err = json.Unmarshal(data, &saved)
	}
	if err != nil || saved.Preferences[agentsKey] != "true" {
		return "", err
	}
	return saved.Preferences[agentTokenKey], nil
}

// agentSetup is the command that connects Claude Code, in every project of the user.
func agentSetup() (string, error) {
	program, err := os.Executable()
	return fmt.Sprintf(`claude mcp add --scope user kermitt "%s" mcp`, program), err
}

// ---- Which window ----

func (a *App) mainOpened(m *mainWindow) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.main = m
	m.closers = append(m.closers, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.main = nil
	})
}

func (a *App) logWindowOpened(p *logPane) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logWindows, a.front = append(a.logWindows, p), p
	p.w.closers = append(p.w.closers, func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.logWindows = slices.DeleteFunc(a.logWindows, func(o *logPane) bool { return o == p })
		if a.front == p {
			a.front = nil
		}
	})
}

// opened is the main window, all log windows, and the one of these that is in front, if any.
func (a *App) opened() (main *mainWindow, logs []*logPane, front *logPane) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.main, slices.Clone(a.logWindows), a.front
}

// ---- Describing ----

// Look tells what the user sees, with a number of log lines above and below those on screen.
func (a *App) Look(ctx context.Context, logLines int) (*Screen, error) {
	main, logs, front := a.opened()
	now := time.Now()
	s := &Screen{Now: now.Format(time.RFC3339), TimeZone: now.Location().String(), InFront: "main window"}
	if zone, _ := now.Zone(); s.TimeZone == "Local" {
		s.TimeZone = zone
	}
	if main != nil {
		var err error
		if s.Main, err = ask(ctx, main.win, answerTime, func(answer func(*MainState, error)) {
			if t := main.drawer.active; front == nil && t != nil && t.pane != nil {
				s.Log = t.pane.describe(logLines)
			}
			answer(main.describe(), nil)
		}); err != nil {
			return nil, err
		}
	}
	for _, p := range logs {
		l, err := ask(ctx, p.w, answerTime, func(answer func(*LogState, error)) { answer(p.describe(logLines), nil) })
		if err != nil {
			continue // it has just closed
		}
		s.LogWindows = append(s.LogWindows, l.Title)
		if p == front {
			s.InFront, s.Log = "log window "+l.Title, l
		}
	}
	return s, nil
}

// describe leaves out what is in the dialogs and shells, as that can be a Secret.
func (m *mainWindow) describe() *MainState {
	_, env := m.prefs.environment(m.context)
	s := &MainState{Context: m.context, Environment: env, Namespace: m.namespace, List: m.view.describe()}
	for _, d := range m.dialogs {
		if d.title != "" {
			s.Dialogs = append(s.Dialogs, d.title)
		}
	}
	slices.Sort(s.Dialogs)
	for _, e := range m.errors {
		s.Errors = append(s.Errors, e.title()+": "+cmp.Or(e.details, e.message))
	}
	for _, t := range m.drawer.tabs {
		kind := "log"
		if t.shell != nil {
			kind = "shell"
		}
		s.Tabs = append(s.Tabs, TabState{t.name(), kind, t == m.drawer.active})
	}
	for _, f := range m.forwards {
		s.PortForwards = append(s.PortForwards, fmt.Sprintf("localhost:%d to port %d of %s %s/%s", f.LocalPort, f.Port, f.Kind, f.Namespace, f.Name))
	}
	return s
}

func (v *listView[T]) describe() ListState {
	s := ListState{Title: v.title, Search: strings.TrimSpace(v.query.Get()), Loading: v.loading, Total: len(v.all), Shown: len(v.items)}
	if v.status != "ALL" {
		s.Status = v.filter().label
	}
	from := 0
	if len(v.items) > maxShownRows {
		_, rowH, _, _ := v.sizes()
		from = max(0, min(int(v.y.Offset/rowH), len(v.items)-maxShownRows))
		s.FirstRow = from + 1
	}
	for i := from; i < min(len(v.items), from+maxShownRows); i++ {
		s.Rows = append(s.Rows, v.rowText(i))
	}
	for _, it := range v.selection() {
		s.Selected = append(s.Selected, v.table.key(it))
	}
	if v.focused && v.focus >= 0 && v.focus < len(v.items) {
		s.Focused = v.table.key(v.items[v.focus])
	}
	return s
}

func (p *pair) describe() ListState { return p.both[p.active].describe() }

var streamStates = map[streamState]string{
	streamConnecting: "connecting", streamLive: "live", streamReconnecting: "reconnecting", streamEnded: "ended", streamFailed: "failed",
}

func (p *logPane) describe(more int) *LogState {
	_, state := p.state()
	s := &LogState{
		Title: p.title, Context: p.context, Kind: p.kind, Namespace: p.namespace, Name: p.target, State: state, TimeRange: p.span.label,
		Following: p.text.following && !p.ended(), Problem: p.problem, Pods: []PodState{},
		Search: strings.TrimSpace(p.query.Get()), Matches: p.text.status(), Lines: len(p.lines), ShownLines: len(p.visible), Selected: p.text.selected(),
	}
	if !p.at.IsZero() {
		s.TimeRange = fmt.Sprintf("%s before and after %s", p.around, p.at.Format(time.RFC3339))
	} else if p.previous {
		s.TimeRange = "the run before the last restart"
	}
	for _, o := range p.streams {
		pod := PodState{o.Pod, o.Namespace, o.Container, streamStates[o.state], p.hidden[o.podKey()]}
		if o.gone {
			pod.State = "deleted"
		}
		s.Pods = append(s.Pods, pod)
	}
	rule := func(what, id, pattern string, regex bool) string {
		if regex {
			what += " regex"
		}
		if strings.HasPrefix(id, agentRule) {
			what += " (by an agent)"
		}
		return what + ": " + pattern
	}
	for _, f := range p.rules.filters {
		if f.Active {
			s.Filters = append(s.Filters, rule(strings.ToLower(filterTypeLabel(f.Type)), f.ID, f.Pattern, f.IsRegex))
		}
	}
	for _, h := range p.rules.highlights {
		if h.Active {
			s.Highlights = append(s.Highlights, rule(h.Color, h.ID, h.Pattern, h.IsRegex))
		}
	}
	from, to := p.text.onScreen()
	s.LinesBefore = p.plain(max(0, from-more), from)
	s.OnScreen = p.plain(from, to)
	s.LinesAfter = p.plain(to, min(len(p.visible), to+more))
	return s
}

// onScreen are the first row in view and the one after the last. Before the text is drawn, those that will be.
func (t *logText) onScreen() (from, to int) {
	n := len(t.rows)
	if n == 0 {
		return 0, 0
	}
	if t.hasLayout() {
		from = t.rowAt(t.y.Offset)
		return from, min(n, from+maxShownLines, t.rowAt(t.y.Offset+t.y.View)+1)
	}
	const about = 20
	if i := slices.IndexFunc(t.rows, func(r logRow) bool { return r.logLine == t.jumped }); i >= 0 {
		return max(0, i-about/2), min(n, i+about/2)
	}
	return max(0, n-about), n
}

// plain are some of the visible lines as text.
func (p *logPane) plain(from, to int) []string {
	var all []string
	for _, l := range p.visible[from:to] {
		s := l.text
		if l.timestamp != "" && !l.banner {
			s = l.timestamp + " " + s
		}
		if len(p.streams) > 1 && !l.banner {
			s = l.prefix() + " " + s
		}
		all = append(all, s)
	}
	return all
}

// IsProblem is whether a log line is a warning or an error.
func IsProblem(line string) bool {
	level := parseLogLevel(line)
	return level == levelWarn || level == levelError
}

// ---- Going to a cluster ----

// UseContext makes sure that a cluster is the active one, and returns its context. If another one is, the
// user is asked. Without a name it is the active one. what is what the agent wants to open.
func (a *App) UseContext(ctx context.Context, name, what string) (string, error) {
	m, _, _ := a.opened()
	if m == nil {
		return "", errNoWindow
	}
	active, err := ask(ctx, m.win, answerTime, func(answer func(string, error)) {
		if m.context == "" {
			answer("", errors.New("no cluster is connected in Kermitt"))
			return
		}
		answer(m.context, nil)
	})
	if err != nil || name == "" || name == active {
		return active, err
	}
	contexts, err := a.Bridge.GetContexts()
	if err != nil {
		return "", err
	}
	if !slices.ContainsFunc(contexts, func(c ipc.KubeContext) bool { return c.Name == name }) {
		return "", fmt.Errorf("there is no context %q; find_resources with kind Context lists them", name)
	}

	a.FocusMain()
	waiting, cancel := context.WithTimeout(ctx, clusterTime)
	defer cancel()
	yes, err := ask(waiting, m.win, clusterTime+time.Second, func(answer func(bool, error)) { m.askForCluster(waiting, name, what, answer) })
	switch {
	case waiting.Err() != nil:
		return "", fmt.Errorf("the user did not answer whether Kermitt may switch to %q. Ask them, and then try again", name)
	case err != nil:
		return "", err
	case !yes:
		return "", fmt.Errorf("the user does not want Kermitt to switch to %q", name)
	}
	return ask(ctx, m.win, switchTime, func(answer func(string, error)) {
		m.switchContext(name, func(err error) { answer(name, err) })
	})
}

// askForCluster asks the user whether to switch, until ctx is over.
func (m *mainWindow) askForCluster(ctx context.Context, name, what string, answer func(bool, error)) {
	if len(m.dialogs) > 0 {
		answer(false, errors.New("the user has a dialog open in Kermitt. Ask them to close it, and then try again"))
		return
	}
	logs, shells := 0, 0
	for _, t := range m.drawer.tabs {
		if t.shell != nil {
			shells++
		} else {
			logs++
		}
	}
	var ends []string
	for _, c := range []struct {
		n   int
		one string
	}{{logs, "log tab"}, {shells, "shell"}, {len(m.forwards), "port forward"}} {
		if c.n > 0 {
			ends = append(ends, fmt.Sprintf("%d %s", c.n, plural(c.n, c.one)))
		}
	}
	note := "Kermitt switches to this cluster and opens the logs."
	if len(ends) > 0 {
		note += " This closes " + strings.Join(ends, ", ") + "."
	}
	place := m.fact("Context", name, 90)
	if badge, ok := m.environmentBadge(name); ok {
		place = row(place.Grow(1), badge)
	}
	m.open(dialog{id: askClusterID, title: "An agent wants to open logs in another cluster", width: 480, footer: "agent-footer", focus: "agent-cancel",
		closed: func() { answer(false, nil) }},
		stack(m.fact("Logs", what, 90), place).Gap(4),
		text(note, textBody, m.pal.text),
		row(spacer(), button("Cancel", fluidui.Outline, noIcon, func() { m.close(askClusterID) }).ID("agent-cancel"),
			button("Switch cluster", fluidui.Default, noIcon, func() {
				answer(true, nil)
				m.close(askClusterID)
			}).ID("agent-switch")).Gap(8).ID("agent-footer"))
	open := m.stillOpen(askClusterID)
	context.AfterFunc(ctx, func() {
		m.post(func() {
			if open() {
				m.close(askClusterID)
			}
		})
	})
}

// ---- Logs ----

// OpenLogs opens logs in the main window, and returns what they show once they are loaded.
func (a *App) OpenLogs(ctx context.Context, r LogsRequest) (*LogState, error) {
	m, _, _ := a.opened()
	if m == nil {
		return nil, errNoWindow
	}
	p, err := ask(ctx, m.win, answerTime, func(answer func(*logPane, error)) {
		if m.context != r.Context || m.switching {
			answer(nil, errors.New("the user went to another cluster meanwhile"))
			return
		}
		switch {
		case !r.At.IsZero():
			m.drawer.openAt(r.Kind, r.Namespace, r.Name, r.Container, r.Pods, r.At, r.Around)
		case r.Kind == "Pod":
			m.drawer.openPod(r.Pods[0], false)
			if r.Container != "" {
				m.drawer.active.pane.selectContainer(r.Container)
			}
		default:
			m.drawer.openWorkload(r.Kind, r.Name, r.Namespace, r.Container)
		}
		m.toast("An agent opened the logs of " + r.Name)
		answer(m.drawer.active.pane, nil)
	})
	if err != nil {
		return nil, err
	}
	a.FocusMain()
	var connected time.Time
	for end := time.Now().Add(loadTime); ; {
		loaded := false
		s, err := ask(ctx, m.win, answerTime, func(answer func(*LogState, error)) {
			if p.resolved && !p.any(streamConnecting) {
				if connected.IsZero() {
					connected = time.Now()
				}
				// The first lines of a live log come a moment after it is connected, if it has any
				loaded = len(p.visible) > 0 && p.text.hasLayout() || p.ended() || time.Since(connected) > time.Second
			}
			answer(p.describe(0), nil)
		})
		if err != nil || loaded || time.Now().After(end) {
			return s, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// PointOut marks lines in the log in front, in place of what an agent marked there before.
func (a *App) PointOut(ctx context.Context, marks Marks) (*LogState, error) {
	if marks.Regex {
		for _, pattern := range slices.Concat(marks.ShowOnly, marks.Hide, marks.Highlight) {
			if problem := regexProblem(pattern); problem != "" {
				return nil, fmt.Errorf("%q: %s", pattern, problem)
			}
		}
	}
	m, _, front := a.opened()
	var w *win
	switch {
	case front != nil:
		w = front.w
	case m != nil:
		w = m.win
	default:
		return nil, errNoWindow
	}
	return ask(ctx, w, answerTime, func(answer func(*LogState, error)) {
		p := front
		if p == nil && m.drawer.active != nil {
			p = m.drawer.active.pane
		}
		if p == nil {
			answer(nil, errors.New("the user has no log in front; open_logs opens one"))
			return
		}
		if err := p.pointOut(marks); err != nil {
			answer(nil, err)
			return
		}
		answer(p.describe(0), nil)
	})
}

func (p *logPane) pointOut(marks Marks) error {
	if p.w.isOpen(filtersID) {
		return errors.New("the user is editing the filters of this log. Try again later")
	}
	if !marks.At.IsZero() {
		var first, last time.Time
		for _, l := range p.lines {
			if at, ok := l.time(); ok {
				if first.IsZero() {
					first = at
				}
				last = at
			}
		}
		// A line can have come just before or after a time that is worth going to
		if first.IsZero() || marks.At.Before(first.Add(-time.Minute)) || marks.At.After(last.Add(time.Minute)) {
			return fmt.Errorf("this log has no lines at %s, only from %s to %s; open_logs can open it at another time",
				marks.At.Format(time.RFC3339), first.Format(time.RFC3339), last.Format(time.RFC3339))
		}
	}

	rules := logRules{preset: p.rules.preset}
	for _, f := range p.rules.filters {
		if !strings.HasPrefix(f.ID, agentRule) {
			rules.filters = append(rules.filters, f)
		}
	}
	for _, h := range p.rules.highlights {
		if !strings.HasPrefix(h.ID, agentRule) {
			rules.highlights = append(rules.highlights, h)
		}
	}
	filter := func(kind string, patterns []string) {
		for _, pattern := range patterns {
			rules.filters = append(rules.filters, filterRule{ID: newID("agent"), Type: kind, Pattern: pattern, IsRegex: marks.Regex, Active: true})
		}
	}
	filter("include", marks.ShowOnly)
	filter("exclude", marks.Hide)
	for i, pattern := range marks.Highlight {
		rules.highlights = append(rules.highlights, highlightRule{
			ID: newID("agent"), Name: "By an agent", Pattern: pattern, IsRegex: marks.Regex, Active: true, Color: highlightColors[i%len(highlightColors)],
		})
	}
	p.setRules(rules)

	if marks.Search != "" || p.agentSearch != "" && p.agentSearch == p.query.Get() { // or else it is the user's
		p.finding = marks.Search != ""
		p.w.setField(logSearchID, p.query, marks.Search)
		p.text.search(marks.Search)
	}
	p.agentSearch = marks.Search
	if !marks.At.IsZero() {
		if row := nearestRow(p.visible, marks.At); row >= 0 {
			p.text.showRow(row)
		}
	}
	p.w.redraw("log-bar")
	if marks.empty() {
		p.w.toast("An agent removed its marks from this log")
	} else {
		p.w.toast("An agent marked something in this log")
	}
	return nil
}

func (m Marks) empty() bool {
	return len(m.ShowOnly)+len(m.Hide)+len(m.Highlight) == 0 && m.Search == "" && m.At.IsZero()
}

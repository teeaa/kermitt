package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// answered lets a window work until call, which waits for it, returns. meanwhile runs between its frames.
func answered[T any](t *testing.T, w *win, call func() (T, error), meanwhile ...func()) (v T, err error) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		v, err = call()
	}()
	w.until(t, "the answer to the agent", func() bool {
		for _, do := range meanwhile {
			do()
		}
		select {
		case <-done:
			return true
		default:
			return false
		}
	})
	return v, err
}

func TestAgentSeesWhatTheUserSees(t *testing.T) {
	ctx := context.Background()
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.pods.search("api")
	m.drawer.openPod(fakePods()[0], false)
	p := m.drawer.active.pane
	m.until(t, "the lines", func() bool { return len(p.text.rows) == len(fakeLines) && p.text.hasLayout() })
	p.setRules(logRules{filters: []filterRule{{ID: "f", Type: "exclude", Pattern: "healthz", Active: true}}})
	p.text.from, p.text.to = logPos{0, 0}, logPos{0, 8}

	s, err := answered(t, m.win, func() (*Screen, error) { return m.Look(ctx, 5) })
	if err != nil {
		t.Fatal(err)
	}
	if s.InFront != "main window" || s.Main.Context != "acme-prod" || s.Main.Environment != "PROD" || s.Main.Namespace != "all" {
		t.Errorf("got %+v", s.Main)
	}
	if l := s.Main.List; l.Title != "Pods" || l.Search != "api" || l.Shown != 1 || l.Total != 5 || !strings.Contains(l.Rows[0], "api-7d9f8b6c5d-x2x9k") {
		t.Errorf("list %+v", l)
	}
	l := s.Log
	if l == nil || l.Selected != "Starting" || l.Lines != 6 || l.ShownLines != 5 || l.State != "Live" || !slices.Equal(l.Filters, []string{"hide: healthz"}) {
		t.Fatalf("log %+v", l)
	}
	if all := slices.Concat(l.LinesBefore, l.OnScreen, l.LinesAfter); len(all) != 5 || all[0] != "2026-12-24T10:15:00.000000000Z Starting server on :8080" {
		t.Errorf("lines %q", all)
	}

	// The log window in front counts, until the main window has the focus again
	w := newWin(m.App)
	popped := w.logWindow(LogTarget{Title: "web", Context: "acme-prod", Streams: []LogStream{{"shop", "web-5f6d7c8b9-qwert", "app"}}})
	m.logWindowOpened(popped)
	if err := w.mount(popped.element()); err != nil {
		t.Fatal(err)
	}
	s, err = answered(t, m.win, func() (*Screen, error) { return m.Look(ctx, 0) }, func() {
		w.until(t, "a frame", func() bool { return true })
	})
	if err != nil || s.InFront != "log window web" || s.Log.Name != "web-5f6d7c8b9-qwert" || !slices.Equal(s.LogWindows, []string{"web"}) {
		t.Errorf("got %+v, %v", s, err)
	}
	m.Emit(EventFocused)
	if _, logs, front := m.opened(); front != nil || len(logs) != 1 {
		t.Error("the main window is not in front")
	}
	w.view.Close()
	if _, logs, _ := m.opened(); len(logs) != 0 {
		t.Error("the closed window is still known")
	}
}

func TestAgentDoesNotSeeSecretsOrShells(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	m.drawer.openShell(fakePods()[0])
	m.openConfigData("secret", "shop", "db")
	m.until(t, "the secret", func() bool { return len(m.dialogs) > 0 && len(m.dirty) == 0 })
	s, err := answered(t, m.win, func() (*Screen, error) { return m.Look(context.Background(), 100) })
	if err != nil {
		t.Fatal(err)
	}
	all, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	for _, private := range []string{"hunter2", "root@api"} {
		if strings.Contains(string(all), private) {
			t.Errorf("%s is in %s", private, all)
		}
	}
	if len(s.Main.Dialogs) != 1 || !strings.Contains(s.Main.Dialogs[0], "db") || s.Main.Tabs[0].Kind != "shell" || s.Log != nil {
		t.Errorf("dialogs %q, tabs %+v, log %+v", s.Main.Dialogs, s.Main.Tabs, s.Log)
	}
}

func TestAgentOpensLogsAroundATime(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	focused := 0
	m.FocusMain = func() { focused++ }
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	r := LogsRequest{Context: "acme-prod", Kind: "Pod", Namespace: "default", Name: fakePods()[0].Name, Pods: fakePods()[:1],
		At: time.Date(2026, 12, 24, 10, 15, 30, 0, time.UTC), Around: time.Minute}
	open := func() (*LogState, error) { return m.OpenLogs(context.Background(), r) }
	l, err := answered(t, m.win, open)
	if err != nil {
		t.Fatal(err)
	}
	if l.Lines != 60 || l.TimeRange != "1m0s before and after 2026-12-24T10:15:30Z" || focused != 1 ||
		!slices.ContainsFunc(l.OnScreen, func(s string) bool { return strings.HasPrefix(s, "2026-12-24T10:15:30Z ") }) {
		t.Errorf("focused %d times, got %+v", focused, l)
	}
	r.Context = "acme-staging"
	if _, err := answered(t, m.win, open); err == nil {
		t.Error("opened logs of a cluster that is not active")
	}
}

func TestAgentAsksBeforeItSwitchesTheCluster(t *testing.T) {
	for name, tt := range map[string]struct {
		context string
		before  func(*mainWindow)
		act     func(m *mainWindow, cancel func())
		want    string // or
		problem string
	}{
		"the active one":      {context: "acme-prod", want: "acme-prod"},
		"no name":             {want: "acme-prod"},
		"unknown":             {context: "nowhere", problem: "no context"},
		"yes":                 {context: "acme-staging", act: func(m *mainWindow, _ func()) { windows[m.win].Click("agent-switch") }, want: "acme-staging"},
		"no":                  {context: "acme-staging", act: func(m *mainWindow, _ func()) { windows[m.win].Click("agent-cancel") }, problem: "does not want"},
		"no answer":           {context: "acme-staging", act: func(_ *mainWindow, cancel func()) { cancel() }, problem: "did not answer"},
		"another dialog open": {context: "acme-staging", before: func(m *mainWindow) { m.openSettings() }, problem: "has a dialog open"},
	} {
		t.Run(name, func(t *testing.T) {
			b := &fakeBridge{}
			m := openMain(t, b)
			m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
			if tt.before != nil {
				tt.before(m)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			asked := false
			got, err := answered(t, m.win, func() (string, error) { return m.UseContext(ctx, tt.context, "Pod shop/api") }, func() {
				if m.isOpen(askClusterID) && !asked {
					asked = true
					if tt.act != nil {
						tt.act(m, cancel)
					}
				}
			})
			if asked != (tt.act != nil) {
				t.Errorf("asked: %v", asked)
			}
			if got != tt.want || (err == nil) != (tt.problem == "") || err != nil && !strings.Contains(err.Error(), tt.problem) {
				t.Errorf("got %q, %v", got, err)
			}
			if b.has("switch acme-staging") != (name == "yes") {
				t.Errorf("calls %q", b.calls)
			}
			m.until(t, "the question to close", func() bool { return !m.isOpen(askClusterID) })
		})
	}
}

func TestAgentMarksKeepTheRulesOfTheUser(t *testing.T) {
	ctx := context.Background()
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 })
	point := func(marks Marks) (*LogState, error) {
		return answered(t, m.win, func() (*LogState, error) { return m.PointOut(ctx, marks) })
	}
	if _, err := point(Marks{Search: "x"}); err == nil {
		t.Error("marked something without a log")
	}
	m.drawer.openPod(fakePods()[0], false)
	p := m.drawer.active.pane
	m.until(t, "the lines", func() bool { return len(p.visible) == len(fakeLines) })
	p.setRules(logRules{filters: []filterRule{{ID: "mine", Type: "exclude", Pattern: "healthz", Active: true}}})

	at := time.Date(2026, 12, 24, 10, 15, 4, 0, time.UTC)
	l, err := point(Marks{Hide: []string{`\bwarn\b`}, Highlight: []string{"ERROR", "10\\."}, Regex: true, Search: "payments", At: at})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Filters) != 2 || len(l.Highlights) != 2 || l.ShownLines != 4 || l.Matches != "1 of 1" || !p.finding || p.text.jumped == nil || p.text.jumped.text != fakeLines[4] {
		t.Errorf("got %+v", l)
	}
	for _, wrong := range []Marks{{Hide: []string{"("}, Regex: true}, {At: at.Add(time.Hour)}} {
		if _, err := point(wrong); err == nil {
			t.Errorf("%+v was accepted", wrong)
		}
	}
	if len(p.rules.filters) != 2 {
		t.Error("a refused call changed the rules")
	}
	l, err = point(Marks{})
	if err != nil || !slices.Equal(l.Filters, []string{"hide: healthz"}) || l.Highlights != nil || l.Search != "" || p.finding {
		t.Errorf("got %+v, %v", l, err)
	}
	p.openSearch()
	p.query.Set("mine")
	if l, _ = point(Marks{}); l.Search != "mine" {
		t.Error("the search of the user is gone")
	}
}

func TestSettingsLetAgentsConnect(t *testing.T) {
	b := &fakeBridge{}
	a := fakeApp(t, b)
	var tokens []string
	var problem error
	a.Agents = func(token string) error {
		tokens = append(tokens, token)
		return problem
	}
	m := openApp(t, a)
	if a.RunAgentServer(); !slices.Equal(tokens, []string{""}) {
		t.Fatalf("agents can connect with %q before the user allows it", tokens)
	}
	d := &settingsDialog{m: m, tab: "agents"}
	m.prefs.set(agentsKey, "true")
	a.RunAgentServer()
	first := m.prefs.get(agentTokenKey)
	if len(first) < 20 || tokens[1] != first {
		t.Errorf("token %q, started with %q", first, tokens[1])
	}
	if setup, err := agentSetup(); err != nil || !strings.HasSuffix(setup, `" mcp`) || strings.Contains(setup, first) {
		t.Errorf("setup %q, %v", setup, err)
	}

	// The token is not on screen, and a port that is taken is
	problem = errors.New("port taken")
	a.RunAgentServer()
	var words []string
	var read func(fluidui.Element)
	read = func(e fluidui.Element) {
		words = append(words, e.Widget.Text)
		for _, c := range e.Children {
			read(c)
		}
	}
	for _, e := range d.agents() {
		read(e)
	}
	if all := strings.Join(words, "\n"); strings.Contains(all, first) || !strings.Contains(all, "port taken") {
		t.Errorf("shows %s", all)
	}
}

func TestSavedAgentToken(t *testing.T) {
	for name, tt := range map[string]struct{ file, want string }{
		"allowed":     {`{"preferences":{"kermitt:agents":"true","kermitt:agent-token":"secret"}}`, "secret"},
		"not allowed": {`{"preferences":{"kermitt:agents":"false","kermitt:agent-token":"secret"}}`, ""},
		"never asked": {`{}`, ""},
	} {
		path := filepath.Join(t.TempDir(), "settings.json")
		if err := os.WriteFile(path, []byte(tt.file), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := SavedAgentToken(path); got != tt.want || err != nil {
			t.Errorf("%s: got %q, %v", name, got, err)
		}
	}
	missing := filepath.Join(t.TempDir(), "settings.json")
	if got, err := SavedAgentToken(missing); got != "" || err != nil {
		t.Errorf("no file: got %q, %v", got, err)
	}
	// The app still has to find a damaged file, so that it can warn about it
	if err := os.WriteFile(missing, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := SavedAgentToken(missing); err == nil {
		t.Error("a damaged file gives no error")
	}
	if _, err := os.Stat(missing); err != nil {
		t.Error("the damaged file is gone")
	}
}

func TestAgentsConnectOnceThereIsSomethingToSee(t *testing.T) {
	a := fakeApp(t, &fakeBridge{})
	a.prefs.set(agentsKey, "true")
	var m *mainWindow
	connected, seen := false, false
	a.Agents = func(token string) error {
		connected, seen = token != "", m != nil && m.context != ""
		return nil
	}
	m = openApp(t, a)
	if connected {
		t.Error("agents can connect before the first load")
	}
	m.until(t, "agents can connect", func() bool { return connected })
	if !seen {
		t.Error("no cluster is there yet")
	}
}

package ui

import (
	"strings"
	"testing"

	"github.com/teeaa/kermitt/pkg/logger"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestParseAppLine(t *testing.T) {
	for _, tc := range []struct {
		raw        string
		level      logLevel
		message    string
		attributes string
	}{
		{`time=2026-01-15T14:00:00Z level=WARN msg="slow list" resource=pods ms=900`, levelWarn, "slow list", "resource=pods ms=900"},
		{"level=ERROR msg=failed code=1", levelError, "failed", "code=1"},
		{"just text", levelInfo, "just text", ""},
		{`level=ERROR msg="pod \"api\" gone" code=1`, levelError, `pod "api" gone`, "code=1"},
		{`msg="C:\\new\tline\u00a0" code=1`, levelInfo, "C:\\new\tline\u00a0", "code=1"},
	} {
		_, level, message, attributes := parseAppLine(tc.raw)
		if level != tc.level || message != tc.message || attributes != tc.attributes {
			t.Errorf("%s: %v %q %q", tc.raw, level, message, attributes)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	for n, want := range map[int64]string{-1: "0 B", 1023: "1023 B", 1536: "1.5 KB", 5 << 20: "5.00 MB", 3 << 30: "3.00 GB"} {
		if got := formatBytes(n); got != want {
			t.Errorf("%d: %s", n, got)
		}
	}
}

func TestPodDetailsLoadEachTab(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.openPodDetails(fakePods()[0], "containers")
	shown := func(id string) func() bool {
		return func() bool { b, ok := m.ui.Bounds(id); return ok && b.H > 0 }
	}
	m.until(t, "the containers", shown("inspector-scroll-containers"))
	m.close(inspectorID)
	m.openYAML("service", "default", "api")
	m.until(t, "the manifest", shown("inspector-yaml"))
	yaml, _ := m.ui.Lookup("inspector-yaml")
	if !strings.Contains(yaml.Text, "name: api") || !yaml.ReadOnly {
		t.Errorf("read only %v: %q", yaml.ReadOnly, yaml.Text)
	}
	if b, _ := m.ui.Bounds("inspector-yaml"); b.H < 300 {
		t.Errorf("the manifest is only %v high", b.H)
	}
}

func TestSecretsStayHidden(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	data, _ := m.Bridge.GetSecretData("", "", "")
	v := &configValues{m: m, data: data, secret: true, shown: map[string]bool{}, query: fluidui.NewProperty("hunter")}
	if keys := v.keys(); len(keys) != 0 {
		t.Errorf("a search told what is in %q", keys)
	}
	m.openConfigData("secret", "default", "db")
	m.until(t, "the keys", func() bool { b, _ := m.ui.Bounds("config-values"); return b.H > 0 })
	if _, ok := m.ui.Lookup("config-value-password"); ok {
		t.Error("the password is on screen")
	}
}

func TestSecretYAMLStaysHidden(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the pods", func() bool { return len(m.pods.items) > 0 }) // the window has its size then
	m.openYAML("secret", "default", "db")
	shows := func(want bool) func() bool {
		return func() bool {
			yaml, ok := m.ui.Lookup("inspector-yaml")
			return ok && strings.Contains(yaml.Text, "aHVudGVyMg==") == want && strings.Contains(yaml.Text, "hunter2") == want
		}
	}
	toggle := func() {
		b, ok := m.ui.Lookup("yaml-reveal")
		if !ok {
			t.Fatal("there is no button to show the values")
		}
		b.OnEvent(fluidui.Event{Type: fluidui.Click})
	}
	m.until(t, "the manifest without its values", shows(false))
	yaml, _ := m.ui.Lookup("inspector-yaml")
	for _, want := range []string{"name: db", "password: Hidden", "last-applied-configuration: Hidden"} {
		if !strings.Contains(yaml.Text, want) {
			t.Errorf("%q is not in %q", want, yaml.Text)
		}
	}
	if b, _ := m.ui.Bounds("inspector-yaml"); b.H < 300 {
		t.Errorf("the manifest is only %v high", b.H)
	}
	toggle()
	m.until(t, "the values", shows(true))
	toggle()
	m.until(t, "the values to be hidden again", shows(false))
}

func TestCopyingAFile(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the context", func() bool { return m.context == "acme-prod" })
	f := m.openFiles("default", "api-1", "", nil)
	m.until(t, "the containers", func() bool { return f.container == "app" })
	f.remote.Set("/var/dump.sql")
	f.toggleBrowser()
	m.until(t, "the files", func() bool { return len(f.entries) == 2 })
	f.copy() // there is no local path yet
	f.local.Set("/tmp/dump.sql")
	f.copy()
	m.until(t, "the copy", func() bool { return len(f.done) == 1 })
	if want := (copiedFile{"/var/dump.sql", "/tmp/dump.sql", "2.0 KB"}); f.done[0] != want {
		t.Errorf("copied %+v", f.done[0])
	}
	if !b.has("list app /var") || !b.has("download acme-prod default/api-1 app /var/dump.sql to /tmp/dump.sql") {
		t.Errorf("calls %q", b.calls)
	}
}

func TestBrowsingUpFromAnyPath(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.until(t, "the context", func() bool { return m.context == "acme-prod" })
	f := m.openFiles("default", "api-1", "app", []string{"app"})
	for _, tc := range []struct {
		remote string
		dirs   []string // the folder listed first, and then those above it
	}{
		{" /var/log//foo ", []string{"/var/log", "/var", "/"}},
		{"/foo", []string{"/"}},
		{"foo", []string{"/tmp"}},
		{"app/logs", []string{"app", ".", "..", "../.."}},
	} {
		f.browsing = false
		f.remote.Set(tc.remote)
		f.toggleBrowser()
		for i, dir := range tc.dirs {
			if i > 0 {
				up := f.browser().Children[0].Children[0].Widget
				if up.Disabled {
					t.Fatalf("%q: the parent of %q cannot be opened", tc.remote, f.dir)
				}
				up.OnEvent(fluidui.Event{Type: fluidui.Click})
			}
			m.until(t, "the files", func() bool { return !f.loading })
			if f.dir != dir || !b.has("list app "+dir) {
				t.Fatalf("%q: listed %q, want %q", tc.remote, f.dir, dir)
			}
		}
	}
}

func TestAppLogShowsNewLines(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.toggleAppLogs()
	d := m.appLog
	m.until(t, "the lines", func() bool { return len(d.text.rows) == 2 })
	m.Emit(logger.EventEntry, `level=WARN msg="slow list"`)
	m.until(t, "the new line", func() bool { return len(d.text.rows) == 3 })
	d.query = "slow"
	d.show()
	if len(d.text.rows) != 1 || d.text.rows[0].level != levelWarn {
		t.Errorf("%d lines match", len(d.text.rows))
	}
	m.toggleAppLogs()
	if m.appLog != nil {
		t.Error("the closed dialog still gets lines")
	}
}

func TestSettingsTabsBuild(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.openSettings()
	d := &settingsDialog{m: m}
	for _, tab := range []string{"appearance", "tools", "alerts", "safety"} {
		d.tab = tab
		m.region("settings-body", d.body)
		d.redraw()
		m.until(t, tab, func() bool { b, _ := m.ui.Bounds("settings-scroll-" + tab); return b.H > 100 })
	}
	d.tab = "appearance"
	d.redraw()
	const area = "settings-scroll-appearance"
	m.until(t, "a page to scroll", func() bool {
		at, _ := m.ui.ScrollState(area)
		return m.ui.ScrollTo(area, 0, 40) == nil && at.Offset.Y == 40
	})
	m.prefs.set(themeModeKey, "light")
	m.until(t, "the light theme", func() bool { return !m.pal.dark && len(m.dirty) == 0 })
	if at, _ := m.ui.ScrollState(area); at.Offset.Y != 40 {
		t.Errorf("the page jumped to %v", at.Offset.Y)
	}
}

func TestSendingATestAlert(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.prefs.setJSON(alertsKey, alertSettings{Enabled: true}) // no sound
	m.openSettings()
	d := &settingsDialog{m: m, tab: "alerts"}
	m.region("settings-body", d.body)
	d.redraw()
	m.click(t, "Send a test alert")
	first := d.tested
	m.click(t, "Test alert sent")
	if first == nil || d.tested == first || first.Stop() {
		t.Error("the first click still ends what the button says after the second")
	}

	stop(&d.tested)
	m.prefs.setJSON(alertsKey, alertSettings{})
	d.redraw()
	m.until(t, "the button", func() bool { return len(m.dirty) == 0 && m.has("Send a test alert") })
	for _, n := range m.ui.AccessibilityTree() {
		if n.Name == "Send a test alert" && m.ui.PerformAccessibilityAction(n.ID, fluidui.AccessibilityActivate) {
			t.Error("a test alert can be sent while alerts are off")
		}
	}
}

// A dialog blocks what is outside it, so the toolkit opens no other one beside it.
func TestShortcutsOpenNothingUnderADialog(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.until(t, "the window", func() bool { return len(m.pods.items) > 0 && len(m.dirty) == 0 })
	cmd := fluidui.Modifiers{Meta: true}
	for key, id := range map[fluidui.Key]string{",": settingsID, "l": appLogID} {
		m.confirm(confirmation{title: "Delete pod", name: "api"})
		press(t, m.win, key, cmd)
		if m.isOpen(id) || !m.isOpen("confirm") {
			t.Errorf("over a dialog: %s open %v, confirm open %v", id, m.isOpen(id), m.isOpen("confirm"))
		}
		press(t, m.win, fluidui.KeyEscape, fluidui.Modifiers{})
		m.until(t, "the dialog to close", func() bool { return !m.isOpen("confirm") })
		if n := len(m.dialogs); n != 0 {
			t.Errorf("%d dialogs are left after %s", n, id)
		}
		press(t, m.win, key, cmd)
		if v, ok := m.ui.Lookup(id); !ok || !v.Open {
			t.Errorf("%s does not open afterwards", id)
		}
		m.closeAll()

		m.openPicker("namespace")
		press(t, m.win, key, cmd)
		if v, ok := m.ui.Lookup(id); !ok || !v.Open {
			t.Errorf("%s does not open over a picker", id)
		}
		m.closeAll()
	}
}

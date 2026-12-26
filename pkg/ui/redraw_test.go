package ui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/teeaa/kermitt/pkg/logger"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

func TestNestedRegionsAreBuiltOncePerRedraw(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	inner := 0
	m.open(dialog{id: "nested", title: "Nested", width: 300}, m.region("outer", func() fluidui.Element {
		return row(m.region("inner", func() fluidui.Element {
			inner++
			return row()
		}))
	}))
	m.until(t, "the first redraws", func() bool { return len(m.dirty) == 0 })
	for range 20 { // the order of the regions was random
		inner = 0
		m.redraw("inner", "outer")
		m.until(t, "the redraw", func() bool { return len(m.dirty) == 0 })
		if inner != 1 {
			t.Fatalf("the inner region was built %d times", inner)
		}
	}
	inner = 0
	m.redraw("inner")
	m.until(t, "the redraw", func() bool { return len(m.dirty) == 0 })
	if inner != 1 {
		t.Errorf("alone, the inner region was built %d times", inner)
	}
}

func TestAppLogDrawsABurstOnce(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.toggleAppLogs()
	d := m.appLog
	m.until(t, "the lines", func() bool { return len(d.text.rows) == 2 })
	for i := range maxAppLines + 50 {
		m.Emit(logger.EventEntry, fmt.Sprintf(`level=INFO msg="line %d"`, i))
	}
	drawn, last := 0, &d.text.rows[0]
	m.until(t, "the last line", func() bool {
		if &d.text.rows[0] != last {
			drawn, last = drawn+1, &d.text.rows[0]
		}
		return strings.HasSuffix(d.text.rows[len(d.text.rows)-1].text, fmt.Sprintf("line %d", maxAppLines+49))
	})
	if len(d.lines) != maxAppLines || drawn > 5 {
		t.Errorf("kept %d lines, drew them %d times", len(d.lines), drawn)
	}
}

func TestAppLogRedrawsItsMessageOnlyWhenThatChanges(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.toggleAppLogs()
	d := m.appLog
	m.until(t, "the lines", func() bool { return len(d.text.rows) == 2 && len(m.dirty) == 0 })
	for _, step := range []struct {
		query   string
		redrawn bool
	}{{"nowhere", true}, {"nowhere", false}, {"else", true}, {"", true}, {"", false}} {
		d.query = step.query
		d.show()
		if m.dirty["app-log-body"] != step.redrawn {
			t.Errorf("searching %q redraws the body: %v, want %v", step.query, !step.redrawn, step.redrawn)
		}
		m.until(t, "the redraw", func() bool { return len(m.dirty) == 0 })
	}
}

func TestSettingsShowFontsOnceRead(t *testing.T) {
	m := openMain(t, &fakeBridge{})
	m.openSettings()
	drawn := func() int {
		m.ui.Flush()
		n := 0
		for _, l := range []string{"INFO  Listening on :8080", "WARN  Slow query: 142 ms", "ERROR Connection to redis:6379 timed out"} {
			for _, node := range m.ui.AccessibilityTree() {
				if node.Name == l {
					n++
				}
			}
		}
		return n
	}
	if n := drawn(); n != 0 {
		t.Fatalf("%d lines were drawn on the UI thread", n)
	}
	m.until(t, "the example", func() bool { return drawn() == 3 })
}

func TestAppLogCopiesTheLinesAsLogged(t *testing.T) {
	b := &fakeBridge{}
	m := openMain(t, b)
	m.toggleAppLogs()
	d := m.appLog
	m.until(t, "the lines", func() bool { return len(d.text.rows) == 2 && len(m.dirty) == 0 })
	for _, node := range m.ui.AccessibilityTree() {
		if node.Name == "Copy logs" {
			m.ui.PerformAccessibilityAction(node.ID, fluidui.AccessibilityActivate)
		}
	}
	lines, _ := b.GetApplicationLogs()
	m.until(t, "the copy", func() bool { return b.has("copy " + strings.Join(lines, "\n")) })
}

func TestAppLogLineKeepsItsOwnLevel(t *testing.T) {
	if l := appLogLine(`level=INFO msg="Pod is in ERROR state"`); l.level != levelInfo {
		t.Errorf("an INFO line that mentions an error has level %v", l.level)
	}
}

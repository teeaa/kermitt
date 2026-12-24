package ui

import (
	"slices"
	"strings"
	"testing"
)

func TestQuickTools(t *testing.T) {
	p := testPrefs(t)
	ids := func() string {
		var all []string
		for _, tool := range p.quickTools() {
			all = append(all, tool.id)
		}
		return strings.Join(all, " ")
	}
	p.toggleQuickTool(quickTools[1])
	p.moveQuickTool(quickTools[2], -1)
	p.moveQuickTool(quickTools[2], -1) // already first
	if got := ids(); got != "exec logs restart kill" {
		t.Errorf("tools = %q", got)
	}
	for _, tool := range slices.Clone(p.quickTools()) {
		p.toggleQuickTool(tool)
	}
	if got := ids(); got != "kill" {
		t.Errorf("the last tool must stay, got %q", got)
	}
}

func TestRemember(t *testing.T) {
	p := testPrefs(t)
	for _, v := range []string{"web", " api ", "x", "web"} {
		p.remember("pods-search", v)
	}
	if got := p.history("pods-search"); !slices.Equal(got, []string{"web", "api"}) {
		t.Errorf("history = %q", got)
	}
	for i := range 30 {
		p.remember("pods-search", strings.Repeat("a", i+2))
	}
	if got := len(p.history("pods-search")); got != historySize {
		t.Errorf("history has %d entries", got)
	}
}

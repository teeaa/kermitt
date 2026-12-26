package ui

import (
	"slices"

	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"
)

// quickTool is a button in every row of the pod table.
type quickTool struct {
	id, label, description string
	icon                   lucide.Icon
	destructive            bool
}

var quickTools = []quickTool{
	{"logs", "View logs", "Follow the logs of its containers.", lucide.FileText, false},
	{"details", "View details", "Containers, limits, labels, events and YAML.", lucide.Info, false},
	{"exec", "Open shell", "A terminal inside the container.", lucide.SquareTerminal, false},
	{"restart", "Restart pod", "Stops the pod so that its controller starts a new one. Asks first.", lucide.RotateCw, true},
	{"kill", "Delete pod", "Asks first.", lucide.Trash, true},
}

const quickToolsKey = "kermitt_quick_tools"

// quickTools are the chosen ones, in the user's order. There is always at least one.
func (p *prefs) quickTools() []quickTool { return cached(p, quickToolsKey, p.readQuickTools) }

func (p *prefs) readQuickTools() []quickTool {
	var chosen []quickTool
	for _, id := range loadJSON[[]string](p, quickToolsKey, nil) {
		if i := slices.IndexFunc(quickTools, func(t quickTool) bool { return t.id == id }); i >= 0 {
			chosen = append(chosen, quickTools[i])
		}
	}
	if len(chosen) == 0 {
		return slices.Clone(quickTools)
	}
	return chosen
}

func (p *prefs) saveQuickTools(tools []quickTool) {
	ids := make([]string, len(tools))
	for i, t := range tools {
		ids[i] = t.id
	}
	p.setJSON(quickToolsKey, ids)
}

func (p *prefs) toggleQuickTool(tool quickTool) {
	chosen := slices.Clone(p.quickTools())
	i := slices.Index(chosen, tool)
	switch {
	case i < 0:
		chosen = append(chosen, tool)
	case len(chosen) > 1:
		chosen = slices.Delete(chosen, i, i+1)
	}
	p.saveQuickTools(chosen)
}

func (p *prefs) moveQuickTool(tool quickTool, by int) {
	chosen := slices.Clone(p.quickTools())
	i := slices.Index(chosen, tool)
	if i < 0 || i+by < 0 || i+by >= len(chosen) {
		return
	}
	chosen[i], chosen[i+by] = chosen[i+by], chosen[i]
	p.saveQuickTools(chosen)
}

package ui

import (
	"cmp"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui"
)

// LogContent is what a log window of its own shows. Its streams go on when the main window changes to
// another cluster.
func (a *App) LogContent(target LogTarget) application.Content {
	return a.content(func(w *win) fluidui.Element { return w.logWindow(target).element() })
}

func (w *win) logWindow(target LogTarget) *logPane {
	kind, namespace, name := "Combined", "", target.Title
	if len(target.Streams) > 0 {
		namespace = target.Streams[0].Namespace
	}
	if len(target.Streams) == 1 {
		kind, name = "Pod", target.Streams[0].Pod
	}
	if target.Kind != "" {
		kind, name = target.Kind, target.Name
	}
	p := newLogPane(w, kind, namespace, name, target.Title)
	p.context, p.previous = target.Context, target.Previous
	p.text.timestamps, p.text.prefixes = true, len(target.Streams) > 1
	p.text.following = !target.Previous
	for i, s := range target.Streams {
		color := colorFor(s.Pod)
		if len(target.Streams) > 1 {
			color = streamColors[i%len(streamColors)]
		}
		p.add(s, color)
	}
	p.pods = func(done func([]ipc.PodSummary, error)) {
		if p.away() {
			done(nil, nil)
			return
		}
		async(w, func() ([]ipc.PodSummary, error) {
			saved, err := w.Bridge.GetAppSettings()
			if err != nil {
				return nil, err
			}
			return w.Bridge.GetPods(cmp.Or(saved.ContextNamespaces[p.context], saved.LastNamespace, "all"), false)
		}, done)
	}
	w.events = append(w.events, func(_ string, data any) { p.event(data) })
	w.closers = append(w.closers, p.stop)
	w.ui.OnKey = func(key fluidui.Key, mods fluidui.Modifiers) bool {
		if key == fluidui.KeyF && (mods.Meta || mods.Control) && len(w.dialogs) == 0 {
			p.openSearch()
			return true
		}
		return false
	}
	if len(p.streams) == 0 {
		p.problem = "This window was opened without a pod. Close it and open the logs again."
		return p
	}
	p.startAll()
	p.loadContainers()
	return p
}

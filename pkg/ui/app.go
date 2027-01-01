// Package ui is Kermitt's interface, drawn with FluidUI.
package ui

import (
	"sync"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/settings"
)

// Host is what the interface needs from the application around it.
type Host struct {
	Bridge        ipc.KubeBridgeContract
	Settings      *settings.Store
	Version       string
	Icon          []byte // PNG
	OpenLogWindow func(LogTarget) error
	Notify        func(title, message string, sound bool) error
	FocusMain     func()
	OnMain        func(func())             // runs a function on the main thread, which is the UI thread of every window
	Agents        func(token string) error // lets AI agents with this token connect, or none if it is empty
}

// LogStream is one container whose logs a window shows. Without a container, the pod's default one.
type LogStream struct{ Namespace, Pod, Container string }

// LogTarget is what a log window of its own shows.
type LogTarget struct {
	Title    string
	Context  string // the cluster that the pods are in
	Streams  []LogStream
	Previous bool // the logs of the run before the last restart
	Prefixes bool // shows the pod of each line

	At     time.Time     // shows the lines around then, unless it is zero
	Around time.Duration // how far before and after that

	Kind, Name string // the workload whose pods they are, if any
}

// App is the state that all windows share.
type App struct {
	Host
	prefs *prefs
	logs  logRouter

	mu        sync.Mutex
	listeners map[int]func(name string, data any)
	nextID    int
	active    string // the context that the backend uses

	main       *mainWindow // while it is open
	logWindows []*logPane
	front      *logPane // the log window that had the focus last, or nil if the main window did

	agentProblem error // why agents can't connect
}

func New(host Host) *App {
	return &App{Host: host, prefs: newPrefs(host.Settings), listeners: map[int]func(string, any){}}
}

// Emit sends an event to all windows. It makes App the bridge's emitter, which keeps events in order.
func (a *App) Emit(name string, data ...any) {
	var payload any
	if len(data) > 0 {
		payload = data[0]
	}
	if a.logs.event(payload) {
		return
	}
	a.mu.Lock()
	if c, ok := payload.(ipc.KubeContext); ok && name == ipc.EventContextChanged {
		a.active = c.Name
	}
	if name == EventFocused {
		a.front = nil
	}
	listeners := make([]func(string, any), 0, len(a.listeners))
	for _, l := range a.listeners {
		listeners = append(listeners, l)
	}
	a.mu.Unlock()
	for _, l := range listeners {
		l(name, payload)
	}
}

func (a *App) activeContext() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.active
}

func (a *App) listen(fn func(name string, data any)) (cancel func()) {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.nextID
	a.nextID++
	a.listeners[id] = fn
	return func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		delete(a.listeners, id)
	}
}

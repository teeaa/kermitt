package main

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/teeaa/kermitt/pkg/ui"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// windowBackground is what a window shows until its content is drawn.
var windowBackground = application.NewRGBA(14, 23, 21, 255)

// App struct
type App struct {
	gui            *ui.App
	clientManager  *kube.ClientManager
	notifier       *notifications.NotificationService
	logWindowSeq   atomic.Uint64
	focusMu        sync.Mutex
	focusedWindows map[string]struct{}
}

// NewApp creates a new App application struct
func NewApp() *App {
	return &App{
		focusedWindows: make(map[string]struct{}),
	}
}

// SetClientManager attaches the live Kubernetes ClientManager instance.
func (a *App) SetClientManager(cm *kube.ClientManager) {
	a.clientManager = cm
}

// TrackWindowFocus hooks WindowFocus, WindowLostFocus, and WindowClosing on non-macOS
// platforms so ClientManager knows when any Kermitt window has OS focus.
func (a *App) TrackWindowFocus(win *application.WebviewWindow) {
	if win == nil || runtime.GOOS == "darwin" {
		return
	}
	name := win.Name()
	win.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) {
		a.focusMu.Lock()
		if a.focusedWindows == nil {
			a.focusedWindows = make(map[string]struct{})
		}
		a.focusedWindows[name] = struct{}{}
		focused := len(a.focusedWindows) > 0
		a.focusMu.Unlock()
		if a.clientManager != nil {
			a.clientManager.SetAppFocused(focused)
		}
	})
	removeFocus := func(_ *application.WindowEvent) {
		a.focusMu.Lock()
		delete(a.focusedWindows, name)
		focused := len(a.focusedWindows) > 0
		a.focusMu.Unlock()
		if a.clientManager != nil {
			a.clientManager.SetAppFocused(focused)
		}
	}
	win.OnWindowEvent(events.Common.WindowLostFocus, removeFocus)
	win.OnWindowEvent(events.Common.WindowClosing, removeFocus)
}

// SetNotificationService attaches the native notifications service.
func (a *App) SetNotificationService(ns *notifications.NotificationService) {
	a.notifier = ns
}

// FocusMainWindow brings the main window to the front.
func (a *App) FocusMainWindow() {
	if win, found := application.Get().Window.GetByName("main"); found {
		win.Focus()
	}
}

// OpenLogWindow opens a window of its own with the logs of the given containers. Its streams keep running
// when the main window goes to another context or namespace, and none start while another context than the
// target's is active.
func (a *App) OpenLogWindow(target ui.LogTarget) error {
	if len(target.Streams) == 0 {
		return fmt.Errorf("no log streams to show")
	}
	app := application.Get()
	seq := a.logWindowSeq.Add(1)
	content, focused := a.gui.LogContent(target)

	opts := application.FluidUIWindowOptions{
		Name:             fmt.Sprintf("log-%d-%s", seq, target.Streams[0].Pod),
		Title:            fmt.Sprintf("Logs: %s [%s]", target.Title, target.Streams[0].Namespace),
		Width:            960,
		Height:           640,
		MinWidth:         480,
		MinHeight:        320,
		BackgroundColour: windowBackground,
		Content:          content,
	}

	if mainWin, found := app.Window.GetByName("main"); found && mainWin != nil {
		baseX, baseY := mainWin.Position()
		cascadeOffset := int((seq-1)%8) * 32
		opts.InitialPosition = application.WindowXY
		opts.X = baseX + 48 + cascadeOffset
		opts.Y = baseY + 48 + cascadeOffset
	}

	logWin := app.Window.NewFluidUIWindow(opts)
	a.TrackWindowFocus(logWin)
	logWin.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) { focused() })
	logWin.Show()
	logWin.Focus()
	return nil
}

// SendNotification dispatches a native desktop notification on macOS and Windows.
func (a *App) SendNotification(title, message string, playSound bool) error {
	if a.notifier != nil {
		var sound *notifications.NotificationSound
		if !playSound {
			sound = &notifications.NotificationSound{Silent: true}
		}
		return a.notifier.SendNotification(notifications.NotificationOptions{
			ID:    fmt.Sprintf("kermitt-notif-%d", time.Now().UnixNano()),
			Title: title,
			Body:  message,
			Sound: sound,
		})
	}
	return fmt.Errorf("notification service not initialized")
}

package main

import (
	"context"
	"fmt"
	"net/url"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// App struct
type App struct {
	ctx            context.Context
	kubeBridge     *ipc.KubeBridge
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
//
//wails:ignore
func (a *App) SetClientManager(cm *kube.ClientManager) {
	a.clientManager = cm
}

// TrackWindowFocus hooks WindowFocus, WindowLostFocus, and WindowClosing on non-macOS
// platforms so ClientManager knows when any Kermitt window has OS focus.
//
//wails:ignore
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

// SetKubeBridge attaches the live KubeBridge instance.
//
//wails:ignore
func (a *App) SetKubeBridge(bridge *ipc.KubeBridge) {
	a.kubeBridge = bridge
}

// SetNotificationService attaches the native notifications service.
//
//wails:ignore
func (a *App) SetNotificationService(ns *notifications.NotificationService) {
	a.notifier = ns
}

// ServiceStartup implements application.ServiceStartup lifecycle in Wails v3.
func (a *App) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	a.ctx = ctx
	return nil
}

// startup is kept for backward compatibility with existing tests and callers.
func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
}

// GetInitialState delegates to KubeBridge.GetInitialState.
func (a *App) GetInitialState() (*ipc.InitialBootstrapState, error) {
	if a.kubeBridge != nil {
		return a.kubeBridge.GetInitialState()
	}
	return nil, fmt.Errorf("kube bridge not initialized")
}

// Greet returns a greeting for the given name
func (a *App) Greet(name string) string {
	return fmt.Sprintf("Hello %s, It's show time!", name)
}

// CopyToClipboard copies text to the system clipboard using Wails v3 application clipboard.
func (a *App) CopyToClipboard(text string) error {
	app := application.Get()
	if app == nil || app.Clipboard == nil {
		return fmt.Errorf("clipboard not available")
	}
	if !app.Clipboard.SetText(text) {
		return fmt.Errorf("failed to copy text to clipboard")
	}
	return nil
}

// GetAppVersion returns the application version exposed to the frontend.
func (a *App) GetAppVersion() string {
	return version
}

// FocusWindow brings the target window (or the main window by default) to the foreground.
func (a *App) FocusWindow(name string) bool {
	app := application.Get()
	if app == nil {
		return false
	}
	if name == "" {
		name = "main"
	}
	win, found := app.Window.GetByName(name)
	if found && win != nil {
		win.Focus()
		return true
	}
	return false
}

// OpenLogWindow opens a new independent WebviewWindow streaming live logs for a pod.
// Because log streaming is handled by Wails v3 event bus and client-go background streams,
// it continues updating independently even when active context or namespace changes in the main window.
func (a *App) OpenLogWindow(streamID, podName, namespace, containerName string) error {
	app := application.Get()
	if app == nil {
		return fmt.Errorf("application not running")
	}

	seq := a.logWindowSeq.Add(1)
	windowName := fmt.Sprintf("log-%d-%s", seq, podName)

	q := url.Values{}
	q.Set("window", "log")
	q.Set("streamId", streamID)
	q.Set("podName", podName)
	q.Set("namespace", namespace)
	q.Set("container", containerName)
	targetURL := "/?" + q.Encode()

	opts := application.WebviewWindowOptions{
		Name:             windowName,
		Title:            fmt.Sprintf("Logs: %s [%s]", podName, namespace),
		Width:            960,
		Height:           640,
		MinWidth:         480,
		MinHeight:        320,
		URL:              targetURL,
		BackgroundColour: application.NewRGBA(27, 38, 54, 255),
		DevToolsEnabled:  true,
	}

	if mainWin, found := app.Window.GetByName("main"); found && mainWin != nil {
		baseX, baseY := mainWin.Position()
		cascadeOffset := int((seq-1)%8) * 32
		opts.InitialPosition = application.WindowXY
		opts.X = baseX + 48 + cascadeOffset
		opts.Y = baseY + 48 + cascadeOffset
	}

	logWin := app.Window.NewWithOptions(opts)
	a.TrackWindowFocus(logWin)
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

// PlayNotificationSound emits an audio trigger event to the UI and plays sound.
func (a *App) PlayNotificationSound() error {
	app := application.Get()
	if app != nil {
		app.Event.Emit("app:play-notification-sound", nil)
	}
	return nil
}

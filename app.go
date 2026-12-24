package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"runtime"
	"strconv"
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

// LogWindowStream is one container whose logs a log window shows.
type LogWindowStream struct {
	Namespace     string `json:"namespace"`
	PodName       string `json:"podName"`
	ContainerName string `json:"containerName"`
}

// logWindowURL returns the address of a log window. DedicatedLogWindow.tsx reads its parameters.
func logWindowURL(contextName, title string, streams []LogWindowStream, previous bool) (string, error) {
	encoded, err := json.Marshal(streams)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	q.Set("window", "log")
	q.Set("context", contextName)
	q.Set("title", title)
	q.Set("streams", string(encoded))
	q.Set("previous", strconv.FormatBool(previous))
	return "/?" + q.Encode(), nil
}

// OpenLogWindow opens a new independent WebviewWindow with the logs of the given containers: live
// ones, or those of the previous run.
// Because log streaming is handled by Wails v3 event bus and client-go background streams,
// it continues updating independently even when active context or namespace changes in the main window.
// The window belongs to the context that is active now, and starts no streams while another one is.
func (a *App) OpenLogWindow(title string, streams []LogWindowStream, previous bool) error {
	if len(streams) == 0 {
		return fmt.Errorf("no log streams to show")
	}
	app := application.Get()
	if app == nil {
		return fmt.Errorf("application not running")
	}

	seq := a.logWindowSeq.Add(1)
	windowName := fmt.Sprintf("log-%d-%s", seq, streams[0].PodName)

	contextName := ""
	if a.clientManager != nil {
		contextName = a.clientManager.GetCurrentContext()
	}
	targetURL, err := logWindowURL(contextName, title, streams, previous)
	if err != nil {
		return err
	}

	opts := application.WebviewWindowOptions{
		Name:             windowName,
		Title:            fmt.Sprintf("Logs: %s [%s]", title, streams[0].Namespace),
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

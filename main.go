package main

import (
	"context"
	_ "embed"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/agent"
	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/teeaa/kermitt/pkg/logger"
	"github.com/teeaa/kermitt/pkg/settings"
	"github.com/teeaa/kermitt/pkg/ui"
	"github.com/teeaa/wails-shared/files"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed build/appicon.png
var icon []byte

// version is injected at build time via -ldflags "-X 'main.version=...'".
var version = "dev"

// WindowConfig stores persisted window dimensions.
type WindowConfig struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

// titleBarHeight is what macOS adds to the height a window is given.
var titleBarHeight = func() int { return 0 }

func getWindowConfigPath() string {
	configDir, err := os.UserConfigDir()
	if err != nil {
		return "window-state.json"
	}
	dir := filepath.Join(configDir, "kermitt")
	_ = os.MkdirAll(dir, 0o755)
	return filepath.Join(dir, "window.json")
}

func loadWindowSize(defaultW, defaultH int) (int, int) {
	var cfg WindowConfig
	if err := files.LoadJSON(getWindowConfigPath(), &cfg); err != nil {
		slog.Warn("Could not read the window size", "error", err)
	}
	if cfg.Width < 800 || cfg.Height < 600 {
		return defaultW, defaultH
	}
	return cfg.Width, cfg.Height
}

func saveWindowSize(w, h int) {
	if w < 800 || h < 600 {
		return
	}
	if err := files.SaveJSON(getWindowConfigPath(), WindowConfig{Width: w, Height: h}); err != nil {
		slog.Warn("Could not save the window size", "error", err)
	}
}

func main() {
	// An agent runs this. It comes before the logger, which writes to the stdout that the agent reads
	if len(os.Args) > 1 && os.Args[1] == "mcp" {
		if err := agent.Stdio(context.Background(), version, settings.DefaultSettingsPath()); err != nil {
			slog.Error("The agent was cut off", "error", err)
			os.Exit(1)
		}
		return
	}

	// Initialize standard log/slog logger writing to os.Stdout and in-memory ring buffer
	logger.InitDefaultLogger()
	slog.Debug("Starting Kermitt application with Wails v3...")

	// Before the kubeconfig is read, which KUBECONFIG can point to
	fixEnvironment()

	// Create an instance of the app structure
	appService := NewApp()

	// Initialize persistent application settings store
	settingsStore := settings.NewStore()

	// Initialize live Kubernetes ClientManager
	clientMgr := kube.NewClientManager()
	savedSettings := settingsStore.Get()
	if savedSettings.LastContext != "" && savedSettings.LastContext != clientMgr.GetCurrentContext() {
		if switchErr := clientMgr.SwitchContext(savedSettings.LastContext); switchErr != nil {
			slog.Warn("Could not restore saved context on startup", "context", savedSettings.LastContext, "error", switchErr)
		} else {
			slog.Info("Restored saved Kubernetes context on startup", "context", savedSettings.LastContext)
		}
	}
	if savedNs := settingsStore.GetNamespaceForContext(clientMgr.GetCurrentContext()); savedNs != "" {
		clientMgr.SetActiveNamespace(savedNs)
	}

	// Initialize live IPC bridge
	kubeBridge := ipc.NewKubeBridge(clientMgr)
	kubeBridge.SetSettingsStore(settingsStore)
	appService.SetClientManager(clientMgr)

	// Initialize native notification service
	notificationService := notifications.New()
	appService.SetNotificationService(notificationService)

	var agents *agent.Server
	gui := ui.New(ui.Host{
		Bridge: kubeBridge, Settings: settingsStore, Version: version, Icon: icon,
		OpenLogWindow: appService.OpenLogWindow, Notify: appService.SendNotification, FocusMain: appService.FocusMainWindow, OnMain: application.InvokeAsync,
		Agents: func(token string) error { return agents.Set(token) },
	})
	agents = agent.New(kubeBridge, gui, version)
	appService.gui = gui
	kubeBridge.SetCustomEmitter(gui)
	logger.Listen(func(line string) { gui.Emit(logger.EventEntry, line) })

	// Create Wails v3 Application
	app := application.New(application.Options{
		Name:        "kermitt",
		Description: "Kubernetes desktop management tool",
		Services: []application.Service{
			application.NewService(notificationService),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// Not after Run, which does not return on every system
		OnShutdown: func() {
			_ = agents.Set("")
			if err := settingsStore.Flush(); err != nil {
				slog.Error("Could not save the settings", "error", err)
			}
			kubeBridge.Close()
		},
	})

	startWidth, startHeight := loadWindowSize(1350, 850)

	// Create Main Window
	mainWindow := app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{
		Name:             "main",
		Title:            "kermitt",
		Width:            startWidth,
		Height:           startHeight,
		MinWidth:         1024,
		MinHeight:        700,
		BackgroundColour: windowBackground,
		Content:          gui.MainContent(),
	})

	// Save window size on closing. A hook, as the app quits before a listener gets its turn
	mainWindow.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !mainWindow.IsFullscreen() && !mainWindow.IsMinimised() {
			w, h := mainWindow.Size()
			saveWindowSize(w, h-titleBarHeight())
		}
	})

	mainWindow.OnWindowEvent(events.Common.WindowFocus, func(_ *application.WindowEvent) { gui.Emit(ui.EventFocused) })
	for event, hidden := range map[events.WindowEventType]bool{
		events.Common.WindowHide: true, events.Common.WindowMinimise: true,
		events.Common.WindowShow: false, events.Common.WindowUnMinimise: false,
	} {
		mainWindow.OnWindowEvent(event, func(_ *application.WindowEvent) { gui.Emit(ui.EventHidden, hidden) })
	}

	// ========================================================================
	// OS Sleep / Wake & App Focus Lifecycle Tracking (Auth Gate Protection)
	// ========================================================================
	if clientMgr != nil {
		app.Event.OnApplicationEvent(events.Common.SystemWillSleep, func(_ *application.ApplicationEvent) {
			slog.Info("[LIFECYCLE] System entering sleep; pausing auth and background polling")
			clientMgr.SetSystemAsleep(true)
		})
		app.Event.OnApplicationEvent(events.Common.SystemDidWake, func(_ *application.ApplicationEvent) {
			slog.Info("[LIFECYCLE] System woke from sleep")
			clientMgr.SetSystemAsleep(false)
		})
		watchScreenLock(func(locked bool) {
			slog.Info("[LIFECYCLE] Screen lock changed", "locked", locked)
			clientMgr.SetScreenLocked(locked)
		})

		if runtime.GOOS == "darwin" {
			app.Event.OnApplicationEvent(events.Mac.ApplicationScreensDidSleep, func(_ *application.ApplicationEvent) {
				slog.Info("[LIFECYCLE] macOS display went to sleep; pausing auth and background polling")
				clientMgr.SetScreenAsleep(true)
			})
			app.Event.OnApplicationEvent(events.Mac.ApplicationScreensDidWake, func(_ *application.ApplicationEvent) {
				slog.Info("[LIFECYCLE] macOS display woke")
				clientMgr.SetScreenAsleep(false)
			})
			app.Event.OnApplicationEvent(events.Mac.ApplicationDidBecomeActive, func(_ *application.ApplicationEvent) {
				slog.Debug("[LIFECYCLE] Application became active (focused)")
				clientMgr.SetAppFocused(true)
			})
			app.Event.OnApplicationEvent(events.Mac.ApplicationDidResignActive, func(_ *application.ApplicationEvent) {
				slog.Debug("[LIFECYCLE] Application resigned active (unfocused)")
				clientMgr.SetAppFocused(false)
			})
		} else {
			appService.TrackWindowFocus(mainWindow)
		}
	}

	// ========================================================================
	// Native Application Menu
	// ========================================================================
	appMenu := app.NewMenu()

	// 1. Kermitt App Menu (macOS)
	if runtime.GOOS == "darwin" {
		kermittMenu := appMenu.AddSubmenu("Kermitt")
		kermittMenu.Add("About Kermitt").OnClick(func(ctx *application.Context) {
			if mainWindow != nil {
				mainWindow.Focus()
			}
			gui.Emit(ui.EventOpenAbout)
		})
		kermittMenu.AddSeparator()
		kermittMenu.Add("Settings...").SetAccelerator("CmdOrCtrl+,").OnClick(func(ctx *application.Context) {
			if mainWindow != nil {
				mainWindow.Focus()
			}
			gui.Emit(ui.EventOpenSettings)
		})
		kermittMenu.AddSeparator()
		kermittMenu.AddRole(application.Hide)
		kermittMenu.AddRole(application.HideOthers)
		kermittMenu.AddRole(application.UnHide)
		kermittMenu.AddSeparator()
		kermittMenu.AddRole(application.Quit)
	}

	// 2. Edit Menu (Standard Clipboard, Undo/Redo)
	appMenu.AddRole(application.EditMenu)

	// 3. View Menu (Zoom In, Zoom Out, Actual Size, Fullscreen)
	viewMenu := appMenu.AddSubmenu("View")
	viewMenu.Add("Zoom In").SetAccelerator("CmdOrCtrl+plus").OnClick(func(ctx *application.Context) {
		gui.Emit(ui.EventZoomIn)
	})
	viewMenu.Add("Zoom Out").SetAccelerator("CmdOrCtrl+-").OnClick(func(ctx *application.Context) {
		gui.Emit(ui.EventZoomOut)
	})
	viewMenu.Add("Actual Size").SetAccelerator("CmdOrCtrl+0").OnClick(func(ctx *application.Context) {
		gui.Emit(ui.EventZoomReset)
	})
	viewMenu.AddSeparator()
	// Not Cmd/Ctrl+F: the menu would take it before the log search sees it
	fullScreenShortcut := "F11"
	if runtime.GOOS == "darwin" {
		fullScreenShortcut = "Ctrl+Cmd+f"
	}
	viewMenu.Add("Toggle Full Screen").SetAccelerator(fullScreenShortcut).OnClick(func(ctx *application.Context) {
		if mainWindow != nil {
			mainWindow.ToggleFullscreen()
		}
	})

	// 4. Window Menu (Minimize, Zoom, Application Logs)
	windowMenu := appMenu.AddSubmenu("Window")
	windowMenu.AddRole(application.Minimise)
	windowMenu.AddRole(application.Zoom)
	windowMenu.AddSeparator()
	windowMenu.Add("Show Application Log").SetAccelerator("CmdOrCtrl+l").OnClick(func(ctx *application.Context) {
		gui.Emit(ui.EventOpenAppLogs)
	})

	app.Menu.Set(appMenu)

	// Run the application
	if err := app.Run(); err != nil {
		slog.Error("Application exited with error", "error", err)
	}
}

// fixEnvironment gives the macOS app the environment it would have if it were started from a terminal,
// as far as finding clusters and signing in to them needs it.
func fixEnvironment() {
	if runtime.GOOS != "darwin" {
		return
	}
	path := "/usr/local/bin:/opt/homebrew/bin:/opt/homebrew/sbin:" + os.Getenv("PATH")
	// Started from Finder (no TERM), the app doesn't get what the user's shell profile sets up: the PATH,
	// which is where many login tools live (e.g. ~/google-cloud-sdk/bin), KUBECONFIG and the AWS settings
	if os.Getenv("TERM") == "" {
		env := loginShellEnv(os.Getenv("SHELL"))
		if env["PATH"] != "" {
			path = env["PATH"] + ":" + path
		}
		addClusterEnv(env)
	}
	os.Setenv("PATH", path)
}

// addClusterEnv sets KUBECONFIG and the AWS variables from env, unless the app has its own.
func addClusterEnv(env map[string]string) {
	for name, value := range env {
		if name != "KUBECONFIG" && !strings.HasPrefix(name, "AWS_") {
			continue
		}
		if _, exists := os.LookupEnv(name); !exists {
			os.Setenv(name, value)
		}
	}
}

// loginShellEnv returns the environment that shell sets up for an interactive login. It is empty if the
// shell can't tell.
func loginShellEnv(shell string) map[string]string {
	if shell == "" {
		shell = "/bin/zsh"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, shell, "-lic", "/usr/bin/env")
	cmd.WaitDelay = time.Second // don't wait for background processes the profile left behind
	out, err := cmd.Output()
	if err != nil {
		slog.Warn("Could not read the environment from the login shell", "shell", shell, "error", err)
	}
	env := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok {
			env[name] = value
		}
	}
	return env
}

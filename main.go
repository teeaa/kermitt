package main

import (
	"context"
	"embed"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/teeaa/kermitt/pkg/ipc"
	"github.com/teeaa/kermitt/pkg/kube"
	"github.com/teeaa/kermitt/pkg/logger"
	"github.com/teeaa/kermitt/pkg/settings"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

//go:embed all:frontend/dist
var assets embed.FS

// version is injected at build time via -ldflags "-X 'main.version=...'".
var version = "dev"

// WindowConfig stores persisted window dimensions.
type WindowConfig struct {
	Width  int `json:"width"`
	Height int `json:"height"`
}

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
	path := getWindowConfigPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return defaultW, defaultH
	}
	var cfg WindowConfig
	if err := json.Unmarshal(data, &cfg); err != nil || cfg.Width < 800 || cfg.Height < 600 {
		return defaultW, defaultH
	}
	return cfg.Width, cfg.Height
}

func saveWindowSize(w, h int) {
	if w < 800 || h < 600 {
		return
	}
	path := getWindowConfigPath()
	cfg := WindowConfig{Width: w, Height: h}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	_ = os.WriteFile(path, data, 0o644)
}

func main() {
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
	clientMgr, err := kube.NewClientManager()
	if err != nil {
		slog.Error("Failed to initialize Kubernetes ClientManager", "error", err)
	} else if clientMgr != nil {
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
	}

	// Initialize live IPC bridge
	kubeBridge := ipc.NewKubeBridge(clientMgr)
	kubeBridge.SetSettingsStore(settingsStore)
	defer kubeBridge.Close()
	appService.SetClientManager(clientMgr)
	appService.SetKubeBridge(kubeBridge)

	// Initialize native notification service
	notificationService := notifications.New()
	appService.SetNotificationService(notificationService)

	// Create Wails v3 Application
	app := application.New(application.Options{
		Name:        "kermitt",
		Description: "Kubernetes desktop management tool",
		Services: []application.Service{
			application.NewService(appService),
			application.NewService(kubeBridge),
			application.NewService(notificationService),
		},
		Assets: application.AssetOptions{
			Handler: application.AssetFileServerFS(assets),
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
	})

	startWidth, startHeight := loadWindowSize(1350, 850)

	// Create Main Window
	mainWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "kermitt",
		Width:            startWidth,
		Height:           startHeight,
		MinWidth:         1024,
		MinHeight:        700,
		URL:              "/",
		BackgroundColour: application.NewRGBA(27, 38, 54, 255),
		DevToolsEnabled:  true,
	})

	// Save window size on closing
	mainWindow.OnWindowEvent(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !mainWindow.IsFullscreen() && !mainWindow.IsMinimised() {
			w, h := mainWindow.Size()
			saveWindowSize(w, h)
		}
	})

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
			app.Event.Emit("menu:open-about", nil)
		})
		kermittMenu.AddSeparator()
		kermittMenu.Add("Settings...").SetAccelerator("CmdOrCtrl+,").OnClick(func(ctx *application.Context) {
			if mainWindow != nil {
				mainWindow.Focus()
			}
			app.Event.Emit("menu:open-settings", nil)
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

	// 3. View Menu (Zoom In, Zoom Out, Actual Size, Fullscreen, DevTools)
	viewMenu := appMenu.AddSubmenu("View")
	viewMenu.Add("Zoom In").SetAccelerator("CmdOrCtrl+plus").OnClick(func(ctx *application.Context) {
		app.Event.Emit("menu:zoom-in", nil)
	})
	viewMenu.Add("Zoom Out").SetAccelerator("CmdOrCtrl+-").OnClick(func(ctx *application.Context) {
		app.Event.Emit("menu:zoom-out", nil)
	})
	viewMenu.Add("Actual Size").SetAccelerator("CmdOrCtrl+0").OnClick(func(ctx *application.Context) {
		app.Event.Emit("menu:zoom-reset", nil)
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
	viewMenu.AddSeparator()
	devToolsShortcut := "CmdOrCtrl+Shift+i"
	if runtime.GOOS == "darwin" {
		devToolsShortcut = "CmdOrCtrl+Option+i"
	}
	viewMenu.Add("Developer Tools").SetAccelerator(devToolsShortcut).OnClick(func(ctx *application.Context) {
		if mainWindow != nil {
			mainWindow.OpenDevTools()
		}
	})

	// 4. Window Menu (Minimize, Zoom, Application Logs)
	windowMenu := appMenu.AddSubmenu("Window")
	windowMenu.AddRole(application.Minimise)
	windowMenu.AddRole(application.Zoom)
	windowMenu.AddSeparator()
	windowMenu.Add("Show Application Log").SetAccelerator("CmdOrCtrl+l").OnClick(func(ctx *application.Context) {
		app.Event.Emit("menu:open-app-logs", nil)
	})

	app.Menu.Set(appMenu)

	// Run the application
	err = app.Run()
	if err != nil {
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

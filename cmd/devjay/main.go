//go:build darwin

package main

import (
	"embed"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

//go:embed frontend
var assets embed.FS

// Load from this executable's bundle so a stale Dock/LaunchServices icon does
// not override the artwork shipped with the app.
func bundledIcon() []byte {
	executable, err := os.Executable()
	if err != nil {
		return nil
	}
	icon, err := os.ReadFile(filepath.Join(filepath.Dir(executable), "..", "Resources", "DevJay.icns"))
	if err != nil {
		log.Printf("Application icon unavailable: %v", err)
		return nil
	}
	return icon
}

type cardState struct {
	Name      string `json:"name"`
	OnDesktop bool   `json:"onDesktop"`
	Focused   bool   `json:"focused"`
	Minimized bool   `json:"minimized"`
}

func main() {
	if claudePermissionHookMode() {
		return
	}
	var manager *siteManager
	index, _ := assets.ReadFile("frontend/index.html")
	appearance := &appearanceAssets{index: index, fallback: application.BundledAssetFileServer(assets)}
	app := application.New(application.Options{
		Name: "DevJay", Description: "Your parallel development workspace",
		Icon:   bundledIcon(),
		Assets: application.AssetOptions{Handler: appearance},
		// Hiding the last ordinary Site window can trigger AppKit termination
		// even while the nonactivating strip panel remains visible. Keep global
		// shortcuts alive when every window is hidden; explicit Quit and the
		// strip close hook below still handle intentional shutdown.
		// Production builds discard Wails messages by default. Keep problems visible.
		Logger:     slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})),
		Mac:        application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
		ShouldQuit: func() bool { return manager == nil || manager.shouldQuit() },
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID: instanceID(),
			OnSecondInstanceLaunch: func(application.SecondInstanceData) {
				if manager != nil {
					go manager.send(manager.userCommand(manager.showStrip))
				}
			},
		},
	})
	config, err := loadSites(siteConfigPath())
	manager = newSiteManager(app, config, err)
	manager.appearanceAssets = appearance
	manager.systemDark = systemAppearanceDark()
	appearance.light.Store(manager.config.resolvedTheme(manager.systemDark) == "light")
	strip := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name: "strip", Title: "DevJay", URL: "/", Width: 900, Height: 174, MinWidth: 234, MinHeight: 120, Frameless: manager.config.decoration() != "normal",
		X: 120, Y: 80, InitialPosition: application.WindowXY, CloseButtonState: application.ButtonEnabled, MaximiseButtonState: application.ButtonDisabled,
		BackgroundColour: manager.config.backgroundColour(manager.systemDark),
		Mac:              application.MacWindow{CornerType: application.MacWindowCornerTypeRounded, WindowClass: application.MacWindowClassPanel, PanelPreferences: application.MacPanelPreferences{NonActivating: true, FloatingPanel: true}, CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces | application.MacWindowCollectionBehaviorStationary | application.MacWindowCollectionBehaviorIgnoresCycle | application.MacWindowCollectionBehaviorFullScreenNone, TabbingMode: application.MacWindowTabbingModeDisallowed},
	})
	manager.strip = strip
	manager.watchView("strip", strip)
	settings := app.Window.NewWithOptions(application.WebviewWindowOptions{Name: "settings", EnableFileDrop: true, Title: "DevJay Settings", URL: "/?settings", Width: 880, Height: 620, MinWidth: 760, MinHeight: 440, Hidden: true, MaximiseButtonState: application.ButtonDisabled, BackgroundColour: manager.config.backgroundColour(manager.systemDark), Mac: application.MacWindow{CornerType: application.MacWindowCornerTypeRounded, CollectionBehavior: application.MacWindowCollectionBehaviorMoveToActiveSpace | application.MacWindowCollectionBehaviorFullScreenNone, TabbingMode: application.MacWindowTabbingModeDisallowed}})
	manager.settings = settings
	manager.watchView("settings", settings)
	settings.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		target := e.Context().DropTargetDetails()
		if target == nil || target.ElementID != "site-drop-zone" {
			return
		}
		paths := append([]string(nil), e.Context().DroppedFiles()...)
		manager.send(func() {
			for _, path := range paths {
				manager.add(path)
			}
		})
	})
	strip.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if app.Context().Err() != nil {
			return
		}
		e.Cancel()
		go app.Quit()
	})
	settings.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if app.Context().Err() != nil {
			return
		}
		e.Cancel()
		settings.Hide()
		manager.send(func() { manager.profiles.targets = nil; manager.broadcast() })
	})
	strip.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		manager.send(func() {
			if !manager.stripReady {
				restoreWindowLayout(strip, "strip")
				if !prepareStrip(strip) {
					log.Print("Strip click handling unavailable")
				}
				manager.stripReady = true
				manager.applyProfileViewSettings()
			}
			if manager.openSettingsPending {
				manager.openSettings()
			}
			manager.syncSettings()
			manager.broadcast()
		})
	})
	settings.OnWindowEvent(events.Common.WindowRuntimeReady, func(*application.WindowEvent) {
		manager.send(func() {
			manager.settingsReady = true
			if manager.openSettingsPending {
				manager.openSettings()
			}
			manager.broadcast()
		})
	})
	manager.registerSuggestionsEvents()
	manager.registerViewerEvents()
	manager.registerPREvents()
	manager.registerCardMenuEvents()
	manager.registerDevelopmentAppEvents()
	manager.registerEvents()
	manager.registerRecoveryEvents()
	manager.registerUpdateEvents()
	menu := app.Menu.New()
	devjay := menu.AddSubmenu("DevJay")
	devjay.AddRole(application.About)
	devjay.Add("Check for Updates…").OnClick(func(*application.Context) { manager.send(manager.userCommand(func() { manager.checkUpdate(true) })) })
	devjay.AddSeparator()
	devjay.Add("Settings…").SetAccelerator("CmdOrCtrl+,").OnClick(func(*application.Context) { manager.send(manager.userCommand(manager.openSettings)) })
	devjay.AddSeparator()
	devjay.AddRole(application.ServicesMenu)
	devjay.AddSeparator()
	devjay.AddRole(application.Hide)
	devjay.AddRole(application.HideOthers)
	devjay.AddRole(application.UnHide)
	devjay.AddSeparator()
	devjay.AddRole(application.Quit)
	manager.addFileMenu(menu)
	menu.AddRole(application.EditMenu)
	view := menu.AddSubmenu("View")
	manager.minimalItem = view.AddCheckbox("Minimize strip", false).OnClick(func(ctx *application.Context) {
		manager.send(manager.userCommand(func() {
			if ctx.IsChecked() {
				manager.setStripMode(stripCompact)
			} else {
				manager.setStripMode(stripFull)
			}
		}))
	})
	manager.hiddenItem = view.Add("Hide strip").OnClick(func(*application.Context) {
		manager.send(manager.userCommand(manager.toggleStripVisibility))
	})
	manager.siteWindowsItem = view.Add("Hide Site windows").OnClick(func(*application.Context) {
		manager.send(manager.userCommand(func() { manager.setSiteWindowsHidden(!manager.config.SiteWindowsHidden) }))
	})
	manager.allDesktopsItem = view.AddCheckbox("Strip on all desktops", true).OnClick(func(ctx *application.Context) {
		manager.send(manager.userCommand(func() { manager.setViewPreference("allDesktops", ctx.IsChecked()) }))
	})
	manager.onTopItem = view.AddCheckbox("Keep strip and Site windows on top", true).OnClick(func(ctx *application.Context) {
		manager.send(manager.userCommand(func() { manager.setViewPreference("onTop", ctx.IsChecked()) }))
	})
	view.Add("Reload windows").OnClick(func(*application.Context) {
		manager.send(manager.userCommand(func() { manager.recovery.manual(time.Now()) }))
	})
	sites := menu.AddSubmenu("Sites")
	sites.Add("Show DevJay").SetAccelerator("CmdOrCtrl+0").OnClick(func(*application.Context) {
		manager.send(manager.userCommand(manager.showStrip))
	})
	// Shortcuts follow the current visible card order, including manual overrides.
	for i := 0; i < 9; i++ {
		index := i
		sites.Add("Site " + string(rune('1'+i))).SetAccelerator("CmdOrCtrl+" + string(rune('1'+i))).OnClick(func(*application.Context) {
			manager.send(manager.userCommand(func() { manager.activateSiteNumber(index) }))
		})
	}
	menu.AddRole(application.WindowMenu)
	app.Menu.Set(menu)
	for _, site := range visibleSites(manager.config) {
		manager.createWindow(site)
	}
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { go manager.run() })
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(*application.ApplicationEvent) {
		manager.send(manager.userCommand(manager.showStrip))
	})
	app.OnShutdown(manager.shutdown)
	if err := app.Run(); err != nil {
		log.Fatal(err)
	}
}

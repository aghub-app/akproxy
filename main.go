//go:build !server

package main

import (
	_ "embed"
	"log"
	"os"
	"runtime"

	"akproxy/internal/desktop"
	"akproxy/internal/plugins"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"
)

const buildMode = "desktop"

//go:embed build/appicon.png
var appIcon []byte

func windowBackground(dark bool) application.RGBA {
	if dark {
		return application.NewRGB(15, 15, 15)
	}
	return application.NewRGB(255, 255, 255)
}

func main() {
	// The parent keeps the profile lock until the updater signals readiness.
	updater.HandleHelperMode()
	// The Grok device helper must run before acquiring the parent's host lock.
	if len(os.Args) == 3 && os.Args[1] == "--device-login" {
		if os.Args[2] != "xai" || desktop.RunDeviceWorker(os.Args[2]) != nil {
			os.Exit(1)
		}
		return
	}
	if runtime.GOOS == "windows" && len(os.Args) == 2 && os.Args[1] == "--uninstall-bundled-cli" {
		if err := desktop.ApplyCLIInstall(false, version); err != nil {
			log.Fatal(err)
		}
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--check-plugin-engine" {
		if err := plugins.CheckEngine(); err != nil {
			log.Fatal(err)
		}
		return
	}
	if err := runDesktop(); err != nil {
		log.Fatal(err)
	}
}

func runDesktop() error {
	service := NewApp()
	if err := service.acquireHostLock(); err != nil {
		return err
	}
	defer service.host.Release()

	app := application.New(application.Options{
		Name:         desktop.AppName(),
		Services:     []application.Service{appService(service)},
		Assets:       application.AssetOptions{Handler: application.AssetFileServerFS(assets)},
		MarshalError: desktop.MarshalAppError,
		Mac:          application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: false},
	})
	if err := configureUpdates(app); err != nil {
		return err
	}
	prefs := scheduler.Status().Prefs
	dark := darkForTheme(prefs.Theme, app.Env.IsDarkMode())
	menu, about := aboutToSettingsMenu(app, prefs.Language == "en")
	service.aboutMenu = about
	app.Menu.Set(menu)
	window := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:                  "main",
		Title:                 desktop.AppName(),
		Width:                 1120,
		Height:                760,
		DisableResize:         true,
		MaximiseButtonState:   application.ButtonDisabled,
		FullscreenButtonState: application.ButtonDisabled,
		Mac: application.MacWindow{
			TitleBar:           application.MacTitleBar{HideTitle: true},
			CollectionBehavior: application.MacWindowCollectionBehaviorFullScreenNone,
		},
		BackgroundColour: windowBackground(dark),
		URL:              "/",
	})
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !appQuitting.Load() {
			window.Hide()
			e.Cancel()
		}
	})
	tray := setupSystemTray(app, dark)
	service.tray = tray
	app.Event.OnApplicationEvent(events.Mac.ApplicationShouldHandleReopen, func(_ *application.ApplicationEvent) {
		tray.Hide()
		presentMainWindow()
	})
	app.Event.OnApplicationEvent(events.Common.ThemeChanged, func(_ *application.ApplicationEvent) {
		nextDark := darkForTheme(scheduler.Status().Prefs.Theme, app.Env.IsDarkMode())
		window.SetBackgroundColour(windowBackground(nextDark))
		tray.SetDark(nextDark)
	})
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(_ *application.ApplicationEvent) {
		// The Dock caches bundle icons aggressively; set the icon at runtime so a
		// new build shows up without flushing the icon cache.
		icon := appIcon
		if app.Env.Info().OS == "darwin" {
			icon = dockIcon(appIcon)
		}
		app.SetIcon(icon)
		if status, err := service.Status(); err == nil {
			tray.SetRunning(status.Running)
		}
		if version != "dev" {
			go func() {
				// The scheduler no-ops this when auto-check is off.
				scheduler.tick()
			}()
		}
	})
	return app.Run()
}

func darkForTheme(theme string, systemDark bool) bool {
	return theme == "dark" || theme == "system" && systemDark
}

// aboutToSettingsMenu routes About to the in-app tab.
func aboutToSettingsMenu(app *application.App, english bool) (*application.Menu, *application.MenuItem) {
	menu := application.NewMenu()
	appMenu := menu.AddSubmenu(desktop.AppName())
	label := "关于 akproxy"
	if english {
		label = "About akproxy"
	}
	about := appMenu.Add(label)
	about.OnClick(func(*application.Context) {
		app.Event.Emit("app:about")
	})
	appMenu.AddSeparator()
	appMenu.AddRole(application.ServicesMenu)
	appMenu.AddSeparator()
	appMenu.AddRole(application.Hide)
	appMenu.AddRole(application.HideOthers)
	appMenu.AddRole(application.UnHide)
	appMenu.AddSeparator()
	appMenu.AddRole(application.Quit)
	menu.AddRole(application.EditMenu)
	menu.AddRole(application.WindowMenu)
	menu.AddRole(application.HelpMenu)
	return menu, about
}

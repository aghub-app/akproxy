package main

import (
	"bytes"
	_ "embed"
	"image/color"
	"image/png"
	"math"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

//go:embed build/trayicon.png
var trayIcon []byte

const (
	trayWindowWidth   = 328
	trayMinHeight     = 160
	trayMaxHeight     = 520
	trayDefaultHeight = 320
	trayWindowOffset  = 3
	trayStoppedAlpha  = 0.42
)

var appQuitting atomic.Bool

type trayController struct {
	tray        *application.SystemTray
	window      *application.WebviewWindow
	runningIcon []byte
	stoppedIcon []byte

	mu          sync.Mutex
	lastRunning *bool
	lastHeight  int
}

func setupSystemTray(app *application.App, dark bool) *trayController {
	runningIcon := trayIcon
	stoppedIcon := trayIconWithAlpha(trayIcon, trayStoppedAlpha)

	trayWindow := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "tray",
		Title:            "akproxy",
		Width:            trayWindowWidth,
		Height:           trayDefaultHeight,
		DisableResize:    true,
		Frameless:        true,
		Hidden:           true,
		AlwaysOnTop:      true,
		HideOnFocusLost:  true,
		HideOnEscape:     true,
		BackgroundType:   application.BackgroundTypeTransparent,
		BackgroundColour: application.NewRGBA(0, 0, 0, 0),
		URL:              "/#/tray",
		Mac: application.MacWindow{
			Backdrop:     application.MacBackdropTransparent,
			CornerType:   application.MacWindowCornerTypeRounded,
			CornerRadius: 16,
			CollectionBehavior: application.MacWindowCollectionBehaviorCanJoinAllSpaces |
				application.MacWindowCollectionBehaviorFullScreenAuxiliary,
		},
	})

	trayWindow.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if !appQuitting.Load() {
			trayWindow.Hide()
			e.Cancel()
		}
	})

	systray := app.SystemTray.New()
	systray.SetTemplateIcon(stoppedIcon)
	systray.SetTooltip("akproxy")
	systray.AttachWindow(trayWindow).WindowOffset(trayWindowOffset)

	ctrl := &trayController{
		tray:        systray,
		window:      trayWindow,
		runningIcon: runningIcon,
		stoppedIcon: stoppedIcon,
		lastHeight:  trayDefaultHeight,
	}

	systray.OnClick(func() {
		if trayWindow.IsVisible() {
			trayWindow.Hide()
			return
		}
		_ = systray.PositionWindow(trayWindow, trayWindowOffset)
		trayWindow.Show().Focus()
		app.Event.Emit("tray:shown")
	})

	return ctrl
}

func (c *trayController) SetRunning(running bool) {
	if c == nil || c.tray == nil {
		return
	}
	c.mu.Lock()
	if c.lastRunning != nil && *c.lastRunning == running {
		c.mu.Unlock()
		return
	}
	state := running
	c.lastRunning = &state
	c.mu.Unlock()

	if running {
		c.tray.SetTemplateIcon(c.runningIcon)
	} else {
		c.tray.SetTemplateIcon(c.stoppedIcon)
	}
}

func (c *trayController) SetDark(_ bool) {
	// Keep the native tray window backdrop transparent so the rounded 16pt
	// WebView surface defines the window silhouette without opaque square corners.
}

func (c *trayController) Resize(height int) {
	if c == nil || c.window == nil {
		return
	}
	clamped := clampTrayHeight(height)
	c.mu.Lock()
	if c.lastHeight == clamped {
		c.mu.Unlock()
		return
	}
	c.lastHeight = clamped
	c.mu.Unlock()

	c.window.SetSize(trayWindowWidth, clamped)
	if c.tray != nil && c.window.IsVisible() {
		_ = c.tray.PositionWindow(c.window, trayWindowOffset)
	}
}

func (c *trayController) Hide() {
	if c == nil || c.window == nil {
		return
	}
	c.window.Hide()
}

func clampTrayHeight(height int) int {
	if height < trayMinHeight {
		return trayMinHeight
	}
	if height > trayMaxHeight {
		return trayMaxHeight
	}
	return height
}

// trayIconWithAlpha scales every pixel's alpha channel by factor so the macOS
// template icon dims cleanly when the proxy is stopped.
func trayIconWithAlpha(pngBytes []byte, factor float64) []byte {
	src, err := png.Decode(bytes.NewReader(pngBytes))
	if err != nil {
		return pngBytes
	}
	img := toNRGBA(src)
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.NRGBAAt(x, y)
			if c.A == 0 {
				continue
			}
			a := uint8(math.Round(float64(c.A) * factor))
			img.SetNRGBA(x, y, color.NRGBA{R: c.R, G: c.G, B: c.B, A: a})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return pngBytes
	}
	return buf.Bytes()
}

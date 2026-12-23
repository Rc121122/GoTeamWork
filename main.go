// GoTeamWork shares clipboards, files and chat between computers on the same
// network.
//
// This file only starts the window. All behaviour lives in internal/app (the
// API the frontend calls) and the packages it uses; the frontend in
// frontend/ only renders.
package main

import (
	"context"
	"embed"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/mac"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
	"github.com/wailsapp/wails/v2/pkg/runtime"

	"github.com/Rc121122/GoTeamWork/internal/app"
)

//go:embed all:frontend/dist
var assets embed.FS

// version is set at build time: -ldflags "-X main.version=v2.0.0".
var version = "dev"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	const minW, minH = 820, 560
	a := app.New(app.Options{Version: version, Log: logger, MinWidth: minW, MinHeight: minH})
	rt := &wailsRuntime{}

	err := wails.Run(&options.App{
		Title:     "GoTeamWork",
		Width:     1080,
		Height:    760,
		MinWidth:  minW,
		MinHeight: minH,
		// Closing the window keeps the app running, so the clipboard gopher
		// keeps working; Quit (⌘Q, or Quit in the sidebar) ends it. Opening
		// the app again brings the window back.
		HideWindowOnClose: true,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "io.github.rc121122.goteamwork",
			OnSecondInstanceLaunch: func(options.SecondInstanceData) { rt.ShowWindow() },
		},
		AssetServer:      &assetserver.Options{Assets: assets},
		BackgroundColour: &options.RGBA{R: 0, G: 0, B: 0, A: 0},
		// The app draws its own title bar. On macOS the window keeps its
		// native frame so the system still draws the close, minimise and
		// zoom buttons over that bar (see Mac.TitleBar); a frameless
		// macOS window has no buttons at all.
		Frameless: goruntime.GOOS != "darwin",
		DragAndDrop: &options.DragAndDrop{
			// Wails gives Go the real paths of dropped files, so the
			// frontend never has to read file contents.
			EnableFileDrop:     true,
			DisableWebViewDrop: true,
		},
		Mac: &mac.Options{
			WebviewIsTransparent: true,
			// Hidden title, full-size content, inset buttons: the
			// buttons sit over the frontend's own title bar, which is
			// as tall as a macOS unified toolbar (52px).
			TitleBar: mac.TitleBarHiddenInset(),
		},
		Windows: &windows.Options{
			// Transparent but not translucent, so the gopher overlay floats
			// on its own instead of on a frosted rectangle.
			WebviewIsTransparent:              true,
			DisableFramelessWindowDecorations: true,
		},
		OnStartup: func(ctx context.Context) {
			rt.ctx = ctx
			app.Start(a, ctx, rt)
			runtime.OnFileDrop(ctx, func(_, _ int, paths []string) { app.HandleDrop(a, paths) })
		},
		OnShutdown: func(context.Context) { app.Stop(a) },
		Bind:       []any{a},
	})
	if err != nil {
		logger.Error("GoTeamWork could not start", "err", err)
		os.Exit(1)
	}
}

// wailsRuntime adapts the Wails runtime to app.Runtime.
type wailsRuntime struct {
	ctx context.Context

	// The window's size and place before PlaceWindow shrank it.
	placed     bool
	w, h, x, y int
}

func (w *wailsRuntime) Emit(event string, data any) { runtime.EventsEmit(w.ctx, event, data) }

func (w *wailsRuntime) OpenPath(path string) {
	// Opening a folder URL shows it in Finder or Explorer; for a file we open
	// its folder rather than launching the file.
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		path = filepath.Dir(path)
	}
	runtime.BrowserOpenURL(w.ctx, "file://"+filepath.ToSlash(path))
}

func (w *wailsRuntime) PickFiles(title string) ([]string, error) {
	return runtime.OpenMultipleFilesDialog(w.ctx, runtime.OpenDialogOptions{Title: title})
}

func (w *wailsRuntime) SetMinSize(width, height int) { runtime.WindowSetMinSize(w.ctx, width, height) }

func (w *wailsRuntime) ShowWindow() {
	runtime.WindowUnminimise(w.ctx)
	runtime.WindowShow(w.ctx)
}

// PlaceWindow is the overlay for Linux, using portable window calls.
func (w *wailsRuntime) PlaceWindow(on bool, width, height, x, y int, hasXY bool) {
	if !on {
		if !w.placed {
			return
		}
		w.placed = false
		runtime.WindowSetAlwaysOnTop(w.ctx, false)
		runtime.WindowSetSize(w.ctx, w.w, w.h)
		runtime.WindowSetPosition(w.ctx, w.x, w.y)
		return
	}
	if !w.placed {
		w.w, w.h = runtime.WindowGetSize(w.ctx)
		w.x, w.y = runtime.WindowGetPosition(w.ctx)
		w.placed = true
	}
	runtime.WindowSetSize(w.ctx, width, height)
	if hasXY {
		runtime.WindowSetPosition(w.ctx, max(0, x), max(0, y))
	} else {
		runtime.WindowCenter(w.ctx)
	}
	runtime.WindowShow(w.ctx)
	runtime.WindowSetAlwaysOnTop(w.ctx, true)
}

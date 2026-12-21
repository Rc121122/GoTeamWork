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
	a := app.New(app.Options{Version: version, Log: logger})

	err := wails.Run(&options.App{
		Title:            "GoTeamWork",
		Width:            1080,
		Height:           760,
		MinWidth:         820,
		MinHeight:        560,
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
			WebviewIsTransparent:              true,
			WindowIsTranslucent:               true,
			DisableFramelessWindowDecorations: true,
		},
		OnStartup: func(ctx context.Context) {
			app.Start(a, ctx, wailsRuntime{ctx})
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
type wailsRuntime struct{ ctx context.Context }

func (w wailsRuntime) Emit(event string, data any) { runtime.EventsEmit(w.ctx, event, data) }

func (w wailsRuntime) OpenPath(path string) {
	// Opening a folder URL shows it in Finder or Explorer; for a file we open
	// its folder rather than launching the file.
	if info, err := os.Stat(path); err == nil && !info.IsDir() {
		path = filepath.Dir(path)
	}
	runtime.BrowserOpenURL(w.ctx, "file://"+filepath.ToSlash(path))
}

func (w wailsRuntime) PickFiles(title string) ([]string, error) {
	return runtime.OpenMultipleFilesDialog(w.ctx, runtime.OpenDialogOptions{Title: title})
}

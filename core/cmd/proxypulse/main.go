package main

import (
	"log"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	mlog "github.com/metacubex/mihomo/log"
	"github.com/proxypulse/healthcore/internal/netenv"
	"github.com/proxypulse/healthcore/internal/uiapp"
)

func main() {
	mygo.App.SetName("ProxyPulse")

	// Ensure launching ProxyPulse again while resident in the menu bar focuses
	// the existing instance instead of spawning a duplicate process.
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}

	// Keep mihomo internal logs quiet while running GUI app
	mlog.SetLevel(mlog.SILENT)

	// Auto-detect physical NIC & bypass active host TUN/Fake-IP (e.g. Surge/Clash utun5)
	envInfo := netenv.Init()
	app := uiapp.NewApp(envInfo)

	mygo.App.Dock.SetMenu(app.BuildDockMenu())

	mygo.App.OnSecondInstance(func(_ []string, _ string) {
		app.ShowMainWindow()
	})
	mygo.App.OnActivate(func(hasVisibleWindows bool) {
		if !hasVisibleWindows {
			app.ShowMainWindow()
		}
	})
	mygo.App.OnWindowAllClosed(func() {
		if runtime.GOOS != "darwin" || !app.ShouldHideOnClose() {
			mygo.App.Quit()
		}
	})
	mygo.App.OnBeforeQuit(func(*mygo.QuitEvent) {
		app.SetQuitting(true)
	})
	mygo.App.OnQuitCanceled(func() {
		app.SetQuitting(false)
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) {
		app.DestroyTray()
	})

	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{
			Title:         "ProxyPulse",
			Width:         1360,
			Height:        860,
			MinWidth:      1020,
			MinHeight:     660,
			StateKey:      "proxypulse-main",
			TitleBarStyle: mygo.TitleBarHiddenInset,
			Content:       ui.View(app.View),
		})
		app.SetWindow(win)
		app.InitTray()
	})

	defer app.Shutdown()

	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}

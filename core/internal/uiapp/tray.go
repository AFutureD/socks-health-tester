package uiapp

import (
	"bytes"
	"fmt"
	"image/color"
	"image/png"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/types"
)

// Crisp Dual-Arc Flow ("双弧通流") template SVGs for the macOS menu bar.
// Rendered to 72x72 PNG (4x 18pt) with IconIsTemplate=true so macOS tints them
// automatically for light/dark menu bars and wallpapers.
var (
	svgTrayIdle   = mustLoadIcon("tray/idle.svg")
	svgTrayActive = mustLoadIcon("tray/active.svg")
)

const trayIconSizePx = 72

func buildTrayIconPNG(svg *ui.SVG) []byte {
	if svg == nil {
		return nil
	}
	img := svg.Image(trayIconSizePx, trayIconSizePx, color.Black)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil
	}
	return buf.Bytes()
}

type trayController struct {
	tray       *mygo.Tray
	menu       *mygo.Menu
	idleIcon   []byte
	activeIcon []byte

	// Cached native state to avoid redundant AppKit updates.
	lastStatus    string
	lastTooltip   string
	lastActive    bool
	lastMonStatus string
	lastHasNodes  bool
	lastKeepBg    bool
	syncedOnce    bool
}

// ShouldHideOnClose reports whether closing the main window should hide it to
// the menu bar instead of terminating the application.
func (a *App) ShouldHideOnClose() bool {
	return a.keepInBackground && !a.quitting
}

// SetQuitting marks whether an explicit application quit is in progress so
// window close interception allows the window to close cleanly.
func (a *App) SetQuitting(v bool) {
	a.quitting = v
}

// SetKeepInBackground updates the background residency preference and persists it.
func (a *App) SetKeepInBackground(enabled bool) {
	if a.keepInBackground == enabled {
		return
	}
	a.keepInBackground = enabled
	a.saveSettings()
	a.syncTray()
}

// ShowMainWindow brings the main window back to the foreground and restores the Dock icon.
func (a *App) ShowMainWindow() {
	mygo.App.Dock.Show()
	if a.win == nil {
		return
	}
	if a.win.IsMinimized() {
		a.win.Restore()
	}
	a.win.Show()
	mygo.App.Focus()
	a.win.Update(func() {})
}

// HideToTray hides the main window and removes the Dock icon so ProxyPulse stays
// quietly resident in the macOS menu bar.
func (a *App) HideToTray() {
	if a.win != nil {
		a.win.Hide()
	}
	mygo.App.Dock.Hide()
	a.syncTray()
}

// InitTray creates the persistent macOS menu bar icon and dropdown menu.
// Must be called after mygo.App is ready (inside App.WhenReady).
func (a *App) InitTray() {
	if a.tray != nil {
		return
	}

	idlePNG := buildTrayIconPNG(svgTrayIdle)
	activePNG := buildTrayIconPNG(svgTrayActive)

	menu := mygo.NewMenu([]*mygo.MenuItem{
		{ID: "status", Label: a.trayStatusSummary(), Disabled: true},
		mygo.Separator(),
		{ID: "show", Label: "打开主窗口", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.ShowMainWindow()
		}},
		{ID: "nav-workbench", Label: "前往「选线」", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.activePage = "workbench"
			a.showCompare = false
			a.showSourcesModal = false
			a.showHistoryModal = false
			a.showSettingsModal = false
			a.showMonChecksModal = false
			a.ShowMainWindow()
		}},
		{ID: "nav-monitor", Label: "前往「守线」", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.activePage = "monitor"
			a.showSourcesModal = false
			a.showHistoryModal = false
			a.showSettingsModal = false
			a.showMonChecksModal = false
			a.ShowMainWindow()
		}},
		mygo.Separator(),
		{ID: "mon-start", Label: "开始后台守线", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.StartMonitor()
			if a.win != nil {
				a.win.Update(func() {})
			}
			a.syncTray()
		}},
		{ID: "mon-pause", Label: "暂停守线", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.PauseMonitor()
			if a.win != nil {
				a.win.Update(func() {})
			}
			a.syncTray()
		}},
		{ID: "mon-resume", Label: "恢复守线", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.ResumeMonitor()
			if a.win != nil {
				a.win.Update(func() {})
			}
			a.syncTray()
		}},
		{ID: "mon-stop", Label: "停止守线", Hidden: true, Click: func(*mygo.MenuItem, *mygo.Window) {
			a.StopMonitor()
			if a.win != nil {
				a.win.Update(func() {})
			}
			a.syncTray()
		}},
		mygo.Separator(),
		{
			ID:      "keep-bg",
			Label:   "关闭窗口时常驻菜单栏",
			Type:    mygo.MenuItemCheckbox,
			Checked: a.keepInBackground,
			Click: func(item *mygo.MenuItem, _ *mygo.Window) {
				a.keepInBackground = item.Checked
				a.saveSettings()
				if a.win != nil {
					a.win.Update(func() {})
				}
				a.syncTray()
			},
		},
		{ID: "settings", Label: "偏好设置…", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.showSettingsModal = true
			a.ShowMainWindow()
		}},
		mygo.Separator(),
		{ID: "quit", Label: "退出 ProxyPulse", Accelerator: "CmdOrCtrl+Q", Click: func(*mygo.MenuItem, *mygo.Window) {
			mygo.App.Quit()
		}},
	})

	tr, err := mygo.NewTray(mygo.TrayOptions{
		ID:             "proxypulse-menubar",
		Icon:           idlePNG,
		IconIsTemplate: true,
		ToolTip:        a.trayTooltipText(),
		Menu:           menu,
	})
	if err != nil {
		log.Println("proxypulse: init menu bar tray failed:", err)
		return
	}

	a.tray = &trayController{
		tray:       tr,
		menu:       menu,
		idleIcon:   idlePNG,
		activeIcon: activePNG,
	}
	a.syncTray()
}

// DestroyTray removes the menu bar icon during app termination.
func (a *App) DestroyTray() {
	if a.tray != nil && a.tray.tray != nil {
		a.tray.tray.Destroy()
		a.tray = nil
	}
}

// BuildDockMenu returns the right-click Dock menu for macOS.
func (a *App) BuildDockMenu() *mygo.Menu {
	return mygo.NewMenu([]*mygo.MenuItem{
		{Label: "打开主窗口", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.ShowMainWindow()
		}},
		{Label: "前往「守线」", Click: func(*mygo.MenuItem, *mygo.Window) {
			a.activePage = "monitor"
			a.ShowMainWindow()
		}},
	})
}

func (a *App) trayIsActive() bool {
	return a.isAuditing || a.monStatus == "running"
}

func (a *App) trayStatusSummary() string {
	switch {
	case a.isAuditing:
		if a.auditTotal > 0 {
			return fmt.Sprintf("试线中 · %d/%d 条", a.auditCompleted, a.auditTotal)
		}
		return "试线中…"
	case a.monStatus == "running":
		nodes := len(a.monNodeStats)
		var samples []types.MonitorSample
		flakyOrDown := 0
		for _, st := range a.monNodeStats {
			if st.State == "flaky" || st.State == "down" {
				flakyOrDown++
			}
			samples = append(samples, st.RecentSamples...)
		}
		m := ComputeIntervalMetrics(samples, MonitorWindow(a.monWindowIdx))
		if flakyOrDown > 0 {
			return fmt.Sprintf("守线中 · %d 条线 · %d 条波动", nodes, flakyOrDown)
		}
		if m.Successes > 0 {
			return fmt.Sprintf("守线中 · %d 条线 · 均 %dms", nodes, m.AvgMs)
		}
		return fmt.Sprintf("守线中 · %d 条线", nodes)
	case a.monStatus == "paused":
		return fmt.Sprintf("守线已暂停 · %d 条线", len(a.monNodeStats))
	default:
		n := len(a.AllPoolNodes())
		if n == 0 {
			return "待命中 · 暂未导入线路"
		}
		return fmt.Sprintf("待命中 · 共 %d 条线路", n)
	}
}

func (a *App) trayTooltipText() string {
	return "ProxyPulse · " + a.trayStatusSummary()
}

func (a *App) syncTray() {
	tc := a.tray
	if tc == nil || tc.tray == nil || tc.menu == nil {
		return
	}

	status := a.trayStatusSummary()
	tooltip := "ProxyPulse · " + status
	active := a.trayIsActive()
	hasNodes := len(a.AllPoolNodes()) > 0
	monStatus := a.monStatus
	keepBg := a.keepInBackground

	if !tc.syncedOnce || status != tc.lastStatus {
		if item := tc.menu.ItemByID("status"); item != nil {
			item.SetLabel(status)
		}
		tc.lastStatus = status
	}
	if !tc.syncedOnce || tooltip != tc.lastTooltip {
		tc.tray.SetToolTip(tooltip)
		tc.lastTooltip = tooltip
	}
	if !tc.syncedOnce || active != tc.lastActive {
		icon := tc.idleIcon
		if active && len(tc.activeIcon) > 0 {
			icon = tc.activeIcon
		}
		if len(icon) > 0 {
			_ = tc.tray.SetIcon(icon, true)
		}
		tc.lastActive = active
	}
	if !tc.syncedOnce || monStatus != tc.lastMonStatus || hasNodes != tc.lastHasNodes {
		if item := tc.menu.ItemByID("mon-start"); item != nil {
			item.SetVisible(monStatus == "idle")
			item.SetEnabled(hasNodes)
		}
		if item := tc.menu.ItemByID("mon-pause"); item != nil {
			item.SetVisible(monStatus == "running")
		}
		if item := tc.menu.ItemByID("mon-resume"); item != nil {
			item.SetVisible(monStatus == "paused")
		}
		if item := tc.menu.ItemByID("mon-stop"); item != nil {
			item.SetVisible(monStatus == "running" || monStatus == "paused")
		}
		tc.lastMonStatus = monStatus
		tc.lastHasNodes = hasNodes
	}
	if !tc.syncedOnce || keepBg != tc.lastKeepBg {
		if item := tc.menu.ItemByID("keep-bg"); item != nil {
			item.SetChecked(keepBg)
		}
		tc.lastKeepBg = keepBg
	}
	tc.syncedOnce = true
}

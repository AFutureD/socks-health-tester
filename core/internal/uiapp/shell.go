package uiapp

import (
	"fmt"

	"github.com/egoist/mygo/ui"
)

// View is the root MyGo Native UI view rendered directly on macOS Metal GPU.
// Architecture: Zero persistent 212px sidebar. One calm macOS titlebar with dual core
// modes (选线 | 守线) and progressive-disclosure low-frequency buttons on the right.
func (a *App) View(c *ui.Context) {
	// Apply user theme preference (0=system, 1=light, 2=dark)
	if a.themeIdx == 1 {
		c.SetTheme(ui.LightTheme())
	} else if a.themeIdx == 2 {
		c.SetTheme(ui.DarkTheme())
	}

	if a.pendingToast != "" {
		msg := a.pendingToast
		a.pendingToast = ""
		c.Toast(msg)
	}

	t := c.Theme()
	pal := makePalette(t)
	bar := c.TitleBar()

	ui.Column(c).Fill().Background(pal.bg).Children(func() {
		// Unified Minimal macOS Top Bar integrated cleanly with window traffic lights
		a.renderTopBar(c, pal, bar)

		// Main Stage Canvas (full window width, breathing space)
		ui.Column(c).Grow(1).Fill().Children(func() {
			switch a.activePage {
			case "monitor":
				a.viewMonitor(c, pal)
			case "profiles":
				a.viewProfiles(c, pal)
			case "history":
				a.viewHistory(c, pal)
			case "settings":
				a.viewSettings(c, pal)
			default:
				a.viewWorkbench(c, pal)
			}
		})
	})

	// Progressive-disclosure drawers & modals (Sources, History, Settings, Sub, Paste, Scope)
	a.viewModals(c, pal)
}

func (a *App) renderTopBar(c *ui.Context, pal palette, bar ui.TitleBar) {
	leftInset := bar.Left + 16
	if leftInset < 88 {
		leftInset = 88
	}
	barH := bar.Height
	if barH < 52 {
		barH = 52
	}

	isFlowActive := a.isAuditing || a.monStatus == "running"

	ui.Row(c).Height(barH).Background(pal.surface).BorderWidth(0, 0, 1, 0).BorderColor(pal.hairline).Padding(0, 16, 0, leftInset).AlignItems(ui.Center).DragWindow().Children(func() {
		// Left: Dual-Arc Flow Mark + quiet app wordmark
		ui.Row(c).AlignItems(ui.Center).Gap(9).Children(func() {
			flowBrandMark(c, pal, isFlowActive)
			ui.Text(c, "ProxyPulse").FontSize(13.5).FontWeight(700).TextColor(pal.text)
		})

		ui.Spacer(c)

		// Center: Dual-Core Minimal Tabs (选线 | 守线) with Kubai icons and active underline
		ui.Row(c).AlignItems(ui.Center).Gap(14).Children(func() {
			selActive := a.activePage != "monitor"
			monActive := a.activePage == "monitor"

			selBadge := ""
			if a.isAuditing && a.auditTotal > 0 {
				selBadge = fmt.Sprintf("%d/%d", a.auditCompleted, a.auditTotal)
			}
			a.topModeTab(c, pal, "workbench", svgCompass, "选线", selActive, a.isAuditing, selBadge, pal.accent)

			monBadge := ""
			if a.monStatus == "running" {
				monBadge = "守候中"
			} else if a.monStatus == "paused" {
				monBadge = "已暂停"
			}
			a.topModeTab(c, pal, "monitor", svgActivity, "守线", monActive, a.monStatus == "running", monBadge, pal.green)
		})

		ui.Spacer(c)

		// Right: Progressive Low-Frequency Controls (线路源, 记录, 设置)
		ui.Row(c).AlignItems(ui.Center).Gap(4).Children(func() {
			if len(a.profiles) == 0 {
				srcBtn := ui.Row(c.Key("top-sources")).Height(30).Radius(8).Padding(0, 10).AlignItems(ui.Center).Gap(5).Cursor(ui.CursorPointer).Tooltip("导入或管理订阅与本地配置")
				srcBtn.Background(pal.accentSoft).Children(func() {
					ui.Icon(c, svgFolderPlus).Width(14.5).Height(14.5).TextColor(pal.accent)
					ui.Text(c, "导入线路").FontSize(12).FontWeight(600).TextColor(pal.accent)
				})
				if srcBtn.Clicked() {
					a.showSourcesModal = true
				}
			} else if iconBtn(c, pal, "top-sources", svgFolderPlus, "管理线路源与订阅", a.showSourcesModal) {
				a.showSourcesModal = true
			}

			if iconBtn(c, pal, "top-history", svgHistory, "试线记录与导出", a.showHistoryModal) {
				a.showHistoryModal = true
			}
			if iconBtn(c, pal, "top-settings", svgSettings, "偏好与检测参数", a.showSettingsModal) {
				a.showSettingsModal = true
			}
		})
	})
}

func (a *App) topModeTab(c *ui.Context, pal palette, pageID string, icon *ui.SVG, label string, active, live bool, badge string, liveCol ui.Color) {
	el := ui.Column(c.Key("top-tab-"+pageID)).Padding(7, 14, 5, 14).AlignItems(ui.Center).Gap(4.5).Cursor(ui.CursorPointer)
	hov := el.Hovered()
	fg := pal.muted
	icCol := pal.muted
	fw := 500
	if active {
		fg = pal.text
		icCol = pal.accent
		fw = 700
	} else if hov {
		fg = pal.secondary
		icCol = pal.secondary
	}
	el.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			if icon != nil {
				ui.Icon(c, icon).Width(15.5).Height(15.5).TextColor(icCol)
			}
			ui.Text(c, label).FontSize(13.5).FontWeight(fw).TextColor(fg)
			if live {
				ui.Box(c).Width(6).Height(6).Radius(3).Background(liveCol)
			}
			if badge != "" {
				ui.Text(c, badge).FontSize(10.5).FontWeight(600).TextColor(liveCol)
			}
		})
		// Delicate fluid indicator bar under active mode
		barCol := ui.Transparent
		if active {
			barCol = pal.accent
		}
		ui.Box(c).Width(32).Height(2.4).Radius(1.5).Background(barCol)
	})
	if el.Clicked() {
		a.activePage = pageID
		a.showCompare = false
	}
}

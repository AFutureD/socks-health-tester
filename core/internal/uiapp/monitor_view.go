package uiapp

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/types"
)

func formatElapsed(sec int) string {
	h := sec / 3600
	m := (sec % 3600) / 60
	s := sec % 60
	if h > 0 {
		return fmt.Sprintf("%02d:%02d:%02d", h, m, s)
	}
	return fmt.Sprintf("%02d:%02d", m, s)
}

// viewMonitor renders the calm "守线" stage:
//   - Idle: airy breathing horizon to pick routes, cadence, and checks.
//   - Active: full-width Multi-Track Hydrology Timeline with uniform-height cards.
//     Clicking any route slides out a dedicated 480px right-side detail drawer
//     without expanding or shifting the track list.
func (a *App) viewMonitor(c *ui.Context, pal palette) {
	allPool := a.AllPoolNodes()
	if len(allPool) == 0 {
		ui.Column(c).Fill().Center().Padding(40).Gap(14).Children(func() {
			heroBreathWave(c, pal, 64)
			ui.Text(c, "还没有可守候的线路").FontSize(16).Bold().TextColor(pal.text)
			ui.Text(c, "先点击右上角线路源图标导入订阅或本地配置，再来挑几条主力线后台盯梢。").FontSize(13).TextColor(pal.muted)
			if accentIconButton(c, pal, "mon-go-prof", svgFolderPlus, "导入线路", false) {
				a.showSourcesModal = true
			}
		})
		return
	}

	isActive := a.monStatus == "running" || a.monStatus == "paused"
	nodes := a.sortedMonitorNodes()

	// Calm Idle Canvas when no watch session has data yet
	if !isActive && len(nodes) == 0 {
		a.renderMonitorIdle(c, pal, allPool)
		return
	}

	win := MonitorWindow(a.monWindowIdx)

	var allWindowSamples []types.MonitorSample
	var flakyOrDown int
	var focusedNode *types.MonitorNodeStats
	for i := range nodes {
		n := &nodes[i]
		if n.State == "flaky" || n.State == "down" {
			flakyOrDown++
		}
		allWindowSamples = append(allWindowSamples, n.RecentSamples...)
		if a.monFocusNodeID != "" && n.NodeID == a.monFocusNodeID {
			cp := *n
			focusedNode = &cp
		}
	}
	overallM := ComputeIntervalMetrics(allWindowSamples, win)

	// Count incidents inside current window
	var cutoff time.Time
	if d := win.Duration(); d > 0 {
		cutoff = time.Now().Add(-d)
	}
	winIncidentCnt := 0
	for _, inc := range a.monIncidents {
		if !cutoff.IsZero() && inc.Timestamp.Before(cutoff) {
			continue
		}
		winIncidentCnt++
	}

	// Allow Esc to close the slide-out detail drawer when no modal is open.
	if focusedNode != nil &&
		!a.showMonChecksModal && !a.showMonScopeModal &&
		!a.showSourcesModal && !a.showHistoryModal && !a.showSettingsModal &&
		!a.showSubModal && !a.showPasteModal &&
		c.Shortcut(0, ui.KeyEscape) {
		a.monFocusNodeID = ""
		focusedNode = nil
	}

	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		// Left: Full-width Multi-Track Hydrology Stage (adapts cleanly when drawer opens)
		ui.Column(c).Grow(1).Shrink(1).Padding(20, 24, 0, 24).Gap(16).Children(func() {
			// Top Hydrology Summary Strip
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(14).Wrap().BorderWidth(0, 0, 1, 0).BorderColor(pal.hairline).Padding(0, 0, 14, 0).Children(func() {
				ui.Column(c).Grow(1).Gap(4).Children(func() {
					dotCol := pal.green
					moodIcon := svgShieldCheck
					mood := "风平浪静"
					if a.monStatus == "paused" {
						dotCol = pal.amber
						moodIcon = svgPause
						mood = "守线已暂停"
					} else if a.monStatus == "idle" {
						dotCol = pal.muted
						moodIcon = svgHistory
						mood = "上次守线记录"
					} else if flakyOrDown > 0 || winIncidentCnt > 0 {
						dotCol = pal.amber
						moodIcon = svgAlert
						mood = fmt.Sprintf("留意到 %d 次波动", winIncidentCnt)
						if winIncidentCnt == 0 {
							mood = fmt.Sprintf("%d 条线略有起伏", flakyOrDown)
						}
					}

					ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
						ui.Icon(c, moodIcon).Width(16.5).Height(16.5).TextColor(dotCol)
						ui.Text(c, mood).FontSize(17).Bold().TextColor(pal.text)
						ui.Textf(c, "· %d 条线 · %s", len(nodes), formatElapsed(a.monElapsedSec)).FontSize(13).TextColor(pal.muted)
					})

					sub := fmt.Sprintf("第 %d 轮 · %s轻触一次", a.monCycle, a.monIntervalLabel)
					if overallM.Total > 0 {
						sub = fmt.Sprintf("综合在线 %.1f%% · 均值 %dms · P95 %dms · %s",
							overallM.Uptime*100, overallM.AvgMs, overallM.P95Ms, a.monIntervalLabel)
					}
					ui.Text(c, sub).FontSize(12).TextColor(pal.muted)
				})

				// Right: Window chips + sleek Kubai icon controls (unified 32px height!)
				ui.Row(c).AlignItems(ui.Center).Gap(6).Wrap().Children(func() {
					ui.Row(c).Height(32).Background(pal.surface).Border(1, pal.hairline).Radius(9).Padding(0, 2).AlignItems(ui.Center).Gap(2).Children(func() {
						for idx, lbl := range []string{"5分", "15分", "1小时", "全程"} {
							if ghostChip(c, pal, fmt.Sprintf("mw-%d", idx), lbl, a.monWindowIdx == idx) {
								a.monWindowIdx = idx
							}
						}
					})

					deepN := a.monChecks.EnabledDeepCount()
					checksTip := "配置守线检查项"
					if deepN > 0 {
						checksTip = fmt.Sprintf("守线检查项（已启用 %d 项深度检查）", deepN)
					}
					chkEl := ui.Row(c.Key("mon-checks-hdr")).Height(32).MinWidth(32).Radius(9).Padding(0, 9).AlignItems(ui.Center).Justify(ui.Center).Gap(5).Cursor(ui.CursorPointer).Tooltip(checksTip)
					chkBg := pal.surface
					chkBc := pal.hairline
					chkFg := pal.secondary
					if deepN > 0 || a.showMonChecksModal {
						chkBg = pal.accentSoft
						chkBc = withAlpha(pal.accent, 90)
						chkFg = pal.accent
					} else if chkEl.Hovered() {
						chkBg = pal.surfaceAlt
						chkFg = pal.text
					}
					chkEl.Background(chkBg).Border(1, chkBc).Children(func() {
						ui.Icon(c, svgSliders).Width(15).Height(15).TextColor(chkFg)
						if deepN > 0 {
							ui.Textf(c, "+%d", deepN).FontSize(11.5).FontWeight(700).TextColor(chkFg)
						}
					})
					if chkEl.Clicked() {
						a.showMonChecksModal = true
					}

					switch a.monStatus {
					case "running":
						if outlinedIconBtn(c, pal, "mon-pause", svgPause, "暂停守线", false, false) {
							a.PauseMonitor()
						}
						if tintedIconBtn(c, pal, "mon-stop", svgStop, "结束守线", pal.red, pal.redSoft, 32, 14) {
							a.StopMonitor()
						}
					case "paused":
						if tintedIconBtn(c, pal, "mon-resume", svgPlay, "继续守线", pal.accent, pal.accentSoft, 32, 14.5) {
							a.ResumeMonitor()
						}
						if tintedIconBtn(c, pal, "mon-stop2", svgStop, "结束守线", pal.red, pal.redSoft, 32, 14) {
							a.StopMonitor()
						}
					default:
						if outlinedIconBtn(c, pal, "mon-reselect", svgListChecks, "重选守线线路", false, false) {
							a.showMonScopeModal = true
						}
						if accentIconButton(c, pal, "mon-restart", svgPlay, "重新守线", false) {
							a.StartMonitor()
						}
					}
				})
			})

			// Uniform-height Multi-Track Hydrology List (never expands inline!)
			ui.Scroll(c.Key("mon-list-scroll")).TrackScroll(&a.monListScroll).Grow(1).Padding(0, 2, 28, 2).Gap(10).Children(func() {
				for _, st := range nodes {
					nodeSt := st
					a.renderHydrologyTrack(c, pal, nodeSt, win)
				}
			})
		})

		// Right: Click-to-Slide-Out Dedicated Route Detail Drawer (fixed 480px width, independent scroll)
		if focusedNode != nil {
			a.renderMonitorDetailDrawer(c, pal, *focusedNode, win, cutoff)
		}
	})
}

func (a *App) renderMonitorIdle(c *ui.Context, pal palette, allPool []PoolNode) {
	favCnt := a.favoriteCount(allPool)
	validSelected := a.validMonitorSelectedCount(allPool)

	ui.Column(c).Fill().Center().Padding(40).Children(func() {
		ui.Column(c).MaxWidth(540).AlignItems(ui.Center).Gap(20).Children(func() {
			heroBreathWave(c, pal, 76)

			ui.Column(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "放后台，替你盯着晚高峰稳不稳").FontSize(20).Bold().TextColor(pal.text).TextAlign(ui.Center)
				ui.Text(c, "不用把所有节点全挂上。挑几条你真正在用的主力线，每隔几十秒轻触一次；风平浪静时不打扰，有卡顿或掉线再记下来。").FontSize(13).TextColor(pal.muted).TextAlign(ui.Center)
			})

			// Clean Scope + Cadence + Checks Controls (unified 32px height row)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Justify(ui.Center).Children(func() {
				if favCnt > 0 {
					favOnlySelected := validSelected == favCnt && validSelected > 0
					stIcon := svgStarOutline
					stCol := pal.muted
					favBg := pal.surface
					favBc := pal.hairline
					favFg := pal.secondary
					if favOnlySelected {
						stIcon = svgStarSolid
						stCol = pal.amber
						favBg = pal.accentSoft
						favBc = withAlpha(pal.accent, 90)
						favFg = pal.accent
					}
					favEl := ui.Row(c.Key("mon-idle-fav")).Height(32).Radius(9).Padding(0, 11).AlignItems(ui.Center).Gap(5.5).Cursor(ui.CursorPointer)
					if !favOnlySelected && favEl.Hovered() {
						favBg = pal.surfaceAlt
						favFg = pal.text
					}
					favEl.Background(favBg).Border(1, favBc).Children(func() {
						ui.Icon(c, stIcon).Width(14).Height(14).TextColor(stCol)
						ui.Textf(c, "只守常用 (%d)", favCnt).FontSize(12).FontWeight(600).TextColor(favFg)
					})
					if favEl.Clicked() {
						if favOnlySelected {
							a.monSelectedKeys = make(map[string]bool)
						} else {
							a.monSelectedKeys = make(map[string]bool, favCnt)
							for _, pn := range allPool {
								if a.favorites[pn.Key] {
									a.monSelectedKeys[pn.Key] = true
								}
							}
						}
						a.saveSettings()
					}
				}

				scopeLbl := fmt.Sprintf("全部 (%d 条)", len(allPool))
				if validSelected > 0 {
					scopeLbl = fmt.Sprintf("已选 %d 条", validSelected)
				}
				if softIconButton(c, pal, "mon-scope-btn", svgListChecks, scopeLbl, "挑选要放后台守候的线路范围", false) {
					a.showMonScopeModal = true
				}

				if ui.Select(c.Key("mon-int"), &a.monIntervalLabel, []string{
					"每 15 秒",
					"每 30 秒（推荐）",
					"每 60 秒（超轻）",
					"每 2 分钟",
				}).Width(148).Changed() {
					a.saveSettings()
				}

				if softIconButton(c, pal, "mon-checks-btn", svgSliders, a.monitorChecksSummary(), "配置守线检查项", false) {
					a.showMonChecksModal = true
				}
			})

			ui.Box(c).Padding(4, 0, 0, 0).Children(func() {
				if accentIconButton(c, pal, "mon-start", svgPlay, "开始守线", false) {
					a.StartMonitor()
				}
			})
		})
	})
}

// originHealthLevel classifies a per-origin probe summary into "good" | "warn" | "bad"
// so occasional transient drops (e.g. 3/4 or 39/40) appear amber rather than solid red.
func originHealthLevel(successes, total int, p95Ms int64) string {
	if total <= 0 {
		return "good"
	}
	rate := float64(successes) / float64(total)
	if successes == 0 || rate < 0.70 {
		return "bad"
	}
	if successes < total || p95Ms >= 800 {
		return "warn"
	}
	return "good"
}

func isLikelyTLSEOFBlackhole(st types.MonitorNodeStats, m IntervalMetrics) bool {
	if m.FailedCount > 0 && m.Successes > 0 && m.TLSEOFCount*2 >= m.FailedCount {
		return true
	}
	if st.DeepCheck != nil && st.DeepCheck.Protocol.MTUPayload.UplinkBlackhole && m.FailedCount > 0 {
		return true
	}
	return false
}

func monitorRouteStateStyle(pal palette, st types.MonitorNodeStats, m IntervalMetrics) (ui.Color, ui.Color, string) {
	if m.Total == 0 {
		return pal.muted, pal.surfaceAlt, "刚发出首次轻触…"
	}
	tlsBlackhole := isLikelyTLSEOFBlackhole(st, m)
	switch {
	case st.State == "down" || m.Uptime < 0.80:
		if tlsBlackhole {
			return pal.red, pal.redSoft, fmt.Sprintf("握手黑洞 · %.0f%%", m.Uptime*100)
		}
		return pal.red, pal.redSoft, fmt.Sprintf("掉线偏多 · %.0f%%", m.Uptime*100)
	case st.State == "flaky" || m.Uptime < 0.96 || m.P95Ms >= 950:
		if tlsBlackhole {
			return pal.amber, pal.amberSoft, fmt.Sprintf("偶发握手黑洞 · %.1f%%", m.Uptime*100)
		}
		return pal.amber, pal.amberSoft, fmt.Sprintf("偶有波动 · %.1f%%", m.Uptime*100)
	default:
		return pal.green, pal.greenSoft, fmt.Sprintf("一直很稳 · %.1f%%", m.Uptime*100)
	}
}

// renderHydrologyTrack renders one compact, fixed-height route track in the left list.
// Clicking selects/toggles the route in the right-side detail drawer without shifting list height.
func (a *App) renderHydrologyTrack(c *ui.Context, pal palette, st types.MonitorNodeStats, win MonitorWindow) {
	m := ComputeIntervalMetrics(st.RecentSamples, win)
	selected := a.monFocusNodeID == st.NodeID
	stateCol, _, stateText := monitorRouteStateStyle(pal, st, m)

	card := ui.Row(c.Key("mtrack-"+st.NodeID)).Radius(14).Cursor(ui.CursorPointer)
	hov := card.Hovered()

	bg := pal.surface
	bc := pal.hairline
	if selected {
		bg = pal.surface
		bc = withAlpha(pal.accent, 155)
	} else if hov {
		bc = withAlpha(pal.accent, 75)
	}

	card.Background(bg).Border(1, bc).AlignItems(ui.Stretch).Children(func() {
		// Subtle inset left accent indicator bar when selected
		if selected {
			ui.Column(c).Padding(12, 0, 12, 6).Children(func() {
				ui.Box(c).Width(3).Grow(1).Background(pal.accent).Radius(2)
			})
		}

		ui.Column(c).Grow(1).Shrink(1).Padding(13, 16).Gap(10).Children(func() {
			// Single-line compact header
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Grow(1).Shrink(1).Children(func() {
					ui.Box(c).Width(8).Height(8).Radius(4).Background(stateCol)
					ui.Text(c, st.NodeName).FontSize(13.5).Bold().TextColor(pal.text).Ellipsis("…")
					if st.ProfileName != "" {
						ui.Text(c, shortSourceName(st.ProfileName)).FontSize(11).TextColor(pal.muted)
					}
					ui.Text(c, "· "+stateText).FontSize(11.5).FontWeight(600).TextColor(stateCol)
					if st.DeepCheck != nil && len(st.DeepCheck.Issues) > 0 {
						pillBadgeWithIcon(c, svgAlert, fmt.Sprintf("专项异常 %d", len(st.DeepCheck.Issues)), pal.amber, pal.amberSoft)
					}
				})

				ui.Row(c).AlignItems(ui.Center).Gap(8).Shrink(0).Children(func() {
					if m.Successes > 0 {
						ui.Textf(c, "均值 %dms · P95 %dms · ±%dms", m.AvgMs, m.P95Ms, m.JitterMs).FontSize(11.5).TextColor(pal.muted)
					}
					if selected {
						ui.Icon(c, svgPanelRight).Width(14.5).Height(14.5).TextColor(pal.accent)
					} else if hov {
						ui.Icon(c, svgChevronRight).Width(14).Height(14).TextColor(pal.muted)
					}
				})
			})

			// Uniform-height smooth GPU hydrology curve
			multiTrackTimeline(c, pal, st.RecentSamples, win, m, 52)
		})
	})

	if card.Clicked() {
		if selected {
			a.monFocusNodeID = ""
		} else {
			a.monFocusNodeID = st.NodeID
			a.monShowRawSamples = false
			a.monFeedScroll = ui.ScrollState{}
		}
	}
}

// renderMonitorDetailDrawer renders the fixed-width right-side inspector drawer for one monitored route.
func (a *App) renderMonitorDetailDrawer(c *ui.Context, pal palette, st types.MonitorNodeStats, win MonitorWindow, cutoff time.Time) {
	m := ComputeIntervalMetrics(st.RecentSamples, win)
	stateCol, stateBg, stateText := monitorRouteStateStyle(pal, st, m)

	ui.Column(c).Width(480).Shrink(0).Background(pal.surface).BorderWidth(0, 0, 0, 1).BorderColor(pal.hairline).Children(func() {
		// 1. Drawer Header
		ui.Row(c).Padding(16, 20, 14, 20).AlignItems(ui.Center).Gap(10).BorderWidth(0, 0, 1, 0).BorderColor(pal.hairline).Children(func() {
			ui.Column(c).Grow(1).Shrink(1).Gap(4).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Box(c).Width(8).Height(8).Radius(4).Background(stateCol)
					ui.Text(c, st.NodeName).FontSize(15).Bold().TextColor(pal.text).Ellipsis("…")
				})
				var metaParts []string
				if st.NodeType != "" {
					metaParts = append(metaParts, strings.ToUpper(st.NodeType))
				}
				if st.ProfileName != "" {
					metaParts = append(metaParts, shortSourceName(st.ProfileName))
				}
				if st.CurrentExitIP != "" {
					metaParts = append(metaParts, "出口 "+st.CurrentExitIP)
				}
				if len(metaParts) > 0 {
					ui.Text(c, strings.Join(metaParts, " · ")).FontSize(11).TextColor(pal.muted).Ellipsis("…")
				}
			})

			pillBadge(c, stateText, stateCol, stateBg)
			if iconBtn(c, pal, "mon-drawer-close", svgClose, "收起详情 (Esc)", false) {
				a.monFocusNodeID = ""
			}
		})

		// 2. Independently Scrollable Inspector Body
		ui.Scroll(c.Key("mon-detail-scroll")).TrackScroll(&a.monFeedScroll).Grow(1).Padding(16, 20, 28, 20).Gap(18).Children(func() {
			// A. Enlarged Hydrology Curve + 4-Cell Key Telemetry Strip
			ui.Column(c).Background(pal.bg).Radius(14).Padding(14, 14, 12, 14).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Textf(c, "延迟曲线（%s）", win.Label()).FontSize(11.5).FontWeight(600).TextColor(pal.muted)
					if st.LastCheckedAt != nil {
						ui.Textf(c, "最近探活 %s", st.LastCheckedAt.Local().Format("15:04:05")).FontSize(10.5).TextColor(pal.muted)
					}
				})

				multiTrackTimeline(c, pal, st.RecentSamples, win, m, 108)

				ui.Box(c).Height(1).Background(pal.hairline)

				ui.Row(c).Gap(8).Children(func() {
					uptimeStr := "-"
					avgStr := "-"
					p95Str := "-"
					jitterStr := "-"
					if m.Total > 0 {
						uptimeStr = fmt.Sprintf("%.1f%%", m.Uptime*100)
					}
					if m.Successes > 0 {
						avgStr = fmt.Sprintf("%dms", m.AvgMs)
						p95Str = fmt.Sprintf("%dms", m.P95Ms)
						jitterStr = fmt.Sprintf("±%dms", m.JitterMs)
					}
					drawerMetricCell(c, pal, "在线率", uptimeStr, fmt.Sprintf("%d/%d 次", m.Successes, m.Total), stateCol)
					drawerMetricCell(c, pal, "均值 Avg", avgStr, fmt.Sprintf("P50 %dms", m.P50Ms), pal.text)
					drawerMetricCell(c, pal, "尾延迟 P95", p95Str, fmt.Sprintf("峰值 %dms", m.MaxMs), pal.text)
					drawerMetricCell(c, pal, "抖动", jitterStr, fmt.Sprintf("TLS %dms", m.AvgTLSMs), pal.text)
				})
			})

			// Diagnostic callout when repeated TLS EOFs / uplink large-packet blackhole are detected
			if m.TLSEOFCount >= 2 || (st.DeepCheck != nil && st.DeepCheck.Protocol.MTUPayload.UplinkBlackhole) {
				ui.Row(c).Background(pal.amberSoft).Border(1, withAlpha(pal.amber, 70)).Radius(11).Padding(10, 12).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, svgAlert).Width(15).Height(15).TextColor(pal.amber)
					ui.Text(c, "TCP 建连正常但多次 TLS 握手 EOF（疑似上行 ≥1.2KB 大包 / 后量子 ClientHello 黑洞；小包或复用连接可能仍可连通，现代浏览器开新站或发长请求易卡 3s 断流）。").FontSize(11).TextColor(pal.amber).Wrap()
				})
			}

			// B. Per-Origin Breakdown
			byOrigin := make(map[string][]types.MonitorSample)
			for _, s := range st.RecentSamples {
				byOrigin[s.Origin] = append(byOrigin[s.Origin], s)
			}
			origKeys := make([]string, 0, len(byOrigin))
			for k := range byOrigin {
				origKeys = append(origKeys, k)
			}
			sort.Strings(origKeys)
			if len(origKeys) > 0 {
				ui.Column(c).Gap(8).Children(func() {
					ui.Text(c, "各目标源表现").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
					ui.Row(c).Gap(6).Wrap().Children(func() {
						for _, k := range origKeys {
							om := ComputeIntervalMetrics(byOrigin[k], win)
							if om.Total == 0 {
								continue
							}
							col, bg := pal.levelColors(originHealthLevel(om.Successes, om.Total, om.P95Ms))
							lbl := fmt.Sprintf("%s %d/%d · %dms", k, om.Successes, om.Total, om.AvgMs)
							pillBadge(c, lbl, col, bg)
						}
					})
				})
			}

			// C. Optional Deep-Check Results (spacious structured list inside drawer!)
			if st.DeepCheck != nil {
				a.renderMonitorDeepCheckDrawerSection(c, pal, st.DeepCheck)
			}

			// D. Fluctuations vs Raw Heartbeats Switcher
			var nodeInc []types.MonitorIncident
			for _, inc := range a.monIncidents {
				if inc.NodeID != st.NodeID {
					continue
				}
				if !cutoff.IsZero() && inc.Timestamp.Before(cutoff) {
					continue
				}
				nodeInc = append(nodeInc, inc)
			}

			var nodeFeed []FeedItem
			for _, it := range a.monFeed {
				if it.NodeID != st.NodeID {
					continue
				}
				if !cutoff.IsZero() && it.Sample.Timestamp.Before(cutoff) {
					continue
				}
				nodeFeed = append(nodeFeed, it)
				if len(nodeFeed) >= 40 {
					break
				}
			}

			ui.Column(c).Gap(10).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					ui.Row(c).Height(32).Background(pal.bg).Border(1, pal.hairline).Radius(9).Padding(0, 2).AlignItems(ui.Center).Gap(2).Children(func() {
						if ghostIconChip(c, pal, "mdet-tab-inc", svgAlert, ui.Color{}, fmt.Sprintf("异常波动 (%d)", len(nodeInc)), !a.monShowRawSamples) {
							a.monShowRawSamples = false
						}
						if ghostIconChip(c, pal, "mdet-tab-raw", svgActivity, ui.Color{}, fmt.Sprintf("全部心跳 (%d)", len(nodeFeed)), a.monShowRawSamples) {
							a.monShowRawSamples = true
						}
					})
					if st.IPDriftCount > 0 {
						ui.Textf(c, "IP 漂移 %d 次", st.IPDriftCount).FontSize(11).TextColor(pal.amber)
					}
				})

				if !a.monShowRawSamples {
					if len(nodeInc) == 0 {
						ui.Row(c).Background(pal.bg).Radius(12).Padding(13, 15).AlignItems(ui.Center).Gap(8).Children(func() {
							ui.Icon(c, svgShieldCheck).Width(16).Height(16).TextColor(pal.green)
							ui.Text(c, "风平浪静 — 当前时间窗口内没有卡顿、掉线或专项异常。").FontSize(12).TextColor(pal.green)
						})
					} else {
						limit := len(nodeInc)
						if limit > 30 {
							limit = 30
						}
						ui.Column(c).Gap(7).Children(func() {
							for _, inc := range nodeInc[:limit] {
								col, bg := pal.amber, pal.amberSoft
								if inc.Severity == "critical" {
									col, bg = pal.red, pal.redSoft
								}
								ui.Column(c).Background(pal.bg).Radius(10).Padding(9, 12).Gap(5).Children(func() {
									ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
										pillBadge(c, incidentKindLabel(inc.Kind), col, bg)
										ui.Text(c, inc.Timestamp.Local().Format("15:04:05")).FontSize(10.5).TextColor(pal.muted)
									})
									ui.Text(c, inc.Detail).FontSize(11.5).TextColor(pal.secondary).Wrap()
								})
							}
						})
					}
				} else {
					if len(nodeFeed) == 0 {
						ui.Box(c).Background(pal.bg).Radius(12).Padding(14, 16).Children(func() {
							ui.Text(c, "当前时间窗口内暂无心跳采样。").FontSize(12).TextColor(pal.muted)
						})
					} else {
						ui.Column(c).Background(pal.bg).Radius(12).Padding(10, 12).Gap(6).Children(func() {
							for _, it := range nodeFeed {
								s := it.Sample
								col := pal.green
								res := fmt.Sprintf("%dms (TLS %dms)", s.TotalMs, s.TLSMs)
								if !s.OK {
									col = pal.red
									res = s.Error
									if s.RetryRecovered {
										res = fmt.Sprintf("首连卡死 → 重试 %dms 秒开", s.RetryMs)
									}
								} else if s.Stalled || s.TotalMs >= 800 {
									col = pal.amber
								}
								ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
									ui.Text(c, s.Timestamp.Local().Format("15:04:05")).Width(56).FontSize(10.5).TextColor(pal.muted)
									ui.Text(c, s.Origin).Width(84).FontSize(11).TextColor(pal.secondary).Ellipsis("…")
									ui.Text(c, res).Grow(1).FontSize(11).FontWeight(500).TextColor(col).Ellipsis("…")
								})
							}
						})
					}
				}
			})
		})
	})
}

func drawerMetricCell(c *ui.Context, pal palette, label, val, sub string, valCol ui.Color) {
	ui.Column(c).Grow(1).Gap(2).Children(func() {
		ui.Text(c, label).FontSize(10.5).TextColor(pal.muted)
		ui.Text(c, val).FontSize(14).Bold().TextColor(valCol)
		ui.Text(c, sub).FontSize(10).TextColor(pal.muted).Ellipsis("…")
	})
}

func (a *App) renderMonitorDeepCheckDrawerSection(c *ui.Context, pal palette, dc *types.MonitorDeepCheckResult) {
	type deepRow struct {
		label  string
		value  string
		status string // "good" | "warn" | "bad"
	}
	var rows []deepRow
	add := func(label, value, status string) {
		rows = append(rows, deepRow{label: label, value: value, status: status})
	}

	if dc.RealtimeMedia.Tested {
		up := dc.RealtimeMedia.Uplink
		if up.Tested {
			switch {
			case !up.SmallOK:
				add("持续上行", "512KB 上传超时或中断", "bad")
			case !up.SustainedOK:
				add("持续上行", fmt.Sprintf("1.5MB 大块卡死（512KB %.1fMbps）", up.SmallMbps), "bad")
			case up.BufferbloatMs >= 150:
				add("持续上行", fmt.Sprintf("%.1f Mbps · 负载膨胀 +%dms", up.SustainedMbps, up.BufferbloatMs), "warn")
			default:
				add("持续上行", fmt.Sprintf("%.1f Mbps · Bufferbloat +%dms", up.SustainedMbps, up.BufferbloatMs), "good")
			}
		}
		udp := dc.RealtimeMedia.UDPPacing
		if udp.Tested {
			switch {
			case !udp.OK || udp.LossRate >= 0.15:
				add("实时 UDP 流", fmt.Sprintf("丢包 %.0f%%（%d/%d）", udp.LossRate*100, udp.PacketsReceived, udp.PacketsSent), "bad")
			case dc.RealtimeMedia.SuspectedUoTBloat:
				add("实时 UDP 流", fmt.Sprintf("疑似 UoT 膨胀 %.1f×（P95 %dms）", udp.LatencyRatio, udp.P95Ms), "warn")
			default:
				add("实时 UDP 流", fmt.Sprintf("P95 %dms · 抖动 ±%dms · 丢包 %.0f%%", udp.P95Ms, udp.JitterMs, udp.LossRate*100), "good")
			}
		}
	}

	if dc.LongConnection.Tested {
		lc := dc.LongConnection
		switch {
		case lc.IdleTested && !lc.IdleSurvived:
			add("长连接保活", fmt.Sprintf("静默 %ds 后原连接断流", lc.IdleDurationSec), "bad")
		case lc.HoldRatio < 0.85 || lc.DropCount > 0:
			add("长连接保活", fmt.Sprintf("保活 %.0f%% · 中断 %d 次", lc.HoldRatio*100, lc.DropCount), "warn")
		default:
			add("长连接保活", fmt.Sprintf("保活 %.0f%% · 静默 %ds 存活", lc.HoldRatio*100, lc.IdleDurationSec), "good")
		}
	}

	if dc.StallBlackhole.Tested {
		sb := dc.StallBlackhole
		if sb.PoolReuseTested && (sb.PoolReuseFailures > 0 || sb.PoolReuseStalls > 0) {
			add("复用与冷域名", fmt.Sprintf("僵尸复用异常 %d/%d", sb.PoolReuseFailures+sb.PoolReuseStalls, sb.PoolReuseAttempts), "bad")
		} else if sb.ColdDomainTested && sb.ColdStalls > 0 {
			add("复用与冷域名", fmt.Sprintf("冷域名首开卡顿 %d/%d", sb.ColdStalls, sb.ColdAttempts), "warn")
		} else {
			add("复用与冷域名", "连接池复用与冷域名首开均正常", "good")
		}
	}

	if dc.Protocol.UDP.Tested {
		if dc.Protocol.UDP.Supported {
			add("UDP / NAT", fmt.Sprintf("支持转发 · NAT %s", dc.Protocol.UDP.NATType), "good")
		} else {
			add("UDP / NAT", "UDP 转发不可用或被阻断", "bad")
		}
	}
	if dc.Protocol.DNS.Tested {
		if dc.Protocol.DNS.OK {
			add("远端 DNS", fmt.Sprintf("解析正常 · 均 %dms", dc.Protocol.DNS.AvgRTTMs), "good")
		} else {
			add("远端 DNS", "解析异常或疑似污染", "bad")
		}
	}
	if dc.Protocol.IPv6.Tested {
		switch {
		case dc.Protocol.IPv6Blackhole || dc.Protocol.DualStackTrap:
			add("IPv6 黑洞", "检测到 IPv6 静默黑洞 / 回退陷阱", "bad")
		case dc.Protocol.IPv6.OK:
			add("IPv6 黑洞", fmt.Sprintf("IPv6 正常可达 · %dms", dc.Protocol.IPv6.RTTMs), "good")
		default:
			add("IPv6 黑洞", "仅 IPv4（快速回退无黑洞）", "warn")
		}
	}
	if dc.Protocol.MTUPayload.Tested {
		mtu := dc.Protocol.MTUPayload
		switch {
		case mtu.OK && mtu.UplinkTested:
			add("双向 MTU", fmt.Sprintf("32KB 下行与 %dB 上行均通过", mtu.UplinkPacketBytes), "good")
		case mtu.OK:
			add("32KB MTU", "中包下行完整通过", "good")
		case mtu.UplinkBlackhole:
			add("双向 MTU", fmt.Sprintf("下行正常 · 上行大包/PQ-TLS 黑洞 (%d/%d)", mtu.UplinkSuccesses, mtu.UplinkAttempts), "bad")
		case mtu.UplinkTested && !mtu.UplinkOK:
			add("双向 MTU", fmt.Sprintf("上行大包异常 (%d/%d)，存在 PMTU 丢包", mtu.UplinkSuccesses, mtu.UplinkAttempts), "bad")
		default:
			add("双向 MTU", "32KB 下行分片失败或中途断流", "bad")
		}
	}
	if dc.ExitQuality.Tested {
		var parts []string
		if dc.ExitQuality.CountryCode != "" {
			parts = append(parts, dc.ExitQuality.CountryCode)
		}
		switch dc.ExitQuality.IPType {
		case "residential":
			parts = append(parts, "原生家宽")
		case "isp", "commercial":
			parts = append(parts, "商用 ISP")
		case "datacenter":
			parts = append(parts, "机房 IP")
		}
		st := "good"
		switch dc.ExitQuality.CaptchaCheck.FrictionLevel {
		case "high":
			parts = append(parts, "高验证码摩擦")
			st = "warn"
		case "medium", "low":
			parts = append(parts, "轻度验证")
		case "none":
			parts = append(parts, "无验证摩擦")
		}
		if len(parts) == 0 {
			parts = append(parts, "已完成检测")
		}
		add("出口纯净度", strings.Join(parts, " · "), st)
	}

	if len(rows) == 0 && len(dc.Services) == 0 {
		return
	}

	ui.Column(c).Gap(8).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Text(c, "深度专项结果").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
			ui.Textf(c, "第 %d 轮 · %s", dc.Cycle, dc.CheckedAt.Local().Format("15:04:05")).FontSize(10.5).TextColor(pal.muted)
		})

		if len(rows) > 0 {
			ui.Column(c).Background(pal.bg).Radius(12).Padding(10, 12).Gap(7).Children(func() {
				for _, r := range rows {
					dotCol, _ := pal.levelColors(r.status)
					ic := svgCircleCheck
					if r.status == "warn" {
						ic = svgAlert
					} else if r.status == "bad" {
						ic = svgCircleX
					}
					valCol := pal.secondary
					if r.status == "bad" || r.status == "warn" {
						valCol = dotCol
					}
					ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
						ui.Icon(c, ic).Width(13.5).Height(13.5).TextColor(dotCol)
						ui.Text(c, r.label).Width(84).FontSize(11.5).FontWeight(600).TextColor(pal.text)
						ui.Text(c, r.value).Grow(1).FontSize(11.5).TextColor(valCol).Ellipsis("…")
					})
				}
			})
		}

		if len(dc.Services) > 0 {
			ui.Column(c).Gap(6).Children(func() {
				okCnt := 0
				for _, svc := range dc.Services {
					if svc.Reachable && !svc.Blocked {
						okCnt++
					}
				}
				ui.Textf(c, "目标服务可达性（%d/%d）", okCnt, len(dc.Services)).FontSize(11).FontWeight(600).TextColor(pal.muted)
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, svc := range dc.Services {
						fg, bg := pal.green, pal.greenSoft
						var ic *ui.SVG
						lbl := svc.Name
						if !svc.Reachable {
							fg, bg = pal.red, pal.redSoft
							ic = svgCircleX
						} else if svc.Blocked {
							fg, bg = pal.amber, pal.amberSoft
							ic = svgAlert
							lbl += " 受限"
						} else if svc.RTTMs > 0 {
							lbl = fmt.Sprintf("%s %dms", svc.Name, svc.RTTMs)
						}
						if ic != nil {
							pillBadgeWithIcon(c, ic, lbl, fg, bg)
						} else {
							pillBadge(c, lbl, fg, bg)
						}
					}
				})
			})
		}
	})
}

func incidentKindLabel(kind string) string {
	switch kind {
	case "blackhole_recovered":
		return "黑洞→秒开"
	case "tls_timeout":
		return "握手超时"
	case "probe_failed":
		return "断连"
	case "high_latency":
		return "延迟尖刺"
	case "ip_drift":
		return "IP 漂移"
	case "uplink_stalled":
		return "上行异常"
	case "udp_pacing_bad":
		return "UDP 异常"
	case "longconn_dropped":
		return "长连断流"
	case "blackhole_reuse":
		return "复用/冷域"
	case "protocol_issue":
		return "协议异常"
	case "exit_risk":
		return "出口风控"
	case "service_blocked":
		return "服务受限"
	default:
		return "波动"
	}
}

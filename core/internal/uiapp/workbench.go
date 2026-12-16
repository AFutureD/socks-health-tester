package uiapp

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/score"
	"github.com/proxypulse/healthcore/internal/types"
)

func (a *App) viewWorkbench(c *ui.Context, pal palette) {
	allPool := a.AllPoolNodes()

	// 1. Calm, airy welcome canvas when no profiles imported yet
	if len(a.profiles) == 0 {
		ui.Column(c).Fill().Center().Padding(40).Children(func() {
			ui.Column(c).MaxWidth(480).AlignItems(ui.Center).Gap(18).Children(func() {
				flowBrandMark(c, pal, true)
				heroBreathWave(c, pal, 72)
				ui.Column(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, "在几十条线路里，挑出真正不卡的那几条").FontSize(20).Bold().TextColor(pal.text).TextAlign(ui.Center)
					ui.Text(c, "不只看 Ping 延迟——持续上行会堵、闲置十几秒假死、视频推流抖动，放水一试便知。").FontSize(13).TextColor(pal.muted).TextAlign(ui.Center)
				})
				ui.Row(c).Gap(10).Padding(6, 0, 0, 0).Children(func() {
					if accentIconButton(c, pal, "empty-import", svgFolderPlus, "导入线路", false) {
						a.showSourcesModal = true
					}
					if softIconButton(c, pal, "empty-demo", svgSparkles, "先用示例体验", "", false) {
						a.LoadSampleProfile()
					}
				})
			})
		})
		return
	}

	// All sources disabled
	if len(allPool) == 0 {
		ui.Column(c).Fill().Center().Padding(40).Gap(12).Children(func() {
			ui.Icon(c, svgFolderOpen).Width(32).Height(32).TextColor(pal.muted)
			ui.Text(c, "当前线路源都已暂停").FontSize(16).Bold().TextColor(pal.text)
			ui.Text(c, "点击右上角线路源图标启用任意订阅或本地配置即可开始试线。").FontSize(13).TextColor(pal.muted)
			if accentIconButton(c, pal, "empty-enable", svgFolderOpen, "管理线路源", false) {
				a.showSourcesModal = true
			}
		})
		return
	}

	// Side-by-side comparison canvas takes full width cleanly
	if a.showCompare {
		a.viewCompare(c, pal)
		return
	}

	// Determine if Deep-Dive Drawer is open on the right
	var selectedPool *PoolNode
	if a.selectedNodeKey != "" {
		if pn, ok := a.PoolNodeByKey(a.selectedNodeKey); ok {
			selectedPool = &pn
		}
	}
	drawerOpen := selectedPool != nil

	ui.Row(c).Fill().AlignItems(ui.Stretch).Children(func() {
		// Main Panoramic Flow Stage (takes full width when calm, cleanly ~870px when 490px drawer opens)
		ui.Column(c).Grow(1).Shrink(1).Children(func() {
			a.renderFlowPanorama(c, pal, allPool, drawerOpen)
		})

		// Slide-over Focused Deep-Dive Drawer (fixed 490px width, full height — never squeezes panorama!)
		if drawerOpen {
			a.renderDeepDiveDrawer(c, pal, *selectedPool)
		}
	})
}

func (a *App) renderFlowPanorama(c *ui.Context, pal palette, allPool []PoolNode, drawerOpen bool) {
	sources := a.SourceCounts()
	filtered := a.filteredWorkbenchNodes()
	isFiltered := len(filtered) < len(allPool)
	multiSource := len(sources) > 1

	// Group filtered nodes by natural fluid character so best routes always rise to the top
	var smoothGroup, quirkyGroup, untestedGroup []PoolNode
	var bestPool *PoolNode
	var bestRep types.NodeHealthReport
	bestScore := -1
	smoothAllCount := 0

	for _, pn := range allPool {
		if rep, ok := a.latestReports[pn.Key]; ok {
			hs := score.BuildHumanSummary(rep)
			if hs.Flow == score.FlowSmooth {
				smoothAllCount++
			}
			if rep.GatePassed && rep.OverallScore > bestScore {
				cp := pn
				bestPool = &cp
				bestRep = rep
				bestScore = rep.OverallScore
			}
		}
	}

	for _, pn := range filtered {
		if _, testing := a.nodeStages[pn.Key]; testing {
			// Actively probing nodes stay visible near the top of tested groups
			smoothGroup = append(smoothGroup, pn)
			continue
		}
		rep, hasRep := a.latestReports[pn.Key]
		if !hasRep {
			untestedGroup = append(untestedGroup, pn)
			continue
		}
		hs := score.BuildHumanSummary(rep)
		if hs.Flow == score.FlowSmooth {
			smoothGroup = append(smoothGroup, pn)
		} else {
			quirkyGroup = append(quirkyGroup, pn)
		}
	}

	// Scrollable panoramic canvas with generous centered breathing room
	ui.Column(c).Grow(1).Children(func() {
		// Centered content container inside the canvas
		ui.Column(c).Grow(1).AlignItems(ui.Center).Children(func() {
			maxW := float32(980)
			padH := float32(28)
			if drawerOpen {
				maxW = 860
				padH = 20
			}
			ui.Column(c).Fill().MaxWidth(maxW).Padding(20, padH, 0, padH).Gap(14).Children(func() {
				// LAYER 1: Focal Horizon (Best recommendation OR live probe stream + sole primary action)
				a.renderFocalHorizon(c, pal, allPool, filtered, isFiltered, bestPool, bestRep, smoothAllCount)

				// LAYER 2: Single Calm Region Strip + Compact Search & Filter Popover
				a.renderStreamToolbar(c, pal, allPool, sources)

				// LAYER 3: Panoramic Flow Stream (Open horizontal channels, zero heavy card stacks!)
				ui.Scroll(c.Key("wb-list-scroll")).TrackScroll(&a.wbListScroll).Grow(1).Padding(2, 2, 72, 2).Gap(18).Children(func() {
					if len(filtered) == 0 {
						ui.Column(c).Padding(56, 20).Center().Gap(10).Children(func() {
							ui.Text(c, "没有符合当前筛选的线路").FontSize(14).FontWeight(600).TextColor(pal.muted)
							if a.hasAnyWorkbenchFilter() {
								if ui.Button(c.Key("wb-empty-rst"), "清除筛选").Clicked() {
									a.resetWorkbenchFilters()
								}
							}
						})
						return
					}

					if len(smoothGroup) > 0 {
						a.renderFlowGroup(c, pal, svgCircleCheck, "一路顺流", "闭眼可用的主力候选", pal.green, smoothGroup, multiSource, drawerOpen)
					}
					if len(quirkyGroup) > 0 {
						a.renderFlowGroup(c, pal, svgAlert, "各有脾气", "存在上行堵、抖动或静默断流短板", pal.amber, quirkyGroup, multiSource, drawerOpen)
					}
					if len(untestedGroup) > 0 {
						hasTested := len(smoothGroup)+len(quirkyGroup) > 0
						a.renderUntestedGroup(c, pal, untestedGroup, hasTested, multiSource, drawerOpen)
					}
				})
			})
		})

		// LAYER 4: Progressive Floating Compare Bar (appears ONLY once user adds >=1 node to compare)
		if len(a.compareKeys) > 0 {
			a.renderFloatingCompareBar(c, pal)
		}
	})
}

func (a *App) renderFocalHorizon(
	c *ui.Context,
	pal palette,
	allPool []PoolNode,
	filtered []PoolNode,
	isFiltered bool,
	bestPool *PoolNode,
	bestRep types.NodeHealthReport,
	smoothAllCount int,
) {
	ui.Column(c).Gap(10).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(16).Children(func() {
			// Left: The single most meaningful answer right now
			ui.Column(c).Grow(1).Gap(4).Children(func() {
				switch {
				case a.isAuditing:
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Icon(c, svgRadar).Width(17).Height(17).TextColor(pal.accent)
						ui.Textf(c, "正在放水试线 · %d / %d", a.auditCompleted, a.auditTotal).FontSize(17).Bold().TextColor(pal.text)
					})
					msg := "感受多源响应、持续上行与静默保活表现…"
					if a.auditStatusMsg != "" {
						msg = a.auditStatusMsg
					}
					ui.Text(c, msg).FontSize(12.5).TextColor(pal.muted).Ellipsis("…")

				case bestPool != nil:
					hs := score.BuildHumanSummary(bestRep)
					col, colBg := pal.flowColor(hs.Flow)
					titleRow := ui.Row(c.Key("focal-best")).AlignItems(ui.Center).Gap(9).Cursor(ui.CursorPointer)
					titleRow.Children(func() {
						pillBadgeWithIcon(c, svgCrown, "此刻最稳", col, colBg)
						ui.Text(c, bestPool.Node.Name).FontSize(18).Bold().TextColor(pal.text).Ellipsis("…")
					})
					if titleRow.Clicked() {
						a.selectedNodeKey = bestPool.Key
						a.showTechDetails = false
					}
					sub := fmt.Sprintf("%s · %dms", hs.FlowLabel, bestRep.Connectivity.P50Ms)
					if bestRep.RealtimeMedia.Tested && bestRep.RealtimeMedia.Uplink.SustainedOK {
						sub += fmt.Sprintf(" · 上行 %.1f Mbps", bestRep.RealtimeMedia.Uplink.SustainedMbps)
					}
					if smoothAllCount > 1 {
						sub += fmt.Sprintf(" · 另有 %d 条一路顺流", smoothAllCount-1)
					}
					ui.Text(c, sub).FontSize(12.5).TextColor(pal.muted).Ellipsis("…")

				default:
					ui.Textf(c, "%d 条线路已就绪", len(allPool)).FontSize(18).Bold().TextColor(pal.text)
					ui.Text(c, "挑几个常用地区放水试一下，十几秒就能摸清谁真稳、谁是假健康。").FontSize(12.5).TextColor(pal.muted)
				}
			})

			// Right: Quiet depth selector Popover + sole primary CTA (unified 32px height)
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				depthAnchor := ui.Row(c.Key("wb-depth-anchor")).Height(32).Background(pal.surface).Border(1, pal.hairline).Radius(9).Padding(0, 10, 0, 11).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer).Tooltip("切换试线深度")
				depthAnchor.Children(func() {
					ui.Icon(c, probeModeIcon(a.modeIdx)).Width(14).Height(14).TextColor(pal.accent)
					ui.Text(c, a.currentModeLabel()).FontSize(12).FontWeight(600).TextColor(pal.secondary)
					ui.Icon(c, svgChevronDown).Width(13.5).Height(13.5).TextColor(pal.muted)
				})
				if depthAnchor.Clicked() && !a.isAuditing {
					a.showDepthPopover = !a.showDepthPopover
				}

				ui.Popover(c.Key("wb-depth-pop"), depthAnchor, &a.showDepthPopover, func() {
					ui.Column(c).Width(260).Padding(8).Gap(4).Children(func() {
						a.depthOption(c, pal, 0, svgZap, "快速摸底", "只测多源握手与出口，几秒初筛大批线路")
						a.depthOption(c, pal, 1, svgGauge, "全面试线", "加上持续上行、实时 UDP 与静默保活（推荐）")
						a.depthOption(c, pal, 2, svgClock, "长连深测", "延长静默保活到 35 秒，专抓偶发断流")
					})
				})

				if a.isAuditing {
					stopBtn := ui.Row(c.Key("wb-stop")).Height(32).Background(pal.red).Radius(9).Padding(0, 14).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
					stopBtn.Children(func() {
						ui.Icon(c, svgStop).Width(12.5).Height(12.5).TextColor(ui.RGB(255, 255, 255))
						ui.Text(c, "停止").FontSize(12.5).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
					})
					if stopBtn.Clicked() {
						a.StopAudit()
					}
				} else {
					ctaLbl := "开始试线"
					if isFiltered && len(filtered) > 0 {
						ctaLbl = fmt.Sprintf("试当前 %d 条", len(filtered))
					} else if len(allPool) > 0 {
						ctaLbl = fmt.Sprintf("试全部 %d 条", len(allPool))
					}
					if accentIconButton(c, pal, "wb-start", svgPlay, ctaLbl, false) {
						if isFiltered && len(filtered) > 0 {
							keys := make([]string, len(filtered))
							for i, pn := range filtered {
								keys[i] = pn.Key
							}
							a.StartAudit(nil, keys)
						} else {
							a.StartAudit(nil, nil)
						}
					}
				}
			})
		})

		// Slim fluid progress line while probing (zero chunky progress bars)
		if a.isAuditing {
			pct := 0.08
			if a.auditTotal > 0 {
				pct = float64(a.auditCompleted) / float64(a.auditTotal)
				if pct < 0.06 {
					pct = 0.06
				}
			}
			ui.Box(c).Height(3).Draw(func(p *ui.Painter, r ui.Rect) {
				p.Fill(r, pal.surfaceAlt, 1.5)
				p.FillGradient(ui.Rect{X: r.X, Y: r.Y, W: r.W * float32(pct), H: r.H}, ui.LinearGradient{
					From:  withAlpha(pal.accent, 140),
					To:    pal.accent,
					Angle: 90,
					Oklab: true,
				}, 1.5)
			})
		}
	})
}

func (a *App) depthOption(c *ui.Context, pal palette, idx int, icon *ui.SVG, title, desc string) {
	selected := a.modeIdx == idx
	el := ui.Column(c.Key(fmt.Sprintf("depth-opt-%d", idx))).Radius(8).Padding(8, 10).Gap(2.5).Cursor(ui.CursorPointer)
	bg := ui.Transparent
	if selected {
		bg = pal.accentSoft
	} else if el.Hovered() {
		bg = pal.hoverBg
	}
	el.Background(bg).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			fg := pal.text
			icCol := pal.muted
			if selected {
				fg = pal.accent
				icCol = pal.accent
			}
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				if icon != nil {
					ui.Icon(c, icon).Width(14).Height(14).TextColor(icCol)
				}
				ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(fg)
			})
			if selected {
				ui.Icon(c, svgCheck).Width(14).Height(14).TextColor(pal.accent)
			}
		})
		ui.Text(c, desc).FontSize(11).TextColor(pal.muted)
	})
	if el.Clicked() {
		a.modeIdx = idx
		a.syncModeFromSegmented()
		a.showDepthPopover = false
	}
}

func (a *App) renderStreamToolbar(c *ui.Context, pal palette, allPool []PoolNode, sources []sourceCount) {
	regions := a.RegionCounts(allPool)
	favCnt := a.favoriteCount(allPool)

	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).BorderWidth(0, 0, 1, 0).BorderColor(pal.hairline).Padding(0, 0, 12, 0).Children(func() {
		// Left: Single calm region strip (max 5 top regions so it never explodes into 2 lines)
		ui.Row(c).AlignItems(ui.Center).Gap(3).Wrap().Grow(1).Children(func() {
			if ghostChip(c, pal, "reg-all", "全部", a.regionFilter == "" && !a.favoritesOnly) {
				a.regionFilter = ""
				a.favoritesOnly = false
			}
			if favCnt > 0 || a.favoritesOnly {
				stIcon := svgStarOutline
				stCol := pal.muted
				if a.favoritesOnly {
					stIcon = svgStarSolid
					stCol = pal.amber
				}
				if ghostIconChip(c, pal, "reg-fav", stIcon, stCol, fmt.Sprintf("常用 %d", favCnt), a.favoritesOnly) {
					a.favoritesOnly = !a.favoritesOnly
				}
			}
			maxReg := len(regions)
			if maxReg > 5 {
				maxReg = 5
			}
			for _, rc := range regions[:maxReg] {
				code := rc.Code
				if ghostChip(c, pal, "reg-"+code, regionLabel(code), a.regionFilter == code) {
					if a.regionFilter == code {
						a.regionFilter = ""
					} else {
						a.regionFilter = code
					}
				}
			}
		})

		// Right: Compact Search + Progressive Filter Popover
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.SearchField(c.Key("wb-search"), &a.searchQuery).Placeholder("搜地区、线路名…").Width(200)

			hasExtraFlt := a.sourceFilter != "" || a.flowFilter != "" || a.testedOnly || a.sortMode != "综合推荐"
			fltAnchor := ui.Row(c.Key("wb-flt-anchor")).Height(32).MinWidth(32).Radius(9).Padding(0, 8).AlignItems(ui.Center).Justify(ui.Center).Gap(4).Cursor(ui.CursorPointer).Tooltip("按流态、来源筛选与排序")
			fltBg := pal.surface
			fltBc := pal.hairline
			fltFg := pal.secondary
			if hasExtraFlt || a.showFilterPopover {
				fltBg = pal.accentSoft
				fltBc = withAlpha(pal.accent, 90)
				fltFg = pal.accent
			} else if fltAnchor.Hovered() {
				fltBg = pal.surfaceAlt
				fltFg = pal.text
			}
			fltAnchor.Background(fltBg).Border(1, fltBc).Children(func() {
				ui.Icon(c, svgFilter).Width(15.5).Height(15.5).TextColor(fltFg)
				if hasExtraFlt {
					ui.Box(c).Width(5).Height(5).Radius(2.5).Background(pal.accent)
				}
			})
			if fltAnchor.Clicked() {
				a.showFilterPopover = !a.showFilterPopover
			}

			ui.Popover(c.Key("wb-flt-pop"), fltAnchor, &a.showFilterPopover, func() {
				ui.Column(c).Width(272).Padding(12).Gap(12).Children(func() {
					// Flow character filter
					ui.Column(c).Gap(6).Children(func() {
						ui.Text(c, "只看流态").FontSize(11).FontWeight(600).TextColor(pal.muted)
						ui.Row(c).Gap(5).Wrap().Children(func() {
							for _, flt := range []struct{ id, lbl string }{
								{"", "全部"},
								{"smooth", "一路顺流"},
								{"narrow", "大流会堵"},
								{"broken", "一停断流"},
								{"choppy", "水势不稳"},
							} {
								if ghostChip(c, pal, "pop-ff-"+flt.id, flt.lbl, a.flowFilter == flt.id) {
									a.flowFilter = flt.id
								}
							}
						})
					})

					// Source filter (only shown if >1 subscription)
					if len(sources) > 1 {
						ui.Column(c).Gap(6).Children(func() {
							ui.Text(c, "线路来源").FontSize(11).FontWeight(600).TextColor(pal.muted)
							ui.Row(c).Gap(5).Wrap().Children(func() {
								if ghostChip(c, pal, "pop-src-all", "全部来源", a.sourceFilter == "") {
									a.sourceFilter = ""
								}
								for _, sc := range sources {
									sid := sc.ProfileID
									if ghostChip(c, pal, "pop-src-"+sid, shortSourceName(sc.ProfileName), a.sourceFilter == sid) {
										if a.sourceFilter == sid {
											a.sourceFilter = ""
										} else {
											a.sourceFilter = sid
										}
									}
								}
							})
						})
					}

					// Sort
					ui.Column(c).Gap(6).Children(func() {
						ui.Text(c, "排序方式").FontSize(11).FontWeight(600).TextColor(pal.muted)
						ui.Row(c).Gap(5).Wrap().Children(func() {
							for _, sm := range []string{"综合推荐", "响应最快", "上行最快", "最稳定"} {
								if ghostChip(c, pal, "pop-sort-"+sm, sm, a.sortMode == sm) {
									a.sortMode = sm
								}
							}
						})
					})

					ui.Divider(c)
					ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						ui.Checkbox(c.Key("pop-tested-only"), &a.testedOnly, "仅看已试过的线")
						if a.hasAnyWorkbenchFilter() {
							if softIconButton(c, pal, "pop-reset", svgReset, "重置", "清除所有筛选条件", false) {
								a.resetWorkbenchFilters()
								a.showFilterPopover = false
							}
						}
					})
				})
			})
		})
	})
}

func (a *App) renderFlowGroup(
	c *ui.Context,
	pal palette,
	icon *ui.SVG,
	title, sub string,
	dotCol ui.Color,
	items []PoolNode,
	multiSource bool,
	drawerOpen bool,
) {
	ui.Column(c).Gap(4).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(7).Padding(0, 6, 4, 6).Children(func() {
			ui.Icon(c, icon).Width(14).Height(14).TextColor(dotCol)
			ui.Text(c, title).FontSize(12).FontWeight(700).TextColor(pal.text)
			ui.Textf(c, "%d", len(items)).FontSize(11.5).FontWeight(600).TextColor(pal.muted)
			ui.Text(c, "· "+sub).FontSize(11.5).TextColor(pal.muted)
		})

		ui.Column(c).Background(pal.surface).Radius(14).Border(1, pal.hairline).Children(func() {
			for i, pn := range items {
				if i > 0 {
					ui.Box(c).Padding(0, 16).Children(func() {
						ui.Box(c).Height(1).Background(pal.hairline)
					})
				}
				item := pn
				rep, hasRep := a.latestReports[item.Key]
				a.renderFlowChannelRow(c, pal, item, rep, hasRep, a.nodeStages[item.Key], multiSource, drawerOpen)
			}
		})
	})
}

func (a *App) renderUntestedGroup(
	c *ui.Context,
	pal palette,
	items []PoolNode,
	hasTested bool,
	multiSource bool,
	drawerOpen bool,
) {
	ui.Column(c).Gap(4).Children(func() {
		tip := ""
		if hasTested {
			tip = "收起未测线路"
			if a.collapseUntested {
				tip = "展开未测线路"
			}
		}
		hdr := ui.Row(c.Key("grp-untested-hdr")).AlignItems(ui.Center).Justify(ui.SpaceBetween).Padding(0, 6, 4, 6).Cursor(ui.CursorPointer)
		if tip != "" {
			hdr = hdr.Tooltip(tip)
		}
		hdr.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Icon(c, svgCircleDashed).Width(14).Height(14).TextColor(pal.muted)
				ui.Text(c, "还没摸过底").FontSize(12).FontWeight(700).TextColor(pal.secondary)
				ui.Textf(c, "%d", len(items)).FontSize(11.5).FontWeight(600).TextColor(pal.muted)
			})
			if hasTested {
				chev := svgChevronUp
				if a.collapseUntested {
					chev = svgChevronDown
				}
				ui.Icon(c, chev).Width(14.5).Height(14.5).TextColor(pal.muted)
			}
		})
		if hasTested && hdr.Clicked() {
			a.collapseUntested = !a.collapseUntested
		}

		if hasTested && a.collapseUntested {
			return
		}

		ui.Column(c).Background(pal.surface).Radius(14).Border(1, pal.hairline).Children(func() {
			for i, pn := range items {
				if i > 0 {
					ui.Box(c).Padding(0, 16).Children(func() {
						ui.Box(c).Height(1).Background(pal.hairline)
					})
				}
				item := pn
				a.renderFlowChannelRow(c, pal, item, types.NodeHealthReport{}, false, a.nodeStages[item.Key], multiSource, drawerOpen)
			}
		})
	})
}

// renderFlowChannelRow renders one wide, calm, borderless horizontal route channel.
// Visual priority: Name + Natural phrase | Wide Metal GPU Flow Signature | Quiet Metric (or Hover Actions).
func (a *App) renderFlowChannelRow(
	c *ui.Context,
	pal palette,
	pn PoolNode,
	rep types.NodeHealthReport,
	hasRep bool,
	stage string,
	multiSource bool,
	drawerOpen bool,
) {
	selected := a.selectedNodeKey == pn.Key
	starred := a.favorites[pn.Key]
	inCompare := a.IsInCompare(pn.Key)
	probing := stage != ""

	var flow score.FlowKind
	var note string
	var metricText string
	var metricCol ui.Color = pal.muted

	if probing {
		note = stage
	} else if hasRep {
		hs := score.BuildHumanSummary(rep)
		flow = hs.Flow
		note = hs.ShortTakeaway
		if rep.Connectivity.Successes > 0 {
			metricText = fmt.Sprintf("%dms", rep.Connectivity.P50Ms)
			if rep.RealtimeMedia.Tested && rep.RealtimeMedia.Uplink.Tested {
				if rep.RealtimeMedia.Uplink.SustainedOK && !rep.RealtimeMedia.Uplink.Stalled {
					metricText += fmt.Sprintf("  ↑%.0fM", rep.RealtimeMedia.Uplink.SustainedMbps)
				} else {
					metricText += "  ↑堵"
				}
			}
		} else {
			metricText = "超时"
		}
		metricCol, _ = pal.flowColor(flow)
	} else {
		note = regionLabel(pn.Node.DeclaredRegion) + " · 还没试过"
		metricText = "—"
	}

	var actionClicked bool
	row := ui.Row(c.Key("flow-row-"+pn.Key)).Padding(11, 16).AlignItems(ui.Center).Gap(14).Cursor(ui.CursorPointer)
	hov := row.Hovered()
	bg := ui.Transparent
	if selected {
		bg = pal.accentSoft
	} else if hov {
		bg = pal.hoverBg
	}

	waveW := float32(138)
	if drawerOpen {
		waveW = 84
	}

	row.Background(bg).Children(func() {
		// Left: Route name + living human phrase
		ui.Column(c).Grow(1).Gap(2.5).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				if starred {
					ui.Icon(c, svgStarSolid).Width(13).Height(13).TextColor(pal.amber)
				}
				ui.Text(c, pn.Node.Name).FontSize(13.5).FontWeight(600).TextColor(pal.text).Ellipsis("…")
				if multiSource && pn.ProfileName != "" {
					ui.Text(c, shortSourceName(pn.ProfileName)).FontSize(10.5).TextColor(pal.muted)
				}
				if inCompare {
					iconBadge(c, svgCompare, pal.accent, pal.accentSoft, "已加入并排对比")
				}
			})
			noteCol := pal.muted
			if probing {
				noteCol = pal.accent
			} else if flow == score.FlowBroken || flow == score.FlowDead {
				noteCol = pal.red
			} else if flow == score.FlowNarrow {
				noteCol = pal.amber
			}
			ui.Text(c, note).FontSize(11.5).TextColor(noteCol).Ellipsis("…")
		})

		// Center: Wide unmistakable Metal GPU Flow Signature
		flowSignatureCanvas(c, pal, flow, probing, waveW, 26, probing)

		// Right: Calm single readout at rest; cohesive 3-icon Kubai action dock on hover/select!
		if hov || selected {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.End).Width(104).Gap(6).Children(func() {
				stIcon := svgStarOutline
				stCol, stBg := pal.secondary, pal.surfaceAlt
				stTip := "收藏为常用线路"
				if starred {
					stIcon = svgStarSolid
					stCol, stBg = pal.amber, pal.amberSoft
					stTip = "取消常用收藏"
				}
				if tintedIconBtn(c, pal, "row-star-"+pn.Key, stIcon, stTip, stCol, stBg, 28, 14.5) {
					actionClicked = true
					a.ToggleFavorite(pn.Key)
				}

				cmpFg, cmpBg, cmpTip := pal.secondary, pal.surfaceAlt, "加入并排对比"
				if inCompare {
					cmpFg, cmpBg, cmpTip = pal.accent, pal.accentSoft, "移出对比"
				}
				if tintedIconBtn(c, pal, "row-cmp-"+pn.Key, svgCompare, cmpTip, cmpFg, cmpBg, 28, 14.5) {
					actionClicked = true
					a.ToggleCompare(pn.Key)
				}

				if !a.isAuditing {
					if tintedIconBtn(c, pal, "row-probe-"+pn.Key, svgPlay, "全面试测这条线", pal.accent, pal.accentSoft, 28, 13.5) {
						actionClicked = true
						a.selectedNodeKey = pn.Key
						m := types.ProbeModeFull
						a.StartAudit(&m, []string{pn.Key})
					}
				}
			})
		} else {
			ui.Box(c).Width(104).AlignItems(ui.End).Children(func() {
				ui.Text(c, metricText).FontSize(12).FontWeight(600).TextColor(metricCol)
			})
		}
	})

	if row.Clicked() && !actionClicked {
		if a.selectedNodeKey == pn.Key {
			a.selectedNodeKey = ""
		} else {
			a.selectedNodeKey = pn.Key
			a.showTechDetails = false
		}
	}
}

func (a *App) renderFloatingCompareBar(c *ui.Context, pal palette) {
	ui.Row(c).Justify(ui.Center).Padding(0, 20, 16, 20).Children(func() {
		ui.Row(c).Background(pal.surface).Border(1, withAlpha(pal.accent, 110)).Radius(14).Padding(8, 12, 8, 14).AlignItems(ui.Center).Gap(10).Draw(func(p *ui.Painter, r ui.Rect) {
			p.Shadow(r, 14, 0, 8, 22, 0, pal.shadow)
		}).Children(func() {
			pillBadgeWithIcon(c, svgCompare, fmt.Sprintf("%d 条", len(a.compareKeys)), pal.accent, pal.accentSoft)
			msg := "再挑 1 条就能并排看高下"
			if len(a.compareKeys) >= 2 {
				msg = "已就绪，把它们的流态放在一起比比"
			}
			ui.Text(c, msg).FontSize(12).TextColor(pal.secondary)
			if tintedIconBtn(c, pal, "flt-cmp-clr", svgTrash, "清空对比列表", pal.muted, pal.surfaceAlt, 32, 15) {
				a.compareKeys = nil
			}
			if accentIconButton(c, pal, "flt-cmp-go", svgCompare, "并排看看", len(a.compareKeys) < 2) {
				a.OpenCompare(a.compareKeys)
			}
		})
	})
}

// renderDeepDiveDrawer renders the Focused Editorial Slide-over Drawer for one inspected route.
// Zero stacked boxed dashboard cards: clean open typography, full-bleed live fluid canvas,
// subtle hairline dividers, and progressive disclosure for deep engineering metrics.
func (a *App) renderDeepDiveDrawer(c *ui.Context, pal palette, pn PoolNode) {
	rep, hasRep := a.latestReports[pn.Key]
	stage := a.nodeStages[pn.Key]
	probing := stage != ""
	starred := a.favorites[pn.Key]
	inCompare := a.IsInCompare(pn.Key)

	ui.Column(c).Width(490).Shrink(0).Background(pal.surface).BorderWidth(0, 0, 0, 1).BorderColor(pal.hairline).Children(func() {
		// Minimal Drawer Header
		ui.Row(c).Padding(14, 20).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).Gap(2).Children(func() {
				ui.Text(c, pn.Node.Name).FontSize(15).Bold().TextColor(pal.text).Ellipsis("…")
				meta := strings.ToUpper(pn.Node.Type)
				if pn.ProfileName != "" {
					meta = shortSourceName(pn.ProfileName) + " · " + meta
				}
				if pn.Node.DeclaredRegion != "" {
					meta += " · " + regionLabel(pn.Node.DeclaredRegion)
				}
				ui.Text(c, meta).FontSize(11).TextColor(pal.muted).Ellipsis("…")
			})

			ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
				stIcon := svgStarOutline
				if starred {
					stIcon = svgStarSolid
				}
				if iconBtn(c, pal, "drw-star", stIcon, "收藏为常用线路", starred) {
					a.ToggleFavorite(pn.Key)
				}
				if iconBtn(c, pal, "drw-cmp", svgCompare, "加入并排对比", inCompare) {
					a.ToggleCompare(pn.Key)
				}
				if !a.isAuditing {
					if iconBtn(c, pal, "drw-retest", svgRefresh, "重新全面试线", false) {
						m := types.ProbeModeFull
						a.StartAudit(&m, []string{pn.Key})
					}
				}
				if iconBtn(c, pal, "drw-close", svgClose, "收起详情", false) {
					a.selectedNodeKey = ""
				}
			})
		})

		if probing {
			ui.Column(c).Grow(1).Center().Padding(28).Gap(16).Children(func() {
				flowSignatureCanvas(c, pal, "", true, 0, 80, true)
				ui.Text(c, stage).FontSize(13).FontWeight(500).TextColor(pal.accent).TextAlign(ui.Center)
			})
			return
		}

		if !hasRep {
			ui.Column(c).Grow(1).Center().Padding(32).Gap(16).Children(func() {
				heroBreathWave(c, pal, 64)
				ui.Column(c).AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Text(c, "这条线还没试过水").FontSize(16).Bold().TextColor(pal.text)
					ui.Text(c, "点一下马上测完它的响应干脆度、持续上行和静默保活。").FontSize(12.5).TextColor(pal.muted).TextAlign(ui.Center)
				})
				if accentIconButton(c, pal, "drw-first-probe", svgPlay, "测一下这条线", a.isAuditing) {
					m := types.ProbeModeFull
					a.StartAudit(&m, []string{pn.Key})
				}
			})
			return
		}

		hs := score.BuildHumanSummary(rep)
		flowCol, flowBg := pal.flowColor(hs.Flow)

		ui.Scroll(c.Key("wb-detail-scroll")).TrackScroll(&a.wbDetailScroll).Grow(1).Padding(0, 22, 28, 22).Gap(20).Children(func() {
			// 1. Living Flow Hero Canvas + Open Editorial Verdict (no outer card frame!)
			ui.Column(c).Gap(12).Children(func() {
				ui.Box(c).Background(pal.bg).Radius(16).Padding(4, 0).Children(func() {
					flowSignatureCanvas(c, pal, hs.Flow, false, 0, 88, true)
				})
				ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
					pillBadge(c, hs.FlowLabel, flowCol, flowBg)
					ui.Textf(c, "试于 %s · %.1fs", rep.TestedAt.Local().Format("01-02 15:04"), float64(rep.DurationMs)/1000.0).FontSize(11).TextColor(pal.muted)
				})
				ui.Column(c).Gap(5).Children(func() {
					ui.Text(c, hs.Headline).FontSize(16.5).Bold().TextColor(pal.text)
					ui.Text(c, hs.Subline).FontSize(12.5).TextColor(pal.secondary)
				})
			})

			ui.Box(c).Height(1).Background(pal.hairline)

			// 2. Real-World 4 Scenarios (open hairline grid, crisp SVG icons)
			ui.Column(c).Gap(12).Children(func() {
				ui.Text(c, "真实场景能干什么").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
				for rowIdx := 0; rowIdx < len(hs.Scenarios); rowIdx += 2 {
					ui.Row(c).Gap(14).Children(func() {
						for colIdx := rowIdx; colIdx < rowIdx+2 && colIdx < len(hs.Scenarios); colIdx++ {
							sv := hs.Scenarios[colIdx]
							fg, _ := pal.levelColors(sv.Level)
							ui.Column(c).Grow(1).Gap(4).Padding(2, 0).Children(func() {
								ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
										ui.Icon(c, scenarioIcon(sv.ID)).Width(17).Height(17).TextColor(fg)
										ui.Text(c, sv.Title).FontSize(12.5).FontWeight(600).TextColor(pal.text)
									})
									ui.Text(c, sv.StatusText).FontSize(11.5).FontWeight(700).TextColor(fg)
								})
								ui.Text(c, sv.Reason).FontSize(11.5).TextColor(pal.muted)
							})
						}
					})
				}
			})

			ui.Box(c).Height(1).Background(pal.hairline)

			// 3. Three Tactile Feeling Rulers
			ui.Column(c).Gap(12).Children(func() {
				ui.Text(c, "三条关键体感").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
				for _, f := range hs.Feels {
					feelBar(c, pal, f)
				}
			})

			// 4. Quiet single-line exit identity
			if rep.ExitQuality.ExitIP != "" {
				ipKind := "机房出口"
				if rep.ExitQuality.IPType == "residential" {
					ipKind = "原生家宽"
				} else if rep.ExitQuality.IPType == "commercial" {
					ipKind = "商用出口"
				}
				ui.Row(c).Background(pal.bg).Radius(10).Padding(7, 10, 7, 12).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(7).Grow(1).Children(func() {
						ui.Icon(c, svgGlobe).Width(14).Height(14).TextColor(pal.muted)
						ui.Textf(c, "%s · %s · %s", rep.ExitQuality.CountryCode, ipKind, rep.ExitQuality.ExitIP).FontSize(11.5).TextColor(pal.secondary).Ellipsis("…")
					})
					if tintedIconBtn(c, pal, "copy-ip", svgCopy, "复制出口 IP", pal.accent, pal.accentSoft, 28, 14.5) {
						c.Services().WriteClipboard(rep.ExitQuality.ExitIP)
						c.Toast("已复制出口 IP: " + rep.ExitQuality.ExitIP)
					}
				})
			}

			// 5. Progressive Disclosure Toggle for Deep Engineering Data
			togRow := ui.Row(c.Key("insp-tech-toggle")).Padding(8, 2).AlignItems(ui.Center).Justify(ui.SpaceBetween).Cursor(ui.CursorPointer)
			togRow.Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(6.5).Children(func() {
					ui.Icon(c, svgCpu).Width(14).Height(14).TextColor(pal.muted)
					ui.Text(c, "深入底层网络数据").FontSize(12).FontWeight(600).TextColor(pal.muted)
				})
				ic := svgChevronDown
				if a.showTechDetails {
					ic = svgChevronUp
				}
				ui.Icon(c, ic).Width(14.5).Height(14.5).TextColor(pal.muted)
			})
			if togRow.Clicked() {
				a.showTechDetails = !a.showTechDetails
			}

			if a.showTechDetails {
				a.renderTechnicalDetails(c, pal, pn, rep)
			}
		})
	})
}

func (a *App) renderTechnicalDetails(c *ui.Context, pal palette, pn PoolNode, rep types.NodeHealthReport) {
	ui.Column(c).Background(pal.bg).Radius(14).Padding(14, 16).Gap(16).Children(func() {
		// Gate Failure Alert
		if !rep.GatePassed && len(rep.GateFailureReasons) > 0 {
			ui.Column(c).Background(pal.redSoft).Radius(10).Padding(10, 12).Gap(3).Children(func() {
				ui.Text(c, "未通过基础连通门禁").FontSize(11.5).Bold().TextColor(pal.red)
				for _, reason := range rep.GateFailureReasons {
					ui.Text(c, "• "+reason).FontSize(11).TextColor(pal.red)
				}
			})
		}

		// 1. Multi-Origin TLS & Stage Waterfall
		ui.Column(c).Gap(8).Children(func() {
			ui.Row(c).Justify(ui.SpaceBetween).Children(func() {
				ui.Text(c, "多源 TLS 握手与建连阶段").FontSize(12).Bold().TextColor(pal.text)
				ui.Textf(c, "P50 %dms / P95 %dms / ±%dms", rep.Connectivity.P50Ms, rep.Connectivity.P95Ms, rep.Connectivity.JitterMs).FontSize(11).TextColor(pal.muted)
			})
			if rep.Connectivity.Successes > 0 {
				stageWaterfall(c, pal, rep.Connectivity.AvgProxyDialMs, rep.Connectivity.AvgTLSHandshakeMs, rep.Connectivity.AvgTTFBMs)
			}
			if len(rep.Connectivity.OriginStats) > 0 {
				ui.Row(c).Gap(6).Wrap().Children(func() {
					for _, o := range rep.Connectivity.OriginStats {
						col, bg := pal.levelColors(originHealthLevel(o.Successes, o.Attempts, o.P95Ms))
						pillBadge(c, fmt.Sprintf("%s %d/%d · %dms", o.Name, o.Successes, o.Attempts, o.P95Ms), col, bg)
					}
				})
			}
		})

		// 2. Sustained Uplink & 1196B UDP Pacing
		if rep.RealtimeMedia.Tested {
			ui.Box(c).Height(1).Background(pal.hairline)
			rt := rep.RealtimeMedia
			up := rt.Uplink
			udpP := rt.UDPPacing
			ui.Column(c).Gap(7).Children(func() {
				ui.Text(c, "持续上行、负载膨胀与实时 UDP").FontSize(12).Bold().TextColor(pal.text)
				upDetail := up.Error
				if up.SustainedOK && !up.Stalled {
					upDetail = fmt.Sprintf("512KB %.1fM → 1.5MB %.1f Mbps (%dms)", up.SmallMbps, up.SustainedMbps, up.SustainedDurMs)
				} else if up.SmallOK && !up.SustainedOK {
					upDetail = fmt.Sprintf("512KB %.1fM 通过，1.5MB 持续上行超时", up.SmallMbps)
				}
				checkRow(c, pal, "阶梯持续上行", up.Tested, up.SustainedOK && !up.Stalled, upDetail)

				bbDetail := "未采样到并发 UDP"
				bbOK := !up.Stalled
				if up.LoadedUDPRecv > 0 && up.IdleUDPRTTMs > 0 {
					bbOK = up.BufferbloatMs < 90
					bbDetail = fmt.Sprintf("空载 %dms → 负载 P95 %dms (+%dms)", up.IdleUDPRTTMs, up.LoadedUDPP95Ms, up.BufferbloatMs)
				}
				checkRow(c, pal, "负载膨胀", up.Tested, bbOK, bbDetail)

				udpDetail := udpP.Error
				if udpP.PacketsReceived > 0 {
					udpDetail = fmt.Sprintf("%d/%d 包 · P95 %dms · ±%dms (%.1f×)", udpP.PacketsReceived, udpP.PacketsSent, udpP.P95Ms, udpP.JitterMs, udpP.LatencyRatio)
				}
				checkRow(c, pal, "1196B 实时 UDP", udpP.Tested, udpP.OK && udpP.LargeMTUOK && !rt.SuspectedUoTBloat, udpDetail)
			})
		}

		// 3. Long Connection & Blackhole
		if rep.LongConnection.Tested || rep.StallBlackhole.Tested {
			ui.Box(c).Height(1).Background(pal.hairline)
			ui.Column(c).Gap(8).Children(func() {
				ui.Text(c, "长连接静默保活与防卡死").FontSize(12).Bold().TextColor(pal.text)
				if rep.LongConnection.Tested {
					heartbeatBarChart(c, pal, rep.LongConnection.Beats)
				}
				if rep.StallBlackhole.Tested {
					sb := rep.StallBlackhole
					if sb.PoolReuseTested {
						d := fmt.Sprintf("静默 %ds 复用正常（最大 %dms）", sb.PoolIdleSec, sb.PoolReuseMaxMs)
						if sb.PoolReuseFailures > 0 || sb.PoolRetryRecovered > 0 {
							d = fmt.Sprintf("静默 %ds 复用异常 %d 次", sb.PoolIdleSec, sb.PoolReuseFailures+sb.PoolRetryRecovered)
						}
						checkRow(c, pal, "连接池复用", true, sb.PoolReuseFailures == 0 && sb.PoolRetryRecovered == 0, d)
					}
					checkRow(c, pal, "冷域名首开", sb.ColdDomainTested, sb.ColdStalls == 0 && sb.ColdRetryRecovered == 0,
						fmt.Sprintf("首开 %dms vs 二开 %dms", sb.ColdFirstAvgMs, sb.ColdSecondAvgMs))
				}
			})
		}

		// 4. Protocol & Services
		ui.Box(c).Height(1).Background(pal.hairline)
		ui.Column(c).Gap(7).Children(func() {
			ui.Text(c, "协议完整性与服务可达").FontSize(12).Bold().TextColor(pal.text)
			pr := rep.Protocol
			udpDetail := pr.UDP.Error
			if pr.UDP.Supported {
				udpDetail = fmt.Sprintf("NAT %s · 丢包 %.0f%% · %dms", pr.UDP.NATType, pr.UDP.LossRate*100, pr.UDP.AvgRTTMs)
			}
			checkRow(c, pal, "UDP & NAT", pr.UDP.Tested, pr.UDP.Supported, udpDetail)

			dnsDetail := pr.DNS.Error
			if pr.DNS.Poisoned {
				dnsDetail = "疑似污染: " + pr.DNS.HijackDetails
			} else if pr.DNS.OK {
				dnsDetail = fmt.Sprintf("无污染 · %dms", pr.DNS.AvgRTTMs)
			}
			checkRow(c, pal, "远端 DNS", pr.DNS.Tested, pr.DNS.OK && !pr.DNS.Poisoned, dnsDetail)

			v4, v6 := "不通", "不通"
			if pr.IPv4.OK {
				v4 = fmt.Sprintf("%dms", pr.IPv4.RTTMs)
			}
			if pr.IPv6.OK {
				v6 = fmt.Sprintf("%dms", pr.IPv6.RTTMs)
			} else if pr.IPv6Blackhole {
				v6 = "黑洞"
			}
			checkRow(c, pal, "IPv4 / IPv6", pr.IPv4.Tested, pr.IPv4.OK && !pr.DualStackTrap, fmt.Sprintf("v4 %s · v6 %s", v4, v6))

			if pr.MTUPayload.Tested {
				mtu := pr.MTUPayload
				mtuDetail := mtu.Error
				if mtu.OK && mtu.UplinkTested {
					mtuDetail = fmt.Sprintf("32KB 下行与 %dB 上行均通过", mtu.UplinkPacketBytes)
				} else if mtu.OK {
					mtuDetail = "32KB 下行完整通过"
				} else if mtu.UplinkBlackhole {
					mtuDetail = fmt.Sprintf("上行大包/PQ-TLS 黑洞 (%d/%d)", mtu.UplinkSuccesses, mtu.UplinkAttempts)
				}
				checkRow(c, pal, "双向 MTU", true, mtu.OK, mtuDetail)
			}

			if len(rep.ExitQuality.Services) > 0 {
				ui.Row(c).Gap(6).Wrap().Padding(4, 0, 0, 0).Children(func() {
					for _, svc := range rep.ExitQuality.Services {
						ok := svc.Reachable && !svc.Blocked
						col, bg := pal.green, pal.greenSoft
						if !ok {
							if svc.Blocked {
								col, bg = pal.amber, pal.amberSoft
							} else {
								col, bg = pal.red, pal.redSoft
							}
						}
						pillBadge(c, fmt.Sprintf("%s %dms", svc.Name, svc.RTTMs), col, bg)
					}
				})
			}
		})

		// 5. Historical off-peak vs peak trend
		hist := a.historyForNode(pn.Key, pn.Node.Name)
		if len(hist) > 1 {
			ui.Box(c).Height(1).Background(pal.hairline)
			ui.Column(c).Gap(6).Children(func() {
				ui.Textf(c, "历史走势（最近 %d 次）", len(hist)).FontSize(12).Bold().TextColor(pal.text)
				limit := len(hist)
				if limit > 6 {
					limit = 6
				}
				for _, h := range hist[:limit] {
					loc := h.TestedAt.Local()
					peak := loc.Hour() >= 20 && loc.Hour() <= 23
					hhs := score.BuildHumanSummary(h)
					fc, _ := pal.flowColor(hhs.Flow)
					ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
						ui.Text(c, loc.Format("01-02 15:04")).Width(76).FontSize(11).TextColor(pal.muted)
						if peak {
							pillBadgeWithIcon(c, svgMoon, "晚高峰", pal.amber, pal.amberSoft)
						} else {
							pillBadgeWithIcon(c, svgSun, "闲时", pal.sky, pal.skySoft)
						}
						ui.Text(c, hhs.FlowLabel).Grow(1).FontSize(11).FontWeight(600).TextColor(fc).Ellipsis("…")
						ui.Textf(c, "%dms", h.Connectivity.P50Ms).FontSize(11).TextColor(pal.muted)
					})
				}
			})
		}
	})
}

func (a *App) syncModeFromSegmented() {
	mode := types.ProbeModeFull
	if a.modeIdx == 0 {
		mode = types.ProbeModeQuick
	} else if a.modeIdx == 2 {
		mode = types.ProbeModeLongConn
	}
	if a.probeConfig.Mode != mode {
		def := types.DefaultProbeConfig(mode)
		a.probeConfig.Mode = mode
		a.probeConfig.Rounds = def.Rounds
		a.probeConfig.BurstConcurrency = def.BurstConcurrency
		a.probeConfig.LongConnDurationSec = def.LongConnDurationSec
		a.probeConfig.EnableMTU = def.EnableMTU
		a.probeConfig.EnableRealtimeMedia = def.EnableRealtimeMedia
		a.saveSettings()
	}
}

func (a *App) currentModeLabel() string {
	switch a.modeIdx {
	case 0:
		return "快速摸底"
	case 2:
		return "长连深测"
	default:
		return "全面试线"
	}
}

func (a *App) hasAnyWorkbenchFilter() bool {
	return strings.TrimSpace(a.searchQuery) != "" ||
		a.sourceFilter != "" ||
		a.regionFilter != "" ||
		a.favoritesOnly ||
		a.testedOnly ||
		a.selectedOnly ||
		a.statusFilter != "" ||
		a.flowFilter != "" ||
		a.protocolFilter != "" ||
		a.tagFilter != ""
}

func (a *App) resetWorkbenchFilters() {
	a.searchQuery = ""
	a.sourceFilter = ""
	a.regionFilter = ""
	a.favoritesOnly = false
	a.testedOnly = false
	a.selectedOnly = false
	a.statusFilter = ""
	a.flowFilter = ""
	a.protocolFilter = ""
	a.tagFilter = ""
	a.sortMode = "综合推荐"
}

package uiapp

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/score"
	"github.com/proxypulse/healthcore/internal/types"
)

type compareEntry struct {
	Pool    PoolNode
	Report  types.NodeHealthReport
	HasRep  bool
	Summary score.HumanSummary
	Stage   string
}

// viewCompare renders an airy, equal-scale side-by-side fluid comparison canvas.
func (a *App) viewCompare(c *ui.Context, pal palette) {
	var entries []compareEntry
	var testedReports []types.NodeHealthReport
	var activeKeys []string

	for _, key := range a.compareKeys {
		pn, ok := a.PoolNodeByKey(key)
		if !ok {
			continue
		}
		rep, hasRep := a.latestReports[key]
		e := compareEntry{
			Pool:   pn,
			Report: rep,
			HasRep: hasRep,
			Stage:  a.nodeStages[key],
		}
		if hasRep {
			e.Summary = score.BuildHumanSummary(rep)
			testedReports = append(testedReports, rep)
		}
		entries = append(entries, e)
		activeKeys = append(activeKeys, key)
	}

	ui.Column(c).Fill().AlignItems(ui.Center).Children(func() {
		ui.Column(c).Fill().MaxWidth(1060).Padding(20, 28, 24, 28).Gap(18).Children(func() {
			// Calm Top Bar
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					if outlinedIconBtn(c, pal, "cmp-back", svgBack, "返回选线", false, false) {
						a.showCompare = false
					}
					ui.Textf(c, "并排看看 · %d 条线路", len(entries)).FontSize(17).Bold().TextColor(pal.text)
				})

				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					if len(activeKeys) > 0 {
						if a.isAuditing {
							stopBtn := ui.Row(c.Key("cmp-stop")).Height(32).Background(pal.red).Radius(9).Padding(0, 13).AlignItems(ui.Center).Gap(6).Cursor(ui.CursorPointer)
							stopBtn.Children(func() {
								ui.Icon(c, svgStop).Width(12.5).Height(12.5).TextColor(ui.RGB(255, 255, 255))
								ui.Textf(c, "停止 (%d/%d)", a.auditCompleted, a.auditTotal).FontSize(12).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
							})
							if stopBtn.Clicked() {
								a.StopAudit()
							}
						} else {
							if accentIconButton(c, pal, "cmp-retest", svgPlay, "同时全面试测", false) {
								m := types.ProbeModeFull
								a.StartAudit(&m, activeKeys)
							}
						}
					}
					if outlinedIconBtn(c, pal, "cmp-clear", svgTrash, "清空并退出对比", false, false) {
						a.compareKeys = nil
						a.showCompare = false
					}
				})
			})

			if len(entries) == 0 {
				ui.Column(c).Grow(1).Center().Gap(10).Children(func() {
					ui.Text(c, "还没有加入对比的线路").FontSize(15).Bold().TextColor(pal.muted)
					if ui.PrimaryButton(c.Key("cmp-go-wb"), "回去挑线路").Clicked() {
						a.showCompare = false
					}
				})
				return
			}

			winnerID, verdictText := score.BuildComparisonVerdict(testedReports)

			ui.Scroll(c.Key("cmp-scroll")).TrackScroll(&a.compareScroll).Grow(1).Gap(18).Padding(0, 2, 16, 2).Children(func() {
				// 1. Plain Natural Verdict Banner
				if len(testedReports) >= 2 {
					col, bg := pal.accent, pal.accentSoft
					if winnerID == "" {
						col, bg = pal.amber, pal.amberSoft
					}
					ui.Column(c).Background(bg).Radius(14).Padding(14, 18).Gap(5).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
							ui.Icon(c, svgSparkles).Width(13.5).Height(13.5).TextColor(col)
							ui.Text(c, "直观结论").FontSize(11).FontWeight(700).TextColor(col)
						})
						ui.Text(c, verdictText).FontSize(14).FontWeight(600).TextColor(pal.text)
					})
				} else if len(testedReports) < len(entries) {
					ui.Row(c).Background(pal.amberSoft).Radius(12).Padding(10, 14).Children(func() {
						ui.Text(c, "有线路还没试过水，点右上角「同时全面试这几条」就能放在同一刻比高下。").FontSize(12).TextColor(pal.amber)
					})
				}

				// 2. Equal-Scale Fluid Columns
				ui.Row(c).Gap(14).AlignItems(ui.Stretch).Children(func() {
					for _, e := range entries {
						entry := e
						isWinner := winnerID != "" && entry.Pool.Key == winnerID && len(testedReports) >= 2
						bc := pal.hairline
						bw := float32(1)
						if isWinner {
							bc = withAlpha(pal.green, 140)
							bw = 1.5
						}

						ui.Column(c.Key("cmp-col-"+entry.Pool.Key)).Grow(1).Background(pal.surface).Border(bw, bc).Radius(16).Padding(16).Gap(14).Children(func() {
							// Header
							ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(6).Children(func() {
								ui.Column(c).Grow(1).Gap(2).Children(func() {
									ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
										ui.Text(c, entry.Pool.Node.Name).FontSize(14).Bold().TextColor(pal.text).Ellipsis("…")
										if isWinner {
											pillBadgeWithIcon(c, svgCrown, "推荐", pal.green, pal.greenSoft)
										}
									})
									ui.Textf(c, "%s · %s", shortSourceName(entry.Pool.ProfileName), strings.ToUpper(entry.Pool.Node.Type)).FontSize(11).TextColor(pal.muted)
								})
								if iconBtn(c, pal, "cmp-rm-"+entry.Pool.Key, svgClose, "移出对比", false) {
									a.RemoveFromCompare(entry.Pool.Key)
								}
							})

							// Equal-scale Living Flow Signature
							probing := entry.Stage != ""
							var fk score.FlowKind
							if entry.HasRep {
								fk = entry.Summary.Flow
							}
							ui.Box(c).Background(pal.bg).Radius(12).Padding(4, 0).Children(func() {
								flowSignatureCanvas(c, pal, fk, probing, 0, 64, true)
							})

							if probing {
								ui.Text(c, entry.Stage).FontSize(12).TextColor(pal.accent)
								return
							}
							if !entry.HasRep {
								ui.Text(c, "还没试过水").FontSize(12.5).TextColor(pal.muted)
								return
							}

							fCol, fBg := pal.flowColor(entry.Summary.Flow)
							ui.Column(c).Gap(6).Children(func() {
								ui.Row(c).Children(func() {
									pillBadge(c, entry.Summary.FlowLabel, fCol, fBg)
								})
								ui.Text(c, entry.Summary.Headline).FontSize(13).FontWeight(600).TextColor(pal.text)
							})

							ui.Box(c).Height(1).Background(pal.hairline)

							// 4 Scenarios cleanly stacked per column
							ui.Column(c).Gap(8).Children(func() {
								for _, sv := range entry.Summary.Scenarios {
									fg, _ := pal.levelColors(sv.Level)
									ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
										ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
											ui.Icon(c, scenarioIcon(sv.ID)).Width(16).Height(16).TextColor(fg)
											ui.Text(c, sv.Title).FontSize(12).TextColor(pal.secondary)
										})
										ui.Text(c, sv.StatusText).FontSize(12).FontWeight(600).TextColor(fg)
									})
								}
							})

							ui.Box(c).Height(1).Background(pal.hairline)

							// 3 Tactile Feel Bars
							ui.Column(c).Gap(10).Children(func() {
								for _, f := range entry.Summary.Feels {
									feelBar(c, pal, f)
								}
							})
						})
					}
				})
			})
		})
	})
}

func frictionLabel(lvl string) string {
	switch lvl {
	case "none":
		return "无风控"
	case "low":
		return "轻度验证"
	case "high":
		return "易弹验证码"
	default:
		return "未知"
	}
}

package uiapp

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/score"
	"github.com/proxypulse/healthcore/internal/storage"
	"github.com/proxypulse/healthcore/internal/types"
)

// viewProfiles / viewHistory / viewSettings remain available both as lightweight modals
// triggered from the minimal top bar AND as standalone views if navigated directly.

func (a *App) viewProfiles(c *ui.Context, pal palette) {
	ui.Column(c).Fill().AlignItems(ui.Center).Padding(24, 28).Children(func() {
		ui.Column(c).Fill().MaxWidth(720).Gap(16).Children(func() {
			a.renderSourcesContent(c, pal, false)
		})
	})
}

func (a *App) renderSourcesContent(c *ui.Context, pal palette, inModal bool) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, "线路源").FontSize(16).Bold().TextColor(pal.text)
			ui.Text(c, "启用的订阅会自动合并到「选线」与「守线」中，可随时停用或刷新").FontSize(11.5).TextColor(pal.muted)
		})
		if inModal {
			if iconBtn(c, pal, "src-mod-close", svgClose, "关闭", false) {
				a.showSourcesModal = false
			}
		}
	})

	// Simple, direct import actions with Kubai icons
	ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
		if accentIconButton(c, pal, "prof-sub", svgLink, "订阅链接", a.profileBusy) {
			a.showSourcesModal = false
			a.showSubModal = true
		}
		if softIconButton(c, pal, "prof-file", svgFolderOpen, "本地 YAML", "导入本地 Clash / mihomo YAML 文件", a.profileBusy) {
			a.showSourcesModal = false
			a.OpenLocalYAMLDialog()
		}
		if softIconButton(c, pal, "prof-paste", svgClipboard, "粘贴配置", "粘贴 YAML 或节点链接", a.profileBusy) {
			a.showSourcesModal = false
			a.showPasteModal = true
		}
		if a.profileBusy {
			ui.Spinner(c)
		}
	})

	ui.Scroll(c.Key("prof-scroll")).TrackScroll(&a.profScroll).Grow(1).Gap(8).Padding(2, 0, 6, 0).Children(func() {
		if len(a.profiles) == 0 {
			ui.Column(c).Padding(36, 20).Center().Gap(10).Children(func() {
				ui.Icon(c, svgFolderOpen).Width(28).Height(28).TextColor(pal.muted)
				ui.Text(c, "还没有导入任何线路").FontSize(13.5).TextColor(pal.muted)
				if softIconButton(c, pal, "prof-demo", svgSparkles, "加载示例配置体验", "", false) {
					a.showSourcesModal = false
					a.LoadSampleProfile()
				}
			})
			return
		}

		cardBg := pal.bg
		if !inModal {
			cardBg = pal.surface
		}
		for _, p := range a.profiles {
			prof := p
			enabled := prof.IsEnabled()
			ui.Column(c.Key("pcard-"+prof.ID)).Background(cardBg).Border(1, pal.hairline).Radius(12).Padding(12, 14).Gap(8).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
							ui.Text(c, prof.Name).FontSize(13.5).Bold().TextColor(pal.text)
							if enabled {
								pillBadge(c, "已启用", pal.green, pal.greenSoft)
							} else {
								pillBadge(c, "已停用", pal.muted, pal.surfaceAlt)
							}
						})
						ui.Textf(c, "%d 条线路 · 更新于 %s", len(prof.Nodes), prof.UpdatedAt.Local().Format("01-02 15:04")).FontSize(11).TextColor(pal.muted)
					})

					if ui.Switch(c.Key("pen-"+prof.ID), &enabled).Label("启用 " + prof.Name).Changed() {
						a.ToggleProfileEnabled(prof.ID)
					}
					ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
						if prof.SubscriptionURL != "" {
							if iconBtn(c, pal, "pref-"+prof.ID, svgRefresh, "刷新订阅", false) && !a.profileBusy {
								a.RefreshSubscriptionAsync(prof.ID)
							}
						}
						if iconBtn(c, pal, "pdel-"+prof.ID, svgTrash, "删除配置", false) {
							a.DeleteProfile(prof.ID)
						}
					})
				})

				if len(prof.ProtocolCounts) > 0 {
					ui.Row(c).Gap(6).Wrap().Children(func() {
						keys := make([]string, 0, len(prof.ProtocolCounts))
						for k := range prof.ProtocolCounts {
							keys = append(keys, k)
						}
						sort.Strings(keys)
						for _, k := range keys {
							ui.Textf(c, "%s ×%d", strings.ToUpper(k), prof.ProtocolCounts[k]).FontSize(10.5).TextColor(pal.muted)
						}
					})
				}
			})
		}
	})
}

func (a *App) viewHistory(c *ui.Context, pal palette) {
	ui.Column(c).Fill().AlignItems(ui.Center).Padding(24, 28).Children(func() {
		ui.Column(c).Fill().MaxWidth(760).Gap(16).Children(func() {
			a.renderHistoryContent(c, pal, false)
		})
	})
}

func (a *App) renderHistoryContent(c *ui.Context, pal palette, inModal bool) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, "试线记录").FontSize(16).Bold().TextColor(pal.text)
			ui.Text(c, "自动保留最近 40 次试线快照，支持随时导出 Markdown 或 JSON").FontSize(11.5).TextColor(pal.muted)
		})
		if inModal {
			if iconBtn(c, pal, "hist-mod-close", svgClose, "关闭", false) {
				a.showHistoryModal = false
			}
		}
	})

	ui.Scroll(c.Key("hist-scroll")).TrackScroll(&a.histScroll).Grow(1).Gap(8).Padding(2, 0, 6, 0).Children(func() {
		if len(a.history) == 0 {
			ui.Box(c).Padding(40).Center().Children(func() {
				ui.Text(c, "还没有历史记录，先在「选线」试跑一次吧。").FontSize(13).TextColor(pal.muted)
			})
			return
		}

		cardBg := pal.bg
		if !inModal {
			cardBg = pal.surface
		}
		for idx, rec := range a.history {
			r := rec
			expanded := a.expandedHistID == r.ID
			avg := int(math.Round(r.AverageScore()))

			ui.Column(c.Key("hcard-"+r.ID)).Background(cardBg).Border(1, pal.hairline).Radius(12).Padding(12, 14).Gap(8).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(10).Children(func() {
					ui.Column(c).Grow(1).Gap(2).Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
							ui.Text(c, r.ProfileName).FontSize(13.5).Bold().TextColor(pal.text).Ellipsis("…")
							if r.IsPeakHour() {
								pillBadgeWithIcon(c, svgMoon, "晚高峰", pal.amber, pal.amberSoft)
							} else {
								pillBadgeWithIcon(c, svgSun, "闲时", pal.sky, pal.skySoft)
							}
						})
						ui.Textf(c, "%s · %d 条线 · 顺流 %d · 均分 %d",
							r.StartedAt.Local().Format("01-02 15:04"), len(r.Reports), r.HealthyCount(), avg).FontSize(11).TextColor(pal.muted)
					})

					ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
						if softIconButton(c, pal, "hmd-"+r.ID, svgFileText, "MD", "导出 Markdown 报告", false) {
							a.ExportRecordDialog(r, true)
						}
						if softIconButton(c, pal, "hjs-"+r.ID, svgFileCode, "JSON", "导出 JSON 数据", false) {
							a.ExportRecordDialog(r, false)
						}
					})
					ui.Row(c).AlignItems(ui.Center).Gap(3).Children(func() {
						ic := svgChevronDown
						if expanded {
							ic = svgChevronUp
						}
						if iconBtn(c, pal, "hexp-"+r.ID, ic, "展开明细", expanded) {
							if expanded {
								a.expandedHistID = ""
							} else {
								a.expandedHistID = r.ID
							}
						}
						if iconBtn(c, pal, "hdel-"+r.ID, svgTrash, "删除记录", false) {
							next := append([]storage.AuditRunRecord(nil), a.history[:idx]...)
							next = append(next, a.history[idx+1:]...)
							a.history = next
							_ = a.store.SaveHistory(a.history)
						}
					})
				})

				if expanded {
					ui.Box(c).Height(1).Background(pal.hairline)
					reps := append([]struct {
						name  string
						flow  score.FlowKind
						label string
						p50   int64
						sc    int
					}{}, func() []struct {
						name  string
						flow  score.FlowKind
						label string
						p50   int64
						sc    int
					} {
						out := make([]struct {
							name  string
							flow  score.FlowKind
							label string
							p50   int64
							sc    int
						}, len(r.Reports))
						for i, rep := range r.Reports {
							hs := score.BuildHumanSummary(rep)
							out[i] = struct {
								name  string
								flow  score.FlowKind
								label string
								p50   int64
								sc    int
							}{rep.NodeName, hs.Flow, hs.FlowLabel, rep.Connectivity.P50Ms, rep.OverallScore}
						}
						sort.Slice(out, func(i, j int) bool { return out[i].sc > out[j].sc })
						return out
					}()...)
					for _, row := range reps {
						fc, _ := pal.flowColor(row.flow)
						ui.Row(c).AlignItems(ui.Center).Gap(8).Padding(2, 0).Children(func() {
							ui.Text(c, row.name).Grow(1).FontSize(11.5).FontWeight(500).TextColor(pal.text).Ellipsis("…")
							ui.Text(c, row.label).FontSize(11).FontWeight(600).TextColor(fc)
							ui.Textf(c, "%dms", row.p50).Width(52).FontSize(11).TextColor(pal.muted).TextAlign(ui.End)
						})
					}
				}
			})
		}
	})
}

func (a *App) viewSettings(c *ui.Context, pal palette) {
	ui.Column(c).Fill().AlignItems(ui.Center).Padding(24, 28).Children(func() {
		ui.Column(c).Fill().MaxWidth(680).Gap(16).Children(func() {
			a.renderSettingsContent(c, pal, false)
		})
	})
}

func (a *App) renderSettingsContent(c *ui.Context, pal palette, inModal bool) {
	ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
		ui.Column(c).Gap(2).Children(func() {
			ui.Text(c, "偏好与试线参数").FontSize(16).Bold().TextColor(pal.text)
			ui.Text(c, "按需微调外观、试线深度项与并发强度").FontSize(11.5).TextColor(pal.muted)
		})
		if inModal {
			if iconBtn(c, pal, "set-mod-close", svgClose, "关闭", false) {
				a.showSettingsModal = false
			}
		}
	})

	cardBg := pal.bg
	if !inModal {
		cardBg = pal.surface
	}

	ui.Scroll(c.Key("set-scroll")).TrackScroll(&a.settingsScroll).Grow(1).Gap(14).Padding(2, 4, 12, 0).Children(func() {
		// Theme
		ui.Row(c).Background(cardBg).Border(1, pal.hairline).Radius(12).Padding(12, 14).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Icon(c, svgSunMoon).Width(15).Height(15).TextColor(pal.muted)
				ui.Text(c, "外观主题").FontSize(12.5).FontWeight(600).TextColor(pal.text)
			})
			if ui.Segmented(c.Key("set-theme"), &a.themeIdx, "跟随系统", "浅色", "深色").Changed() {
				a.saveSettings()
			}
		})

		// Background residency & menu bar behavior
		ui.Column(c).Background(cardBg).Border(1, pal.hairline).Radius(12).Padding(14).Gap(10).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, svgLayers).Width(13.5).Height(13.5).TextColor(pal.muted)
				ui.Text(c, "后台与菜单栏").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
			})
			if switchRow(c, pal, "sw-keep-bg", "关闭窗口时常驻菜单栏", "点击关闭按钮时收起到顶部菜单栏，后台「守线」不中断；按 ⌘Q 或从菜单栏退出", &a.keepInBackground) {
				a.saveSettings()
			}
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(12).Padding(2, 0).Children(func() {
				ui.Column(c).Grow(1).Gap(1.5).Children(func() {
					ui.Text(c, "持续守线检查项").FontSize(12.5).FontWeight(600).TextColor(pal.text)
					ui.Textf(c, "当前：%s（不含并发承压）", a.monitorChecksSummary()).FontSize(11).TextColor(pal.muted)
				})
				if softIconButton(c, pal, "set-open-mon-checks", svgSliders, "配置", "配置持续守线检查项", false) {
					a.showSettingsModal = false
					a.showMonChecksModal = true
				}
			})
		})

		// Core probe toggles
		ui.Column(c).Background(cardBg).Border(1, pal.hairline).Radius(12).Padding(14).Gap(10).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, svgSliders).Width(13.5).Height(13.5).TextColor(pal.muted)
				ui.Text(c, "试线检测项").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
			})
			if switchRow(c, pal, "sw-rt", "持续上行与实时推流", "抓「刷网页快但视频会议/推流卡死」的假健康线路", &a.probeConfig.EnableRealtimeMedia) {
				a.saveSettings()
			}
			if switchRow(c, pal, "sw-exit", "出口纯净度与人机验证", "识别原生家宽 / 商用 / 机房 IP 及验证码摩擦", &a.probeConfig.EnableExitQuality) {
				a.saveSettings()
			}
			if switchRow(c, pal, "sw-svc", "AI 与常用服务可达性", "探活 OpenAI / Claude / Gemini / GitHub / YouTube", &a.probeConfig.EnableServices) {
				a.saveSettings()
			}
			if switchRow(c, pal, "sw-udp", "UDP 转发与 NAT 类型", "验证音视频与实时语音所需的 UDP 通道", &a.probeConfig.EnableUDP) {
				a.saveSettings()
			}
			if switchRow(c, pal, "sw-dns", "远端 DNS 防污染", "排查劫持与解析异常", &a.probeConfig.EnableDNS) {
				a.saveSettings()
			}
			if switchRow(c, pal, "sw-v6", "IPv6 静默黑洞检查", "识别返回 AAAA 但 IPv6 静默超时的回退陷阱", &a.probeConfig.EnableIPv6) {
				a.saveSettings()
			}
			if switchRow(c, pal, "sw-mtu", "双向 MTU / 上行大包", "验证 32KB 下行与 ≥1.5KB 上行大包/PQ-TLS 黑洞", &a.probeConfig.EnableMTU) {
				a.saveSettings()
			}
		})

		// Fine-tuning sliders
		ui.Column(c).Background(cardBg).Border(1, pal.hairline).Radius(12).Padding(14).Gap(10).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
				ui.Icon(c, svgGauge).Width(13.5).Height(13.5).TextColor(pal.muted)
				ui.Text(c, "探测强度微调").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
			})
			conc := float64(a.probeConfig.Concurrency)
			if sliderRow(c, pal, "s-conc", "同时试线并发数", "过高可能受本地出口或节点服务商并发限制", &conc, 1, 12, 1, fmt.Sprintf("%d 条", int(conc))) {
				a.probeConfig.Concurrency = int(conc)
				a.saveSettings()
			}
			rounds := float64(a.probeConfig.Rounds)
			if sliderRow(c, pal, "s-rnd", "多源握手轮次", "轮转多目标计算稳定延迟与抖动", &rounds, 3, 20, 1, fmt.Sprintf("%d 轮", int(rounds))) {
				a.probeConfig.Rounds = int(rounds)
				a.saveSettings()
			}
			lcSec := float64(a.probeConfig.LongConnDurationSec)
			lcLbl := "跳过"
			if int(lcSec) > 0 {
				lcLbl = fmt.Sprintf("%d 秒", int(lcSec))
			}
			if sliderRow(c, pal, "s-lc", "静默保活时长", "活跃心跳 + 静默等待 + 原连接恢复", &lcSec, 0, 60, 5, lcLbl) {
				a.probeConfig.LongConnDurationSec = int(lcSec)
				a.saveSettings()
			}
			tout := float64(a.probeConfig.TimeoutMs / 1000)
			if sliderRow(c, pal, "s-tout", "单次超时上限", "握手与业务探活的等待阈值", &tout, 3, 20, 1, fmt.Sprintf("%d 秒", int(tout))) {
				a.probeConfig.TimeoutMs = int(tout) * 1000
				a.saveSettings()
			}
		})

		// Quiet runtime network note + Kubai Icons credit
		ui.Column(c).Gap(5).Padding(2, 4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Icon(c, svgShieldCheck).Width(13).Height(13).TextColor(pal.green)
				envTxt := "内置 mihomo v1.19.29 直连出网"
				if a.envInfo.BypassingTun {
					envTxt = fmt.Sprintf("直连物理网卡 %s · 已自动绕过 %s", a.envInfo.PhysicalInterface, a.envInfo.DetectedTun)
				} else if a.envInfo.PhysicalInterface != "" {
					envTxt = fmt.Sprintf("直连物理网卡 %s · 内置 mihomo v1.19.29", a.envInfo.PhysicalInterface)
				}
				ui.Text(c, envTxt).FontSize(11).TextColor(pal.muted)
			})
			ui.Row(c).AlignItems(ui.Center).Gap(7).Children(func() {
				ui.Icon(c, svgSparkles).Width(13).Height(13).TextColor(pal.muted)
				ui.Text(c, "图标致谢：Kubai Icons (github.com/kubai087/kubai-icons) · MIT License").FontSize(11).TextColor(pal.muted)
			})
		})
	})
}

func (a *App) viewModals(c *ui.Context, pal palette) {
	// 1. Low-Frequency Sources Drawer Modal (+ 线路)
	ui.Modal(c.Key("modal-sources"), &a.showSourcesModal, func() {
		ui.Column(c).Width(560).Height(480).Gap(14).Children(func() {
			a.renderSourcesContent(c, pal, true)
		})
	})

	// 2. Low-Frequency History Modal (记录)
	ui.Modal(c.Key("modal-history"), &a.showHistoryModal, func() {
		ui.Column(c).Width(600).Height(500).Gap(14).Children(func() {
			a.renderHistoryContent(c, pal, true)
		})
	})

	// 3. Low-Frequency Settings Modal (设置)
	ui.Modal(c.Key("modal-settings"), &a.showSettingsModal, func() {
		ui.Column(c).Width(540).Height(540).Gap(14).Children(func() {
			a.renderSettingsContent(c, pal, true)
		})
	})

	// 4. Subscription URL Modal
	ui.Modal(c.Key("modal-sub"), &a.showSubModal, func() {
		ui.Column(c).Width(460).Gap(12).Children(func() {
			ui.Text(c, "从订阅链接导入").FontSize(15.5).Bold().TextColor(pal.text)
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "订阅 URL（支持 Clash YAML 与 Base64）").FontSize(11.5).TextColor(pal.muted)
				ui.TextInput(c.Key("sub-url"), &a.subURLInput).Placeholder("https://example.com/subscribe?token=...").AutoFocus()
			})
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "备注名称（可选）").FontSize(11.5).TextColor(pal.muted)
				ui.TextInput(c.Key("sub-name"), &a.subNameInput).Placeholder("例如：主力订阅")
			})
			ui.Column(c).Gap(4).Children(func() {
				ui.Text(c, "User-Agent").FontSize(11.5).TextColor(pal.muted)
				ui.TextInput(c.Key("sub-ua"), &a.subUAInput)
			})
			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				if ui.Button(c.Key("sub-cancel"), "取消").Clicked() {
					a.showSubModal = false
				}
				if ui.PrimaryButton(c.Key("sub-ok"), "拉取并加入").Disabled(strings.TrimSpace(a.subURLInput) == "").Clicked() {
					url := strings.TrimSpace(a.subURLInput)
					name := strings.TrimSpace(a.subNameInput)
					ua := strings.TrimSpace(a.subUAInput)
					a.showSubModal = false
					a.subURLInput = ""
					a.subNameInput = ""
					a.ImportSubscriptionAsync(url, name, ua)
				}
			})
		})
	})

	// 5. Paste Raw YAML Modal
	ui.Modal(c.Key("modal-paste"), &a.showPasteModal, func() {
		ui.Column(c).Width(540).Gap(12).Children(func() {
			ui.Text(c, "粘贴 Clash / mihomo YAML 或节点链接").FontSize(15.5).Bold().TextColor(pal.text)
			ui.TextInput(c.Key("paste-name"), &a.pasteNameInput).Placeholder("配置名称")
			ui.TextArea(c.Key("paste-yaml"), &a.pasteYAMLInput).Lines(10, 14).Placeholder("proxies:\n  - name: \"新加坡 01\"\n    type: anytls\n    server: ...\n    port: 443").AutoFocus()
			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				if ui.Button(c.Key("paste-cancel"), "取消").Clicked() {
					a.showPasteModal = false
				}
				if ui.PrimaryButton(c.Key("paste-ok"), "解析并加入").Disabled(strings.TrimSpace(a.pasteYAMLInput) == "").Clicked() {
					raw := a.pasteYAMLInput
					name := a.pasteNameInput
					a.showPasteModal = false
					a.pasteYAMLInput = ""
					if err := a.ImportYAML(name, raw); err != nil {
						a.notify("解析失败: " + err.Error())
					} else {
						a.activePage = "workbench"
						if p := a.ActiveProfile(); p != nil {
							a.notify(fmt.Sprintf("已加入「%s」（%d 条线路）", p.Name, len(p.Nodes)))
						}
					}
				}
			})
		})
	})

	// 6. Watch Scope Picker Modal (挑几条线放后台守)
	ui.Modal(c.Key("modal-mon-scope"), &a.showMonScopeModal, func() {
		allPool := a.AllPoolNodes()
		if len(allPool) == 0 {
			a.showMonScopeModal = false
			return
		}
		sources := a.SourceCounts()
		regions := a.RegionCounts(allPool)
		ui.Column(c).Width(560).Height(500).Gap(10).Children(func() {
			validCnt := a.validMonitorSelectedCount(allPool)
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
				lbl := fmt.Sprintf("挑几条线放后台守（当前：全部 %d 条）", len(allPool))
				if validCnt > 0 {
					lbl = fmt.Sprintf("已选 %d 条线（自动记住，下次免重选）", validCnt)
				}
				ui.Text(c, lbl).FontSize(15).Bold().TextColor(pal.text)
				if validCnt > 0 {
					if outlinedIconBtn(c, pal, "mscope-clear", svgTrash, "清空已选线路", false, false) {
						a.monSelectedKeys = make(map[string]bool)
						a.monScopeSelectedOnly = false
						a.saveSettings()
					}
				}
			})
			ui.SearchField(c.Key("mscope-search"), &a.monScopeSearch).Placeholder("搜地区、线路名或来源…")

			if len(sources) > 1 {
				ui.Row(c).Gap(4).Wrap().Children(func() {
					if ghostChip(c, pal, "ms-src-all", "全部来源", a.monScopeSourceFlt == "") {
						a.monScopeSourceFlt = ""
					}
					for _, sc := range sources {
						sid := sc.ProfileID
						if ghostChip(c, pal, "ms-src-"+sid, shortSourceName(sc.ProfileName), a.monScopeSourceFlt == sid) {
							if a.monScopeSourceFlt == sid {
								a.monScopeSourceFlt = ""
							} else {
								a.monScopeSourceFlt = sid
							}
						}
					}
				})
			}
			if len(regions) > 0 {
				ui.Row(c).Gap(4).Wrap().Children(func() {
					if ghostChip(c, pal, "ms-reg-all", "全部地区", a.monScopeRegionFlt == "") {
						a.monScopeRegionFlt = ""
					}
					maxR := len(regions)
					if maxR > 6 {
						maxR = 6
					}
					for _, rc := range regions[:maxR] {
						code := rc.Code
						if ghostChip(c, pal, "ms-reg-"+code, regionLabel(code), a.monScopeRegionFlt == code) {
							if a.monScopeRegionFlt == code {
								a.monScopeRegionFlt = ""
							} else {
								a.monScopeRegionFlt = code
							}
						}
					}
				})
			}

			matched := a.poolNodesMatchingQuery(a.monScopeSearch, a.monScopeSourceFlt, a.monScopeRegionFlt)
			displayNodes := matched
			if a.monScopeSelectedOnly {
				filteredSel := make([]PoolNode, 0, len(matched))
				for _, pn := range matched {
					if a.monSelectedKeys[pn.Key] {
						filteredSel = append(filteredSel, pn)
					}
				}
				displayNodes = filteredSel
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				if ui.Button(c.Key("mscope-sel-flt"), fmt.Sprintf("全选当前 (%d)", len(matched))).Disabled(len(matched) == 0).Clicked() {
					for _, pn := range matched {
						a.monSelectedKeys[pn.Key] = true
					}
					a.saveSettings()
				}
				if ui.Button(c.Key("mscope-only-flt"), "仅选当前").Disabled(len(matched) == 0).Clicked() {
					a.monSelectedKeys = make(map[string]bool, len(matched))
					for _, pn := range matched {
						a.monSelectedKeys[pn.Key] = true
					}
					a.saveSettings()
				}
				if validCnt > 0 {
					if ghostChip(c, pal, "mscope-sel-only", fmt.Sprintf("仅看已选 (%d)", validCnt), a.monScopeSelectedOnly) {
						a.monScopeSelectedOnly = !a.monScopeSelectedOnly
					}
				}
			})

			ui.Scroll(c.Key("mscope-scroll")).TrackScroll(&a.scopeListScroll).Grow(1).Gap(4).Children(func() {
				for _, pn := range displayNodes {
					item := pn
					checked := a.monSelectedKeys[item.Key]
					lbl := item.Node.Name
					if len(sources) > 1 {
						lbl = fmt.Sprintf("[%s] %s", shortSourceName(item.ProfileName), item.Node.Name)
					}
					if ui.Checkbox(c.Key("mchk-"+item.Key), &checked, lbl).Changed() {
						if checked {
							a.monSelectedKeys[item.Key] = true
						} else {
							delete(a.monSelectedKeys, item.Key)
						}
						a.saveSettings()
					}
				}
			})

			ui.Row(c).Justify(ui.End).Gap(8).Children(func() {
				if ui.PrimaryButton(c.Key("mscope-done"), "确定").Clicked() {
					a.showMonScopeModal = false
				}
			})
		})
	})

	// 7. Continuous Monitor Check Options Modal (守线检查项)
	ui.Modal(c.Key("modal-mon-checks"), &a.showMonChecksModal, func() {
		ui.Column(c).Width(560).Height(560).Gap(12).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(10).Children(func() {
				ui.Column(c).Gap(2).Children(func() {
					ui.Text(c, "守线检查项").FontSize(16).Bold().TextColor(pal.text)
					ui.Text(c, "自定义持续监测要执行的项目（已剔除并发承压）；运行中修改也会实时生效").FontSize(11.5).TextColor(pal.muted)
				})
				if iconBtn(c, pal, "mchk-mod-close", svgClose, "关闭", false) {
					a.showMonChecksModal = false
				}
			})

			// Quick presets
			ui.Row(c).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
				ui.Text(c, "快捷预设：").FontSize(11.5).TextColor(pal.muted)
				if ghostChip(c, pal, "mpreset-lite", "轻量默认", a.monChecks.EnabledDeepCount() == 0 && a.monChecks.RetryOnStall && a.monChecks.ExitIPDrift) {
					a.monChecks = types.DefaultMonitorChecks()
					a.ApplyMonitorChecks()
				}
				mediaPresetOn := a.monChecks.RealtimeMedia && a.monChecks.LongConn && a.monChecks.UDP && a.monChecks.EnabledDeepCount() == 3
				if ghostChip(c, pal, "mpreset-media", "音视频防卡", mediaPresetOn) {
					d := types.DefaultMonitorChecks()
					d.RealtimeMedia = true
					d.LongConn = true
					d.UDP = true
					a.monChecks = d
					a.ApplyMonitorChecks()
				}
				allPresetOn := a.monChecks.EnabledDeepCount() == 9
				if ghostChip(c, pal, "mpreset-all", "全项深度", allPresetOn) {
					d := types.DefaultMonitorChecks()
					d.RealtimeMedia = true
					d.LongConn = true
					d.StallBlackhole = true
					d.UDP = true
					d.DNS = true
					d.IPv6 = true
					d.MTU = true
					d.ExitQuality = true
					d.Services = true
					a.monChecks = d
					a.ApplyMonitorChecks()
				}
			})

			ui.Scroll(c.Key("mchk-scroll")).TrackScroll(&a.monChecksScroll).Grow(1).Gap(12).Padding(2, 4, 8, 0).Children(func() {
				// Group 1: Lightweight baseline
				ui.Column(c).Background(pal.bg).Radius(12).Padding(14).Gap(10).Children(func() {
					ui.Text(c, "基础探活（每轮执行）").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
					ui.Row(c).AlignItems(ui.Center).Gap(10).Padding(2, 0).Children(func() {
						ui.Box(c).Width(7).Height(7).Radius(3.5).Background(pal.green)
						ui.Column(c).Grow(1).Gap(1.5).Children(func() {
							ui.Text(c, "多源 HTTPS / TLS 轮转探活").FontSize(12.5).FontWeight(600).TextColor(pal.text)
							ui.Text(c, "核心必开：轮转 Google / GitHub / OpenAI / Claude 计算在线率、延迟与抖动").FontSize(11).TextColor(pal.muted)
						})
						pillBadge(c, "必开", pal.green, pal.greenSoft)
					})
					if switchRow(c, pal, "msw-retry", "首连失败/卡顿即时重试验证", "超时或 ≥ 2.5s 卡顿时立刻补发 1 次，识别疑似黑洞/僵尸复用", &a.monChecks.RetryOnStall) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-drift", "出口 IP 漂移检查", "每 10 轮低频核对出口 IPv4，捕捉中转切换或出口漂移", &a.monChecks.ExitIPDrift) {
						a.ApplyMonitorChecks()
					}
				})

				// Group 2: Optional periodic deep checks (no Burst!)
				ui.Column(c).Background(pal.bg).Radius(12).Padding(14).Gap(10).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Justify(ui.SpaceBetween).Gap(8).Children(func() {
						ui.Column(c).Gap(1.5).Children(func() {
							ui.Text(c, "深度专项检查（按轮次周期执行）").FontSize(11.5).FontWeight(700).TextColor(pal.muted)
							ui.Text(c, "第 1 轮立即测一次，之后按设定频次在可达节点上执行").FontSize(10.5).TextColor(pal.muted)
						})
						ui.Row(c).Background(pal.surface).Border(1, pal.hairline).Radius(8).Padding(2, 3).Gap(2).Children(func() {
							for _, opt := range []struct {
								n   int
								lbl string
							}{
								{1, "每轮"},
								{5, "每5轮"},
								{10, "每10轮"},
								{20, "每20轮"},
							} {
								nVal := opt.n
								if ghostChip(c, pal, fmt.Sprintf("mdeep-n-%d", nVal), opt.lbl, a.monChecks.DeepCheckEveryN == nVal) {
									a.monChecks.DeepCheckEveryN = nVal
									a.ApplyMonitorChecks()
								}
							}
						})
					})

					if switchRow(c, pal, "msw-rt", "持续上行与实时推流", "512KB→1.5MB 持续上行、Bufferbloat 与 1196B 实时 UDP 媒体流", &a.monChecks.RealtimeMedia) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-lc", "长连接静默保活", "活跃心跳 + 静默等待 + 原连接恢复，捕捉 NAT/AnyTLS 静默断流", &a.monChecks.LongConn) {
						a.ApplyMonitorChecks()
					}
					if a.monChecks.LongConn {
						lcSec := float64(a.monChecks.LongConnDurationSec)
						if sliderRow(c, pal, "msw-lc-sec", "静默保活时长", "每次深度轮次中长连接保持与静默等待的总时长", &lcSec, 10, 45, 5, fmt.Sprintf("%d 秒", int(lcSec))) {
							a.monChecks.LongConnDurationSec = int(lcSec)
							a.ApplyMonitorChecks()
						}
					}
					if switchRow(c, pal, "msw-bh", "连接池僵尸复用与冷域名黑洞", "跨 12s 静默连接池复用 + 冷域名首开/二开对比（不含并发承压）", &a.monChecks.StallBlackhole) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-udp", "UDP 转发与 NAT 类型", "验证音视频与实时语音所需的 UDP 通道", &a.monChecks.UDP) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-dns", "远端 DNS 防污染", "排查解析劫持与异常", &a.monChecks.DNS) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-v6", "IPv6 静默黑洞检查", "识别返回 AAAA 但 IPv6 静默超时的回退陷阱", &a.monChecks.IPv6) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-mtu", "双向 MTU / 上行大包", "验证 32KB 下行与 ≥1.5KB 上行大包/PQ-TLS 黑洞", &a.monChecks.MTU) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-exit", "出口纯净度与人机验证", "识别原生家宽 / 商用 / 机房 IP 及验证码摩擦", &a.monChecks.ExitQuality) {
						a.ApplyMonitorChecks()
					}
					if switchRow(c, pal, "msw-svc", "AI 与常用服务可达性", "探活 OpenAI / Claude / Gemini / GitHub / YouTube / Netflix", &a.monChecks.Services) {
						a.ApplyMonitorChecks()
					}
				})
			})

			ui.Row(c).Justify(ui.SpaceBetween).AlignItems(ui.Center).Children(func() {
				ui.Textf(c, "已启用：%s", a.monitorChecksSummary()).FontSize(11.5).TextColor(pal.muted)
				if ui.PrimaryButton(c.Key("mchk-done"), "完成").Clicked() {
					a.showMonChecksModal = false
				}
			})
		})
	})
}

func sliderRow(c *ui.Context, pal palette, key, title, sub string, val *float64, lo, hi, step float64, display string) bool {
	changed := false
	ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Column(c).Grow(3).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(pal.text)
			ui.Text(c, sub).FontSize(11).TextColor(pal.muted)
		})
		if ui.StepSlider(c.Key(key), val, lo, hi, step).Grow(2).Changed() {
			changed = true
		}
		ui.Text(c, display).Width(56).FontSize(12).Bold().TextColor(pal.accent).TextAlign(ui.End)
	})
	return changed
}

func switchRow(c *ui.Context, pal palette, key, title, sub string, on *bool) bool {
	changed := false
	ui.Row(c).AlignItems(ui.Center).Gap(12).Padding(2, 0).Children(func() {
		ui.Column(c).Grow(1).Gap(1.5).Children(func() {
			ui.Text(c, title).FontSize(12.5).FontWeight(600).TextColor(pal.text)
			ui.Text(c, sub).FontSize(11).TextColor(pal.muted)
		})
		if ui.Switch(c.Key(key), on).Label(title).Changed() {
			changed = true
		}
	})
	return changed
}

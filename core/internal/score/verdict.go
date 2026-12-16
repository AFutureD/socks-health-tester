package score

import (
	"fmt"
	"strings"

	"github.com/proxypulse/healthcore/internal/types"
)

// FlowKind characterizes the living fluid signature of a proxy route.
type FlowKind string

const (
	FlowSmooth FlowKind = "smooth" // 一路顺流
	FlowNarrow FlowKind = "narrow" // 细水还行，大流会堵
	FlowChoppy FlowKind = "choppy" // 水势不稳
	FlowBroken FlowKind = "broken" // 一停就断流
	FlowDead   FlowKind = "dead"   // 此路不通
)

// ScenarioVerdict translates low-level network telemetry into a plain-language
// user-facing capability assessment for one real-world usage scenario.
type ScenarioVerdict struct {
	ID         string // "web" | "ai" | "ssh" | "media"
	Title      string // e.g. "刷网页"
	Level      string // "good" | "warn" | "bad" | "untested"
	StatusText string // e.g. "干脆" | "勉强" | "会卡死" | "未测"
	Reason     string // short plain-Chinese explanation
}

// FeelMetric represents one intuitive tactile dimension instead of raw numeric tables.
type FeelMetric struct {
	Label  string // e.g. "响应干脆度"
	Anchor string // e.g. "干脆利落" | "一推就堵" | "稳如磐石"
	Detail string // concise factual proof, e.g. "92ms · 抖动 ±8ms"
	Level  string // "good" | "warn" | "bad" | "untested"
	Pct    int    // 0..100 visual fullness
}

// HumanSummary provides an intuitive, living verdict for a node report.
type HumanSummary struct {
	Flow          FlowKind
	FlowLabel     string // e.g. "一路顺流"
	Headline      string // vivid 1-sentence human judgment
	Subline       string // warm supporting explanation
	ShortTakeaway string // compact phrase for list rows
	TopIssue      string // primary bottleneck in plain language (empty if none)
	Scenarios     []ScenarioVerdict
	Feels         []FeelMetric
}

// BuildHumanSummary translates a NodeHealthReport into intuitive Flow-language conclusions.
func BuildHumanSummary(r types.NodeHealthReport) HumanSummary {
	web := assessWebScenario(r)
	ai := assessAIScenario(r)
	ssh := assessSSHScenario(r)
	media := assessMediaScenario(r)
	scenarios := []ScenarioVerdict{web, ai, ssh, media}
	feels := buildFeelMetrics(r)

	topIssue := ""
	switch {
	case !r.GatePassed && len(r.GateFailureReasons) > 0:
		if r.Connectivity.Successes == 0 {
			topIssue = "线路无法连通"
		} else if r.Protocol.DNS.Poisoned {
			topIssue = "远端 DNS 疑似被污染"
		} else if r.Connectivity.TLSErrorCount >= 2 {
			topIssue = "握手频繁超时或断连"
		} else {
			topIssue = "丢包或超时严重"
		}
	case r.RealtimeMedia.Tested && r.RealtimeMedia.Uplink.Tested && (r.RealtimeMedia.Uplink.Stalled || !r.RealtimeMedia.Uplink.SustainedOK):
		topIssue = "持续上行堵死，开视频会或远程桌面会卡住"
	case r.RealtimeMedia.Tested && r.RealtimeMedia.UDPPacing.Tested && r.Protocol.UDP.Supported && !r.RealtimeMedia.UDPPacing.LargeMTUOK:
		topIssue = "视频大包丢帧严重，实时画面易冻结"
	case r.StallBlackhole.PoolRetryRecovered > 0 || r.StallBlackhole.PoolReuseFailures > 0:
		topIssue = "闲置后首开容易发愣，刷新一下才醒"
	case r.LongConnection.Tested && r.LongConnection.IdleTested && !r.LongConnection.IdleSurvived:
		topIssue = "停手十几秒就会静默断流，SSH 易掉线"
	case r.RealtimeMedia.Tested && r.RealtimeMedia.SuspectedUoTBloat:
		topIssue = fmt.Sprintf("实时 UDP 推流延迟放大 %.1f×，画面容易粘滞", r.RealtimeMedia.UDPPacing.LatencyRatio)
	case r.RealtimeMedia.Tested && r.RealtimeMedia.Uplink.BufferbloatMs >= 160:
		topIssue = fmt.Sprintf("一上传延迟就暴涨 +%dms", r.RealtimeMedia.Uplink.BufferbloatMs)
	case r.Connectivity.JitterMs >= 150:
		topIssue = fmt.Sprintf("延迟起伏偏大（±%dms），体感忽快忽慢", r.Connectivity.JitterMs)
	case r.Connectivity.P95Ms >= 1000:
		topIssue = fmt.Sprintf("尾延迟偏高（%dms），偶尔会转圈", r.Connectivity.P95Ms)
	case r.ExitQuality.Tested && r.ExitQuality.CaptchaCheck.FrictionLevel == "high":
		topIssue = "出口容易频繁弹人机验证"
	}

	flow := classifyFlow(r)
	flowLabel := FlowDisplayLabel(flow)

	headline, subline, shortTake := buildNarrative(r, flow, topIssue, web, ai, ssh, media)

	return HumanSummary{
		Flow:          flow,
		FlowLabel:     flowLabel,
		Headline:      headline,
		Subline:       subline,
		ShortTakeaway: shortTake,
		TopIssue:      topIssue,
		Scenarios:     scenarios,
		Feels:         feels,
	}
}

func FlowDisplayLabel(f FlowKind) string {
	switch f {
	case FlowSmooth:
		return "一路顺流"
	case FlowNarrow:
		return "细水还行，大流会堵"
	case FlowBroken:
		return "一停就断流"
	case FlowChoppy:
		return "水势不稳"
	default:
		return "此路不通"
	}
}

func classifyFlow(r types.NodeHealthReport) FlowKind {
	if !r.GatePassed || r.Connectivity.Successes == 0 {
		return FlowDead
	}
	// Check idle disconnect / blackhole first if severe
	if (r.LongConnection.Tested && r.LongConnection.IdleTested && !r.LongConnection.IdleSurvived) ||
		r.StallBlackhole.PoolReuseFailures > 0 || r.StallBlackhole.PoolRetryRecovered > 0 {
		return FlowBroken
	}
	// Check narrow uplink / UoT congestion ("fake healthy")
	if r.RealtimeMedia.Tested {
		if (r.RealtimeMedia.Uplink.Tested && (r.RealtimeMedia.Uplink.Stalled || !r.RealtimeMedia.Uplink.SustainedOK)) ||
			(r.RealtimeMedia.UDPPacing.Tested && r.Protocol.UDP.Supported && !r.RealtimeMedia.UDPPacing.LargeMTUOK) ||
			r.RealtimeMedia.SuspectedUoTBloat || r.RealtimeMedia.Uplink.BufferbloatMs >= 150 {
			return FlowNarrow
		}
	}
	// Check jitter / tail latency spikes / degraded
	if r.Connectivity.Failures > 0 || r.Connectivity.JitterMs >= 110 || r.Connectivity.P95Ms >= 850 || r.Status == types.StatusDegraded {
		return FlowChoppy
	}
	if r.Status == types.StatusUnhealthy {
		return FlowDead
	}
	return FlowSmooth
}

func buildNarrative(r types.NodeHealthReport, flow FlowKind, topIssue string, web, ai, ssh, media ScenarioVerdict) (headline, subline, shortTake string) {
	switch flow {
	case FlowDead:
		if r.Protocol.DNS.Poisoned {
			return "出口 DNS 疑似被污染，不建议继续用。",
				"基础连接虽有响应，但解析结果异常，存在劫持风险。",
				"DNS 异常 · 不推荐"
		}
		return "这条线现在走不通，先换别的吧。",
			"多源握手频繁超时或丢包严重，日常使用会直接卡断。",
			"无法连通 · 先避开"

	case FlowSmooth:
		if media.Level == "good" && ssh.Level == "good" {
			return "闭眼当主力，什么场景都稳。",
				"反应干脆、久放不断，连视频会议和远程桌面都很顺滑。",
				"刷网页干脆 · 音视频丝滑"
		}
		if ai.Level == "bad" || ai.Level == "warn" {
			return "通道本身很顺，只是 AI 出口略挑剔。",
				"日常网页与基础传输都很干脆，但访问部分 AI 服务可能受地区或验证影响。",
				"线路很顺 · AI 出口略受限"
		}
		if r.RealtimeMedia.Tested && media.Level == "good" {
			return "一路顺流，日常和推流都能扛。",
				"响应干脆、持续上行充裕，没有明显拥塞与尾延迟尖刺。",
				"顺流主力 · 上下都畅快"
		}
		return "轻快顺滑，适合日常主力使用。",
			"多源响应干脆且抖动极低；若要开视频会，可跑一次全面试线确认上行承压。",
			"轻快顺滑 · 日常主力"

	case FlowNarrow:
		if web.Level == "good" {
			return "刷网页挺快，但一开视频会就露馅。",
				"日常轻请求和文字聊天很舒服；可一旦持续上传或共享屏幕，通道就会收窄发堵。",
				"网页快 · 一推流就堵"
		}
		return "通道偏窄，大流量上行容易堵死。",
			topIssue + "，不建议用于视频会议、远程桌面或大文件上传。",
			"上行受限 · 仅宜轻浏览"

	case FlowBroken:
		if r.StallBlackhole.PoolRetryRecovered > 0 || r.StallBlackhole.PoolReuseFailures > 0 {
			return "放一会儿就会“睡着”，首开容易转圈。",
				"连续点击时挺快，但闲置十几秒再复用连接常会卡死，刷新一下才醒过来。",
				"闲置易发愣 · 刷新才醒"
		}
		return "停手一会儿就断流，挂不住长连接。",
			"短请求没问题，但静默十几秒后原连接容易断开，SSH 和终端会话经常掉线。",
			"一停就断流 · SSH 易掉"

	default: // FlowChoppy
		if r.Connectivity.JitterMs >= 150 {
			return "快的时候飞快，但时不时会抖一下。",
				fmt.Sprintf("延迟起伏达到 ±%dms，浏览或输入偶有发愣，更适合做备用线。", r.Connectivity.JitterMs),
				"时快时慢 · 适合备用"
		}
		if topIssue != "" {
			return "整体能用，但水势不够平。",
				topIssue + "，日常应急可以，长时间主力略折腾。",
				"略有波动 · 可作备用"
		}
		return "基本可用，表现中规中矩。",
			"能够满足日常上网，但在稳定性或出口纯净度上还有更好选择。",
			"常规可用 · 适合备用"
	}
}

func buildFeelMetrics(r types.NodeHealthReport) []FeelMetric {
	// 1. 响应干脆度
	resp := FeelMetric{Label: "响应干脆度", Level: "untested", Anchor: "未测", Pct: 0}
	if r.Connectivity.Attempts > 0 {
		if r.Connectivity.Successes == 0 {
			resp.Level, resp.Anchor, resp.Pct = "bad", "完全无响应", 6
			resp.Detail = "握手全部超时"
		} else {
			p50, p95, jit := r.Connectivity.P50Ms, r.Connectivity.P95Ms, r.Connectivity.JitterMs
			resp.Detail = fmt.Sprintf("%dms · 抖动 ±%dms", p50, jit)
			switch {
			case r.Connectivity.Failures == 0 && p95 < 420 && jit < 60:
				resp.Level, resp.Anchor, resp.Pct = "good", "干脆利落", clampPct(100-int(p50/7)-int(jit/3), 76, 98)
			case r.Connectivity.Failures == 0 && p95 < 850 && jit < 130:
				resp.Level, resp.Anchor, resp.Pct = "good", "轻快平稳", clampPct(86-int(p95/25), 62, 84)
			case p95 < 1400:
				resp.Level, resp.Anchor, resp.Pct = "warn", "偶尔发愣", clampPct(58-int(jit/8), 34, 58)
			default:
				resp.Level, resp.Anchor, resp.Pct = "bad", "拖沓易转圈", 18
			}
		}
	}

	// 2. 上行承压感
	up := FeelMetric{Label: "上行承压感", Level: "untested", Anchor: "快速未测", Detail: "切「全面」可摸底上行", Pct: 0}
	if r.RealtimeMedia.Tested && r.RealtimeMedia.Uplink.Tested {
		u := r.RealtimeMedia.Uplink
		switch {
		case u.Stalled || !u.SustainedOK:
			up.Level, up.Anchor, up.Pct = "bad", "一推就堵", 14
			if u.SmallOK {
				up.Detail = fmt.Sprintf("512KB %.1fM · 1.5MB 超时", u.SmallMbps)
			} else {
				up.Detail = "持续上行超时中断"
			}
		case r.RealtimeMedia.SuspectedUoTBloat || u.BufferbloatMs >= 150:
			up.Level, up.Anchor, up.Pct = "warn", "负载发紧", 42
			if r.RealtimeMedia.SuspectedUoTBloat {
				up.Detail = fmt.Sprintf("%.1f Mbps · UDP 放大 %.1f×", u.SustainedMbps, r.RealtimeMedia.UDPPacing.LatencyRatio)
			} else {
				up.Detail = fmt.Sprintf("%.1f Mbps · 膨胀 +%dms", u.SustainedMbps, u.BufferbloatMs)
			}
		case u.SustainedMbps >= 10 && u.BufferbloatMs < 60:
			up.Level, up.Anchor, up.Pct = "good", "大流不堵", clampPct(75+int(u.SustainedMbps), 82, 98)
			up.Detail = fmt.Sprintf("%.1f Mbps · 膨胀 +%dms", u.SustainedMbps, u.BufferbloatMs)
		case u.SustainedMbps >= 5:
			up.Level, up.Anchor, up.Pct = "good", "推流顺滑", clampPct(64+int(u.SustainedMbps*2), 68, 86)
			up.Detail = fmt.Sprintf("%.1f Mbps · 膨胀 +%dms", u.SustainedMbps, u.BufferbloatMs)
		default:
			up.Level, up.Anchor, up.Pct = "warn", "带宽偏细", 46
			up.Detail = fmt.Sprintf("%.1f Mbps", u.SustainedMbps)
		}
	}

	// 3. 久放不断线
	lc := FeelMetric{Label: "久放不断线", Level: "untested", Anchor: "快速未测", Detail: "切「全面」可测静默保活", Pct: 0}
	if r.LongConnection.Tested {
		l := r.LongConnection
		sb := r.StallBlackhole
		switch {
		case (l.IdleTested && !l.IdleSurvived) || l.DropCount > 0 || l.RSTCount > 0 || l.HangCount > 0:
			lc.Level, lc.Anchor, lc.Pct = "bad", "静默就断", 16
			lc.Detail = fmt.Sprintf("静置 %ds 后无响应", l.IdleDurationSec)
		case sb.PoolReuseFailures > 0 || sb.PoolRetryRecovered > 0:
			lc.Level, lc.Anchor, lc.Pct = "warn", "复用易卡", 38
			lc.Detail = fmt.Sprintf("闲置复用异常 %d 次", sb.PoolReuseFailures+sb.PoolRetryRecovered)
		default:
			lc.Level, lc.Anchor, lc.Pct = "good", "稳如磐石", clampPct(96-int(l.JitterMs/4), 78, 97)
			if l.IdleTested {
				lc.Detail = fmt.Sprintf("静置 %ds 秒回 (%dms)", l.IdleDurationSec, l.PostIdleRTTMs)
			} else {
				lc.Detail = fmt.Sprintf("保活 %.0f%% · 心跳 ±%dms", l.HoldRatio*100, l.JitterMs)
			}
		}
	}

	return []FeelMetric{resp, up, lc}
}

func clampPct(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func assessWebScenario(r types.NodeHealthReport) ScenarioVerdict {
	v := ScenarioVerdict{ID: "web", Title: "刷网页"}
	if !r.GatePassed || r.Connectivity.Successes == 0 {
		v.Level, v.StatusText, v.Reason = "bad", "走不通", "握手失败或丢包严重"
		return v
	}
	if r.StallBlackhole.PoolRetryRecovered > 0 || r.StallBlackhole.PoolReuseFailures > 0 {
		v.Level, v.StatusText, v.Reason = "warn", "首开易愣", "闲置后首开容易转圈，刷新才快"
		return v
	}
	if r.Connectivity.Failures > 0 || r.Connectivity.P95Ms >= 1000 || r.Connectivity.JitterMs >= 180 {
		v.Level, v.StatusText, v.Reason = "warn", "偶发转圈", fmt.Sprintf("尾延迟 %dms · 抖动 ±%dms", r.Connectivity.P95Ms, r.Connectivity.JitterMs)
		return v
	}
	if r.StallBlackhole.ColdRetryRecovered > 0 {
		v.Level, v.StatusText, v.Reason = "warn", "首开略慢", "冷门站点首次打开偏慢"
		return v
	}
	v.Level, v.StatusText, v.Reason = "good", "干脆", fmt.Sprintf("响应约 %dms，点开就出", r.Connectivity.P50Ms)
	return v
}

func assessAIScenario(r types.NodeHealthReport) ScenarioVerdict {
	v := ScenarioVerdict{ID: "ai", Title: "用 AI"}
	if !r.GatePassed || r.Connectivity.Successes == 0 {
		v.Level, v.StatusText, v.Reason = "bad", "不可用", "基础连通未通过"
		return v
	}
	if !r.ExitQuality.Tested || len(r.ExitQuality.Services) == 0 {
		v.Level, v.StatusText, v.Reason = "untested", "未测", "未开启业务可达性检查"
		return v
	}
	aiTotal, aiOK := 0, 0
	var blockedNames []string
	for _, s := range r.ExitQuality.Services {
		if s.Category == "ai" {
			aiTotal++
			if s.Reachable && !s.Blocked {
				aiOK++
			} else {
				blockedNames = append(blockedNames, s.Name)
			}
		}
	}
	if aiTotal > 0 && aiOK == 0 {
		v.Level, v.StatusText, v.Reason = "bad", "受限", "主流 AI 接口地区受限或被拦截"
		return v
	}
	if aiOK < aiTotal {
		v.Level, v.StatusText, v.Reason = "warn", "部分受限", fmt.Sprintf("%s 不可达或风控", strings.Join(blockedNames, "/"))
		return v
	}
	if r.ExitQuality.CaptchaCheck.FrictionLevel == "high" || r.ExitQuality.IPDrifted {
		v.Level, v.StatusText, v.Reason = "warn", "易弹验证", "出口容易触发人机验证或 IP 漂移"
		return v
	}
	if r.Connectivity.Failures > 0 || r.Connectivity.P95Ms >= 1100 {
		v.Level, v.StatusText, v.Reason = "warn", "偶有停顿", "接口可达但长输出时偶有抖动"
		return v
	}
	v.Level, v.StatusText, v.Reason = "good", "顺畅", "OpenAI / Claude / GitHub 全通无风控"
	return v
}

func assessSSHScenario(r types.NodeHealthReport) ScenarioVerdict {
	v := ScenarioVerdict{ID: "ssh", Title: "挂 SSH"}
	if !r.GatePassed || r.Connectivity.Successes == 0 {
		v.Level, v.StatusText, v.Reason = "bad", "易掉线", "基础链路不稳定"
		return v
	}
	if !r.LongConnection.Tested {
		v.Level, v.StatusText, v.Reason = "untested", "未测", "快速模式未测静默保活"
		return v
	}
	lc := r.LongConnection
	if (lc.IdleTested && !lc.IdleSurvived) || lc.DropCount > 0 || lc.RSTCount > 0 || lc.HangCount > 0 {
		v.Level, v.StatusText, v.Reason = "bad", "易断流", "停手静默后原连接会断开或假死"
		return v
	}
	if r.StallBlackhole.PoolReuseFailures > 0 || r.Connectivity.JitterMs >= 120 {
		v.Level, v.StatusText, v.Reason = "warn", "偶发卡顿", "抖动偏高或复用连接有停顿"
		return v
	}
	v.Level, v.StatusText, v.Reason = "good", "稳如磐石", fmt.Sprintf("静置 %ds 不断流，心跳 ±%dms", lc.IdleDurationSec, lc.JitterMs)
	return v
}

func assessMediaScenario(r types.NodeHealthReport) ScenarioVerdict {
	v := ScenarioVerdict{ID: "media", Title: "视频 / 推流"}
	if !r.GatePassed || r.Connectivity.Successes == 0 {
		v.Level, v.StatusText, v.Reason = "bad", "不可用", "基础链路不可达"
		return v
	}
	if !r.RealtimeMedia.Tested {
		if r.Protocol.UDP.Tested && !r.Protocol.UDP.Supported {
			v.Level, v.StatusText, v.Reason = "bad", "无 UDP", "未开启 UDP 转发，音视频易卡顿"
			return v
		}
		v.Level, v.StatusText, v.Reason = "untested", "未测", "快速模式未测持续上行与 UDP"
		return v
	}
	rt := r.RealtimeMedia
	if rt.Uplink.Tested && (rt.Uplink.Stalled || !rt.Uplink.SustainedOK) {
		if rt.Uplink.SmallOK {
			v.Level, v.StatusText, v.Reason = "bad", "会卡死", fmt.Sprintf("大块上行超时（仅 512KB %.1fMbps）", rt.Uplink.SmallMbps)
		} else {
			v.Level, v.StatusText, v.Reason = "bad", "会卡死", "持续上行超时或严重限速"
		}
		return v
	}
	if rt.UDPPacing.Tested && r.Protocol.UDP.Supported && !rt.UDPPacing.LargeMTUOK {
		v.Level, v.StatusText, v.Reason = "bad", "大包丢帧", "1196B 视频帧 UDP 丢包严重"
		return v
	}
	if rt.SuspectedUoTBloat || rt.Uplink.BufferbloatMs >= 150 || rt.Uplink.SustainedMbps < 5.0 {
		reason := fmt.Sprintf("上行 %.1f Mbps", rt.Uplink.SustainedMbps)
		if rt.SuspectedUoTBloat {
			reason = fmt.Sprintf("UDP 推流拥塞 %.1f×（疑似 UoT 阻塞）", rt.UDPPacing.LatencyRatio)
		} else if rt.Uplink.BufferbloatMs >= 150 {
			reason = fmt.Sprintf("上行时延迟暴涨 +%dms", rt.Uplink.BufferbloatMs)
		}
		v.Level, v.StatusText, v.Reason = "warn", "勉强", reason
		return v
	}
	if rt.Ready {
		v.Level, v.StatusText, v.Reason = "good", "丝滑", fmt.Sprintf("持续上行 %.1f Mbps · 膨胀 +%dms", rt.Uplink.SustainedMbps, rt.Uplink.BufferbloatMs)
		return v
	}
	v.Level, v.StatusText, v.Reason = "warn", "有波动", fmt.Sprintf("上行 %.1f Mbps，实时流略有抖动", rt.Uplink.SustainedMbps)
	return v
}

// BuildComparisonVerdict summarizes who wins and why across 2+ compared nodes in plain Chinese.
func BuildComparisonVerdict(reports []types.NodeHealthReport) (winnerID string, summary string) {
	if len(reports) == 0 {
		return "", "至少挑 2 条测过的线路，就能放在一起并排看高下。"
	}
	bestIdx := 0
	for i := 1; i < len(reports); i++ {
		if reports[i].OverallScore > reports[bestIdx].OverallScore {
			bestIdx = i
		} else if reports[i].OverallScore == reports[bestIdx].OverallScore &&
			reports[i].RealtimeMedia.Score > reports[bestIdx].RealtimeMedia.Score {
			bestIdx = i
		}
	}
	best := reports[bestIdx]
	bestLabel := displayNodeWithSource(best)
	if !best.GatePassed || best.OverallScore < 55 {
		return "", "这几条线目前都存在明显的连通或稳定短板，建议换其他地区的线路再试试。"
	}

	var highlights []string
	if best.RealtimeMedia.Tested && best.RealtimeMedia.Uplink.SustainedOK {
		highlights = append(highlights, fmt.Sprintf("持续上行 %.1f Mbps", best.RealtimeMedia.Uplink.SustainedMbps))
		if best.RealtimeMedia.Uplink.BufferbloatMs <= 40 && best.RealtimeMedia.Uplink.LoadedUDPRecv > 0 {
			highlights = append(highlights, fmt.Sprintf("膨胀仅 +%dms", best.RealtimeMedia.Uplink.BufferbloatMs))
		}
	}
	if best.Connectivity.P50Ms > 0 {
		highlights = append(highlights, fmt.Sprintf("响应 %dms", best.Connectivity.P50Ms))
	}

	var flaws []string
	for i, r := range reports {
		if i == bestIdx {
			continue
		}
		hs := BuildHumanSummary(r)
		if hs.TopIssue != "" {
			flaws = append(flaws, fmt.Sprintf("「%s」%s", displayNodeWithSource(r), hs.TopIssue))
		}
	}

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("直接选「%s」更省心", bestLabel))
	if len(highlights) > 0 {
		sb.WriteString("（" + strings.Join(highlights, "、") + "）")
	}
	if len(flaws) > 0 {
		if len(flaws) > 2 {
			flaws = flaws[:2]
		}
		sb.WriteString("；相比之下，" + strings.Join(flaws, "；"))
	}
	sb.WriteString("。")
	return best.NodeID, sb.String()
}

func displayNodeWithSource(r types.NodeHealthReport) string {
	if r.ProfileName != "" {
		return fmt.Sprintf("[%s] %s", r.ProfileName, r.NodeName)
	}
	return r.NodeName
}

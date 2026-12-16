package score

import (
	"fmt"
	"math"
	"strings"

	"github.com/proxypulse/healthcore/internal/types"
)

// Evaluate computes the hard gate verdict, 4 dimension sub-scores, weakest-link constrained
// overall score, grade (S/A/B/C/D/F), and actionable Chinese scenario tags for a NodeHealthReport.
func Evaluate(r *types.NodeHealthReport) {
	var gateFailures []string

	// --- Strict Hard Liveness Gate ---
	if r.Connectivity.Attempts == 0 || r.Connectivity.Successes == 0 {
		gateFailures = append(gateFailures, "端到端握手完全失败，线路不可达")
	} else if r.Connectivity.SuccessRate < 0.80 {
		gateFailures = append(gateFailures, fmt.Sprintf("多源握手成功率仅 %.0f%%（低于 80%% 门禁），丢包或超时严重", r.Connectivity.SuccessRate*100))
	}
	if r.Connectivity.TLSErrorCount >= 2 {
		gateFailures = append(gateFailures, fmt.Sprintf("发生 %d 次 TLS 握手超时/异常（易导致 GitHub/AI 断连）", r.Connectivity.TLSErrorCount))
	}
	if r.Protocol.TLSIntegrity.Tested && r.Protocol.TLSIntegrity.MITMSuspected {
		gateFailures = append(gateFailures, "检测到异常 TLS 证书链（疑似中间人劫持）")
	}
	if r.Protocol.DNS.Tested && r.Protocol.DNS.Poisoned {
		gateFailures = append(gateFailures, "远端 DNS 存在明显污染或劫持")
	}

	r.GateFailureReasons = gateFailures
	r.GatePassed = len(gateFailures) == 0

	// --- 4 Dimension Sub-Scores (+ Realtime Media / Uplink Readiness) ---
	connScore := scoreConnectivity(r.Connectivity, r.StallBlackhole)
	longScore := scoreLongConnection(r.LongConnection, r.Connectivity, r.StallBlackhole)
	protoScore := scoreProtocol(r.Protocol)
	exitScore := scoreExitQuality(r.ExitQuality)
	if r.RealtimeMedia.Tested {
		scoreRealtimeMedia(&r.RealtimeMedia)
	}

	r.DimensionScores = types.DimensionScores{
		Connectivity:   connScore,
		LongConnection: longScore,
		Protocol:       protoScore,
		ExitQuality:    exitScore,
	}

	// Weighted composite score (transport stability carries highest weight)
	totalWeight := 0.0
	weightedSum := 0.0
	addDim := func(score int, weight float64) {
		weightedSum += float64(score) * weight
		totalWeight += weight
	}

	addDim(connScore, 0.35)
	if r.LongConnection.Tested {
		addDim(longScore, 0.25)
	}
	if hasProtocolChecks(r.Protocol) {
		addDim(protoScore, 0.18)
	}
	if r.ExitQuality.Tested {
		addDim(exitScore, 0.22)
	}
	if r.RealtimeMedia.Tested {
		addDim(r.RealtimeMedia.Score, 0.16)
	}

	overall := 0
	if totalWeight > 0 {
		overall = int(math.Round(weightedSum / totalWeight))
	}

	// --- Weakest-Link Bottleneck Caps (prevent high protocol/exit scores from masking flaky transport!) ---
	minCore := connScore
	if r.LongConnection.Tested && longScore < minCore {
		minCore = longScore
	}
	if minCore < 70 && overall > minCore+10 {
		overall = minCore + 10
	}

	// Any single handshake failure prevents S/A Healthy grade
	if r.Connectivity.Failures > 0 && overall > 68 {
		overall = 68
	}
	// Any burst concurrency failure caps below healthy threshold
	if r.Connectivity.Burst.Tested && r.Connectivity.Burst.Failed > 0 && overall > 72 {
		overall = 72
	}
	// Silent idle disconnect caps at degraded
	if r.LongConnection.Tested && r.LongConnection.IdleTested && !r.LongConnection.IdleSurvived && overall > 64 {
		overall = 64
	}
	// Zombie session-pool blackhole ("hangs on first open -> retry opens fast") severely degrades UX
	if r.StallBlackhole.PoolRetryRecovered > 0 || r.StallBlackhole.PoolReuseFailures > 0 {
		if overall > 62 {
			overall = 62
		}
	}
	// Severe concurrent burst tail-spike (e.g. P50=230ms -> BurstMax=4500ms, >8x spike & >2.5s)
	if r.StallBlackhole.BurstSpikeRatio >= 8.0 && r.Connectivity.Burst.MaxMs >= 2500 && overall > 72 {
		overall = 72
	}
	// Cold-domain first-hit stall recovered on retry
	if r.StallBlackhole.ColdRetryRecovered > 0 && overall > 74 {
		overall = 74
	}
	// Realtime media / sustained uplink bottlenecks (fast downlink cannot mask stalled uplink or UoT HoL bloat)
	if r.RealtimeMedia.Tested {
		if r.RealtimeMedia.Uplink.Tested && (r.RealtimeMedia.Uplink.Stalled || !r.RealtimeMedia.Uplink.SustainedOK) && overall > 66 {
			overall = 66
		}
		if r.RealtimeMedia.UDPPacing.Tested && r.Protocol.UDP.Supported && !r.RealtimeMedia.UDPPacing.LargeMTUOK && overall > 72 {
			overall = 72
		}
		if (r.RealtimeMedia.SuspectedUoTBloat || r.RealtimeMedia.Uplink.BufferbloatMs >= 160) && overall > 76 {
			overall = 76
		}
	}
	// Extreme tail latency or jitter cannot masquerade as Grade A/S
	if r.Connectivity.Successes > 0 {
		if r.Connectivity.JitterMs >= 250 && overall > 69 {
			overall = 69
		} else if r.Connectivity.JitterMs >= 150 && overall > 78 {
			overall = 78
		}
		if r.Connectivity.P95Ms >= 1200 && overall > 65 {
			overall = 65
		} else if r.Connectivity.P95Ms >= 800 && overall > 76 {
			overall = 76
		}
	}

	if !r.GatePassed {
		if r.Connectivity.Successes == 0 {
			overall = 0
		} else if overall > 44 {
			overall = 44
		}
	}

	r.OverallScore = clamp(overall, 0, 100)
	r.Grade = scoreToGrade(r.OverallScore, r.GatePassed)
	r.Status = deriveStatus(r.OverallScore, r.GatePassed)
	r.Tags = buildTags(r)
}

func scoreConnectivity(c types.ConnectivityResult, sb types.StallBlackholeResult) int {
	if c.Attempts == 0 || c.Successes == 0 {
		return 0
	}

	// 1. Reliability & zero-drop score (40 pts, steep non-linear penalty for any failure)
	failRate := 1.0 - c.SuccessRate
	relPts := 40.0 * math.Pow(c.SuccessRate, 3.0)
	if failRate > 0 {
		relPts -= float64(c.TLSErrorCount*8 + c.TimeoutCount*6)
	}
	if relPts < 0 {
		relPts = 0
	}

	// 2. Tail latency P95 across real origins (25 pts)
	var p95Pts float64
	switch {
	case c.P95Ms <= 220:
		p95Pts = 25
	case c.P95Ms <= 350:
		p95Pts = 21
	case c.P95Ms <= 500:
		p95Pts = 16
	case c.P95Ms <= 750:
		p95Pts = 11
	case c.P95Ms <= 1100:
		p95Pts = 6
	case c.P95Ms <= 1600:
		p95Pts = 2
	default:
		p95Pts = 0
	}

	// 3. Jitter stability (20 pts — high jitter directly causes flaky dev/AI UX)
	var jitPts float64
	switch {
	case c.JitterMs <= 25:
		jitPts = 20
	case c.JitterMs <= 55:
		jitPts = 16
	case c.JitterMs <= 95:
		jitPts = 11
	case c.JitterMs <= 150:
		jitPts = 6
	case c.JitterMs <= 250:
		jitPts = 2
	default:
		jitPts = 0
	}

	// 4. Mixed-origin Burst Concurrency Stress (15 pts)
	var burstPts float64
	if c.Burst.Tested && c.Burst.Concurrency > 0 {
		ratio := float64(c.Burst.Succeeded) / float64(c.Burst.Concurrency)
		burstPts = 15.0 * math.Pow(ratio, 2.5)
		if c.Burst.MaxMs > 2500 {
			burstPts -= 7
		} else if c.Burst.MaxMs > 1500 {
			burstPts -= 4
		} else if c.Burst.MaxMs > 1000 {
			burstPts -= 2
		}
		if burstPts < 0 {
			burstPts = 0
		}
	} else {
		burstPts = 15.0 * math.Pow(c.SuccessRate, 2.0)
	}

	// Deduct for cold-domain first-hit stalls & burst tail-spike blackholes
	penalty := float64(sb.ColdStalls*5 + sb.ColdRetryRecovered*6)
	if sb.BurstSpikeRatio >= 10.0 && c.Burst.MaxMs >= 2500 {
		penalty += 10
	} else if sb.BurstSpikeRatio >= 6.0 && c.Burst.MaxMs >= 1800 {
		penalty += 5
	}

	return clamp(int(math.Round(relPts+p95Pts+jitPts+burstPts-penalty)), 0, 100)
}

func scoreLongConnection(lc types.LongConnResult, c types.ConnectivityResult, sb types.StallBlackholeResult) int {
	if !lc.Tested {
		if c.Successes == 0 {
			return 0
		}
		return clamp(int(math.Round(c.SuccessRate*65)), 0, 65)
	}
	if lc.HeartbeatsSent == 0 && lc.HeldSec == 0 {
		return 0
	}

	// 1. Hold ratio (35 pts)
	score := lc.HoldRatio * 35.0

	// 2. Heartbeat ack rate (20 pts)
	if lc.HeartbeatsSent > 0 {
		ackRate := float64(lc.HeartbeatsAcked) / float64(lc.HeartbeatsSent)
		score += ackRate * 20.0
	}

	// 3. Idle-silence survival (25 pts — catches NAT/AnyTLS silent idle drops!)
	if lc.IdleTested {
		if lc.IdleSurvived {
			idlePts := 25.0
			if lc.PostIdleRTTMs > 1500 {
				idlePts = 14.0
			} else if lc.PostIdleRTTMs > 800 {
				idlePts = 19.0
			}
			score += idlePts
		} else {
			// Failed to survive silence: hard cap later
			score -= 10
		}
	} else {
		score += lc.HoldRatio * 20.0
	}

	// 4. Heartbeat RTT & jitter quality (20 pts)
	switch {
	case lc.JitterMs <= 25 && lc.AvgHeartbeatMs <= 250:
		score += 20
	case lc.JitterMs <= 55 && lc.AvgHeartbeatMs <= 450:
		score += 15
	case lc.JitterMs <= 100 && lc.AvgHeartbeatMs <= 750:
		score += 10
	case lc.JitterMs <= 180:
		score += 5
	default:
		score += 1
	}

	// Penalties for any disconnects / RST / silent hangs / zombie session-pool reuse failures
	if lc.DropCount > 0 || lc.RSTCount > 0 || lc.HangCount > 0 {
		score -= float64(lc.DropCount*18 + lc.RSTCount*24 + lc.HangCount*22)
	}
	if sb.PoolReuseTested {
		score -= float64(sb.PoolReuseFailures*18 + sb.PoolReuseStalls*10 + sb.PoolRetryRecovered*10)
	}
	if lc.IdleTested && !lc.IdleSurvived && score > 38 {
		score = 38
	}

	return clamp(int(math.Round(score)), 0, 100)
}

func hasProtocolChecks(p types.ProtocolResult) bool {
	return p.UDP.Tested || p.DNS.Tested || p.IPv4.Tested || p.IPv6.Tested || p.TLSIntegrity.Tested || p.MTUPayload.Tested
}

func scoreProtocol(p types.ProtocolResult) int {
	if !hasProtocolChecks(p) {
		return 0
	}
	earned := 0.0
	possible := 0.0

	if p.UDP.Tested {
		possible += 28
		if p.UDP.Supported {
			udpPts := 20.0 * (1.0 - p.UDP.LossRate)
			switch p.UDP.NATType {
			case "cone":
				udpPts += 8
			case "symmetric":
				udpPts += 4
			default:
				udpPts += 2
			}
			earned += udpPts
		}
	}

	if p.DNS.Tested {
		possible += 24
		if p.DNS.OK && !p.DNS.Poisoned {
			dnsPts := 24.0
			if p.DNS.AvgRTTMs > 400 {
				dnsPts = 14.0
			} else if p.DNS.AvgRTTMs > 200 {
				dnsPts = 19.0
			}
			earned += dnsPts
		}
	}

	if p.IPv4.Tested || p.IPv6.Tested {
		possible += 22
		if p.IPv4.OK {
			earned += 12
		}
		if p.IPv6.Tested {
			if p.IPv6.OK {
				earned += 10
			} else if !p.DualStackTrap {
				earned += 5
			}
			// DualStackTrap == true: 0 pts for IPv6 (explicit penalty for Happy Eyeballs stalls)
		} else {
			earned += 10
		}
	}

	if p.TLSIntegrity.Tested {
		possible += 16
		if p.TLSIntegrity.OK && !p.TLSIntegrity.MITMSuspected {
			earned += 16
		}
	}

	if p.MTUPayload.Tested {
		possible += 10
		if p.MTUPayload.OK {
			earned += 10
		}
	}

	if possible == 0 {
		return 0
	}
	return clamp(int(math.Round((earned/possible)*100.0)), 0, 100)
}

func scoreExitQuality(eq types.ExitQualityResult) int {
	if !eq.Tested {
		return 0
	}
	if eq.ExitIP == "" && len(eq.Services) == 0 {
		return 0
	}

	score := 0.0

	// 1. IP Type & Risk Reputation (28 pts)
	switch eq.IPType {
	case "residential":
		score += 28
	case "commercial":
		score += 18
	case "datacenter":
		score += 14
	default:
		score += 14
	}
	if eq.RiskLevel == "high" {
		score -= 8
	}

	// 2. Captcha / WAF Friction (22 pts)
	if eq.CaptchaCheck.Tested {
		switch eq.CaptchaCheck.FrictionLevel {
		case "none":
			score += 22
		case "low":
			score += 12
		case "high":
			score += 2
		default:
			score += 10
		}
	} else {
		score += 12
	}

	// 3. Exit Stability & Geo Consistency (15 pts)
	stabPts := 15.0
	if eq.IPDrifted {
		stabPts -= 9
	}
	if eq.GeoMatchesDeclared != nil && !*eq.GeoMatchesDeclared {
		stabPts -= 6
	}
	if stabPts < 0 {
		stabPts = 0
	}
	score += stabPts

	// 4. Target Business / AI / Dev Services Reachability & Responsiveness (35 pts)
	if len(eq.Services) > 0 {
		ptsSum := 0.0
		for _, s := range eq.Services {
			if s.Reachable && !s.Blocked {
				itemPts := 1.0
				// Penalize shared noisy exit IP rate limits (e.g. GitHub 403 rate limit)
				if strings.Contains(s.Note, "限流") {
					itemPts -= 0.25
				}
				// Penalize sluggish AI/Dev API responses (>1200ms)
				if (s.Category == "ai" || s.Category == "dev") && s.RTTMs > 1500 {
					itemPts -= 0.35
				} else if (s.Category == "ai" || s.Category == "dev") && s.RTTMs > 800 {
					itemPts -= 0.15
				}
				if itemPts < 0.2 {
					itemPts = 0.2
				}
				ptsSum += itemPts
			}
		}
		score += (ptsSum / float64(len(eq.Services))) * 35.0
	} else {
		score += 18
	}

	return clamp(int(math.Round(score)), 0, 100)
}

func scoreRealtimeMedia(rt *types.RealtimeMediaResult) {
	earned := 0.0
	possible := 0.0

	if rt.Uplink.Tested {
		possible += 50.0
		up := rt.Uplink
		// 1. Sustained upload throughput (38 pts)
		switch {
		case up.SustainedOK && up.SustainedMbps >= 10.0:
			earned += 38.0
		case up.SustainedOK && up.SustainedMbps >= 5.0:
			earned += 32.0
		case up.SustainedOK && up.SustainedMbps >= 2.5:
			earned += 22.0
		case up.SustainedOK && up.SustainedMbps >= 1.5:
			earned += 12.0
		case up.SmallOK:
			// 512KB passed but sustained 1.5MB stalled/timed out
			earned += 5.0
		}

		// 2. Bufferbloat under upload load (12 pts)
		if up.SustainedOK {
			if up.LoadedUDPRecv > 0 && up.IdleUDPRTTMs > 0 {
				switch {
				case up.BufferbloatMs <= 30:
					earned += 12.0
				case up.BufferbloatMs <= 70:
					earned += 9.0
				case up.BufferbloatMs <= 140:
					earned += 5.0
				}
			} else {
				// UDP unavailable or upload completed too quickly for concurrent sample
				earned += 8.0
			}
		}
	}

	if rt.UDPPacing.Tested {
		possible += 50.0
		up := rt.UDPPacing
		if up.LargeMTUOK && up.PacketsReceived > 0 {
			// Delivery ratio (16 pts)
			delivery := 1.0 - up.LossRate
			if delivery < 0 {
				delivery = 0
			}
			if delivery >= 0.95 {
				earned += 16.0
			} else {
				earned += 16.0 * delivery
			}

			// Latency inflation / UoT head-of-line blocking resistance (18 pts)
			delta := int64(0)
			if up.IdleRTTMs > 0 && up.P95Ms > up.IdleRTTMs {
				delta = up.P95Ms - up.IdleRTTMs
			}
			switch {
			case delta <= 25 || (up.LatencyRatio > 0 && up.LatencyRatio <= 1.35):
				earned += 18.0
			case delta <= 55 || (up.LatencyRatio > 0 && up.LatencyRatio <= 1.75):
				earned += 13.0
			case up.LatencyRatio > 0 && up.LatencyRatio <= 2.2:
				earned += 7.0
			}

			// Pacing jitter stability (16 pts)
			switch {
			case up.JitterMs <= 6:
				earned += 16.0
			case up.JitterMs <= 14:
				earned += 12.0
			case up.JitterMs <= 25:
				earned += 7.0
			case up.JitterMs <= 45:
				earned += 3.0
			}
		}
	}

	if possible == 0 {
		rt.Score = 0
		rt.Ready = false
		return
	}
	rt.Score = clamp(int(math.Round((earned/possible)*100.0)), 0, 100)

	uplinkReady := !rt.Uplink.Tested || (rt.Uplink.SustainedOK && !rt.Uplink.Stalled && rt.Uplink.SustainedMbps >= 5.0 && rt.Uplink.BufferbloatMs <= 120)
	udpReady := !rt.UDPPacing.Tested || (rt.UDPPacing.OK && rt.UDPPacing.LargeMTUOK && !rt.SuspectedUoTBloat && rt.UDPPacing.JitterMs <= 20)
	rt.Ready = rt.Score >= 75 && uplinkReady && udpReady && (rt.Uplink.Tested || rt.UDPPacing.Tested)
}

func scoreToGrade(score int, gatePassed bool) string {
	if !gatePassed {
		return "F"
	}
	switch {
	case score >= 90:
		return "S"
	case score >= 80:
		return "A"
	case score >= 70:
		return "B"
	case score >= 55:
		return "C"
	case score >= 40:
		return "D"
	default:
		return "F"
	}
}

func deriveStatus(score int, gatePassed bool) types.HealthStatus {
	if !gatePassed || score < 55 {
		return types.StatusUnhealthy
	}
	if score < 78 {
		return types.StatusDegraded
	}
	return types.StatusHealthy
}

func buildTags(r *types.NodeHealthReport) []types.TagItem {
	var tags []types.TagItem
	add := func(id, label, kind string) {
		tags = append(tags, types.TagItem{ID: id, Label: label, Kind: kind})
	}

	if !r.GatePassed {
		add("unhealthy", "未通过存活门禁", "negative")
	}

	// TLS / GitHub / Dev stability
	if r.Connectivity.TLSErrorCount > 0 || r.Connectivity.TimeoutCount > 0 {
		add("tls_unstable", "TLS 握手超时/异常", "negative")
	} else if r.Connectivity.Failures > 0 {
		add("conn_loss", "存在偶发丢包", "warning")
	}

	// Long connection / Idle-silence survival
	if r.LongConnection.Tested {
		if r.LongConnection.IdleTested && !r.LongConnection.IdleSurvived {
			add("idle_drop", "静默空闲断流", "negative")
		} else if r.LongConnection.DropCount > 0 || r.LongConnection.RSTCount > 0 || r.LongConnection.HangCount > 0 {
			add("conn_drops", "长连接存在断流", "negative")
		} else if r.LongConnection.HoldRatio >= 0.98 && r.Connectivity.Failures == 0 && r.Connectivity.JitterMs <= 75 {
			add("ssh_ready", "适合 SSH / 长连接", "positive")
		}
	}

	// AI / Dev / Exit cleanliness
	if r.ExitQuality.Tested {
		aiTotal, aiOK, aiSlow := 0, 0, 0
		githubRateLimited := false
		for _, s := range r.ExitQuality.Services {
			if s.Category == "ai" {
				aiTotal++
				if s.Reachable && !s.Blocked {
					aiOK++
					if s.RTTMs > 1200 {
						aiSlow++
					}
				}
			}
			if s.Name == "GitHub" && strings.Contains(s.Note, "限流") {
				githubRateLimited = true
			}
		}
		if aiTotal > 0 && aiOK == aiTotal && aiSlow == 0 &&
			r.ExitQuality.CaptchaCheck.FrictionLevel != "high" &&
			!r.ExitQuality.IPDrifted &&
			r.Connectivity.Failures == 0 {
			add("ai_friendly", "适合 AI / 风控友好", "positive")
		} else if aiTotal > 0 && aiOK < aiTotal {
			add("ai_partial", fmt.Sprintf("AI 部分受限 (%d/%d)", aiOK, aiTotal), "warning")
		}
		if githubRateLimited {
			add("gh_ratelimit", "GitHub 匿名限流", "warning")
		}

		if r.ExitQuality.IPType == "residential" {
			add("clean_isp", "原生家宽出口", "positive")
		} else if r.ExitQuality.IPType == "datacenter" {
			add("datacenter_ip", "机房/代理池 IP", "warning")
		} else if r.ExitQuality.IPType == "commercial" {
			add("commercial_ip", "商用网络出口", "warning")
		}

		if r.ExitQuality.CaptchaCheck.GoogleCaptcha || r.ExitQuality.CaptchaCheck.CloudflareChallenge {
			add("captcha_high", "易触发人机验证", "warning")
		}
		if r.ExitQuality.IPDrifted {
			add("ip_drift", "出口 IP 漂移", "warning")
		}
		if r.ExitQuality.GeoMatchesDeclared != nil && !*r.ExitQuality.GeoMatchesDeclared {
			add("geo_mismatch", "地区与标称不符", "warning")
		}
	}

	// Latency & jitter
	if r.Connectivity.Successes > 0 {
		if r.Connectivity.JitterMs >= 150 {
			add("high_jitter", fmt.Sprintf("高抖动 (±%dms)", r.Connectivity.JitterMs), "negative")
		} else if r.Connectivity.JitterMs >= 90 {
			add("med_jitter", fmt.Sprintf("抖动偏高 (±%dms)", r.Connectivity.JitterMs), "warning")
		}
		if r.Connectivity.P95Ms >= 1000 {
			add("high_p95", fmt.Sprintf("尾延迟偏高 (%dms)", r.Connectivity.P95Ms), "negative")
		}
		if r.Connectivity.Burst.Tested && r.Connectivity.Burst.Failed > 0 {
			add("burst_loss", "并发承压丢包", "negative")
		}
	}

	// Protocol completeness
	if r.Protocol.UDP.Tested && r.Protocol.UDP.Supported &&
		r.Protocol.DNS.OK && !r.Protocol.DNS.Poisoned &&
		r.Protocol.TLSIntegrity.OK && !r.Protocol.TLSIntegrity.MITMSuspected &&
		!r.Protocol.DualStackTrap {
		add("full_proto", "全协议完整", "positive")
	}
	if r.Protocol.UDP.Tested && !r.Protocol.UDP.Supported {
		add("no_udp", "UDP 不可用", "warning")
	}
	if r.Protocol.DualStackTrap {
		if r.Protocol.IPv6Blackhole {
			add("ipv6_blackhole", "IPv6 静默黑洞", "negative")
		} else {
			add("dual_stack_trap", "IPv6 回退陷阱", "warning")
		}
	}
	if r.Protocol.MTUPayload.Tested && !r.Protocol.MTUPayload.OK {
		if r.Protocol.MTUPayload.UplinkBlackhole {
			add("mtu_uplink_blackhole", "上行大包/PQ-TLS MTU黑洞", "negative")
		} else {
			add("mtu_issue", "中包传输异常/MTU风险", "negative")
		}
	}

	// Blackhole / Zombie Pool / Cold-Domain Stall tags
	sb := r.StallBlackhole
	if sb.PoolRetryRecovered > 0 || sb.PoolReuseFailures > 0 {
		add("zombie_pool_blackhole", "僵尸复用黑洞（首连卡死/重开秒开）", "negative")
	} else if sb.PoolReuseStalls > 0 {
		add("pool_reuse_stall", "空闲复用首包卡顿", "warning")
	}
	if sb.ColdRetryRecovered > 0 {
		add("cold_domain_stall", "冷域名首开卡死/二开秒开", "negative")
	} else if sb.ColdStalls > 0 {
		add("cold_domain_slow", "冷域名首开偏慢", "warning")
	}
	if sb.BurstSpikeRatio >= 8.0 && r.Connectivity.Burst.MaxMs >= 2200 {
		add("burst_spike", fmt.Sprintf("并发黑洞尖刺 (%.1f× / %dms)", sb.BurstSpikeRatio, r.Connectivity.Burst.MaxMs), "negative")
	} else if sb.BurstSpikeRatio >= 6.0 && r.Connectivity.Burst.MaxMs >= 1600 {
		add("burst_spike_warn", fmt.Sprintf("并发尾延迟放大 (%.1f×)", sb.BurstSpikeRatio), "warning")
	}

	// Realtime Media / Uplink / Bufferbloat / UDP Pacing tags
	if r.RealtimeMedia.Tested {
		rt := r.RealtimeMedia
		if rt.Ready {
			add("realtime_ready", "适合实时音视频/推流", "positive")
		}
		if rt.Uplink.Tested && (rt.Uplink.Stalled || !rt.Uplink.SustainedOK) {
			add("uplink_stalled", "上行受限/超时", "negative")
		}
		if rt.Uplink.Tested && rt.Uplink.BufferbloatMs >= 160 {
			add("bufferbloat", fmt.Sprintf("上行延迟膨胀 (+%dms)", rt.Uplink.BufferbloatMs), "negative")
		} else if rt.Uplink.Tested && rt.Uplink.BufferbloatMs >= 90 {
			add("bufferbloat", fmt.Sprintf("上行轻度膨胀 (+%dms)", rt.Uplink.BufferbloatMs), "warning")
		}
		if rt.UDPPacing.Tested && r.Protocol.UDP.Supported && !rt.UDPPacing.LargeMTUOK {
			add("udp_mtu_blackhole", "UDP 大包黑洞", "negative")
		} else if rt.SuspectedUoTBloat {
			add("uot_hol_bloat", fmt.Sprintf("UDP 推流拥塞 (%.1f×)", rt.UDPPacing.LatencyRatio), "warning")
		}
	}

	return tags
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

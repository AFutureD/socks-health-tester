package monitor

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/probe"
	"github.com/proxypulse/healthcore/internal/types"
)

const maxWindowSamples = 240
const maxRetainedIncidents = 200

type monitorOrigin struct {
	name        string
	url         string
	acceptCodes func(int) bool
}

func monitorOrigins(customURL string) []monitorOrigin {
	if strings.TrimSpace(customURL) != "" && customURL != "https://www.gstatic.com/generate_204" {
		return []monitorOrigin{
			{
				name:        "自定义目标",
				url:         customURL,
				acceptCodes: func(c int) bool { return c >= 200 && c < 400 },
			},
		}
	}
	return []monitorOrigin{
		{name: "Google Edge", url: "https://www.gstatic.com/generate_204", acceptCodes: func(c int) bool { return c == 204 || c == 200 }},
		{name: "GitHub API", url: "https://api.github.com/zen", acceptCodes: func(c int) bool { return c == 200 || c == 403 || c == 401 }},
		{name: "OpenAI API", url: "https://api.openai.com/v1/models", acceptCodes: func(c int) bool { return c == 200 || c == 401 }},
		{name: "Claude API", url: "https://api.anthropic.com/v1/messages", acceptCodes: func(c int) bool { return c == 200 || c == 400 || c == 401 || c == 405 }},
		{name: "GitHub Web", url: "https://github.com/robots.txt", acceptCodes: func(c int) bool { return c >= 200 && c < 400 }},
	}
}

type monitoredNode struct {
	task    probe.NodeTask
	proxy   C.Proxy
	stats   types.MonitorNodeStats
	lastV4  string
	mu      sync.Mutex
}

// Session manages a long-running, gentle, pausable continuous health monitoring loop.
type Session struct {
	ID         string
	cfg        types.MonitorConfig
	checksMu   sync.RWMutex
	checks     types.MonitorChecks
	origins    []monitorOrigin
	nodes      []*monitoredNode
	ctx        context.Context
	cancel     context.CancelFunc
	paused     atomic.Bool
	stopped    atomic.Bool
	cycle      atomic.Int32
	totalCount atomic.Int32

	resumeCh chan struct{}

	mu        sync.Mutex
	incidents []types.MonitorIncident
	subs      map[chan types.MonitorEvent]struct{}
	done      bool
}

// NewSession builds and initializes persistent mihomo proxy instances for all monitored nodes.
func NewSession(id string, tasks []probe.NodeTask, cfg types.MonitorConfig) (*Session, error) {
	cfg.Normalize()
	ctx, cancel := context.WithCancel(context.Background())

	s := &Session{
		ID:       id,
		cfg:      cfg,
		checks:   cfg.EffectiveChecks(),
		origins:  monitorOrigins(cfg.TargetURL),
		ctx:      ctx,
		cancel:   cancel,
		resumeCh: make(chan struct{}, 1),
		subs:     make(map[chan types.MonitorEvent]struct{}),
	}

	for _, t := range tasks {
		p, err := config.BuildProxy(t.Mapping)
		if err != nil {
			continue
		}
		mn := &monitoredNode{
			task:  t,
			proxy: p,
			stats: types.MonitorNodeStats{
				NodeID:         t.Node.ID,
				ProfileID:      t.Node.ProfileID,
				ProfileName:    t.Node.ProfileName,
				NodeName:       t.Node.Name,
				NodeType:       t.Node.Type,
				DeclaredRegion: t.Node.DeclaredRegion,
				State:          "pending",
				RecentSamples:  make([]types.MonitorSample, 0, maxWindowSamples),
			},
		}
		s.nodes = append(s.nodes, mn)
	}

	if len(s.nodes) == 0 {
		cancel()
		return nil, fmt.Errorf("没有可监控的有效节点")
	}

	return s, nil
}

func (s *Session) NodeCount() int {
	return len(s.nodes)
}

// Checks returns a snapshot of the session's active monitoring check options.
func (s *Session) Checks() types.MonitorChecks {
	s.checksMu.RLock()
	defer s.checksMu.RUnlock()
	return s.checks
}

// UpdateChecks updates the active monitoring check options live without restarting the session.
func (s *Session) UpdateChecks(c types.MonitorChecks) {
	c.Normalize()
	s.checksMu.Lock()
	s.checks = c
	s.checksMu.Unlock()
}

func (s *Session) StateString() string {
	if s.stopped.Load() {
		return "stopped"
	}
	if s.paused.Load() {
		return "paused"
	}
	return "running"
}

// Start launches the background gentle monitoring loop.
func (s *Session) Start() {
	s.publish(types.MonitorEvent{
		Type:      "monitor_started",
		MonitorID: s.ID,
		State:     "running",
		Message:   fmt.Sprintf("已启动持续巡检：%d 个节点，每 %ds 轻探 1 次（轮转多源 TLS + 低频出口漂移检测）", len(s.nodes), s.cfg.IntervalSec),
	})

	go s.runLoop()
}

func (s *Session) Pause() {
	if s.stopped.Load() || s.paused.Swap(true) {
		return
	}
	s.publish(types.MonitorEvent{
		Type:        "monitor_paused",
		MonitorID:   s.ID,
		State:       "paused",
		Cycle:       int(s.cycle.Load()),
		TotalProbes: int(s.totalCount.Load()),
		Message:     "持续巡检已暂停（已保留当前累积数据与异常日志）",
	})
}

func (s *Session) Resume() {
	if s.stopped.Load() || !s.paused.Swap(false) {
		return
	}
	select {
	case s.resumeCh <- struct{}{}:
	default:
	}
	s.publish(types.MonitorEvent{
		Type:        "monitor_resumed",
		MonitorID:   s.ID,
		State:       "running",
		Cycle:       int(s.cycle.Load()),
		TotalProbes: int(s.totalCount.Load()),
		Message:     "持续巡检已恢复",
	})
}

func (s *Session) Stop() {
	if s.stopped.Swap(true) {
		return
	}
	s.cancel()
	for _, mn := range s.nodes {
		_ = mn.proxy.Close()
	}
	s.publish(types.MonitorEvent{
		Type:        "monitor_stopped",
		MonitorID:   s.ID,
		State:       "stopped",
		Cycle:       int(s.cycle.Load()),
		TotalProbes: int(s.totalCount.Load()),
		Message:     "持续巡检已停止",
	})
}

// Snapshot returns current per-node rolling stats and recent incidents for late subscribers or REST queries.
func (s *Session) Snapshot() (state string, cycle int, totalProbes int, stats []types.MonitorNodeStats, incidents []types.MonitorIncident) {
	stats = make([]types.MonitorNodeStats, 0, len(s.nodes))
	for _, mn := range s.nodes {
		mn.mu.Lock()
		cp := cloneMonitorNodeStats(mn.stats)
		mn.mu.Unlock()
		stats = append(stats, cp)
	}
	s.mu.Lock()
	incidents = append([]types.MonitorIncident(nil), s.incidents...)
	s.mu.Unlock()
	return s.StateString(), int(s.cycle.Load()), int(s.totalCount.Load()), stats, incidents
}

func (s *Session) Subscribe() (chan types.MonitorEvent, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.done {
		return nil, true
	}
	ch := make(chan types.MonitorEvent, 256)
	s.subs[ch] = struct{}{}
	return ch, false
}

func (s *Session) Unsubscribe(ch chan types.MonitorEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.subs[ch]; ok {
		delete(s.subs, ch)
		close(ch)
	}
}

func (s *Session) publish(ev types.MonitorEvent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if ev.Incident != nil {
		s.incidents = append([]types.MonitorIncident{*ev.Incident}, s.incidents...)
		if len(s.incidents) > maxRetainedIncidents {
			s.incidents = s.incidents[:maxRetainedIncidents]
		}
	}
	for i := len(ev.Incidents) - 1; i >= 0; i-- {
		s.incidents = append([]types.MonitorIncident{ev.Incidents[i]}, s.incidents...)
	}
	if len(s.incidents) > maxRetainedIncidents {
		s.incidents = s.incidents[:maxRetainedIncidents]
	}
	if ev.Type == "monitor_stopped" {
		s.done = true
	}
	for ch := range s.subs {
		select {
		case ch <- ev:
		default:
		}
	}
	if s.done {
		for ch := range s.subs {
			close(ch)
			delete(s.subs, ch)
		}
	}
}

func (s *Session) runLoop() {
	interval := time.Duration(s.cfg.IntervalSec) * time.Second

	for {
		if s.ctx.Err() != nil {
			return
		}
		if s.paused.Load() {
			select {
			case <-s.ctx.Done():
				return
			case <-s.resumeCh:
				continue
			case <-time.After(500 * time.Millisecond):
				continue
			}
		}

		cycleNum := int(s.cycle.Add(1))
		cycleStart := time.Now()
		s.runOneCycle(cycleNum)

		if s.ctx.Err() != nil {
			return
		}

		// Sleep for the remaining interval time (interruptible by pause/stop)
		elapsed := time.Since(cycleStart)
		waitDur := interval - elapsed
		if waitDur < 2*time.Second {
			waitDur = 2 * time.Second
		}
		timer := time.NewTimer(waitDur)
		select {
		case <-s.ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}

func (s *Session) runOneCycle(cycleNum int) {
	sem := make(chan struct{}, s.cfg.Concurrency)
	var wg sync.WaitGroup

	// Gentle stagger across nodes so we never create traffic spikes on local uplink or relay servers
	stagger := 220 * time.Millisecond
	if len(s.nodes) > 0 {
		perNodeBudget := time.Duration(s.cfg.IntervalSec*400/max(len(s.nodes), 1)) * time.Millisecond
		if perNodeBudget > stagger && perNodeBudget <= 1200*time.Millisecond {
			stagger = perNodeBudget
		}
	}

	for idx, mn := range s.nodes {
		if s.ctx.Err() != nil || s.paused.Load() {
			break
		}
		if idx > 0 {
			select {
			case <-s.ctx.Done():
				return
			case <-time.After(stagger):
			}
		}
		if s.paused.Load() {
			break
		}

		wg.Add(1)
		sem <- struct{}{}
		go func(nodeIdx int, node *monitoredNode) {
			defer wg.Done()
			defer func() { <-sem }()
			s.probeNodeOnce(cycleNum, nodeIdx, node)
		}(idx, mn)
	}

	wg.Wait()
}

func (s *Session) probeNodeOnce(cycleNum, nodeIdx int, mn *monitoredNode) {
	if s.ctx.Err() != nil || s.paused.Load() {
		return
	}

	orig := s.origins[(cycleNum-1+nodeIdx)%len(s.origins)]
	timeout := time.Duration(s.cfg.TimeoutMs) * time.Millisecond
	checks := s.Checks()

	pCtx, cancel := context.WithTimeout(s.ctx, timeout)
	out := probe.TimedHTTPProbe(pCtx, mn.proxy, orig.url)
	cancel()

	now := time.Now().UTC()
	ok := out.Error == nil && orig.acceptCodes(out.HTTPStatus)
	stalled := !ok || out.TotalMs >= 2500

	var retryRecovered bool
	var retryMs int64

	// If this probe failed or stalled >= 2.5s (classic zombie-session / blackhole symptom),
	// fire ONE immediate verification retry when RetryOnStall is enabled.
	if checks.RetryOnStall && stalled && s.ctx.Err() == nil && !s.paused.Load() {
		rCtx, rCancel := context.WithTimeout(s.ctx, timeout)
		rOut := probe.TimedHTTPProbe(rCtx, mn.proxy, orig.url)
		rCancel()
		if rOut.Error == nil && orig.acceptCodes(rOut.HTTPStatus) && rOut.TotalMs <= 1000 {
			retryRecovered = true
			retryMs = rOut.TotalMs
		}
	}

	// Low-frequency exit IP drift check (every ExitCheckEveryN cycles, only when ExitIPDrift is enabled)
	var ipDriftIncident *types.MonitorIncident
	if checks.ExitIPDrift && ok && (cycleNum == 1 || cycleNum%s.cfg.ExitCheckEveryN == 0) && s.cfg.TargetURL == "" {
		if ip := fetchLightweightExitIP(s.ctx, mn.proxy, minDur(timeout, 4*time.Second)); ip != "" {
			mn.mu.Lock()
			if mn.lastV4 != "" && mn.lastV4 != ip && !strings.Contains(ip, ":") {
				mn.stats.IPDriftCount++
				ipDriftIncident = &types.MonitorIncident{
					ID:        newIncID(),
					Timestamp: now,
					NodeID:    mn.stats.NodeID,
					NodeName:  mn.stats.NodeName,
					Kind:      "ip_drift",
					Severity:  "warning",
					Detail:    fmt.Sprintf("出口 IP 发生漂移：%s → %s", mn.lastV4, ip),
				}
			}
			if !strings.Contains(ip, ":") {
				mn.lastV4 = ip
			}
			mn.stats.CurrentExitIP = ip
			mn.mu.Unlock()
		}
	}

	errStr := ""
	if out.Error != nil {
		errStr = out.Error.Error()
	} else if !ok {
		errStr = fmt.Sprintf("非预期状态码 HTTP %d", out.HTTPStatus)
	}

	totalProbes := int(s.totalCount.Add(1))

	mn.mu.Lock()
	mn.stats.TotalProbes++
	mn.stats.LastOrigin = orig.name
	mn.stats.LastMs = out.TotalMs
	mn.stats.LastCheckedAt = &now

	sample := types.MonitorSample{
		Seq:            mn.stats.TotalProbes,
		Timestamp:      now,
		Origin:         orig.name,
		OK:             ok,
		Stalled:        stalled,
		RetryRecovered: retryRecovered,
		RetryMs:        retryMs,
		ProxyDialMs:    out.ProxyDialMs,
		TotalMs:        out.TotalMs,
		TLSMs:          out.TLSHandshakeMs,
		HTTPStatus:     out.HTTPStatus,
		Error:          errStr,
	}

	var incident *types.MonitorIncident

	if ok {
		mn.stats.TotalSuccesses++
		mn.stats.ConsecutiveFailures = 0
		mn.stats.LastError = ""
		if stalled {
			mn.stats.BlackholeCount++
			if retryRecovered {
				mn.stats.RetryRecoveredCount++
				incident = &types.MonitorIncident{
					ID:        newIncID(),
					Timestamp: now,
					NodeID:    mn.stats.NodeID,
					NodeName:  mn.stats.NodeName,
					Kind:      "blackhole_recovered",
					Severity:  "warning",
					Origin:    orig.name,
					Detail:    fmt.Sprintf("访问 %s 首连卡顿 %dms，立即重试 %dms 恢复（疑似僵尸复用/黑洞）", orig.name, out.TotalMs, retryMs),
				}
			} else {
				incident = &types.MonitorIncident{
					ID:        newIncID(),
					Timestamp: now,
					NodeID:    mn.stats.NodeID,
					NodeName:  mn.stats.NodeName,
					Kind:      "high_latency",
					Severity:  "warning",
					Origin:    orig.name,
					Detail:    fmt.Sprintf("访问 %s 延迟尖刺 %dms", orig.name, out.TotalMs),
				}
			}
		}
	} else {
		mn.stats.ConsecutiveFailures++
		mn.stats.LastError = errStr
		mn.stats.BlackholeCount++
		lowerErr := strings.ToLower(errStr)
		isTLS := strings.Contains(lowerErr, "tls") || strings.Contains(lowerErr, "handshake") || strings.Contains(lowerErr, "bad record mac")
		isTLSEOF := isTLS && strings.Contains(lowerErr, "eof")
		if isTLS {
			mn.stats.TLSErrorCount++
		}
		if retryRecovered {
			mn.stats.RetryRecoveredCount++
			detail := fmt.Sprintf("访问 %s 首连失败（%s），立即重试 %dms 秒开！", orig.name, errStr, retryMs)
			if isTLSEOF && out.ProxyDialMs > 0 {
				detail = fmt.Sprintf("访问 %s TCP 建连已通(%dms) 但 TLS 握手 EOF（疑似上行大包/PQ-TLS 黑洞），立即重试 %dms 秒开！", orig.name, out.ProxyDialMs, retryMs)
			}
			incident = &types.MonitorIncident{
				ID:        newIncID(),
				Timestamp: now,
				NodeID:    mn.stats.NodeID,
				NodeName:  mn.stats.NodeName,
				Kind:      "blackhole_recovered",
				Severity:  "critical",
				Origin:    orig.name,
				Detail:    detail,
			}
		} else {
			kind := "probe_failed"
			detail := fmt.Sprintf("访问 %s 失败（连续第 %d 次）：%s", orig.name, mn.stats.ConsecutiveFailures, errStr)
			if isTLS {
				kind = "tls_timeout"
				if isTLSEOF && out.ProxyDialMs > 0 {
					detail = fmt.Sprintf("访问 %s TCP 建连已通(%dms) 但 TLS 握手 EOF（疑似上行大包/PQ-TLS 黑洞，连续第 %d 次）", orig.name, out.ProxyDialMs, mn.stats.ConsecutiveFailures)
				}
			}
			incident = &types.MonitorIncident{
				ID:        newIncID(),
				Timestamp: now,
				NodeID:    mn.stats.NodeID,
				NodeName:  mn.stats.NodeName,
				Kind:      kind,
				Severity:  "critical",
				Origin:    orig.name,
				Detail:    detail,
			}
		}
	}

	mn.stats.RecentSamples = append(mn.stats.RecentSamples, sample)
	if len(mn.stats.RecentSamples) > maxWindowSamples {
		mn.stats.RecentSamples = mn.stats.RecentSamples[len(mn.stats.RecentSamples)-maxWindowSamples:]
	}

	recomputeRollingStats(&mn.stats)

	snapshot := cloneMonitorNodeStats(mn.stats)
	mn.mu.Unlock()

	if incident == nil {
		incident = ipDriftIncident
	}

	s.publish(types.MonitorEvent{
		Type:        "monitor_sample",
		MonitorID:   s.ID,
		State:       s.StateString(),
		Cycle:       cycleNum,
		TotalProbes: totalProbes,
		NodeStats:   &snapshot,
		Incident:    incident,
	})

	// Run optional user-enabled deep checks on cycle 1 and every DeepCheckEveryN cycles
	// (only on reachable nodes, explicitly excluding concurrent burst stress).
	if ok && checks.HasDeepChecks() && (cycleNum == 1 || cycleNum%checks.DeepCheckEveryN == 0) && s.cfg.TargetURL == "" && s.ctx.Err() == nil && !s.paused.Load() {
		s.runDeepChecksForNode(cycleNum, mn, checks)
	}
}

func (s *Session) runDeepChecksForNode(cycleNum int, mn *monitoredNode, checks types.MonitorChecks) {
	timeoutMs := s.cfg.TimeoutMs
	if timeoutMs < 8000 {
		timeoutMs = 8000
	}
	timeout := time.Duration(timeoutMs) * time.Millisecond

	deep := &types.MonitorDeepCheckResult{
		Cycle:     cycleNum,
		CheckedAt: time.Now().UTC(),
	}

	var wg sync.WaitGroup
	var protoRes types.ProtocolResult
	var exitRes types.ExitQualityResult
	var servicesRes []types.ServiceCheck
	var longRes types.LongConnResult
	var stallRes types.StallBlackholeResult
	var rtRes types.RealtimeMediaResult

	// Phase 1: Lightweight Protocol + ExitQuality + Services run uncontested before heavy uplink stress
	lightDone := make(chan struct{})
	needProto := checks.UDP || checks.DNS || checks.IPv6 || checks.MTU
	if needProto || checks.ExitQuality || checks.Services {
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer close(lightDone)
			ipv4Exit := ""
			if needProto && s.ctx.Err() == nil {
				pCfg := types.ProbeConfig{
					TimeoutMs:  timeoutMs,
					EnableUDP:  checks.UDP,
					EnableDNS:  checks.DNS,
					EnableIPv6: checks.IPv6,
					EnableMTU:  checks.MTU,
				}
				protoRes = probe.RunProtocol(s.ctx, mn.proxy, pCfg, types.TLSIntegrityResult{})
				ipv4Exit = protoRes.IPv4.ExitIP
			}
			if checks.ExitQuality && s.ctx.Err() == nil {
				eqCfg := types.ProbeConfig{
					TimeoutMs:         timeoutMs,
					EnableExitQuality: true,
					EnableServices:    checks.Services,
				}
				exitRes = probe.RunExitQuality(s.ctx, mn.proxy, mn.task.Node, eqCfg, ipv4Exit)
				servicesRes = exitRes.Services
			} else if checks.Services && s.ctx.Err() == nil {
				servicesRes = probe.RunTargetServices(s.ctx, mn.proxy, timeout)
			}
		}()
	} else {
		close(lightDone)
	}

	if checks.LongConn && s.ctx.Err() == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			lcCfg := types.ProbeConfig{
				TimeoutMs:           timeoutMs,
				LongConnDurationSec: checks.LongConnDurationSec,
				LongConnIntervalSec: 2,
				TargetURL:           "https://www.gstatic.com/generate_204",
			}
			longRes = probe.RunLongConnection(s.ctx, mn.proxy, lcCfg)
		}()
	}

	if checks.StallBlackhole && s.ctx.Err() == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sbCfg := types.ProbeConfig{
				Mode:                types.ProbeModeFull,
				TimeoutMs:           timeoutMs,
				LongConnDurationSec: 12, // triggers 12s isolated zombie-pool reuse without burst stress
			}
			stallRes = probe.RunStallAndBlackhole(s.ctx, mn.task.Mapping, mn.proxy, sbCfg, types.ConnectivityResult{})
		}()
	}

	// Phase 2: Heavy RealtimeMedia (512KB/1.5MB uplink + 48x UDP) waits for lightweight Protocol/Exit/Services
	// to complete first so upload saturation never starves concurrent service or DNS probes.
	if checks.RealtimeMedia && s.ctx.Err() == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-lightDone:
			case <-s.ctx.Done():
				return
			}
			rtCfg := types.ProbeConfig{
				TimeoutMs:           timeoutMs,
				EnableRealtimeMedia: true,
				EnableUDP:           true,
			}
			// Only apply LongConn active-beat sleep if Phase 1 was skipped (no lightweight checks waited).
			if checks.LongConn && !(needProto || checks.ExitQuality || checks.Services) {
				rtCfg.LongConnDurationSec = checks.LongConnDurationSec
			}
			rtRes = probe.RunRealtimeMedia(s.ctx, mn.task.Mapping, mn.proxy, rtCfg)
		}()
	}

	wg.Wait()
	if s.ctx.Err() != nil {
		return
	}

	deep.RealtimeMedia = rtRes
	deep.LongConnection = longRes
	deep.StallBlackhole = stallRes
	deep.Protocol = protoRes
	deep.ExitQuality = exitRes
	deep.Services = servicesRes

	issues, incidents := EvaluateDeepCheckIssues(mn.stats.NodeID, mn.stats.NodeName, deep.CheckedAt, deep)
	deep.Issues = issues

	mn.mu.Lock()
	mn.stats.DeepCheck = deep
	if exitRes.ExitIP != "" {
		mn.stats.CurrentExitIP = exitRes.ExitIP
		if !strings.Contains(exitRes.ExitIP, ":") {
			mn.lastV4 = exitRes.ExitIP
		}
	}
	recomputeRollingStats(&mn.stats)
	snapshot := cloneMonitorNodeStats(mn.stats)
	mn.mu.Unlock()

	s.publish(types.MonitorEvent{
		Type:        "monitor_deep_check",
		MonitorID:   s.ID,
		State:       s.StateString(),
		Cycle:       cycleNum,
		TotalProbes: int(s.totalCount.Load()),
		NodeStats:   &snapshot,
		Incidents:   incidents,
	})
}

func cloneMonitorNodeStats(st types.MonitorNodeStats) types.MonitorNodeStats {
	cp := st
	cp.RecentSamples = append([]types.MonitorSample(nil), st.RecentSamples...)
	if st.DeepCheck != nil {
		dc := *st.DeepCheck
		dc.Issues = append([]string(nil), st.DeepCheck.Issues...)
		dc.Services = append([]types.ServiceCheck(nil), st.DeepCheck.Services...)
		cp.DeepCheck = &dc
	}
	return cp
}

// EvaluateDeepCheckIssues summarizes any anomalies found in optional deep checks
// into concise labels and MonitorIncidents.
func EvaluateDeepCheckIssues(nodeID, nodeName string, ts time.Time, deep *types.MonitorDeepCheckResult) ([]string, []types.MonitorIncident) {
	if deep == nil {
		return nil, nil
	}
	var issues []string
	var incidents []types.MonitorIncident
	add := func(label, kind, severity, detail string) {
		issues = append(issues, label)
		incidents = append(incidents, types.MonitorIncident{
			ID:        newIncID(),
			Timestamp: ts,
			NodeID:    nodeID,
			NodeName:  nodeName,
			Kind:      kind,
			Severity:  severity,
			Detail:    detail,
		})
	}

	if deep.RealtimeMedia.Tested {
		up := deep.RealtimeMedia.Uplink
		if up.Tested {
			if !up.SmallOK {
				add("上行失败", "uplink_stalled", "critical", "持续上行探活失败（512KB 上传超时或中断）")
			} else if !up.SustainedOK {
				add("大块上行卡死", "uplink_stalled", "critical", fmt.Sprintf("持续上行 1.5MB 中途卡死（512KB 仅 %.1fMbps）", up.SmallMbps))
			} else if up.BufferbloatMs >= 150 {
				add("上行延迟膨胀", "uplink_stalled", "warning", fmt.Sprintf("上行负载下并发 UDP 延迟膨胀 +%dms（Bufferbloat）", up.BufferbloatMs))
			}
		}
		udp := deep.RealtimeMedia.UDPPacing
		if udp.Tested {
			if !udp.OK || udp.LossRate >= 0.15 {
				add("实时 UDP 异常", "udp_pacing_bad", "critical", fmt.Sprintf("1196B 实时 UDP 媒体流丢包 %.0f%%（%d/%d）", udp.LossRate*100, udp.PacketsReceived, udp.PacketsSent))
			} else if deep.RealtimeMedia.SuspectedUoTBloat {
				add("疑似 UoT 膨胀", "udp_pacing_bad", "warning", fmt.Sprintf("1196B 实时 UDP 延迟放大 %.1f×（P95 %dms）", udp.LatencyRatio, udp.P95Ms))
			}
		}
	}

	if deep.LongConnection.Tested {
		lc := deep.LongConnection
		if lc.IdleTested && !lc.IdleSurvived {
			add("长连静默断流", "longconn_dropped", "critical", fmt.Sprintf("长连接静默 %ds 后原连接无法恢复（疑似 NAT/AnyTLS 静默断流）", lc.IdleDurationSec))
		} else if lc.HoldRatio < 0.85 || lc.DropCount > 0 {
			add("长连不稳定", "longconn_dropped", "warning", fmt.Sprintf("长连接保活率 %.0f%%（中断 %d 次）", lc.HoldRatio*100, lc.DropCount))
		}
	}

	if deep.StallBlackhole.Tested {
		sb := deep.StallBlackhole
		if sb.PoolReuseTested && (sb.PoolReuseFailures > 0 || sb.PoolReuseStalls > 0) {
			add("僵尸复用异常", "blackhole_reuse", "critical", fmt.Sprintf("闲置 %ds 后连接池复用异常（失败 %d / 卡顿 %d）", sb.PoolIdleSec, sb.PoolReuseFailures, sb.PoolReuseStalls))
		}
		if sb.ColdDomainTested && sb.ColdStalls > 0 {
			add("冷域名首开卡顿", "blackhole_reuse", "warning", fmt.Sprintf("冷域名首开卡顿 %d/%d 次", sb.ColdStalls, sb.ColdAttempts))
		}
	}

	if deep.Protocol.UDP.Tested && !deep.Protocol.UDP.Supported {
		add("UDP 不可用", "protocol_issue", "warning", "UDP 转发不可用或被阻断")
	}
	if deep.Protocol.DNS.Tested && !deep.Protocol.DNS.OK {
		add("DNS 异常", "protocol_issue", "warning", "远端 DNS 解析异常或疑似污染")
	}
	if deep.Protocol.IPv6.Tested && (deep.Protocol.IPv6Blackhole || deep.Protocol.DualStackTrap) {
		add("IPv6 黑洞", "protocol_issue", "warning", "检测到 IPv6 静默黑洞或双栈回退陷阱")
	}
	if deep.Protocol.MTUPayload.Tested && !deep.Protocol.MTUPayload.OK {
		mtu := deep.Protocol.MTUPayload
		if mtu.UplinkBlackhole {
			add("上行大包 MTU 黑洞", "protocol_issue", "warning",
				fmt.Sprintf("小包可通但 %dB 上行大包/PQ-TLS 首包异常（%d/%d 通过），现代浏览器与 API 易遇 3s EOF",
					mtu.UplinkPacketBytes, mtu.UplinkSuccesses, mtu.UplinkAttempts))
		} else if mtu.UplinkTested && !mtu.UplinkOK {
			add("上行大包异常", "protocol_issue", "warning",
				fmt.Sprintf("%dB 上行大包探测失败（%d/%d 通过），存在 PMTU/分片丢包风险",
					mtu.UplinkPacketBytes, mtu.UplinkSuccesses, mtu.UplinkAttempts))
		} else {
			add("MTU 分片异常", "protocol_issue", "warning", "32KB 中包下行失败或中途断流")
		}
	}

	if deep.ExitQuality.Tested && deep.ExitQuality.CaptchaCheck.FrictionLevel == "high" {
		add("高验证摩擦", "exit_risk", "warning", "出口 IP 触发高强度人机验证 / WAF 拦截")
	}

	if len(deep.Services) > 0 {
		var bad []string
		for _, svc := range deep.Services {
			if !svc.Reachable || svc.Blocked {
				bad = append(bad, svc.Name)
			}
		}
		if len(bad) > 0 {
			sev := "warning"
			if len(bad) >= 3 {
				sev = "critical"
			}
			add(fmt.Sprintf("%d 项服务受限", len(bad)), "service_blocked", sev, "以下目标服务不可达或受限："+strings.Join(bad, "、"))
		}
	}

	return issues, incidents
}

func recomputeRollingStats(st *types.MonitorNodeStats) {
	n := len(st.RecentSamples)
	if n == 0 {
		return
	}
	okCount := 0
	var okTotals []int64
	var sumTotal, sumTLS int64
	var stalledCount int
	for _, sp := range st.RecentSamples {
		if sp.OK {
			okCount++
			okTotals = append(okTotals, sp.TotalMs)
			sumTotal += sp.TotalMs
			sumTLS += sp.TLSMs
		}
		if sp.Stalled {
			stalledCount++
		}
	}
	st.WindowUptime = float64(okCount) / float64(n)

	if len(okTotals) > 0 {
		sorted := make([]int64, len(okTotals))
		copy(sorted, okTotals)
		sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
		st.MinMs = sorted[0]
		st.AvgMs = sumTotal / int64(len(okTotals))
		st.AvgTLSMs = sumTLS / int64(len(okTotals))
		st.P50Ms = pct(sorted, 0.50)
		st.P95Ms = pct(sorted, 0.95)
		st.MaxMs = sorted[len(sorted)-1]
		if len(okTotals) >= 2 {
			var sum float64
			for i := 1; i < len(okTotals); i++ {
				sum += math.Abs(float64(okTotals[i] - okTotals[i-1]))
			}
			st.JitterMs = int64(math.Round(sum / float64(len(okTotals)-1)))
		}
	}

	hasDeepIssue := st.DeepCheck != nil && len(st.DeepCheck.Issues) > 0
	switch {
	case st.ConsecutiveFailures >= 2 || st.WindowUptime < 0.80:
		st.State = "down"
	case st.ConsecutiveFailures > 0 || st.WindowUptime < 0.96 || stalledCount > 0 || st.P95Ms >= 1000 || st.JitterMs >= 160 || hasDeepIssue:
		st.State = "flaky"
	default:
		st.State = "stable"
	}
}

func fetchLightweightExitIP(ctx context.Context, proxy C.Proxy, timeout time.Duration) string {
	client := probe.NewHTTPClient(proxy, timeout, true)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.cloudflare.com/cdn-cgi/trace", nil)
	if err != nil {
		return ""
	}
	req.Header.Set("User-Agent", "ProxyPulse-Monitor/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return ""
	}
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "ip=") {
			return strings.TrimSpace(strings.TrimPrefix(line, "ip="))
		}
	}
	return ""
}

func pct(sorted []int64, p float64) int64 {
	if len(sorted) == 0 {
		return 0
	}
	if len(sorted) == 1 {
		return sorted[0]
	}
	idx := p * float64(len(sorted)-1)
	lo := int(math.Floor(idx))
	hi := int(math.Ceil(idx))
	if lo == hi {
		return sorted[lo]
	}
	frac := idx - float64(lo)
	return int64(math.Round(float64(sorted[lo])*(1-frac) + float64(sorted[hi])*frac))
}

func minDur(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

func newIncID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

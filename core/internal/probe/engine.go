package probe

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/score"
	"github.com/proxypulse/healthcore/internal/types"
)

// EventSink receives live diagnostic progress events during a test run.
type EventSink func(ev types.RunEvent)

// NodeTask pairs parsed Node metadata with its raw mihomo mapping.
type NodeTask struct {
	Node    types.ProxyNode
	Mapping map[string]any
}

// RunAll orchestrates concurrent multi-dimension health probing across selected proxy nodes.
func RunAll(
	ctx context.Context,
	runID string,
	tasks []NodeTask,
	cfg types.ProbeConfig,
	emit EventSink,
) []types.NodeHealthReport {
	cfg.Normalize()
	total := len(tasks)
	reports := make([]types.NodeHealthReport, total)

	if emit != nil {
		emit(types.RunEvent{
			Type:       "run_started",
			RunID:      runID,
			TotalNodes: total,
			Message:    fmt.Sprintf("开始检测 %d 个节点（模式: %s）", total, cfg.Mode),
		})
	}

	sem := make(chan struct{}, cfg.Concurrency)
	var wg sync.WaitGroup
	var completed atomic.Int32

	for i, task := range tasks {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, t NodeTask) {
			defer wg.Done()
			defer func() { <-sem }()

			rep := EvaluateNode(ctx, runID, t, cfg, total, &completed, emit)
			reports[idx] = rep
			done := int(completed.Add(1))
			if emit != nil {
				emit(types.RunEvent{
					Type:           "node_completed",
					RunID:          runID,
					NodeID:         t.Node.ID,
					NodeName:       t.Node.Name,
					CompletedNodes: done,
					TotalNodes:     total,
					Report:         &rep,
				})
			}
		}(i, task)
	}

	wg.Wait()

	if emit != nil {
		evType := "run_completed"
		msg := fmt.Sprintf("检测完成，共评估 %d 个节点", int(completed.Load()))
		if ctx.Err() != nil {
			evType = "run_cancelled"
			msg = "检测已中止"
		}
		emit(types.RunEvent{
			Type:           evType,
			RunID:          runID,
			CompletedNodes: int(completed.Load()),
			TotalNodes:     total,
			Message:        msg,
		})
	}
	return reports
}

// EvaluateNode executes all configured health dimensions for one proxy node via mihomo.
func EvaluateNode(
	ctx context.Context,
	runID string,
	task NodeTask,
	cfg types.ProbeConfig,
	total int,
	completed *atomic.Int32,
	emit EventSink,
) types.NodeHealthReport {
	start := time.Now()
	report := types.NodeHealthReport{
		NodeID:         task.Node.ID,
		ProfileID:      task.Node.ProfileID,
		ProfileName:    task.Node.ProfileName,
		NodeName:       task.Node.Name,
		NodeType:       task.Node.Type,
		Server:         task.Node.Server,
		Port:           task.Node.Port,
		DeclaredRegion: task.Node.DeclaredRegion,
		TestedAt:       start.UTC(),
		Mode:           cfg.Mode,
	}

	stage := func(stageName, msg string) {
		if emit == nil {
			return
		}
		done := 0
		if completed != nil {
			done = int(completed.Load())
		}
		emit(types.RunEvent{
			Type:           "node_stage",
			RunID:          runID,
			NodeID:         task.Node.ID,
			NodeName:       task.Node.Name,
			Stage:          stageName,
			CompletedNodes: done,
			TotalNodes:     total,
			Message:        msg,
		})
	}

	proxy, err := config.BuildProxy(task.Mapping)
	if err != nil {
		report.GateFailureReasons = []string{fmt.Sprintf("mihomo 初始化节点失败: %v", err)}
		report.DurationMs = time.Since(start).Milliseconds()
		score.Evaluate(&report)
		return report
	}
	defer proxy.Close()

	// Stage 1: Connectivity, Dial/TLS/TTFB breakdown, P50/P95/P99 & Jitter
	stage("connectivity", "正在检测端到端握手、延迟分位数与抖动...")
	connRes, tlsIntegrity := RunConnectivity(ctx, proxy, cfg)
	report.Connectivity = connRes

	// Early short-circuit if node is completely unreachable (0 successes)
	if connRes.Successes == 0 || ctx.Err() != nil {
		report.Protocol.TLSIntegrity = tlsIntegrity
		report.DurationMs = time.Since(start).Milliseconds()
		score.Evaluate(&report)
		return report
	}

	// Stage 2: Concurrency Burst Stress
	if cfg.BurstConcurrency > 0 && ctx.Err() == nil {
		stage("burst", fmt.Sprintf("正在进行 %d 并发承压与复用测试...", cfg.BurstConcurrency))
		report.Connectivity.Burst = RunBurst(ctx, proxy, cfg)
	}

	// Stage 3: Stagger lightweight protocol/exit/service checks before heavy RealtimeMedia uplink
	// so sustained 512KB/1.5MB uploads never starve concurrent service/DNS/MTU probes on fragile links.
	var wg sync.WaitGroup
	var protoRes types.ProtocolResult
	var exitRes types.ExitQualityResult
	var longRes types.LongConnResult
	var stallRes types.StallBlackholeResult
	var rtRes types.RealtimeMediaResult

	lightDone := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		defer close(lightDone)
		stage("protocol", "正在检测 UDP/NAT、DNS 健康度、IPv4/IPv6 黑洞与双向 MTU...")
		protoRes = RunProtocol(ctx, proxy, cfg, tlsIntegrity)
		if cfg.EnableExitQuality && ctx.Err() == nil {
			stage("exit_quality", "正在检测出口 IP 声誉、人机验证与目标业务可达性...")
			exitRes = RunExitQuality(ctx, proxy, task.Node, cfg, protoRes.IPv4.ExitIP)
		}
	}()

	if cfg.LongConnDurationSec > 0 && ctx.Err() == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stage("long_conn", fmt.Sprintf("正在测试长连接静默保活与僵尸复用黑洞（%ds）...", cfg.LongConnDurationSec))
			longRes = RunLongConnection(ctx, proxy, cfg)
		}()
	}

	if ctx.Err() == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			stallRes = RunStallAndBlackhole(ctx, task.Mapping, proxy, cfg, report.Connectivity)
		}()
	}

	if cfg.EnableRealtimeMedia && ctx.Err() == nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Wait for lightweight protocol/exit/service checks to finish before heavy uplink stress
			select {
			case <-lightDone:
			case <-ctx.Done():
				return
			}
			stage("realtime_media", "正在检测持续上行吞吐、Bufferbloat 与 1196B 实时 UDP 媒体流...")
			rtCfg := cfg
			// Already waited past lightweight checks (~4-6s), avoid redundant extra delay
			rtCfg.LongConnDurationSec = 0
			rtRes = RunRealtimeMedia(ctx, task.Mapping, proxy, rtCfg)
		}()
	}

	wg.Wait()

	report.Protocol = protoRes
	report.ExitQuality = exitRes
	report.LongConnection = longRes
	report.StallBlackhole = stallRes
	report.RealtimeMedia = rtRes

	stage("scoring", "正在汇总健康评分与场景标签...")
	report.DurationMs = time.Since(start).Milliseconds()
	score.Evaluate(&report)
	return report
}

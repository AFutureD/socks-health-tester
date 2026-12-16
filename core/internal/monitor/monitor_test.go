package monitor

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/proxypulse/healthcore/internal/probe"
	"github.com/proxypulse/healthcore/internal/types"
)

func TestMonitorStartPauseResumeStop(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer ts.Close()

	// Use direct proxy mapping (mihomo supports type: direct? Or socks5; let's use direct!)
	// Wait: adapter.ParseProxy supports "direct" only via builtin; use an HTTP proxy pointing to httptest?
	// Even simpler: test Session lifecycle with a socks5 proxy pointing to closed port -> records failed probe cleanly!
	tasks := []probe.NodeTask{
		{
			Node: types.ProxyNode{
				ID:   "n1",
				Name: "测试节点",
				Type: "socks5",
			},
			Mapping: map[string]any{
				"name":   "测试节点",
				"type":   "socks5",
				"server": "127.0.0.1",
				"port":   1,
			},
		},
	}

	sess, err := NewSession("mon-test-1", tasks, types.MonitorConfig{
		IntervalSec: 10,
		Concurrency: 1,
		TimeoutMs:   1500,
		TargetURL:   ts.URL,
	})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}

	ch, done := sess.Subscribe()
	if done || ch == nil {
		t.Fatalf("expected active subscription")
	}
	sess.Start()

	// Wait for first sample event
	deadline := time.After(4 * time.Second)
	gotSample := false
	for !gotSample {
		select {
		case ev := <-ch:
			if ev.Type == "monitor_sample" && ev.NodeStats != nil {
				gotSample = true
			}
		case <-deadline:
			t.Fatalf("timed out waiting for first monitor_sample")
		}
	}

	sess.Pause()
	if sess.StateString() != "paused" {
		t.Fatalf("expected paused state, got %s", sess.StateString())
	}

	sess.Resume()
	if sess.StateString() != "running" {
		t.Fatalf("expected running state, got %s", sess.StateString())
	}

	sess.Stop()
	if sess.StateString() != "stopped" {
		t.Fatalf("expected stopped state, got %s", sess.StateString())
	}
}

func TestMonitorChecksLiveUpdateAndDeepEvaluation(t *testing.T) {
	tasks := []probe.NodeTask{
		{
			Node: types.ProxyNode{ID: "n1", Name: "新加坡 01", Type: "socks5"},
			Mapping: map[string]any{
				"name": "新加坡 01", "type": "socks5", "server": "127.0.0.1", "port": 1,
			},
		},
	}

	sess, err := NewSession("mon-checks-1", tasks, types.MonitorConfig{IntervalSec: 30})
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Stop()

	def := sess.Checks()
	if !def.RetryOnStall || !def.ExitIPDrift || def.HasDeepChecks() || def.DeepCheckEveryN != 5 {
		t.Fatalf("unexpected default checks: %+v", def)
	}

	updated := def
	updated.RealtimeMedia = true
	updated.LongConn = true
	updated.Services = true
	updated.DeepCheckEveryN = 10
	updated.LongConnDurationSec = 20
	sess.UpdateChecks(updated)

	got := sess.Checks()
	if got.EnabledDeepCount() != 3 || got.DeepCheckEveryN != 10 || got.LongConnDurationSec != 20 {
		t.Fatalf("unexpected updated checks: %+v", got)
	}

	deep := &types.MonitorDeepCheckResult{
		Cycle:     1,
		CheckedAt: time.Now().UTC(),
		RealtimeMedia: types.RealtimeMediaResult{
			Tested:            true,
			SuspectedUoTBloat: true,
			Uplink:            types.UplinkProbeResult{Tested: true, SmallOK: true, SmallMbps: 2.1, SustainedOK: false},
			UDPPacing:         types.UDPPacingResult{Tested: true, OK: true, P95Ms: 240, LatencyRatio: 3.2},
		},
		LongConnection: types.LongConnResult{
			Tested: true, IdleTested: true, IdleDurationSec: 15, IdleSurvived: false,
		},
		StallBlackhole: types.StallBlackholeResult{
			Tested: true, PoolReuseTested: true, PoolIdleSec: 12, PoolReuseFailures: 1,
		},
		Protocol: types.ProtocolResult{
			UDP:        types.UDPResult{Tested: true, Supported: false},
			DNS:        types.DNSResult{Tested: true, OK: false},
			IPv6:       types.StackResult{Tested: true, OK: false},
			IPv6Blackhole: true,
			MTUPayload: types.MTUResult{Tested: true, OK: false},
		},
		ExitQuality: types.ExitQualityResult{
			Tested:       true,
			CaptchaCheck: types.CaptchaResult{Tested: true, FrictionLevel: "high"},
		},
		Services: []types.ServiceCheck{
			{Name: "OpenAI API", Reachable: false, Blocked: true},
			{Name: "Claude", Reachable: true, Blocked: false},
		},
	}

	issues, incidents := EvaluateDeepCheckIssues("n1", "新加坡 01", deep.CheckedAt, deep)
	if len(issues) != 10 || len(incidents) != 10 {
		t.Fatalf("expected 10 deep-check issues/incidents, got issues=%d (%v) incidents=%d", len(issues), issues, len(incidents))
	}

	// Verify uplink large-packet MTU blackhole produces a dedicated descriptive issue
	bhDeep := &types.MonitorDeepCheckResult{
		Cycle:     2,
		CheckedAt: time.Now().UTC(),
		Protocol: types.ProtocolResult{
			MTUPayload: types.MTUResult{
				Tested:            true,
				OK:                false,
				UplinkTested:      true,
				UplinkOK:          false,
				UplinkPacketBytes: 2048,
				UplinkAttempts:    3,
				UplinkSuccesses:   0,
				UplinkBlackhole:   true,
			},
		},
	}
	bhIssues, _ := EvaluateDeepCheckIssues("n1", "新加坡 01", bhDeep.CheckedAt, bhDeep)
	if len(bhIssues) != 1 || bhIssues[0] != "上行大包 MTU 黑洞" {
		t.Fatalf("expected 上行大包 MTU 黑洞 issue, got %v", bhIssues)
	}
}

package score

import (
	"testing"

	"github.com/proxypulse/healthcore/internal/types"
)

func TestEvaluateHealthyResidentialNode(t *testing.T) {
	match := true
	r := &types.NodeHealthReport{
		NodeName: "JP-Residential",
		Connectivity: types.ConnectivityResult{
			Attempts:    5,
			Successes:   5,
			SuccessRate: 1.0,
			P50Ms:       120,
			P95Ms:       180,
			JitterMs:    15,
			Burst: types.BurstResult{
				Tested:      true,
				Concurrency: 10,
				Succeeded:   10,
			},
		},
		LongConnection: types.LongConnResult{
			Tested:          true,
			PlannedSec:      18,
			HeldSec:         18,
			HoldRatio:       1.0,
			HeartbeatsSent:  4,
			HeartbeatsAcked: 4,
			AvgHeartbeatMs:  120,
			JitterMs:        12,
			IdleTested:      true,
			IdleDurationSec: 12,
			IdleSurvived:    true,
			PostIdleRTTMs:   140,
		},
		Protocol: types.ProtocolResult{
			UDP:          types.UDPResult{Tested: true, Supported: true, LossRate: 0, NATType: "cone"},
			DNS:          types.DNSResult{Tested: true, OK: true, AvgRTTMs: 80, Poisoned: false},
			IPv4:         types.StackResult{Tested: true, OK: true},
			IPv6:         types.StackResult{Tested: true, OK: true},
			TLSIntegrity: types.TLSIntegrityResult{Tested: true, OK: true, MITMSuspected: false},
			MTUPayload:   types.MTUResult{Tested: true, OK: true, ExpectedBytes: 32768, ReceivedBytes: 32768},
		},
		ExitQuality: types.ExitQualityResult{
			Tested:             true,
			ExitIP:             "203.0.113.5",
			CountryCode:        "JP",
			IPType:             "residential",
			RiskLevel:          "low",
			GeoMatchesDeclared: &match,
			CaptchaCheck:       types.CaptchaResult{Tested: true, FrictionLevel: "none"},
			Services: []types.ServiceCheck{
				{Name: "OpenAI API", Category: "ai", Reachable: true},
				{Name: "Claude", Category: "ai", Reachable: true},
				{Name: "GitHub", Category: "dev", Reachable: true},
			},
		},
	}

	Evaluate(r)

	if !r.GatePassed {
		t.Fatalf("expected gate to pass, failed: %v", r.GateFailureReasons)
	}
	if r.Status != types.StatusHealthy {
		t.Fatalf("expected healthy status, got %s (score=%d)", r.Status, r.OverallScore)
	}
	if r.Grade != "S" {
		t.Fatalf("expected S grade, got %s (score=%d)", r.Grade, r.OverallScore)
	}
}

func TestEvaluateGateFailureOnDNSPoison(t *testing.T) {
	r := &types.NodeHealthReport{
		NodeName: "Poisoned-Node",
		Connectivity: types.ConnectivityResult{
			Attempts:    5,
			Successes:   5,
			SuccessRate: 1.0,
			P95Ms:       150,
			JitterMs:    10,
		},
		Protocol: types.ProtocolResult{
			DNS: types.DNSResult{Tested: true, OK: true, Poisoned: true},
		},
	}

	Evaluate(r)

	if r.GatePassed {
		t.Fatalf("expected gate to fail on DNS poisoning")
	}
	if r.Status != types.StatusUnhealthy || r.Grade != "F" {
		t.Fatalf("expected unhealthy/F, got %s/%s (score=%d)", r.Status, r.Grade, r.OverallScore)
	}
}

func TestEvaluateHighJitterAndIdleDropArePenalized(t *testing.T) {
	r := &types.NodeHealthReport{
		NodeName: "Flaky-Node",
		Connectivity: types.ConnectivityResult{
			Attempts:    10,
			Successes:   10,
			SuccessRate: 1.0,
			P95Ms:       900,
			JitterMs:    300,
			Burst:       types.BurstResult{Tested: true, Concurrency: 10, Succeeded: 10},
		},
		LongConnection: types.LongConnResult{
			Tested:          true,
			PlannedSec:      18,
			HeldSec:         18,
			HoldRatio:       0.75,
			HeartbeatsSent:  4,
			HeartbeatsAcked: 3,
			IdleTested:      true,
			IdleDurationSec: 12,
			IdleSurvived:    false,
			DropCount:       1,
		},
		Protocol: types.ProtocolResult{
			UDP:          types.UDPResult{Tested: true, Supported: true, NATType: "cone"},
			DNS:          types.DNSResult{Tested: true, OK: true, AvgRTTMs: 80},
			IPv4:         types.StackResult{Tested: true, OK: true},
			TLSIntegrity: types.TLSIntegrityResult{Tested: true, OK: true},
		},
	}

	Evaluate(r)

	if r.Status == types.StatusHealthy || r.OverallScore >= 70 {
		t.Fatalf("expected degraded/unhealthy <70 for high-jitter + idle-drop node, got %s (score=%d, grade=%s)", r.Status, r.OverallScore, r.Grade)
	}
}

func TestEvaluateStalledUplinkCapsHealthyNode(t *testing.T) {
	r := &types.NodeHealthReport{
		NodeName: "FastDown-DeadUp-AnyTLS",
		Connectivity: types.ConnectivityResult{
			Attempts:    10,
			Successes:   10,
			SuccessRate: 1.0,
			P50Ms:       180,
			P95Ms:       250,
			JitterMs:    18,
			Burst:       types.BurstResult{Tested: true, Concurrency: 10, Succeeded: 10, MaxMs: 400},
		},
		LongConnection: types.LongConnResult{
			Tested:          true,
			PlannedSec:      18,
			HeldSec:         18,
			HoldRatio:       1.0,
			HeartbeatsSent:  4,
			HeartbeatsAcked: 4,
			AvgHeartbeatMs:  160,
			JitterMs:        12,
			IdleTested:      true,
			IdleDurationSec: 12,
			IdleSurvived:    true,
			PostIdleRTTMs:   180,
		},
		Protocol: types.ProtocolResult{
			UDP:          types.UDPResult{Tested: true, Supported: true, NATType: "cone"},
			DNS:          types.DNSResult{Tested: true, OK: true, AvgRTTMs: 70},
			IPv4:         types.StackResult{Tested: true, OK: true},
			TLSIntegrity: types.TLSIntegrityResult{Tested: true, OK: true},
			MTUPayload:   types.MTUResult{Tested: true, OK: true, ExpectedBytes: 32768, ReceivedBytes: 32768},
		},
		RealtimeMedia: types.RealtimeMediaResult{
			Tested:            true,
			SuspectedUoTBloat: true,
			Uplink: types.UplinkProbeResult{
				Tested:         true,
				OK:             false,
				SmallBytes:     512 * 1024,
				SmallOK:        true,
				SmallMbps:      2.3,
				SustainedBytes: 1536 * 1024,
				SustainedOK:    false,
				Stalled:        true,
				Error:          "1.5MB 持续上行超时",
			},
			UDPPacing: types.UDPPacingResult{
				Tested:          true,
				OK:              true,
				PacketsSent:     48,
				PacketsReceived: 48,
				IdleRTTMs:       77,
				P50Ms:           150,
				P95Ms:           237,
				MaxMs:           255,
				JitterMs:        16,
				LatencyRatio:    3.1,
				LargeMTUOK:      true,
			},
		},
	}

	Evaluate(r)

	if r.Status == types.StatusHealthy || r.OverallScore > 66 {
		t.Fatalf("expected stalled-uplink node to be capped <=66 (degraded), got %s (score=%d, grade=%s)", r.Status, r.OverallScore, r.Grade)
	}
	if r.RealtimeMedia.Ready {
		t.Fatalf("expected RealtimeMedia.Ready=false for stalled uplink")
	}

	hasUplinkTag, hasBloatTag := false, false
	for _, tg := range r.Tags {
		if tg.ID == "uplink_stalled" {
			hasUplinkTag = true
		}
		if tg.ID == "uot_hol_bloat" {
			hasBloatTag = true
		}
	}
	if !hasUplinkTag || !hasBloatTag {
		t.Fatalf("expected uplink_stalled and uot_hol_bloat tags, got %+v", r.Tags)
	}
}

func TestEvaluateRealtimeReadyNodeGetsPositiveTag(t *testing.T) {
	r := &types.NodeHealthReport{
		NodeName: "Smooth-SS-SG",
		Connectivity: types.ConnectivityResult{
			Attempts:    10,
			Successes:   10,
			SuccessRate: 1.0,
			P50Ms:       150,
			P95Ms:       210,
			JitterMs:    14,
			Burst:       types.BurstResult{Tested: true, Concurrency: 10, Succeeded: 10, MaxMs: 360},
		},
		Protocol: types.ProtocolResult{
			UDP:          types.UDPResult{Tested: true, Supported: true, NATType: "cone"},
			DNS:          types.DNSResult{Tested: true, OK: true, AvgRTTMs: 70},
			IPv4:         types.StackResult{Tested: true, OK: true},
			TLSIntegrity: types.TLSIntegrityResult{Tested: true, OK: true},
		},
		RealtimeMedia: types.RealtimeMediaResult{
			Tested: true,
			Uplink: types.UplinkProbeResult{
				Tested:         true,
				OK:             true,
				SmallOK:        true,
				SmallMbps:      7.2,
				SustainedOK:    true,
				SustainedMbps:  21.0,
				IdleUDPRTTMs:   95,
				LoadedUDPP50Ms: 95,
				LoadedUDPP95Ms: 98,
				LoadedUDPSent:  6,
				LoadedUDPRecv:  6,
				BufferbloatMs:  3,
			},
			UDPPacing: types.UDPPacingResult{
				Tested:          true,
				OK:              true,
				PacketsSent:     48,
				PacketsReceived: 47,
				LossRate:        0.02,
				IdleRTTMs:       85,
				P50Ms:           84,
				P95Ms:           93,
				MaxMs:           94,
				JitterMs:        2,
				LatencyRatio:    1.1,
				LargeMTUOK:      true,
			},
		},
	}

	Evaluate(r)

	if !r.RealtimeMedia.Ready || r.RealtimeMedia.Score < 90 {
		t.Fatalf("expected RealtimeMedia Ready=true & score>=90, got ready=%v score=%d", r.RealtimeMedia.Ready, r.RealtimeMedia.Score)
	}
	found := false
	for _, tg := range r.Tags {
		if tg.ID == "realtime_ready" {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected realtime_ready tag, got %+v", r.Tags)
	}
}

func TestBuildHumanSummaryAndComparisonVerdict(t *testing.T) {
	good := types.NodeHealthReport{
		NodeID:      "provider-a:sg1",
		ProfileName: "主力订阅",
		NodeName:    "🇸🇬 新加坡 01",
		Connectivity: types.ConnectivityResult{
			Attempts: 10, Successes: 10, SuccessRate: 1.0, P50Ms: 140, P95Ms: 210, JitterMs: 12,
			Burst: types.BurstResult{Tested: true, Concurrency: 10, Succeeded: 10, MaxMs: 320},
		},
		Protocol: types.ProtocolResult{
			UDP: types.UDPResult{Tested: true, Supported: true, NATType: "cone"},
			DNS: types.DNSResult{Tested: true, OK: true, AvgRTTMs: 60},
		},
		RealtimeMedia: types.RealtimeMediaResult{
			Tested: true,
			Uplink: types.UplinkProbeResult{
				Tested: true, OK: true, SmallOK: true, SmallMbps: 7.5, SustainedOK: true, SustainedMbps: 21.2,
				IdleUDPRTTMs: 90, LoadedUDPP50Ms: 92, LoadedUDPP95Ms: 93, LoadedUDPSent: 6, LoadedUDPRecv: 6, BufferbloatMs: 3,
			},
			UDPPacing: types.UDPPacingResult{
				Tested: true, OK: true, PacketsSent: 48, PacketsReceived: 47, LossRate: 0.02,
				IdleRTTMs: 85, P50Ms: 84, P95Ms: 92, JitterMs: 2, LatencyRatio: 1.1, LargeMTUOK: true,
			},
		},
	}
	Evaluate(&good)

	badUp := types.NodeHealthReport{
		NodeID:      "provider-b:sg2",
		ProfileName: "备用订阅",
		NodeName:    "🇸🇬 新加坡 02",
		Connectivity: types.ConnectivityResult{
			Attempts: 10, Successes: 10, SuccessRate: 1.0, P50Ms: 160, P95Ms: 230, JitterMs: 16,
			Burst: types.BurstResult{Tested: true, Concurrency: 10, Succeeded: 10, MaxMs: 380},
		},
		Protocol: types.ProtocolResult{
			UDP: types.UDPResult{Tested: true, Supported: true, NATType: "cone"},
			DNS: types.DNSResult{Tested: true, OK: true, AvgRTTMs: 60},
		},
		RealtimeMedia: types.RealtimeMediaResult{
			Tested:            true,
			SuspectedUoTBloat: true,
			Uplink: types.UplinkProbeResult{
				Tested: true, SmallOK: true, SmallMbps: 2.3, SustainedOK: false, Stalled: true,
			},
			UDPPacing: types.UDPPacingResult{
				Tested: true, OK: true, PacketsSent: 48, PacketsReceived: 48,
				IdleRTTMs: 77, P50Ms: 150, P95Ms: 237, JitterMs: 16, LatencyRatio: 3.1, LargeMTUOK: true,
			},
		},
	}
	Evaluate(&badUp)

	hs := BuildHumanSummary(badUp)
	if hs.TopIssue == "" || len(hs.Scenarios) != 4 {
		t.Fatalf("expected plain-Chinese top issue & 4 scenarios, got %+v", hs)
	}
	if hs.Scenarios[3].Level != "bad" {
		t.Fatalf("expected media scenario level=bad for stalled uplink, got %+v", hs.Scenarios[3])
	}

	winnerID, verdict := BuildComparisonVerdict([]types.NodeHealthReport{badUp, good})
	if winnerID != good.NodeID || verdict == "" {
		t.Fatalf("expected primary SG 01 to win comparison, got winner=%s verdict=%s", winnerID, verdict)
	}
}


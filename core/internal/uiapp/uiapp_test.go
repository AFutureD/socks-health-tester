package uiapp

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/netenv"
	"github.com/proxypulse/healthcore/internal/storage"
	"github.com/proxypulse/healthcore/internal/types"
)

func TestComputeIntervalMetricsWindowFiltering(t *testing.T) {
	now := time.Now()
	samples := []types.MonitorSample{
		{Seq: 1, Timestamp: now.Add(-20 * time.Minute), Origin: "Google Edge", OK: true, TotalMs: 999, TLSMs: 400},
		{Seq: 2, Timestamp: now.Add(-2 * time.Minute), Origin: "GitHub API", OK: true, TotalMs: 100, TLSMs: 40},
		{Seq: 3, Timestamp: now.Add(-1 * time.Minute), Origin: "OpenAI API", OK: true, TotalMs: 200, TLSMs: 60},
		{Seq: 4, Timestamp: now.Add(-15 * time.Second), Origin: "Claude API", OK: true, TotalMs: 300, TLSMs: 80},
	}

	m5 := ComputeIntervalMetrics(samples, Window5m)
	if m5.Total != 3 || m5.Successes != 3 || m5.AvgMs != 200 || m5.P50Ms != 200 || m5.P95Ms != 290 || m5.AvgTLSMs != 60 {
		t.Fatalf("unexpected Window5m metrics: %+v", m5)
	}

	mAll := ComputeIntervalMetrics(samples, WindowAll)
	if mAll.Total != 4 || mAll.MaxMs != 999 {
		t.Fatalf("unexpected WindowAll metrics: %+v", mAll)
	}
}

func TestOriginHealthLevelAndTLSEOFStateLabel(t *testing.T) {
	if got := originHealthLevel(4, 4, 300); got != "good" {
		t.Fatalf("4/4 fast want good, got %s", got)
	}
	if got := originHealthLevel(4, 4, 900); got != "warn" {
		t.Fatalf("4/4 slow want warn, got %s", got)
	}
	if got := originHealthLevel(3, 4, 350); got != "warn" {
		t.Fatalf("3/4 (75%%) want warn, got %s", got)
	}
	if got := originHealthLevel(39, 40, 350); got != "warn" {
		t.Fatalf("39/40 want warn, got %s", got)
	}
	if got := originHealthLevel(2, 4, 350); got != "bad" {
		t.Fatalf("2/4 (50%%) want bad, got %s", got)
	}
	if got := originHealthLevel(0, 4, 0); got != "bad" {
		t.Fatalf("0/4 want bad, got %s", got)
	}

	now := time.Now()
	eofSamples := []types.MonitorSample{
		{Seq: 1, Timestamp: now.Add(-2 * time.Minute), OK: true, TotalMs: 280},
		{Seq: 2, Timestamp: now.Add(-1 * time.Minute), OK: false, ProxyDialMs: 52, Error: "TLS 握手失败: EOF"},
		{Seq: 3, Timestamp: now.Add(-30 * time.Second), OK: false, ProxyDialMs: 49, Error: "TLS 握手失败: EOF"},
		{Seq: 4, Timestamp: now.Add(-10 * time.Second), OK: true, TotalMs: 310},
	}
	m := ComputeIntervalMetrics(eofSamples, Window15m)
	if m.FailedCount != 2 || m.TLSEOFCount != 2 {
		t.Fatalf("expected FailedCount=2 TLSEOFCount=2, got %+v", m)
	}
	pal := palette{}
	_, _, lbl := monitorRouteStateStyle(pal, types.MonitorNodeStats{State: "down"}, m)
	if lbl != "握手黑洞 · 50%" {
		t.Fatalf("expected 握手黑洞 · 50%%, got %q", lbl)
	}

	dialFailSamples := []types.MonitorSample{
		{Seq: 1, Timestamp: now.Add(-30 * time.Second), OK: false, Error: "代理建连失败: connection refused"},
		{Seq: 2, Timestamp: now.Add(-10 * time.Second), OK: false, Error: "代理建连失败: i/o timeout"},
	}
	m2 := ComputeIntervalMetrics(dialFailSamples, Window15m)
	_, _, lbl2 := monitorRouteStateStyle(pal, types.MonitorNodeStats{State: "down"}, m2)
	if lbl2 != "掉线偏多 · 0%" {
		t.Fatalf("expected 掉线偏多 · 0%%, got %q", lbl2)
	}
}

func TestHeadlessRenderAllPages(t *testing.T) {
	app := NewApp(netenv.EnvInfo{
		PhysicalInterface: "en1",
		DetectedTun:       "utun5",
		BypassingTun:      true,
	})

	pages := []string{"workbench", "monitor", "profiles", "history", "settings"}
	for _, p := range pages {
		app.activePage = p
		rec := ui.NewRecorder(app.View, ui.RecorderOptions{Width: 1360, Height: 860})
		rec.Frame(0)
	}

	// Verify workbench inspector (both intuitive & expanded technical view) and multi-node comparison view
	pool := app.AllPoolNodes()
	if len(pool) > 0 {
		first := pool[0]
		app.activePage = "workbench"
		app.selectedNodeKey = first.Key
		app.latestReports[first.Key] = types.NodeHealthReport{
			NodeID:       first.Key,
			ProfileID:    first.ProfileID,
			ProfileName:  first.ProfileName,
			NodeName:     first.Node.Name,
			NodeType:     first.Node.Type,
			OverallScore: 66,
			Grade:        "C",
			Status:       types.StatusDegraded,
			GatePassed:   true,
			TestedAt:     time.Now(),
			Connectivity: types.ConnectivityResult{Attempts: 5, Successes: 5, SuccessRate: 1, P50Ms: 120, P95Ms: 180, JitterMs: 15},
			RealtimeMedia: types.RealtimeMediaResult{
				Tested:            true,
				Score:             32,
				Ready:             false,
				SuspectedUoTBloat: true,
				Uplink: types.UplinkProbeResult{
					Tested: true, SmallOK: true, SmallMbps: 2.3, SustainedOK: false, Stalled: true,
					IdleUDPRTTMs: 77, LoadedUDPP50Ms: 150, LoadedUDPP95Ms: 240, LoadedUDPSent: 5, LoadedUDPRecv: 5, BufferbloatMs: 163,
				},
				UDPPacing: types.UDPPacingResult{
					Tested: true, OK: true, Target: "Cloudflare STUN (3478)", PacketSize: 1196,
					PacketsSent: 48, PacketsReceived: 48, IdleRTTMs: 77, P50Ms: 150, P95Ms: 237, JitterMs: 16, LatencyRatio: 3.1, LargeMTUOK: true,
				},
			},
		}
		rec := ui.NewRecorder(app.View, ui.RecorderOptions{Width: 1360, Height: 860})
		rec.Frame(0)
		app.showTechDetails = true
		rec.Frame(1)

		// Render side-by-side comparison view with 2 nodes
		if len(pool) >= 2 {
			second := pool[1]
			app.latestReports[second.Key] = types.NodeHealthReport{
				NodeID:       second.Key,
				ProfileID:    second.ProfileID,
				ProfileName:  second.ProfileName,
				NodeName:     second.Node.Name,
				NodeType:     second.Node.Type,
				OverallScore: 88,
				Grade:        "A",
				Status:       types.StatusHealthy,
				GatePassed:   true,
				TestedAt:     time.Now(),
				Connectivity: types.ConnectivityResult{Attempts: 5, Successes: 5, SuccessRate: 1, P50Ms: 95, P95Ms: 140, JitterMs: 8},
				RealtimeMedia: types.RealtimeMediaResult{
					Tested: true, Score: 96, Ready: true,
					Uplink: types.UplinkProbeResult{
						Tested: true, OK: true, SmallOK: true, SmallMbps: 8.5, SustainedOK: true, SustainedMbps: 21.2,
						IdleUDPRTTMs: 80, LoadedUDPP50Ms: 82, LoadedUDPP95Ms: 83, LoadedUDPSent: 6, LoadedUDPRecv: 6, BufferbloatMs: 3,
					},
					UDPPacing: types.UDPPacingResult{
						Tested: true, OK: true, Target: "Cloudflare STUN (3478)", PacketSize: 1196,
						PacketsSent: 48, PacketsReceived: 47, LossRate: 0.02, IdleRTTMs: 80, P50Ms: 80, P95Ms: 88, JitterMs: 2, LatencyRatio: 1.1, LargeMTUOK: true,
					},
				},
			}
			app.OpenCompare([]string{first.Key, second.Key})
			rec.Frame(2)
		}
	}
}

func TestFlattenedPoolMultiProfileFilteringAndToggle(t *testing.T) {
	app := NewApp(netenv.EnvInfo{})
	app.store = storage.NewStoreAt(t.TempDir())
	app.profiles = nil
	app.latestReports = make(map[string]types.NodeHealthReport)
	app.favorites = make(map[string]bool)

	const yamlA = `proxies:
  - name: "🇸🇬 新加坡 01"
    type: ss
    server: sg-a.example.com
    port: 12000
    cipher: aes-128-gcm
    password: pw
`
	const yamlB = `proxies:
  - name: "🇸🇬 新加坡 01"
    type: anytls
    server: sg-b.example.com
    port: 20385
    password: pw
  - name: "🇯🇵 东京 01"
    type: anytls
    server: jp-b.example.com
    port: 20386
    password: pw
`
	if err := app.ImportYAML("线路源 A", yamlA); err != nil {
		t.Fatalf("import source A: %v", err)
	}
	if err := app.ImportYAML("线路源 B", yamlB); err != nil {
		t.Fatalf("import source B: %v", err)
	}

	pool := app.AllPoolNodes()
	if len(pool) != 3 {
		t.Fatalf("expected 3 flattened nodes across source A + source B, got %d", len(pool))
	}
	// Duplicate names across profiles must have distinct pool keys!
	keys := make(map[string]bool)
	for _, pn := range pool {
		if keys[pn.Key] {
			t.Fatalf("duplicate pool key detected: %s", pn.Key)
		}
		keys[pn.Key] = true
	}

	// Region filter: SG should return both source A and source B SG nodes
	app.regionFilter = "SG"
	sgNodes := app.filteredWorkbenchNodes()
	if len(sgNodes) != 2 {
		t.Fatalf("expected 2 SG nodes across both profiles, got %d", len(sgNodes))
	}

	// Multi-keyword search: "线路源 B 新加坡" should narrow to 1
	app.searchQuery = "线路源 B 新加坡"
	srcBSG := app.filteredWorkbenchNodes()
	if len(srcBSG) != 1 || srcBSG[0].ProfileName != "线路源 B" {
		t.Fatalf("expected 1 source B SG node, got %+v", srcBSG)
	}

	// Disabling source B profile removes its nodes from the unified pool
	app.resetWorkbenchFilters()
	for _, p := range app.profiles {
		if p.Name == "线路源 B" {
			app.ToggleProfileEnabled(p.ID)
		}
	}
	if got := len(app.AllPoolNodes()); got != 1 {
		t.Fatalf("expected 1 node after disabling source B, got %d", got)
	}
}

func TestRenderVisualSnapshots(t *testing.T) {
	outDir := os.Getenv("PROXYPULSE_DUMP_SHOTS")
	if outDir == "" {
		t.Skip("set PROXYPULSE_DUMP_SHOTS to render visual inspection PNGs")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}

	app := NewApp(netenv.EnvInfo{
		PhysicalInterface: "en1",
		DetectedTun:       "utun5",
		BypassingTun:      true,
	})
	app.store = storage.NewStoreAt(t.TempDir())
	app.profiles = nil
	app.latestReports = make(map[string]types.NodeHealthReport)
	app.favorites = make(map[string]bool)

	const yamlPrimary = `proxies:
  - name: "🇸🇬 新加坡 · 原生 01"
    type: anytls
    server: sg1.example.com
    port: 443
    password: pw
  - name: "🇯🇵 东京 · 软银 03"
    type: anytls
    server: jp3.example.com
    port: 443
    password: pw
  - name: "🇺🇸 洛杉矶 · 住宅 04"
    type: anytls
    server: us4.example.com
    port: 443
    password: pw
`
	const yamlBackup = `proxies:
  - name: "🇸🇬 新加坡 · 高速 02"
    type: trojan
    server: sg2.example.com
    port: 443
    password: pw
  - name: "🇭🇰 香港 · IPLC 01"
    type: ss
    server: hk1.example.com
    port: 8388
    cipher: aes-128-gcm
    password: pw
`
	_ = app.ImportYAML("主力订阅", yamlPrimary)
	_ = app.ImportYAML("备用订阅", yamlBackup)

	pool := app.AllPoolNodes()
	findKey := func(substr string) PoolNode {
		for _, pn := range pool {
			if len(pn.Node.Name) >= len(substr) {
				for i := 0; i+len(substr) <= len(pn.Node.Name); i++ {
					if pn.Node.Name[i:i+len(substr)] == substr {
						return pn
					}
				}
			}
		}
		return pool[0]
	}

	sg1 := findKey("原生 01")
	sg2 := findKey("高速 02")
	jp3 := findKey("软银 03")
	hk1 := findKey("IPLC 01")

	app.favorites[sg1.Key] = true
	app.favorites[sg2.Key] = true
	app.favorites[jp3.Key] = true

	now := time.Now()
	app.latestReports[sg1.Key] = types.NodeHealthReport{
		NodeID: sg1.Key, ProfileID: sg1.ProfileID, ProfileName: sg1.ProfileName,
		NodeName: sg1.Node.Name, NodeType: sg1.Node.Type,
		OverallScore: 93, Grade: "S", Status: types.StatusHealthy, GatePassed: true,
		TestedAt: now, DurationMs: 14200,
		Connectivity: types.ConnectivityResult{
			Attempts: 10, Successes: 10, SuccessRate: 1, P50Ms: 92, P95Ms: 136, JitterMs: 8,
			AvgProxyDialMs: 28, AvgTLSHandshakeMs: 36, AvgTTFBMs: 28,
		},
		LongConnection: types.LongConnResult{
			Tested: true, PlannedSec: 20, HeldSec: 20, HoldRatio: 1, IdleTested: true, IdleDurationSec: 20, IdleSurvived: true, PostIdleRTTMs: 96, JitterMs: 5,
		},
		Protocol: types.ProtocolResult{
			UDP: types.UDPResult{Tested: true, Supported: true, NATType: "cone", AvgRTTMs: 80},
			DNS: types.DNSResult{Tested: true, OK: true, AvgRTTMs: 42},
			IPv4: types.StackResult{Tested: true, OK: true, RTTMs: 85},
			IPv6: types.StackResult{Tested: true, OK: true, RTTMs: 92},
		},
		ExitQuality: types.ExitQualityResult{
			Tested: true, ExitIP: "203.0.113.88", CountryCode: "SG", IPType: "residential",
			CaptchaCheck: types.CaptchaResult{Tested: true, FrictionLevel: "none"},
			Services: []types.ServiceCheck{
				{Name: "OpenAI", Category: "ai", Reachable: true, RTTMs: 112},
				{Name: "Claude", Category: "ai", Reachable: true, RTTMs: 124},
				{Name: "GitHub", Category: "dev", Reachable: true, RTTMs: 98},
			},
		},
		RealtimeMedia: types.RealtimeMediaResult{
			Tested: true, Score: 96, Ready: true,
			Uplink:    types.UplinkProbeResult{Tested: true, OK: true, SmallOK: true, SmallMbps: 18.2, SustainedOK: true, SustainedMbps: 21.4, SustainedDurMs: 620, IdleUDPRTTMs: 80, LoadedUDPP95Ms: 84, LoadedUDPSent: 6, LoadedUDPRecv: 6, BufferbloatMs: 4},
			UDPPacing: types.UDPPacingResult{Tested: true, OK: true, PacketsSent: 48, PacketsReceived: 48, IdleRTTMs: 80, P50Ms: 82, P95Ms: 86, JitterMs: 2, LatencyRatio: 1.08, LargeMTUOK: true},
		},
	}

	app.latestReports[sg2.Key] = types.NodeHealthReport{
		NodeID: sg2.Key, ProfileID: sg2.ProfileID, ProfileName: sg2.ProfileName,
		NodeName: sg2.Node.Name, NodeType: sg2.Node.Type,
		OverallScore: 64, Grade: "C", Status: types.StatusDegraded, GatePassed: true,
		TestedAt: now, DurationMs: 18900,
		Connectivity: types.ConnectivityResult{
			Attempts: 10, Successes: 10, SuccessRate: 1, P50Ms: 108, P95Ms: 162, JitterMs: 14,
			AvgProxyDialMs: 34, AvgTLSHandshakeMs: 42, AvgTTFBMs: 32,
		},
		LongConnection: types.LongConnResult{
			Tested: true, PlannedSec: 20, HeldSec: 20, HoldRatio: 1, IdleTested: true, IdleDurationSec: 20, IdleSurvived: true, PostIdleRTTMs: 112, JitterMs: 9,
		},
		Protocol: types.ProtocolResult{
			UDP: types.UDPResult{Tested: true, Supported: true, NATType: "symmetric", AvgRTTMs: 77},
			DNS: types.DNSResult{Tested: true, OK: true, AvgRTTMs: 48},
			IPv4: types.StackResult{Tested: true, OK: true, RTTMs: 95},
		},
		ExitQuality: types.ExitQualityResult{
			Tested: true, ExitIP: "198.51.100.19", CountryCode: "SG", IPType: "commercial",
			CaptchaCheck: types.CaptchaResult{Tested: true, FrictionLevel: "low"},
			Services: []types.ServiceCheck{
				{Name: "OpenAI", Category: "ai", Reachable: true, RTTMs: 138},
				{Name: "Claude", Category: "ai", Reachable: true, RTTMs: 145},
			},
		},
		RealtimeMedia: types.RealtimeMediaResult{
			Tested: true, Score: 24, Ready: false, SuspectedUoTBloat: true,
			Uplink:    types.UplinkProbeResult{Tested: true, SmallOK: true, SmallMbps: 2.3, SustainedOK: false, Stalled: true, IdleUDPRTTMs: 77, LoadedUDPP95Ms: 269, LoadedUDPSent: 5, LoadedUDPRecv: 5, BufferbloatMs: 192},
			UDPPacing: types.UDPPacingResult{Tested: true, OK: true, PacketsSent: 48, PacketsReceived: 48, IdleRTTMs: 77, P50Ms: 165, P95Ms: 262, JitterMs: 21, LatencyRatio: 3.4, LargeMTUOK: true},
		},
	}

	app.latestReports[jp3.Key] = types.NodeHealthReport{
		NodeID: jp3.Key, ProfileID: jp3.ProfileID, ProfileName: jp3.ProfileName,
		NodeName: jp3.Node.Name, NodeType: jp3.Node.Type,
		OverallScore: 56, Grade: "C", Status: types.StatusDegraded, GatePassed: true,
		TestedAt: now, DurationMs: 16400,
		Connectivity:   types.ConnectivityResult{Attempts: 10, Successes: 10, SuccessRate: 1, P50Ms: 145, P95Ms: 260, JitterMs: 28},
		LongConnection: types.LongConnResult{Tested: true, PlannedSec: 18, HeldSec: 12, HoldRatio: 0.66, IdleTested: true, IdleDurationSec: 15, IdleSurvived: false, DropCount: 1},
		StallBlackhole: types.StallBlackholeResult{Tested: true, PoolReuseTested: true, PoolIdleSec: 12, PoolReuseAttempts: 3, PoolReuseFailures: 2, PoolRetryRecovered: 2},
	}

	app.latestReports[hk1.Key] = types.NodeHealthReport{
		NodeID: hk1.Key, ProfileID: hk1.ProfileID, ProfileName: hk1.ProfileName,
		NodeName: hk1.Node.Name, NodeType: hk1.Node.Type,
		OverallScore: 62, Grade: "C", Status: types.StatusDegraded, GatePassed: true,
		TestedAt: now, DurationMs: 15100,
		Connectivity: types.ConnectivityResult{Attempts: 10, Successes: 10, SuccessRate: 1, P50Ms: 196, P95Ms: 980, JitterMs: 165},
	}

	saveShot := func(name string) {
		img := ui.Render(app.View, 1360, 860, 1)
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Panoramic Flow Stream (Light mode, no drawer open)
	app.themeIdx = 1
	app.activePage = "workbench"
	app.selectedNodeKey = ""
	saveShot("01_panorama_light.png")

	// 2. Slide-Over Deep-Dive Drawer on "Fake Healthy" SG-02 (Dark mode)
	app.themeIdx = 2
	app.selectedNodeKey = sg2.Key
	app.compareKeys = []string{sg1.Key, sg2.Key}
	saveShot("02_drawer_dark.png")

	// 3. Equal-Scale Side-by-Side Flow Compare (Light mode)
	app.themeIdx = 1
	app.showCompare = true
	saveShot("03_compare_light.png")
	app.showCompare = false

	// 4. Multi-Track Hydrology Watch Mode (Running + 1 expanded track, Dark mode)
	app.themeIdx = 2
	app.activePage = "monitor"
	app.monStatus = "running"
	app.monElapsedSec = 1104
	app.monCycle = 36
	makeSamples := func(base int64, spikeIdx, failIdx int) []types.MonitorSample {
		var out []types.MonitorSample
		origins := []string{"Google Edge", "OpenAI API", "GitHub API", "Claude API"}
		for i := 0; i < 24; i++ {
			ok := i != failIdx
			ms := base + int64((i%5)*7-12)
			if i == spikeIdx {
				ms = 920
			}
			out = append(out, types.MonitorSample{
				Seq: i + 1, Timestamp: now.Add(-time.Duration(24-i) * 30 * time.Second),
				Origin: origins[i%len(origins)], OK: ok, TotalMs: ms, TLSMs: ms / 3, Stalled: i == spikeIdx,
			})
		}
		return out
	}
	app.monNodeStats[sg1.Key] = types.MonitorNodeStats{
		NodeID: sg1.Key, ProfileName: sg1.ProfileName, NodeName: sg1.Node.Name, NodeType: sg1.Node.Type,
		State: "stable", RecentSamples: makeSamples(92, -1, -1), P95Ms: 112,
	}
	app.monNodeStats[sg2.Key] = types.MonitorNodeStats{
		NodeID: sg2.Key, ProfileName: sg2.ProfileName, NodeName: sg2.Node.Name, NodeType: sg2.Node.Type,
		State: "flaky", RecentSamples: makeSamples(118, 16, -1), P95Ms: 920,
	}
	app.monNodeStats[jp3.Key] = types.MonitorNodeStats{
		NodeID: jp3.Key, ProfileName: jp3.ProfileName, NodeName: jp3.Node.Name, NodeType: jp3.Node.Type,
		State: "flaky", RecentSamples: makeSamples(148, -1, 19), P95Ms: 210, BlackholeCount: 1,
	}
	app.monIncidents = []types.MonitorIncident{
		{NodeID: jp3.Key, NodeName: jp3.Node.Name, Timestamp: now.Add(-2 * time.Minute), Kind: "blackhole_recovered", Severity: "critical", Detail: "OpenAI API 首次握手超时，重试 138ms 后立即恢复"},
	}
	app.monFocusNodeID = jp3.Key
	saveShot("04_watch_dark.png")

	// 5. Watch Idle Canvas (Light mode)
	app.themeIdx = 1
	app.monStatus = "idle"
	app.monNodeStats = make(map[string]types.MonitorNodeStats)
	saveShot("05_watch_idle_light.png")

	// 6. Settings Modal with Kubai Icons & Credits (Light mode)
	app.activePage = "settings"
	saveShot("06_settings_light.png")
}

func TestKubaiIconsSupportedByMyGo(t *testing.T) {
	if len(allKubaiIcons) == 0 {
		t.Fatal("expected kubai icons to be registered")
	}
	for name, svg := range allKubaiIcons {
		if svg == nil {
			t.Fatalf("icon %s is nil", name)
		}
		if unsup := svg.Unsupported(); len(unsup) > 0 {
			t.Errorf("icon %s has unsupported SVG features: %v", name, unsup)
		}
		img := svg.Image(48, 48, nil)
		nonEmpty := false
		for i := 3; i < len(img.Pix); i += 4 {
			if img.Pix[i] > 0 {
				nonEmpty = true
				break
			}
		}
		if !nonEmpty {
			t.Errorf("icon %s rendered completely transparent", name)
		}
	}
}

package uiapp

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/netenv"
	"github.com/proxypulse/healthcore/internal/storage"
	"github.com/proxypulse/healthcore/internal/types"
)

func TestTrayIconPNGRendering(t *testing.T) {
	for name, svg := range map[string]*ui.SVG{
		"idle":   svgTrayIdle,
		"active": svgTrayActive,
	} {
		data := buildTrayIconPNG(svg)
		if len(data) == 0 {
			t.Fatalf("%s tray icon PNG is empty", name)
		}
		img, err := png.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s tray icon PNG decode failed: %v", name, err)
		}
		b := img.Bounds()
		if b.Dx() != trayIconSizePx || b.Dy() != trayIconSizePx {
			t.Fatalf("%s tray icon size = %dx%d, want %dx%d", name, b.Dx(), b.Dy(), trayIconSizePx, trayIconSizePx)
		}
	}
}

func TestKeepInBackgroundClosePolicyAndPersistence(t *testing.T) {
	dir := t.TempDir()

	// Legacy settings.json without keepInBackground should default to true.
	legacy := `{"config":{"mode":"full"},"themeMode":"dark"}`
	if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	st := storage.NewStoreAt(dir)
	loaded := st.LoadAll()
	if !loaded.KeepInBackground {
		t.Fatalf("expected KeepInBackground=true by default for legacy settings.json")
	}

	app := NewApp(netenv.EnvInfo{})
	app.store = st
	app.keepInBackground = loaded.KeepInBackground

	if !app.ShouldHideOnClose() {
		t.Fatalf("expected ShouldHideOnClose() == true when keepInBackground=true and not quitting")
	}

	app.SetQuitting(true)
	if app.ShouldHideOnClose() {
		t.Fatalf("expected ShouldHideOnClose() == false while quitting")
	}
	app.SetQuitting(false)

	app.SetKeepInBackground(false)
	if app.ShouldHideOnClose() {
		t.Fatalf("expected ShouldHideOnClose() == false after disabling keepInBackground")
	}

	reloaded := st.LoadAll()
	if reloaded.KeepInBackground {
		t.Fatalf("expected persisted KeepInBackground=false after reload")
	}
}

func TestTrayStatusSummaryAcrossStates(t *testing.T) {
	app := NewApp(netenv.EnvInfo{})
	app.store = storage.NewStoreAt(t.TempDir())
	app.profiles = nil

	if got := app.trayStatusSummary(); !strings.Contains(got, "暂未导入线路") {
		t.Fatalf("empty pool status = %q", got)
	}

	const yamlA = `proxies:
  - name: "🇸🇬 新加坡 01"
    type: ss
    server: sg.example.com
    port: 12000
    cipher: aes-128-gcm
    password: pw
`
	if err := app.ImportYAML("测试源", yamlA); err != nil {
		t.Fatal(err)
	}
	if got := app.trayStatusSummary(); !strings.Contains(got, "共 1 条线路") {
		t.Fatalf("idle pool status = %q", got)
	}

	app.isAuditing = true
	app.auditCompleted = 2
	app.auditTotal = 5
	if got := app.trayStatusSummary(); got != "试线中 · 2/5 条" {
		t.Fatalf("auditing status = %q", got)
	}
	if !app.trayIsActive() {
		t.Fatalf("expected trayIsActive() == true during audit")
	}
	app.isAuditing = false

	now := time.Now()
	app.monStatus = "running"
	app.monNodeStats["k1"] = types.MonitorNodeStats{
		NodeID: "k1",
		State:  "stable",
		RecentSamples: []types.MonitorSample{
			{Seq: 1, Timestamp: now.Add(-10 * time.Second), OK: true, TotalMs: 88},
		},
	}
	if got := app.trayStatusSummary(); got != "守线中 · 1 条线 · 均 88ms" {
		t.Fatalf("running calm status = %q", got)
	}
	if !app.trayIsActive() {
		t.Fatalf("expected trayIsActive() == true while monitoring")
	}

	app.monNodeStats["k2"] = types.MonitorNodeStats{
		NodeID: "k2",
		State:  "flaky",
	}
	if got := app.trayStatusSummary(); got != "守线中 · 2 条线 · 1 条波动" {
		t.Fatalf("running flaky status = %q", got)
	}

	app.monStatus = "paused"
	if got := app.trayStatusSummary(); got != "守线已暂停 · 2 条线" {
		t.Fatalf("paused status = %q", got)
	}
	if app.trayIsActive() {
		t.Fatalf("expected trayIsActive() == false while paused")
	}
}

func TestMonitorChecksPersistenceAndHeadlessRender(t *testing.T) {
	dir := t.TempDir()
	st := storage.NewStoreAt(dir)

	// Fresh store defaults to lightweight checks (0 deep checks, retry + drift enabled)
	initData := st.LoadAll()
	if !initData.MonitorChecks.RetryOnStall || !initData.MonitorChecks.ExitIPDrift || initData.MonitorChecks.HasDeepChecks() {
		t.Fatalf("unexpected default MonitorChecks: %+v", initData.MonitorChecks)
	}

	app := NewApp(netenv.EnvInfo{})
	app.store = st
	app.monChecks = initData.MonitorChecks
	app.monChecks.RealtimeMedia = true
	app.monChecks.LongConn = true
	app.monChecks.Services = true
	app.monChecks.DeepCheckEveryN = 10
	app.ApplyMonitorChecks()

	reloaded := st.LoadAll()
	if !reloaded.MonitorChecks.RealtimeMedia || !reloaded.MonitorChecks.LongConn || !reloaded.MonitorChecks.Services || reloaded.MonitorChecks.DeepCheckEveryN != 10 {
		t.Fatalf("reloaded MonitorChecks mismatch: %+v", reloaded.MonitorChecks)
	}

	// Render Monitor Checks modal and expanded track with DeepCheck results headlessly
	app.activePage = "monitor"
	app.monStatus = "running"
	now := time.Now()
	app.monNodeStats["k1"] = types.MonitorNodeStats{
		NodeID:   "k1",
		NodeName: "🇸🇬 新加坡 01",
		State:    "flaky",
		RecentSamples: []types.MonitorSample{
			{Seq: 1, Timestamp: now, Origin: "Google Edge", OK: true, TotalMs: 95},
		},
		DeepCheck: &types.MonitorDeepCheckResult{
			Cycle:     1,
			CheckedAt: now,
			RealtimeMedia: types.RealtimeMediaResult{
				Tested: true,
				Uplink: types.UplinkProbeResult{Tested: true, SmallOK: true, SustainedOK: true, SustainedMbps: 19.5, BufferbloatMs: 12},
				UDPPacing: types.UDPPacingResult{Tested: true, OK: true, P95Ms: 84, JitterMs: 3},
			},
			LongConnection: types.LongConnResult{Tested: true, HoldRatio: 1, IdleTested: true, IdleSurvived: true},
			Services:       []types.ServiceCheck{{Name: "OpenAI API", Reachable: true}},
			Issues:         []string{"DNS 异常"},
		},
	}
	app.monFocusNodeID = "k1"
	app.showMonChecksModal = true

	rec := ui.NewRecorder(app.View, ui.RecorderOptions{Width: 1360, Height: 860})
	rec.Frame(0)
}

func TestMonitorSelectionAndIntervalPersistenceAndReconcile(t *testing.T) {
	dir := t.TempDir()
	st := storage.NewStoreAt(dir)

	app := NewApp(netenv.EnvInfo{})
	app.store = st
	app.profiles = nil
	app.monSelectedKeys = make(map[string]bool)

	const yamlA = `proxies:
  - name: "🇸🇬 新加坡 01"
    type: ss
    server: sg1.example.com
    port: 12000
    cipher: aes-128-gcm
    password: pw
  - name: "🇯🇵 东京 01"
    type: ss
    server: jp1.example.com
    port: 12001
    cipher: aes-128-gcm
    password: pw
`
	if err := app.ImportYAML("主力订阅", yamlA); err != nil {
		t.Fatal(err)
	}
	pool := app.AllPoolNodes()
	if len(pool) != 2 {
		t.Fatalf("expected 2 nodes, got %d", len(pool))
	}

	sgNode := pool[0]
	app.monSelectedKeys[sgNode.Key] = true
	app.monIntervalLabel = "每 60 秒（超轻）"
	app.saveSettings()

	// Simulate app restart loading from disk
	reloaded := st.LoadAll()
	if reloaded.MonitorIntervalSec != 60 {
		t.Fatalf("expected MonitorIntervalSec=60, got %d", reloaded.MonitorIntervalSec)
	}
	if len(reloaded.MonitorSelectedKeys) != 1 || reloaded.MonitorSelectedKeys[0] != sgNode.Key {
		t.Fatalf("expected persisted selected key %q, got %v", sgNode.Key, reloaded.MonitorSelectedKeys)
	}

	// Simulate subscription refresh where SG node keeps its name but server/port changed (new ID)
	profID := sgNode.ProfileID
	oldNodes := []types.ProxyNode{sgNode.Node, pool[1].Node}
	newNodes := []types.ProxyNode{
		{ID: "new-sg-id", Name: sgNode.Node.Name, Type: "ss"},
		pool[1].Node,
	}
	app.reconcileMonitorSelectionAfterProfileUpdate(profID, oldNodes, newNodes)
	wantMigrated := makePoolKey(profID, "new-sg-id")
	if !app.monSelectedKeys[wantMigrated] || app.monSelectedKeys[sgNode.Key] {
		t.Fatalf("expected selection migrated to %q, got %+v", wantMigrated, app.monSelectedKeys)
	}

	// Reload from disk again to confirm migrated selection was persisted
	reloaded2 := st.LoadAll()
	if len(reloaded2.MonitorSelectedKeys) != 1 || reloaded2.MonitorSelectedKeys[0] != wantMigrated {
		t.Fatalf("expected persisted migrated key %q, got %v", wantMigrated, reloaded2.MonitorSelectedKeys)
	}
}

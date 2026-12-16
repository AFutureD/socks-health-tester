package uiapp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/proxypulse/healthcore/internal/config"
	"github.com/proxypulse/healthcore/internal/monitor"
	"github.com/proxypulse/healthcore/internal/netenv"
	"github.com/proxypulse/healthcore/internal/probe"
	"github.com/proxypulse/healthcore/internal/score"
	"github.com/proxypulse/healthcore/internal/storage"
	"github.com/proxypulse/healthcore/internal/types"
)

// MonitorWindow defines the statistical aggregation window in Continuous Monitor.
type MonitorWindow int

const (
	Window5m MonitorWindow = iota
	Window15m
	Window1h
	WindowAll
)

func (w MonitorWindow) Label() string {
	switch w {
	case Window5m:
		return "最近 5 分钟"
	case Window15m:
		return "最近 15 分钟"
	case Window1h:
		return "最近 1 小时"
	default:
		return "本次全程"
	}
}

func (w MonitorWindow) Duration() time.Duration {
	switch w {
	case Window5m:
		return 5 * time.Minute
	case Window15m:
		return 15 * time.Minute
	case Window1h:
		return time.Hour
	default:
		return 0
	}
}

// IntervalMetrics summarizes healthy & overall probe telemetry over a time window.
type IntervalMetrics struct {
	Total        int
	Successes    int
	FailedCount  int
	TLSEOFCount  int
	Uptime       float64
	AvgMs        int64
	MinMs        int64
	P50Ms        int64
	P95Ms        int64
	MaxMs        int64
	AvgTLSMs     int64
	JitterMs     int64
	StalledCount int
}

func isTLSEOFError(errStr string) bool {
	lower := strings.ToLower(errStr)
	return (strings.Contains(lower, "tls") || strings.Contains(lower, "handshake")) && strings.Contains(lower, "eof")
}

func ComputeIntervalMetrics(samples []types.MonitorSample, w MonitorWindow) IntervalMetrics {
	var filtered []types.MonitorSample
	if d := w.Duration(); d > 0 {
		cutoff := time.Now().Add(-d)
		for _, s := range samples {
			if !s.Timestamp.Before(cutoff) {
				filtered = append(filtered, s)
			}
		}
	} else {
		filtered = samples
	}
	if len(filtered) == 0 {
		return IntervalMetrics{}
	}

	var okTotals []int64
	var sumTotal, sumTLS int64
	stalled := 0
	failed := 0
	tlsEOF := 0
	for _, s := range filtered {
		if s.OK {
			okTotals = append(okTotals, s.TotalMs)
			sumTotal += s.TotalMs
			sumTLS += s.TLSMs
		} else {
			failed++
			if isTLSEOFError(s.Error) {
				tlsEOF++
			}
		}
		if s.Stalled {
			stalled++
		}
	}
	out := IntervalMetrics{
		Total:        len(filtered),
		Successes:    len(okTotals),
		FailedCount:  failed,
		TLSEOFCount:  tlsEOF,
		Uptime:       float64(len(okTotals)) / float64(len(filtered)),
		StalledCount: stalled,
	}
	if len(okTotals) == 0 {
		return out
	}

	sorted := append([]int64(nil), okTotals...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	out.MinMs = sorted[0]
	out.MaxMs = sorted[len(sorted)-1]
	out.AvgMs = sumTotal / int64(len(okTotals))
	out.AvgTLSMs = sumTLS / int64(len(okTotals))
	out.P50Ms = pctInt64(sorted, 0.50)
	out.P95Ms = pctInt64(sorted, 0.95)

	if len(okTotals) >= 2 {
		var diff float64
		for i := 1; i < len(okTotals); i++ {
			diff += math.Abs(float64(okTotals[i] - okTotals[i-1]))
		}
		out.JitterMs = int64(math.Round(diff / float64(len(okTotals)-1)))
	}
	return out
}

func pctInt64(sorted []int64, p float64) int64 {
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

// PoolNode represents one proxy node inside the unified flattened multi-profile pool.
type PoolNode struct {
	Key         string // "profileID:nodeID" — unique across all profiles even when names collide
	ProfileID   string
	ProfileName string
	Node        types.ProxyNode
}

func makePoolKey(profileID, nodeID string) string {
	if strings.Contains(nodeID, ":") {
		return nodeID
	}
	if profileID == "" {
		return nodeID
	}
	return profileID + ":" + nodeID
}

type regionCount struct {
	Code  string
	Count int
}

type sourceCount struct {
	ProfileID   string
	ProfileName string
	Count       int
}

// FeedItem represents one live healthy or anomalous continuous monitor sample.
type FeedItem struct {
	NodeID      string
	ProfileName string
	NodeName    string
	NodeType    string
	Sample      types.MonitorSample
}

// App owns the entire native desktop application state, backed directly by in-process mihomo.
type App struct {
	win              *mygo.Window
	tray             *trayController
	store            *storage.Store
	envInfo          netenv.EnvInfo
	keepInBackground bool
	quitting         bool

	// Navigation & layout
	activePage     string // "workbench" | "monitor" | "profiles" | "history" | "settings"
	workbenchSplit float32
	monitorSplit   float32
	themeIdx       int // 0=system, 1=light, 2=dark
	pendingToast   string

	// Profiles & persisted history
	profiles        []storage.ProxyProfile
	activeProfileID string
	history         []storage.AuditRunRecord
	probeConfig     types.ProbeConfig
	favorites       map[string]bool // poolKey -> starred

	// Workbench audit state (flattened across all enabled profiles!)
	modeIdx         int // 0=quick, 1=full, 2=long_conn
	isAuditing      bool
	auditCancel     context.CancelFunc
	auditCompleted  int
	auditTotal      int
	auditStatusMsg  string
	latestReports   map[string]types.NodeHealthReport // poolKey -> latest report
	nodeStages      map[string]string                 // poolKey -> current stage text
	selectedNodeKey string                            // inspected node poolKey
	showTechDetails bool                              // progressive disclosure in inspector

	// Side-by-side comparison state
	compareKeys   []string
	showCompare   bool
	compareScroll ui.ScrollState

	// Workbench faceted filters & sort
	searchQuery    string
	sourceFilter   string // "" or profileID
	regionFilter   string // "" or "SG" / "JP" / ...
	favoritesOnly  bool
	testedOnly     bool
	selectedOnly   bool
	statusFilter     string // "" | "healthy" | "degraded" | "unhealthy"
	flowFilter       string // "" | "smooth" | "narrow" | "choppy" | "broken"
	protocolFilter   string
	tagFilter        string
	sortMode         string // "综合推荐" | "响应最快" | "上行最快" | "最稳定" | "按名称"
	wbSelectedKeys   map[string]bool
	collapseUntested bool

	// Continuous Monitor state (flattened across all enabled profiles!)
	monSession        *monitor.Session
	monStatus         string // "idle" | "running" | "paused"
	monChecks         types.MonitorChecks
	monIntervalLabel  string // "每 15 秒" | "每 30 秒（推荐）" | "每 60 秒（超轻）" | "每 2 分钟"
	monConcurLabel    string // "2 节点" | "3 节点" | "4 节点"
	monSelectedKeys   map[string]bool
	monInlineKeyword  string
	monNodeStats      map[string]types.MonitorNodeStats
	monIncidents      []types.MonitorIncident
	monFeed           []FeedItem
	monCycle          int
	monTotalProbes    int
	monStartedAt      time.Time
	monElapsedSec     int
	monClockCancel    context.CancelFunc
	monWindowIdx      int // MonitorWindow
	monFeedModeIdx    int // 0=allSamples(with healthy), 1=incidentsOnly
	monFocusNodeID    string
	monShowRawSamples bool
	monScopeSourceFlt string
	monScopeRegionFlt string

	// Progressive disclosure overlays, popovers & low-frequency drawers
	showSourcesModal  bool
	showHistoryModal  bool
	showSettingsModal bool
	showFilterPopover bool
	showDepthPopover  bool
	showSubModal      bool
	subURLInput       string
	subNameInput      string
	subUAInput        string
	showPasteModal    bool
	pasteNameInput    string
	pasteYAMLInput    string
	showMonScopeModal    bool
	showMonChecksModal   bool
	monScopeSearch       string
	monScopeSelectedOnly bool
	profileBusy       bool
	expandedHistID    string

	// Scroll states
	wbListScroll    ui.ScrollState
	wbDetailScroll  ui.ScrollState
	monListScroll   ui.ScrollState
	monFeedScroll   ui.ScrollState
	profScroll      ui.ScrollState
	histScroll      ui.ScrollState
	settingsScroll  ui.ScrollState
	scopeListScroll ui.ScrollState
	monChecksScroll ui.ScrollState
}

func NewApp(envInfo netenv.EnvInfo) *App {
	st := storage.NewStore()
	data := st.LoadAll()
	if data.Favorites == nil {
		data.Favorites = make(map[string]bool)
	}

	monSel := make(map[string]bool, len(data.MonitorSelectedKeys))
	for _, k := range data.MonitorSelectedKeys {
		if k != "" {
			monSel[k] = true
		}
	}

	a := &App{
		store:            st,
		envInfo:          envInfo,
		keepInBackground: data.KeepInBackground,
		activePage:       "workbench",
		workbenchSplit:   560,
		monitorSplit:     660,
		profiles:         data.Profiles,
		activeProfileID:  data.ActiveProfileID,
		history:          data.History,
		probeConfig:      data.ProbeConfig,
		favorites:        data.Favorites,
		latestReports:    make(map[string]types.NodeHealthReport),
		nodeStages:       make(map[string]string),
		sortMode:         "综合推荐",
		wbSelectedKeys:   make(map[string]bool),
		monStatus:        "idle",
		monChecks:        data.MonitorChecks,
		monIntervalLabel: monitorIntervalLabelForSec(data.MonitorIntervalSec),
		monConcurLabel:   "3 节点",
		monSelectedKeys:  monSel,
		monNodeStats:     make(map[string]types.MonitorNodeStats),
		monWindowIdx:     int(Window15m),
		monFeedModeIdx:   0,
		subUAInput:       "clash.meta/v1.19.29 FlClash/0.9",
		pasteNameInput:   "手动粘贴配置",
	}

	switch data.ThemeMode {
	case "light":
		a.themeIdx = 1
	case "dark":
		a.themeIdx = 2
	default:
		a.themeIdx = 0
	}

	switch data.ProbeConfig.Mode {
	case types.ProbeModeQuick:
		a.modeIdx = 0
	case types.ProbeModeLongConn:
		a.modeIdx = 2
	default:
		a.modeIdx = 1
	}

	a.loadLatestReportsAllProfiles()
	return a
}

func (a *App) SetWindow(w *mygo.Window) {
	a.win = w
	if w != nil {
		w.OnClose(func(e *mygo.CloseEvent) {
			if a.ShouldHideOnClose() {
				e.PreventDefault()
				a.HideToTray()
			}
		})
	}
}

func (a *App) Shutdown() {
	if a.auditCancel != nil {
		a.auditCancel()
	}
	if a.monClockCancel != nil {
		a.monClockCancel()
	}
	if a.monSession != nil {
		a.monSession.Stop()
	}
}

func (a *App) notify(msg string) {
	a.pendingToast = msg
}

// ActiveProfile returns the primary profile (kept for backward compatibility in tests/helpers).
func (a *App) ActiveProfile() *storage.ProxyProfile {
	if len(a.profiles) == 0 {
		return nil
	}
	for i := range a.profiles {
		if a.profiles[i].ID == a.activeProfileID {
			return &a.profiles[i]
		}
	}
	return &a.profiles[0]
}

// EnabledProfiles returns all subscriptions currently enabled in the flattened pool.
func (a *App) EnabledProfiles() []storage.ProxyProfile {
	var out []storage.ProxyProfile
	for _, p := range a.profiles {
		if p.IsEnabled() {
			out = append(out, p)
		}
	}
	return out
}

// AllPoolNodes flattens all enabled profiles into one unified node list with source metadata.
func (a *App) AllPoolNodes() []PoolNode {
	var out []PoolNode
	for _, prof := range a.profiles {
		if !prof.IsEnabled() {
			continue
		}
		for _, n := range prof.Nodes {
			nc := n
			nc.ProfileID = prof.ID
			nc.ProfileName = prof.Name
			key := makePoolKey(prof.ID, nc.ID)
			out = append(out, PoolNode{
				Key:         key,
				ProfileID:   prof.ID,
				ProfileName: prof.Name,
				Node:        nc,
			})
		}
	}
	return out
}

func (a *App) PoolNodeByKey(key string) (PoolNode, bool) {
	for _, pn := range a.AllPoolNodes() {
		if pn.Key == key {
			return pn, true
		}
	}
	return PoolNode{}, false
}

// loadLatestReportsAllProfiles populates the latest persisted report for every node across all profiles.
func (a *App) loadLatestReportsAllProfiles() {
	a.latestReports = make(map[string]types.NodeHealthReport)
	// History is stored newest-first, so the first hit for a key is the latest report.
	for _, rec := range a.history {
		for _, rep := range rec.Reports {
			profID := rep.ProfileID
			if profID == "" {
				profID = rec.ProfileID
			}
			profName := rep.ProfileName
			if profName == "" {
				profName = rec.ProfileName
			}
			key := makePoolKey(profID, rep.NodeID)
			if _, exists := a.latestReports[key]; !exists {
				cp := rep
				cp.NodeID = key
				cp.ProfileID = profID
				cp.ProfileName = profName
				a.latestReports[key] = cp
			}
		}
	}
}

func (a *App) ToggleProfileEnabled(id string) {
	for i := range a.profiles {
		if a.profiles[i].ID == id {
			next := !a.profiles[i].IsEnabled()
			a.profiles[i].Enabled = &next
			if !next && a.sourceFilter == id {
				a.sourceFilter = ""
			}
			break
		}
	}
	_ = a.store.SaveProfiles(a.profiles, a.activeProfileID)
	a.syncTray()
}

func (a *App) SwitchProfile(id string) {
	a.activeProfileID = id
	_ = a.store.SaveProfiles(a.profiles, a.activeProfileID)
}

func (a *App) DeleteProfile(id string) {
	next := make([]storage.ProxyProfile, 0, len(a.profiles))
	for _, p := range a.profiles {
		if p.ID != id {
			next = append(next, p)
		}
	}
	a.profiles = next
	if a.activeProfileID == id {
		if len(next) > 0 {
			a.activeProfileID = next[0].ID
		} else {
			a.activeProfileID = ""
		}
	}
	if a.sourceFilter == id {
		a.sourceFilter = ""
	}
	// Clean up selection & compare keys belonging to removed profile
	prefix := id + ":"
	for k := range a.wbSelectedKeys {
		if strings.HasPrefix(k, prefix) {
			delete(a.wbSelectedKeys, k)
		}
	}
	monSelChanged := false
	for k := range a.monSelectedKeys {
		if strings.HasPrefix(k, prefix) {
			delete(a.monSelectedKeys, k)
			monSelChanged = true
		}
	}
	var keptCompare []string
	for _, k := range a.compareKeys {
		if !strings.HasPrefix(k, prefix) {
			keptCompare = append(keptCompare, k)
		}
	}
	a.compareKeys = keptCompare
	if strings.HasPrefix(a.selectedNodeKey, prefix) {
		a.selectedNodeKey = ""
	}
	_ = a.store.SaveProfiles(a.profiles, a.activeProfileID)
	if monSelChanged {
		a.saveSettings()
	} else {
		a.syncTray()
	}
}

func (a *App) ToggleFavorite(key string) {
	if a.favorites[key] {
		delete(a.favorites, key)
	} else {
		a.favorites[key] = true
	}
	a.saveSettings()
}

func (a *App) IsInCompare(key string) bool {
	for _, k := range a.compareKeys {
		if k == key {
			return true
		}
	}
	return false
}

func (a *App) ToggleCompare(key string) {
	for i, k := range a.compareKeys {
		if k == key {
			a.compareKeys = append(a.compareKeys[:i], a.compareKeys[i+1:]...)
			if len(a.compareKeys) < 2 {
				a.showCompare = false
			}
			return
		}
	}
	a.compareKeys = append(a.compareKeys, key)
	if len(a.compareKeys) >= 2 {
		a.notify(fmt.Sprintf("已加入对比列表（当前 %d 个节点），点击顶部「对比」查看", len(a.compareKeys)))
	}
}

func (a *App) OpenCompare(keys []string) {
	seen := make(map[string]bool)
	var clean []string
	for _, k := range keys {
		if !seen[k] {
			seen[k] = true
			clean = append(clean, k)
		}
	}
	if len(clean) < 2 {
		a.notify("请至少勾选或添加 2 个节点进行横向对比")
		return
	}
	a.compareKeys = clean
	a.showCompare = true
}

func (a *App) RemoveFromCompare(key string) {
	for i, k := range a.compareKeys {
		if k == key {
			a.compareKeys = append(a.compareKeys[:i], a.compareKeys[i+1:]...)
			break
		}
	}
	if len(a.compareKeys) == 0 {
		a.showCompare = false
	}
}

func (a *App) saveSettings() {
	tm := "system"
	if a.themeIdx == 1 {
		tm = "light"
	} else if a.themeIdx == 2 {
		tm = "dark"
	}
	a.monChecks.Normalize()
	monKeys := make([]string, 0, len(a.monSelectedKeys))
	for k, ok := range a.monSelectedKeys {
		if ok && k != "" {
			monKeys = append(monKeys, k)
		}
	}
	_ = a.store.SaveSettings(
		a.probeConfig,
		tm,
		a.favorites,
		a.keepInBackground,
		a.monChecks,
		monKeys,
		a.monitorIntervalSec(),
	)
	a.syncTray()
}

// reconcileMonitorSelectionAfterProfileUpdate keeps saved monitor selections intact
// across subscription refreshes even when a node's server/port changed under the same name.
func (a *App) reconcileMonitorSelectionAfterProfileUpdate(profID string, oldNodes, newNodes []types.ProxyNode) {
	prefix := profID + ":"
	oldNameByKey := make(map[string]string, len(oldNodes))
	for _, n := range oldNodes {
		oldNameByKey[makePoolKey(profID, n.ID)] = n.Name
	}
	newKeySet := make(map[string]bool, len(newNodes))
	newKeyByName := make(map[string]string, len(newNodes))
	for _, n := range newNodes {
		k := makePoolKey(profID, n.ID)
		newKeySet[k] = true
		if _, exists := newKeyByName[n.Name]; !exists {
			newKeyByName[n.Name] = k
		}
	}

	changed := false
	for k := range a.monSelectedKeys {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		if newKeySet[k] {
			continue
		}
		delete(a.monSelectedKeys, k)
		changed = true
		if oldName, ok := oldNameByKey[k]; ok {
			if migratedKey, ok := newKeyByName[oldName]; ok {
				a.monSelectedKeys[migratedKey] = true
			}
		}
	}
	if changed {
		a.saveSettings()
	}
}

func (a *App) validMonitorSelectedCount(pool []PoolNode) int {
	n := 0
	for _, pn := range pool {
		if a.monSelectedKeys[pn.Key] {
			n++
		}
	}
	return n
}

// ApplyMonitorChecks persists updated monitor check options and pushes them live to any running monitor session.
func (a *App) ApplyMonitorChecks() {
	a.monChecks.Normalize()
	a.saveSettings()
	if a.monSession != nil {
		a.monSession.UpdateChecks(a.monChecks)
	}
}

func (a *App) monitorChecksSummary() string {
	n := a.monChecks.EnabledDeepCount()
	if n == 0 {
		return "轻量默认"
	}
	return fmt.Sprintf("基础 + %d 项深度", n)
}

func (a *App) ImportYAML(name, raw string) error {
	parsed, _, err := config.ParseRawConfig(raw)
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		name = "本地配置"
	}
	enabled := true
	prof := storage.ProxyProfile{
		ID:             newShortID(),
		Name:           strings.TrimSpace(name),
		Enabled:        &enabled,
		RawYAML:        parsed.RawYAML,
		Nodes:          parsed.Nodes,
		ProtocolCounts: parsed.ProtocolCounts,
		UpdatedAt:      time.Now(),
		Warnings:       parsed.Warnings,
	}
	a.profiles = append([]storage.ProxyProfile{prof}, a.profiles...)
	a.activeProfileID = prof.ID
	_ = a.store.SaveProfiles(a.profiles, a.activeProfileID)
	a.syncTray()
	return nil
}

func (a *App) ImportSubscriptionAsync(subURL, customName, ua string) {
	if a.profileBusy {
		return
	}
	a.profileBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		raw, srcName, err := config.FetchSubscription(ctx, subURL, ua)
		var parsed *types.ParseProfileResponse
		if err == nil {
			parsed, _, err = config.ParseRawConfig(raw)
		}
		a.win.Update(func() {
			a.profileBusy = false
			if err != nil {
				a.notify("订阅导入失败: " + err.Error())
				return
			}
			name := strings.TrimSpace(customName)
			if name == "" {
				name = srcName
			}
			if name == "" {
				name = "远程订阅"
			}
			enabled := true
			prof := storage.ProxyProfile{
				ID:              newShortID(),
				Name:            name,
				SubscriptionURL: strings.TrimSpace(subURL),
				Enabled:         &enabled,
				RawYAML:         parsed.RawYAML,
				Nodes:           parsed.Nodes,
				ProtocolCounts:  parsed.ProtocolCounts,
				UpdatedAt:       time.Now(),
				Warnings:        parsed.Warnings,
			}
			a.profiles = append([]storage.ProxyProfile{prof}, a.profiles...)
			a.activeProfileID = prof.ID
			_ = a.store.SaveProfiles(a.profiles, a.activeProfileID)
			a.activePage = "workbench"
			a.notify(fmt.Sprintf("订阅「%s」导入成功，已并入统一节点池（+%d 个节点）", prof.Name, len(prof.Nodes)))
			a.syncTray()
		})
	}()
}

func (a *App) RefreshSubscriptionAsync(profID string) {
	if a.profileBusy {
		return
	}
	var target *storage.ProxyProfile
	for i := range a.profiles {
		if a.profiles[i].ID == profID {
			cp := a.profiles[i]
			target = &cp
			break
		}
	}
	if target == nil || target.SubscriptionURL == "" {
		return
	}
	a.profileBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		defer cancel()
		raw, _, err := config.FetchSubscription(ctx, target.SubscriptionURL, a.subUAInput)
		var parsed *types.ParseProfileResponse
		if err == nil {
			parsed, _, err = config.ParseRawConfig(raw)
		}
		a.win.Update(func() {
			a.profileBusy = false
			if err != nil {
				a.notify("刷新订阅失败: " + err.Error())
				return
			}
			var oldNodes []types.ProxyNode
			for i := range a.profiles {
				if a.profiles[i].ID == profID {
					oldNodes = a.profiles[i].Nodes
					a.profiles[i].RawYAML = parsed.RawYAML
					a.profiles[i].Nodes = parsed.Nodes
					a.profiles[i].ProtocolCounts = parsed.ProtocolCounts
					a.profiles[i].UpdatedAt = time.Now()
					a.profiles[i].Warnings = parsed.Warnings
					break
				}
			}
			_ = a.store.SaveProfiles(a.profiles, a.activeProfileID)
			a.reconcileMonitorSelectionAfterProfileUpdate(profID, oldNodes, parsed.Nodes)
			a.notify(fmt.Sprintf("已更新订阅「%s」（%d 个节点）", target.Name, len(parsed.Nodes)))
			a.syncTray()
		})
	}()
}

func (a *App) OpenLocalYAMLDialog() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent: a.win,
			Title:  "选择 Clash / mihomo YAML 配置文件",
			Filters: []mygo.FileFilter{
				{Name: "Clash YAML 配置", Extensions: []string{"yaml", "yml", "txt", "conf"}},
			},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		b, readErr := os.ReadFile(paths[0])
		a.win.Update(func() {
			if readErr != nil {
				a.notify("读取文件失败: " + readErr.Error())
				return
			}
			base := strings.TrimSuffix(filepath.Base(paths[0]), filepath.Ext(paths[0]))
			if err := a.ImportYAML(base, string(b)); err != nil {
				a.notify("配置解析失败: " + err.Error())
				return
			}
			a.activePage = "workbench"
			a.notify(fmt.Sprintf("已导入「%s」并加入统一节点池", base))
		})
	}()
}

func (a *App) LoadSampleProfile() {
	const sample = `proxies:
  - name: "🇭🇰 香港-IPLC-AnyTLS"
    type: anytls
    server: hk-demo.example.com
    port: 443
    password: demo-password
    sni: hk-demo.example.com
    udp: true
  - name: "🇯🇵 东京-住宅-SS"
    type: ss
    server: jp-demo.example.com
    port: 8388
    cipher: aes-128-gcm
    password: demo-password
    udp: true
  - name: "🇺🇸 洛杉矶-原生-SOCKS5"
    type: socks5
    server: 127.0.0.1
    port: 1080
    udp: true
`
	if err := a.ImportYAML("示例多协议配置", sample); err != nil {
		a.notify("加载示例失败: " + err.Error())
		return
	}
	a.activePage = "workbench"
	a.notify("已加载多协议示例配置（AnyTLS / SS / SOCKS5）")
}

// buildTasksFromPoolKeys resolves poolKeys across all enabled profiles into runnable probe.NodeTasks.
// If poolKeys is empty, builds tasks for every node across all enabled profiles.
func (a *App) buildTasksFromPoolKeys(poolKeys []string) ([]probe.NodeTask, []string, error) {
	enabled := a.EnabledProfiles()
	if len(enabled) == 0 {
		return nil, nil, fmt.Errorf("请先在「配置与订阅」导入并启用至少一个配置")
	}

	want := make(map[string]bool, len(poolKeys))
	for _, k := range poolKeys {
		want[k] = true
	}

	var tasks []probe.NodeTask
	usedProfNames := make(map[string]bool)
	var profNamesOrder []string

	for _, prof := range enabled {
		// Skip parsing YAML of profiles that have no requested keys when filtering
		if len(want) > 0 {
			prefix := prof.ID + ":"
			hasAny := false
			for k := range want {
				if strings.HasPrefix(k, prefix) {
					hasAny = true
					break
				}
			}
			if !hasAny {
				continue
			}
		}

		parsed, mappings, err := config.ParseRawConfig(prof.RawYAML)
		if err != nil {
			continue
		}
		for i, n := range parsed.Nodes {
			key := makePoolKey(prof.ID, n.ID)
			if len(want) > 0 && !want[key] {
				continue
			}
			nc := n
			nc.ID = key
			nc.ProfileID = prof.ID
			nc.ProfileName = prof.Name
			tasks = append(tasks, probe.NodeTask{Node: nc, Mapping: mappings[i]})
			if !usedProfNames[prof.Name] {
				usedProfNames[prof.Name] = true
				profNamesOrder = append(profNamesOrder, prof.Name)
			}
		}
	}

	if len(tasks) == 0 {
		return nil, nil, fmt.Errorf("没有匹配的待测节点")
	}
	return tasks, profNamesOrder, nil
}

// StartAudit runs a unified health audit across any mix of profiles/nodes directly in-process via mihomo.
func (a *App) StartAudit(modeOverride *types.ProbeMode, poolKeys []string) {
	if a.isAuditing {
		a.StopAudit()
	}

	tasks, profNames, err := a.buildTasksFromPoolKeys(poolKeys)
	if err != nil {
		a.notify(err.Error())
		return
	}

	cfg := a.probeConfig
	if modeOverride != nil {
		cfg = types.DefaultProbeConfig(*modeOverride)
		cfg.Concurrency = a.probeConfig.Concurrency
		cfg.TimeoutMs = a.probeConfig.TimeoutMs
		cfg.EnableUDP = a.probeConfig.EnableUDP
		cfg.EnableDNS = a.probeConfig.EnableDNS
		cfg.EnableIPv6 = a.probeConfig.EnableIPv6
		cfg.EnableMTU = a.probeConfig.EnableMTU
		cfg.EnableExitQuality = a.probeConfig.EnableExitQuality
		cfg.EnableServices = a.probeConfig.EnableServices
		if *modeOverride != types.ProbeModeQuick {
			cfg.EnableRealtimeMedia = a.probeConfig.EnableRealtimeMedia
		}
	}
	cfg.PreviousExitIPs = make(map[string]string)
	for _, rep := range a.latestReports {
		if rep.ExitQuality.ExitIP != "" {
			cfg.PreviousExitIPs[rep.NodeName] = rep.ExitQuality.ExitIP
		}
	}
	cfg.Normalize()

	runID := newShortID()
	startedAt := time.Now()
	ctx, cancel := context.WithCancel(context.Background())

	a.isAuditing = true
	a.auditCancel = cancel
	a.auditCompleted = 0
	a.auditTotal = len(tasks)
	a.nodeStages = make(map[string]string)
	a.auditStatusMsg = fmt.Sprintf("正在检测 %d 个节点...", len(tasks))
	a.syncTray()

	runProfileID := "unified"
	runProfileName := strings.Join(profNames, " + ")
	if len(profNames) == 1 && len(tasks) > 0 {
		runProfileID = tasks[0].Node.ProfileID
	}

	go func() {
		var collected []types.NodeHealthReport
		probe.RunAll(ctx, runID, tasks, cfg, func(ev types.RunEvent) {
			a.win.Update(func() {
				switch ev.Type {
				case "node_stage":
					if ev.NodeID != "" {
						a.nodeStages[ev.NodeID] = ev.Message
					}
					a.auditCompleted = ev.CompletedNodes
					a.auditTotal = ev.TotalNodes
				case "node_completed":
					if ev.Report != nil {
						rep := *ev.Report
						collected = append(collected, rep)
						a.latestReports[rep.NodeID] = rep
						delete(a.nodeStages, rep.NodeID)
					}
					a.auditCompleted = ev.CompletedNodes
					a.auditTotal = ev.TotalNodes
				case "run_completed", "run_cancelled":
					a.isAuditing = false
					a.auditCancel = nil
					a.nodeStages = make(map[string]string)
					a.auditStatusMsg = ev.Message
					if len(collected) > 0 {
						rec := storage.AuditRunRecord{
							ID:          runID,
							ProfileID:   runProfileID,
							ProfileName: runProfileName,
							Mode:        cfg.Mode,
							StartedAt:   startedAt,
							FinishedAt:  time.Now(),
							Reports:     collected,
						}
						a.history = append([]storage.AuditRunRecord{rec}, a.history...)
						if len(a.history) > 40 {
							a.history = a.history[:40]
						}
						_ = a.store.SaveHistory(a.history)
					}
					a.notify(ev.Message)
				}
				a.syncTray()
			})
		})
	}()
}

func (a *App) StopAudit() {
	if a.auditCancel != nil {
		a.auditCancel()
		a.auditCancel = nil
	}
	a.isAuditing = false
	a.nodeStages = make(map[string]string)
	a.auditStatusMsg = "已手动停止检测"
	a.syncTray()
}

// StartMonitor launches a gentle, pausable continuous monitor across any selected nodes in the flattened pool.
func (a *App) StartMonitor() {
	if a.monSession != nil {
		a.StopMonitor()
	}

	var keys []string
	for _, pn := range a.AllPoolNodes() {
		if len(a.monSelectedKeys) > 0 && !a.monSelectedKeys[pn.Key] {
			continue
		}
		keys = append(keys, pn.Key)
	}
	if len(keys) == 0 {
		for _, pn := range a.AllPoolNodes() {
			keys = append(keys, pn.Key)
		}
	}

	tasks, _, err := a.buildTasksFromPoolKeys(keys)
	if err != nil {
		a.notify("启动持续巡检失败: " + err.Error())
		return
	}

	checksCopy := a.monChecks
	checksCopy.Normalize()
	cfg := types.MonitorConfig{
		IntervalSec:     a.monitorIntervalSec(),
		Concurrency:     a.monitorConcurrency(),
		TimeoutMs:       6000,
		ExitCheckEveryN: 10,
		Checks:          &checksCopy,
	}

	sess, err := monitor.NewSession(newShortID(), tasks, cfg)
	if err != nil {
		a.notify("启动持续巡检失败: " + err.Error())
		return
	}

	a.monSession = sess
	a.monStatus = "running"
	a.monNodeStats = make(map[string]types.MonitorNodeStats)
	a.monIncidents = nil
	a.monFeed = nil
	a.monCycle = 0
	a.monTotalProbes = 0
	a.monStartedAt = time.Now()
	a.monElapsedSec = 0
	a.monFocusNodeID = ""

	_, _, _, initStats, _ := sess.Snapshot()
	for _, st := range initStats {
		a.monNodeStats[st.NodeID] = st
	}

	ch, _ := sess.Subscribe()
	sess.Start()

	clockCtx, clockCancel := context.WithCancel(context.Background())
	a.monClockCancel = clockCancel

	go func() {
		tk := time.NewTicker(time.Second)
		defer tk.Stop()
		for {
			select {
			case <-clockCtx.Done():
				return
			case <-tk.C:
				a.win.Update(func() {
					if a.monStatus == "running" {
						a.monElapsedSec++
					}
				})
			}
		}
	}()

	go func() {
		for ev := range ch {
			evCopy := ev
			a.win.Update(func() {
				switch evCopy.Type {
				case "monitor_sample":
					if evCopy.NodeStats != nil {
						ns := *evCopy.NodeStats
						prev, existed := a.monNodeStats[ns.NodeID]
						a.monNodeStats[ns.NodeID] = ns
						if len(ns.RecentSamples) > 0 && (!existed || ns.TotalProbes > prev.TotalProbes) {
							latest := ns.RecentSamples[len(ns.RecentSamples)-1]
							a.monFeed = append([]FeedItem{{
								NodeID:      ns.NodeID,
								ProfileName: ns.ProfileName,
								NodeName:    ns.NodeName,
								NodeType:    ns.NodeType,
								Sample:      latest,
							}}, a.monFeed...)
							if len(a.monFeed) > 300 {
								a.monFeed = a.monFeed[:300]
							}
						}
					}
					if evCopy.Incident != nil {
						a.monIncidents = append([]types.MonitorIncident{*evCopy.Incident}, a.monIncidents...)
						if len(a.monIncidents) > 200 {
							a.monIncidents = a.monIncidents[:200]
						}
					}
					a.monCycle = evCopy.Cycle
					a.monTotalProbes = evCopy.TotalProbes
				case "monitor_deep_check":
					if evCopy.NodeStats != nil {
						ns := *evCopy.NodeStats
						a.monNodeStats[ns.NodeID] = ns
					}
					if len(evCopy.Incidents) > 0 {
						for i := len(evCopy.Incidents) - 1; i >= 0; i-- {
							a.monIncidents = append([]types.MonitorIncident{evCopy.Incidents[i]}, a.monIncidents...)
						}
						if len(a.monIncidents) > 200 {
							a.monIncidents = a.monIncidents[:200]
						}
					}
				case "monitor_paused":
					a.monStatus = "paused"
				case "monitor_resumed":
					a.monStatus = "running"
				case "monitor_stopped":
					a.monStatus = "idle"
				}
				a.syncTray()
			})
		}
	}()

	a.notify(fmt.Sprintf("已开始持续巡检 %d 个节点（每 %ds 一轮）", len(tasks), cfg.IntervalSec))
	a.syncTray()
}

func (a *App) PauseMonitor() {
	if a.monSession != nil && a.monStatus == "running" {
		a.monSession.Pause()
		a.monStatus = "paused"
		a.notify("持续巡检已暂停（已保留所有统计与记录）")
		a.syncTray()
	}
}

func (a *App) ResumeMonitor() {
	if a.monSession != nil && a.monStatus == "paused" {
		a.monSession.Resume()
		a.monStatus = "running"
		a.notify("持续巡检已恢复")
		a.syncTray()
	}
}

func (a *App) StopMonitor() {
	if a.monClockCancel != nil {
		a.monClockCancel()
		a.monClockCancel = nil
	}
	if a.monSession != nil {
		a.monSession.Stop()
		a.monSession = nil
	}
	a.monStatus = "idle"
	a.notify("持续巡检已停止")
	a.syncTray()
}

func (a *App) ExportRecordDialog(rec storage.AuditRunRecord, asMarkdown bool) {
	ext := "json"
	title := "导出 JSON 原始体检数据"
	if asMarkdown {
		ext = "md"
		title = "导出 Markdown 体检报告"
	}
	defaultName := fmt.Sprintf("proxy_health_%s.%s", rec.StartedAt.Local().Format("20060102_1504"), ext)
	go func() {
		outPath, err := mygo.Dialog.Save(mygo.SaveDialogOptions{
			Parent:      a.win,
			Title:       title,
			DefaultPath: defaultName,
		})
		if err != nil || outPath == "" {
			return
		}
		var data []byte
		if asMarkdown {
			data = []byte(storage.FormatMarkdownReport(rec))
		} else {
			data, _ = json.MarshalIndent(rec, "", "  ")
		}
		wErr := os.WriteFile(outPath, data, 0o644)
		a.win.Update(func() {
			if wErr != nil {
				a.notify("导出失败: " + wErr.Error())
			} else {
				a.notify("报告已导出至 " + filepath.Base(outPath))
			}
		})
	}()
}

func (a *App) monitorIntervalSec() int {
	switch a.monIntervalLabel {
	case "每 15 秒":
		return 15
	case "每 60 秒（超轻）":
		return 60
	case "每 2 分钟":
		return 120
	default:
		return 30
	}
}

func monitorIntervalLabelForSec(sec int) string {
	switch sec {
	case 15:
		return "每 15 秒"
	case 60:
		return "每 60 秒（超轻）"
	case 120:
		return "每 2 分钟"
	default:
		return "每 30 秒（推荐）"
	}
}

func (a *App) monitorConcurrency() int {
	switch a.monConcurLabel {
	case "2 节点":
		return 2
	case "4 节点":
		return 4
	default:
		return 3
	}
}

func (a *App) selectedWorkbenchKeys() []string {
	if len(a.wbSelectedKeys) == 0 {
		return nil
	}
	var keys []string
	for _, pn := range a.AllPoolNodes() {
		if a.wbSelectedKeys[pn.Key] {
			keys = append(keys, pn.Key)
		}
	}
	return keys
}

func (a *App) RegionCounts(pool []PoolNode) []regionCount {
	cnt := make(map[string]int)
	for _, pn := range pool {
		code := pn.Node.DeclaredRegion
		if code == "" {
			code = "OTHER"
		}
		cnt[code]++
	}
	priority := map[string]int{
		"SG": 1, "JP": 2, "HK": 3, "US": 4, "TW": 5, "KR": 6, "GB": 7, "DE": 8,
	}
	var out []regionCount
	for code, c := range cnt {
		out = append(out, regionCount{Code: code, Count: c})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Code == "OTHER" {
			return false
		}
		if out[j].Code == "OTHER" {
			return true
		}
		pi, oi := priority[out[i].Code]
		pj, oj := priority[out[j].Code]
		if oi && oj && pi != pj {
			return pi < pj
		}
		if oi != oj {
			return oi
		}
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		return out[i].Code < out[j].Code
	})
	return out
}

func (a *App) SourceCounts() []sourceCount {
	var out []sourceCount
	for _, p := range a.profiles {
		if !p.IsEnabled() {
			continue
		}
		out = append(out, sourceCount{
			ProfileID:   p.ID,
			ProfileName: p.Name,
			Count:       len(p.Nodes),
		})
	}
	return out
}

func (a *App) favoriteCount(pool []PoolNode) int {
	n := 0
	for _, pn := range pool {
		if a.favorites[pn.Key] {
			n++
		}
	}
	return n
}

// matchesMultiKeyword performs intuitive space-separated AND search across name, source, region, protocol, and IP.
func matchesMultiKeyword(pn PoolNode, rep *types.NodeHealthReport, query string) bool {
	tokens := strings.Fields(strings.ToLower(strings.TrimSpace(query)))
	if len(tokens) == 0 {
		return true
	}
	hay := strings.ToLower(pn.ProfileName + " " + pn.Node.Name + " " + pn.Node.Type + " " + pn.Node.Server + " " + pn.Node.DeclaredRegion + " " + regionLabel(pn.Node.DeclaredRegion))
	if rep != nil {
		hay += " " + strings.ToLower(rep.ExitQuality.ExitIP+" "+rep.ExitQuality.Org+" "+rep.ExitQuality.CountryCode)
	}
	for _, tok := range tokens {
		if !strings.Contains(hay, tok) {
			return false
		}
	}
	return true
}

func (a *App) poolNodesMatchingQuery(query, sourceFlt, regionFlt string) []PoolNode {
	pool := a.AllPoolNodes()
	var out []PoolNode
	for _, pn := range pool {
		if sourceFlt != "" && pn.ProfileID != sourceFlt {
			continue
		}
		if regionFlt != "" {
			reg := pn.Node.DeclaredRegion
			if reg == "" {
				reg = "OTHER"
			}
			if reg != regionFlt {
				continue
			}
		}
		var repPtr *types.NodeHealthReport
		if r, ok := a.latestReports[pn.Key]; ok {
			repPtr = &r
		}
		if !matchesMultiKeyword(pn, repPtr, query) {
			continue
		}
		out = append(out, pn)
	}
	return out
}

func (a *App) filteredWorkbenchNodes() []PoolNode {
	pool := a.AllPoolNodes()
	var out []PoolNode
	for _, pn := range pool {
		if a.sourceFilter != "" && pn.ProfileID != a.sourceFilter {
			continue
		}
		if a.regionFilter != "" {
			reg := pn.Node.DeclaredRegion
			if reg == "" {
				reg = "OTHER"
			}
			if reg != a.regionFilter {
				continue
			}
		}
		if a.favoritesOnly && !a.favorites[pn.Key] {
			continue
		}
		if a.selectedOnly && !a.wbSelectedKeys[pn.Key] {
			continue
		}
		if a.protocolFilter != "" && pn.Node.Type != a.protocolFilter {
			continue
		}
		rep, hasRep := a.latestReports[pn.Key]
		if a.testedOnly && !hasRep {
			continue
		}
		if a.statusFilter != "" {
			if !hasRep || string(rep.Status) != a.statusFilter {
				continue
			}
		}
		if a.flowFilter != "" {
			if !hasRep {
				continue
			}
			hs := score.BuildHumanSummary(rep)
			if string(hs.Flow) != a.flowFilter {
				continue
			}
		}
		if a.tagFilter != "" {
			if !hasRep {
				continue
			}
			matched := false
			for _, t := range rep.Tags {
				if t.ID == a.tagFilter {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}
		var repPtr *types.NodeHealthReport
		if hasRep {
			repPtr = &rep
		}
		if !matchesMultiKeyword(pn, repPtr, a.searchQuery) {
			continue
		}
		out = append(out, pn)
	}

	sort.Slice(out, func(i, j int) bool {
		ra, ha := a.latestReports[out[i].Key]
		rb, hb := a.latestReports[out[j].Key]
		switch a.sortMode {
		case "响应最快":
			pa, pb := int64(999999), int64(999999)
			if ha && ra.Connectivity.Successes > 0 {
				pa = ra.Connectivity.P95Ms
			}
			if hb && rb.Connectivity.Successes > 0 {
				pb = rb.Connectivity.P95Ms
			}
			if pa != pb {
				return pa < pb
			}
		case "最稳定":
			ja, jb := int64(999999), int64(999999)
			if ha && ra.Connectivity.Successes > 0 {
				ja = ra.Connectivity.JitterMs
			}
			if hb && rb.Connectivity.Successes > 0 {
				jb = rb.Connectivity.JitterMs
			}
			if ja != jb {
				return ja < jb
			}
		case "上行最快":
			ua, ub := -1.0, -1.0
			if ha && ra.RealtimeMedia.Tested && ra.RealtimeMedia.Uplink.Tested {
				if ra.RealtimeMedia.Uplink.SustainedOK {
					ua = ra.RealtimeMedia.Uplink.SustainedMbps
				} else if ra.RealtimeMedia.Uplink.SmallOK {
					ua = ra.RealtimeMedia.Uplink.SmallMbps * 0.1
				} else {
					ua = 0
				}
			}
			if hb && rb.RealtimeMedia.Tested && rb.RealtimeMedia.Uplink.Tested {
				if rb.RealtimeMedia.Uplink.SustainedOK {
					ub = rb.RealtimeMedia.Uplink.SustainedMbps
				} else if rb.RealtimeMedia.Uplink.SmallOK {
					ub = rb.RealtimeMedia.Uplink.SmallMbps * 0.1
				} else {
					ub = 0
				}
			}
			if ua != ub {
				return ua > ub
			}
		case "按名称":
			if out[i].Node.Name != out[j].Node.Name {
				return out[i].Node.Name < out[j].Node.Name
			}
			return out[i].ProfileName < out[j].ProfileName
		default: // 综合推荐
			// Tested nodes first by score, then favorites, then name
			sa, sb := -1, -1
			if ha {
				sa = ra.OverallScore
			}
			if hb {
				sb = rb.OverallScore
			}
			if sa != sb {
				return sa > sb
			}
			fa, fb := a.favorites[out[i].Key], a.favorites[out[j].Key]
			if fa != fb {
				return fa
			}
		}
		if out[i].Node.Name != out[j].Node.Name {
			return out[i].Node.Name < out[j].Node.Name
		}
		return out[i].ProfileName < out[j].ProfileName
	})

	return out
}

func (a *App) historyForNode(poolKey, nodeName string) []types.NodeHealthReport {
	var out []types.NodeHealthReport
	for _, rec := range a.history {
		for _, r := range rec.Reports {
			profID := r.ProfileID
			if profID == "" {
				profID = rec.ProfileID
			}
			if makePoolKey(profID, r.NodeID) == poolKey || (r.ProfileID == "" && r.NodeName == nodeName) {
				out = append(out, r)
			}
		}
	}
	return out
}

func (a *App) sortedMonitorNodes() []types.MonitorNodeStats {
	out := make([]types.MonitorNodeStats, 0, len(a.monNodeStats))
	for _, st := range a.monNodeStats {
		out = append(out, st)
	}
	order := func(s string) int {
		switch s {
		case "down":
			return 0
		case "flaky":
			return 1
		case "stable":
			return 2
		default:
			return 3
		}
	}
	sort.Slice(out, func(i, j int) bool {
		oi, oj := order(out[i].State), order(out[j].State)
		if oi != oj {
			return oi < oj
		}
		if out[i].BlackholeCount != out[j].BlackholeCount {
			return out[i].BlackholeCount > out[j].BlackholeCount
		}
		if out[i].P95Ms != out[j].P95Ms {
			return out[i].P95Ms < out[j].P95Ms
		}
		return out[i].NodeName < out[j].NodeName
	})
	return out
}

func newShortID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func regionLabel(code string) string {
	switch strings.ToUpper(code) {
	case "JP":
		return "🇯🇵 日本"
	case "SG":
		return "🇸🇬 新加坡"
	case "HK":
		return "🇭🇰 香港"
	case "US":
		return "🇺🇸 美国"
	case "TW":
		return "🇨🇳 台湾"
	case "GB":
		return "🇬🇧 英国"
	case "KR":
		return "🇰🇷 韩国"
	case "DE":
		return "🇩🇪 德国"
	case "OTHER":
		return "🌐 其他"
	default:
		return code
	}
}

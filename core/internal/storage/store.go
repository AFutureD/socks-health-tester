package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/proxypulse/healthcore/internal/types"
)

// ProxyProfile persists an imported Clash/mihomo YAML profile or subscription.
type ProxyProfile struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	SubscriptionURL string            `json:"subscriptionUrl,omitempty"`
	Enabled         *bool             `json:"enabled,omitempty"` // nil or true => included in unified flattened pool
	RawYAML         string            `json:"rawYaml"`
	Nodes           []types.ProxyNode `json:"nodes"`
	ProtocolCounts  map[string]int    `json:"protocolCounts"`
	UpdatedAt       time.Time         `json:"updatedAt"`
	Warnings        []string          `json:"warnings,omitempty"`
}

func (p ProxyProfile) IsEnabled() bool {
	return p.Enabled == nil || *p.Enabled
}

// AuditRunRecord persists one completed batch or single-node health audit.
type AuditRunRecord struct {
	ID          string                   `json:"id"`
	ProfileID   string                   `json:"profileId"`
	ProfileName string                   `json:"profileName"`
	Mode        types.ProbeMode          `json:"mode"`
	StartedAt   time.Time                `json:"startedAt"`
	FinishedAt  time.Time                `json:"finishedAt"`
	Reports     []types.NodeHealthReport `json:"reports"`
}

func (r AuditRunRecord) HealthyCount() int {
	n := 0
	for _, rep := range r.Reports {
		if rep.Status == types.StatusHealthy {
			n++
		}
	}
	return n
}

func (r AuditRunRecord) DegradedCount() int {
	n := 0
	for _, rep := range r.Reports {
		if rep.Status == types.StatusDegraded {
			n++
		}
	}
	return n
}

func (r AuditRunRecord) UnhealthyCount() int {
	n := 0
	for _, rep := range r.Reports {
		if rep.Status == types.StatusUnhealthy {
			n++
		}
	}
	return n
}

func (r AuditRunRecord) AverageScore() float64 {
	if len(r.Reports) == 0 {
		return 0
	}
	sum := 0
	for _, rep := range r.Reports {
		sum += rep.OverallScore
	}
	return float64(sum) / float64(len(r.Reports))
}

func (r AuditRunRecord) IsPeakHour() bool {
	h := r.StartedAt.Local().Hour()
	return h >= 20 && h <= 23
}

// AppData holds all persisted user data in ~/Library/Application Support/proxypulse/.
type AppData struct {
	Profiles            []ProxyProfile
	ActiveProfileID     string
	History             []AuditRunRecord
	ProbeConfig         types.ProbeConfig
	MonitorChecks       types.MonitorChecks
	MonitorSelectedKeys []string // persisted continuous monitor route pool keys
	MonitorIntervalSec  int      // persisted continuous monitor interval in seconds
	ThemeMode           string   // "system" | "light" | "dark"
	Favorites           map[string]bool // starred node keys ("profileID:nodeID")
	KeepInBackground    bool            // true => closing window hides to menu bar instead of quitting
}

type profilesDoc struct {
	ActiveProfileID string         `json:"activeProfileId"`
	Profiles        []ProxyProfile `json:"profiles"`
}

type settingsDoc struct {
	Config              types.ProbeConfig    `json:"config"`
	MonitorChecks       *types.MonitorChecks `json:"monitorChecks,omitempty"`
	MonitorSelectedKeys []string             `json:"monitorSelectedKeys,omitempty"`
	MonitorIntervalSec  int                  `json:"monitorIntervalSec,omitempty"`
	ThemeMode           string               `json:"themeMode"`
	Favorites           map[string]bool      `json:"favorites,omitempty"`
	KeepInBackground    *bool                `json:"keepInBackground,omitempty"`
}

// Store handles atomic JSON persistence in macOS Application Support.
type Store struct {
	dir string
}

func NewStore() *Store {
	home, _ := os.UserHomeDir()
	dir := filepath.Join(os.TempDir(), "proxypulse")
	if home != "" {
		dir = filepath.Join(home, "Library", "Application Support", "proxypulse")
	}
	return NewStoreAt(dir)
}

func NewStoreAt(dir string) *Store {
	_ = os.MkdirAll(dir, 0o755)
	return &Store{dir: dir}
}

func (s *Store) LoadAll() AppData {
	data := AppData{
		ProbeConfig:        types.DefaultProbeConfig(types.ProbeModeFull),
		MonitorChecks:      types.DefaultMonitorChecks(),
		MonitorIntervalSec: 30,
		ThemeMode:          "system",
		Favorites:          make(map[string]bool),
		KeepInBackground:   true,
	}

	if b, err := os.ReadFile(filepath.Join(s.dir, "profiles.json")); err == nil {
		var doc profilesDoc
		if json.Unmarshal(b, &doc) == nil {
			data.Profiles = doc.Profiles
			data.ActiveProfileID = doc.ActiveProfileID
		}
	}

	if b, err := os.ReadFile(filepath.Join(s.dir, "history.json")); err == nil {
		var hist []AuditRunRecord
		if json.Unmarshal(b, &hist) == nil {
			data.History = hist
		}
	}

	if b, err := os.ReadFile(filepath.Join(s.dir, "settings.json")); err == nil {
		var doc settingsDoc
		if json.Unmarshal(b, &doc) == nil {
			// Backward-compatible migration: enable realtime media probe by default for legacy settings.json
			if !strings.Contains(string(b), `"enableRealtimeMedia"`) && doc.Config.Mode != types.ProbeModeQuick {
				doc.Config.EnableRealtimeMedia = true
			}
			doc.Config.Normalize()
			data.ProbeConfig = doc.Config
			if doc.ThemeMode != "" {
				data.ThemeMode = doc.ThemeMode
			}
			if doc.Favorites != nil {
				data.Favorites = doc.Favorites
			}
			if doc.KeepInBackground != nil {
				data.KeepInBackground = *doc.KeepInBackground
			}
			if doc.MonitorChecks != nil {
				mc := *doc.MonitorChecks
				mc.Normalize()
				data.MonitorChecks = mc
			}
			if len(doc.MonitorSelectedKeys) > 0 {
				data.MonitorSelectedKeys = append([]string(nil), doc.MonitorSelectedKeys...)
			}
			if doc.MonitorIntervalSec > 0 {
				data.MonitorIntervalSec = doc.MonitorIntervalSec
			}
		}
	}

	if data.ActiveProfileID == "" && len(data.Profiles) > 0 {
		data.ActiveProfileID = data.Profiles[0].ID
	}
	return data
}

func (s *Store) SaveProfiles(profiles []ProxyProfile, activeID string) error {
	b, err := json.MarshalIndent(profilesDoc{
		ActiveProfileID: activeID,
		Profiles:        profiles,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, "profiles.json"), b, 0o600)
}

func (s *Store) SaveHistory(history []AuditRunRecord) error {
	if len(history) > 40 {
		history = history[:40]
	}
	b, err := json.Marshal(history)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, "history.json"), b, 0o600)
}

func (s *Store) SaveSettings(
	cfg types.ProbeConfig,
	themeMode string,
	favorites map[string]bool,
	keepInBackground bool,
	monChecks types.MonitorChecks,
	monSelectedKeys []string,
	monIntervalSec int,
) error {
	keep := keepInBackground
	mc := monChecks
	mc.Normalize()
	sortedKeys := append([]string(nil), monSelectedKeys...)
	sort.Strings(sortedKeys)
	b, err := json.MarshalIndent(settingsDoc{
		Config:              cfg,
		MonitorChecks:       &mc,
		MonitorSelectedKeys: sortedKeys,
		MonitorIntervalSec:  monIntervalSec,
		ThemeMode:           themeMode,
		Favorites:           favorites,
		KeepInBackground:    &keep,
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, "settings.json"), b, 0o600)
}

// FormatMarkdownReport exports an AuditRunRecord as a clean Chinese Markdown table.
func FormatMarkdownReport(rec AuditRunRecord) string {
	var sb strings.Builder
	sb.WriteString("# 代理线路健康度体检报告\n\n")
	peakLabel := "闲时"
	if rec.IsPeakHour() {
		peakLabel = "晚高峰"
	}
	sb.WriteString(fmt.Sprintf("- **配置名称**：%s\n", rec.ProfileName))
	sb.WriteString(fmt.Sprintf("- **检测模式**：%s\n", rec.Mode))
	sb.WriteString(fmt.Sprintf("- **检测时间**：%s（%s）\n", rec.StartedAt.Local().Format("2006-01-02 15:04:05"), peakLabel))
	sb.WriteString(fmt.Sprintf("- **节点概览**：共 %d 个｜健康 %d｜亚健康 %d｜不健康 %d｜平均 %.1f 分\n\n",
		len(rec.Reports), rec.HealthyCount(), rec.DegradedCount(), rec.UnhealthyCount(), rec.AverageScore()))
	sb.WriteString("| 来源 | 节点名称 | 协议 | 等级/总分 | 状态 | 连通率 / P95 / 抖动 | 长连静默保活 | 并发尖刺 | 上行 / 实时媒体 | 出口 IP | 场景标签 |\n")
	sb.WriteString("| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |\n")

	sorted := append([]types.NodeHealthReport(nil), rec.Reports...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].OverallScore > sorted[j].OverallScore })

	for _, r := range sorted {
		connStr := fmt.Sprintf("%.0f%% / %dms / ±%dms", r.Connectivity.SuccessRate*100, r.Connectivity.P95Ms, r.Connectivity.JitterMs)
		lcStr := "未测"
		if r.LongConnection.Tested {
			idleStr := ""
			if r.LongConnection.IdleTested {
				if r.LongConnection.IdleSurvived {
					idleStr = " · 静默存活"
				} else {
					idleStr = " · 静默断流"
				}
			}
			lcStr = fmt.Sprintf("%.0f%%%s", r.LongConnection.HoldRatio*100, idleStr)
		}
		spikeStr := "-"
		if r.StallBlackhole.BurstSpikeRatio > 0 {
			spikeStr = fmt.Sprintf("%.1f× (%dms)", r.StallBlackhole.BurstSpikeRatio, r.Connectivity.Burst.MaxMs)
		}
		rtStr := "未测"
		if r.RealtimeMedia.Tested {
			up := r.RealtimeMedia.Uplink
			upPart := "上行失败"
			if up.SustainedOK {
				upPart = fmt.Sprintf("%.1fMbps (+%dms)", up.SustainedMbps, up.BufferbloatMs)
			} else if up.SmallOK {
				upPart = fmt.Sprintf("大块超时 (512K %.1fMbps)", up.SmallMbps)
			}
			udpPart := ""
			if r.RealtimeMedia.UDPPacing.Tested {
				if r.RealtimeMedia.UDPPacing.OK {
					udpPart = fmt.Sprintf(" · UDP %dms/±%dms", r.RealtimeMedia.UDPPacing.P95Ms, r.RealtimeMedia.UDPPacing.JitterMs)
				} else {
					udpPart = " · UDP异常"
				}
			}
			rtStr = upPart + udpPart
		}
		exitStr := "-"
		if r.ExitQuality.ExitIP != "" {
			exitStr = fmt.Sprintf("%s (%s)", r.ExitQuality.ExitIP, r.ExitQuality.CountryCode)
		}
		var tags []string
		for _, t := range r.Tags {
			tags = append(tags, t.Label)
		}
		name := strings.ReplaceAll(r.NodeName, "|", "/")
		src := strings.ReplaceAll(r.ProfileName, "|", "/")
		if src == "" {
			src = rec.ProfileName
		}
		sb.WriteString(fmt.Sprintf("| %s | %s | %s | **%s** (%d) | %s | %s | %s | %s | %s | %s | %s |\n",
			src, name, strings.ToUpper(r.NodeType), r.Grade, r.OverallScore, r.Status, connStr, lcStr, spikeStr, rtStr, exitStr, strings.Join(tags, "、")))
	}
	return sb.String()
}

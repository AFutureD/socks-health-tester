package types

import "time"

// MonitorChecks lets the user choose which checks run during continuous monitoring
// (explicitly excluding concurrent burst stress).
type MonitorChecks struct {
	RetryOnStall        bool `json:"retryOnStall"`        // Immediate retry verification on failure or >=2.5s stall
	ExitIPDrift         bool `json:"exitIpDrift"`         // Low-frequency exit IPv4 drift check
	RealtimeMedia       bool `json:"realtimeMedia"`       // Sustained uplink (512KB->1.5MB) + Bufferbloat + 1196B UDP pacing
	LongConn            bool `json:"longConn"`            // Two-phase active heartbeat + idle silence keepalive
	StallBlackhole      bool `json:"stallBlackhole"`      // Isolated zombie-pool reuse + cold-domain stall (no burst)
	UDP                 bool `json:"udp"`                 // UDP relay & STUN NAT type
	DNS                 bool `json:"dns"`                 // Remote DNS health & poisoning check
	IPv6                bool `json:"ipv6"`                // IPv6 silent blackhole & dual-stack trap check
	MTU                 bool `json:"mtu"`                 // 32KB medium payload MTU integrity
	ExitQuality         bool `json:"exitQuality"`         // Exit IP classification (residential/commercial/DC) & captcha friction
	Services            bool `json:"services"`            // AI & major service reachability (OpenAI/Claude/Gemini/GitHub/YouTube/Netflix)
	LongConnDurationSec int  `json:"longConnDurationSec"` // Keepalive test duration when LongConn is enabled (default 15s)
	DeepCheckEveryN     int  `json:"deepCheckEveryN"`     // Run enabled deep checks on cycle 1 and every N cycles (default 5)
}

func DefaultMonitorChecks() MonitorChecks {
	return MonitorChecks{
		RetryOnStall:        true,
		ExitIPDrift:         true,
		LongConnDurationSec: 15,
		DeepCheckEveryN:     5,
	}
}

func (c *MonitorChecks) Normalize() {
	if c.LongConnDurationSec <= 0 {
		c.LongConnDurationSec = 15
	}
	if c.LongConnDurationSec < 10 {
		c.LongConnDurationSec = 10
	}
	if c.LongConnDurationSec > 45 {
		c.LongConnDurationSec = 45
	}
	if c.DeepCheckEveryN <= 0 {
		c.DeepCheckEveryN = 5
	}
	if c.DeepCheckEveryN > 60 {
		c.DeepCheckEveryN = 60
	}
}

func (c MonitorChecks) EnabledDeepCount() int {
	n := 0
	for _, on := range []bool{
		c.RealtimeMedia,
		c.LongConn,
		c.StallBlackhole,
		c.UDP,
		c.DNS,
		c.IPv6,
		c.MTU,
		c.ExitQuality,
		c.Services,
	} {
		if on {
			n++
		}
	}
	return n
}

func (c MonitorChecks) HasDeepChecks() bool {
	return c.EnabledDeepCount() > 0
}

// MonitorConfig tunes the cadence and gentle intensity of continuous background monitoring.
type MonitorConfig struct {
	IntervalSec     int            `json:"intervalSec"`     // Seconds between probe cycles per node (default 30, min 10, max 300)
	Concurrency     int            `json:"concurrency"`     // Max nodes probed simultaneously (default 3, gentle)
	TimeoutMs       int            `json:"timeoutMs"`       // Per-probe timeout (default 6000)
	ExitCheckEveryN int            `json:"exitCheckEveryN"` // Check exit IP drift every N cycles (default 10, ~5 min)
	TargetURL       string         `json:"targetUrl,omitempty"`
	Checks          *MonitorChecks `json:"checks,omitempty"` // nil => DefaultMonitorChecks()
}

func (c *MonitorConfig) EffectiveChecks() MonitorChecks {
	if c.Checks == nil {
		return DefaultMonitorChecks()
	}
	cp := *c.Checks
	cp.Normalize()
	return cp
}

func (c *MonitorConfig) Normalize() {
	if c.IntervalSec <= 0 {
		c.IntervalSec = 30
	}
	if c.IntervalSec < 10 {
		c.IntervalSec = 10
	}
	if c.IntervalSec > 300 {
		c.IntervalSec = 300
	}
	if c.Concurrency <= 0 {
		c.Concurrency = 3
	}
	if c.Concurrency > 8 {
		c.Concurrency = 8
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = 6000
	}
	if c.TimeoutMs < 1500 {
		c.TimeoutMs = 1500
	}
	if c.ExitCheckEveryN <= 0 {
		c.ExitCheckEveryN = 10
	}
	if c.Checks != nil {
		c.Checks.Normalize()
	}
}

// StartMonitorRequest starts a continuous low-intensity monitoring session.
type StartMonitorRequest struct {
	RawYAML   string        `json:"rawYaml"`
	NodeNames []string      `json:"nodeNames,omitempty"`
	Config    MonitorConfig `json:"config"`
}

type StartMonitorResponse struct {
	MonitorID  string `json:"monitorId"`
	TotalNodes int    `json:"totalNodes"`
}

// MonitorSample records a single lightweight probe point in a node's rolling timeline.
type MonitorSample struct {
	Seq            int       `json:"seq"`
	Timestamp      time.Time `json:"timestamp"`
	Origin         string    `json:"origin"`
	OK             bool      `json:"ok"`
	Stalled        bool      `json:"stalled"` // true if failed or >= 2500ms
	RetryRecovered bool      `json:"retryRecovered"`
	RetryMs        int64     `json:"retryMs,omitempty"`
	ProxyDialMs    int64     `json:"proxyDialMs,omitempty"`
	TotalMs        int64     `json:"totalMs"`
	TLSMs          int64     `json:"tlsMs"`
	HTTPStatus     int       `json:"httpStatus"`
	Error          string    `json:"error,omitempty"`
}

// MonitorIncident captures a notable anomaly (timeout, blackhole/retry-recovery, TLS error, IP drift).
type MonitorIncident struct {
	ID        string    `json:"id"`
	Timestamp time.Time `json:"timestamp"`
	NodeID    string    `json:"nodeId"`
	NodeName  string    `json:"nodeName"`
	Kind      string    `json:"kind"`     // "blackhole_recovered" | "tls_timeout" | "probe_failed" | "high_latency" | "ip_drift"
	Severity  string    `json:"severity"` // "critical" | "warning" | "info"
	Origin    string    `json:"origin,omitempty"`
	Detail    string    `json:"detail"`
}

// MonitorDeepCheckResult captures the latest results of optional user-enabled deep checks for a node.
type MonitorDeepCheckResult struct {
	Cycle          int                  `json:"cycle"`
	CheckedAt      time.Time            `json:"checkedAt"`
	RealtimeMedia  RealtimeMediaResult  `json:"realtimeMedia,omitempty"`
	LongConnection LongConnResult       `json:"longConnection,omitempty"`
	StallBlackhole StallBlackholeResult `json:"stallBlackhole,omitempty"`
	Protocol       ProtocolResult       `json:"protocol,omitempty"`
	ExitQuality    ExitQualityResult    `json:"exitQuality,omitempty"`
	Services       []ServiceCheck       `json:"services,omitempty"`
	Issues         []string             `json:"issues,omitempty"`
}

// MonitorNodeStats is the live rolling-window health snapshot for one monitored node.
type MonitorNodeStats struct {
	NodeID              string                  `json:"nodeId"`
	ProfileID           string                  `json:"profileId,omitempty"`
	ProfileName         string                  `json:"profileName,omitempty"`
	NodeName            string                  `json:"nodeName"`
	NodeType            string                  `json:"nodeType"`
	DeclaredRegion      string                  `json:"declaredRegion"`
	State               string                  `json:"state"` // "stable" | "flaky" | "down" | "pending"
	TotalProbes         int                     `json:"totalProbes"`
	TotalSuccesses      int                     `json:"totalSuccesses"`
	WindowUptime        float64                 `json:"windowUptime"` // 0..1 over last 240 probes
	ConsecutiveFailures int                     `json:"consecutiveFailures"`
	LastMs              int64                   `json:"lastMs"`
	LastOrigin          string                  `json:"lastOrigin,omitempty"`
	LastError           string                  `json:"lastError,omitempty"`
	LastCheckedAt       *time.Time              `json:"lastCheckedAt,omitempty"`
	AvgMs               int64                   `json:"avgMs"`
	MinMs               int64                   `json:"minMs"`
	P50Ms               int64                   `json:"p50Ms"`
	P95Ms               int64                   `json:"p95Ms"`
	MaxMs               int64                   `json:"maxMs"`
	AvgTLSMs            int64                   `json:"avgTlsMs"`
	JitterMs            int64                   `json:"jitterMs"`
	TLSErrorCount       int                     `json:"tlsErrorCount"`
	BlackholeCount      int                     `json:"blackholeCount"`
	RetryRecoveredCount int                     `json:"retryRecoveredCount"`
	CurrentExitIP       string                  `json:"currentExitIp,omitempty"`
	IPDriftCount        int                     `json:"ipDriftCount"`
	RecentSamples       []MonitorSample         `json:"recentSamples"` // rolling window (up to 240 points)
	DeepCheck           *MonitorDeepCheckResult `json:"deepCheck,omitempty"`
}

// MonitorEvent is streamed to update the Continuous Monitor view in real time.
type MonitorEvent struct {
	Type        string            `json:"type"` // "monitor_started" | "monitor_sample" | "monitor_deep_check" | "monitor_paused" | "monitor_resumed" | "monitor_stopped"
	MonitorID   string            `json:"monitorId"`
	State       string            `json:"state"` // "running" | "paused" | "stopped"
	Cycle       int               `json:"cycle"`
	TotalProbes int               `json:"totalProbes"`
	Message     string            `json:"message,omitempty"`
	NodeStats   *MonitorNodeStats `json:"nodeStats,omitempty"`
	Incident    *MonitorIncident  `json:"incident,omitempty"`
	Incidents   []MonitorIncident `json:"incidents,omitempty"`
}

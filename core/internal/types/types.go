package types

import "time"

// ProbeMode defines the depth and duration of a health check run.
type ProbeMode string

const (
	ProbeModeQuick    ProbeMode = "quick"
	ProbeModeFull     ProbeMode = "full"
	ProbeModeLongConn ProbeMode = "long_conn"
)

// HealthStatus is the top-level verdict for a proxy node.
type HealthStatus string

const (
	StatusHealthy   HealthStatus = "healthy"
	StatusDegraded  HealthStatus = "degraded"
	StatusUnhealthy HealthStatus = "unhealthy"
)

// ProxyNode represents a parsed proxy node from Clash/mihomo YAML config.
type ProxyNode struct {
	ID             string         `json:"id"`
	ProfileID      string         `json:"profileId,omitempty"`
	ProfileName    string         `json:"profileName,omitempty"`
	Name           string         `json:"name"`
	Type           string         `json:"type"`
	Server         string         `json:"server"`
	Port           int            `json:"port"`
	UDPEnabled     bool           `json:"udpEnabled"`
	DeclaredRegion string         `json:"declaredRegion"`
	RawConfig      map[string]any `json:"rawConfig,omitempty"`
}

// ParseProfileRequest accepts raw YAML content or a subscription URL.
type ParseProfileRequest struct {
	Content   string `json:"content,omitempty"`
	URL       string `json:"url,omitempty"`
	UserAgent string `json:"userAgent,omitempty"`
}

// ParseProfileResponse returns parsed nodes and protocol summary.
type ParseProfileResponse struct {
	Nodes          []ProxyNode    `json:"nodes"`
	ProtocolCounts map[string]int `json:"protocolCounts"`
	Warnings       []string       `json:"warnings,omitempty"`
	RawYAML        string         `json:"rawYaml,omitempty"`
	SourceName     string         `json:"sourceName,omitempty"`
}

// ProbeConfig controls all tunable parameters for a health test run.
type ProbeConfig struct {
	Mode                ProbeMode         `json:"mode"`
	Rounds              int               `json:"rounds"`
	Concurrency         int               `json:"concurrency"`
	BurstConcurrency    int               `json:"burstConcurrency"`
	LongConnDurationSec int               `json:"longConnDurationSec"`
	LongConnIntervalSec int               `json:"longConnIntervalSec"`
	TimeoutMs           int               `json:"timeoutMs"`
	TargetURL           string            `json:"targetUrl"`
	EnableUDP           bool              `json:"enableUdp"`
	EnableDNS           bool              `json:"enableDns"`
	EnableIPv6          bool              `json:"enableIpv6"`
	EnableMTU           bool              `json:"enableMtu"`
	EnableExitQuality   bool              `json:"enableExitQuality"`
	EnableServices      bool              `json:"enableServices"`
	EnableRealtimeMedia bool              `json:"enableRealtimeMedia"`
	PreviousExitIPs     map[string]string `json:"previousExitIps,omitempty"`
}

// DefaultProbeConfig returns balanced defaults for a given mode.
func DefaultProbeConfig(mode ProbeMode) ProbeConfig {
	cfg := ProbeConfig{
		Mode:                mode,
		Rounds:              10,
		Concurrency:         4,
		BurstConcurrency:    10,
		LongConnDurationSec: 18,
		LongConnIntervalSec: 3,
		TimeoutMs:           8000,
		TargetURL:           "https://www.gstatic.com/generate_204",
		EnableUDP:           true,
		EnableDNS:           true,
		EnableIPv6:          true,
		EnableMTU:           true,
		EnableExitQuality:   true,
		EnableServices:      true,
		EnableRealtimeMedia: true,
	}
	switch mode {
	case ProbeModeQuick:
		cfg.Rounds = 5
		cfg.BurstConcurrency = 6
		cfg.LongConnDurationSec = 0
		cfg.EnableMTU = false
		cfg.EnableRealtimeMedia = false
	case ProbeModeLongConn:
		cfg.Rounds = 10
		cfg.BurstConcurrency = 12
		cfg.LongConnDurationSec = 35
		cfg.LongConnIntervalSec = 3
	}
	return cfg
}

// Normalize fills missing or out-of-range fields safely.
func (c *ProbeConfig) Normalize() {
	if c.Mode == "" {
		c.Mode = ProbeModeFull
	}
	def := DefaultProbeConfig(c.Mode)
	if c.Rounds <= 0 {
		c.Rounds = def.Rounds
	}
	if c.Rounds > 30 {
		c.Rounds = 30
	}
	if c.Concurrency <= 0 {
		c.Concurrency = def.Concurrency
	}
	if c.Concurrency > 16 {
		c.Concurrency = 16
	}
	if c.BurstConcurrency <= 0 {
		c.BurstConcurrency = def.BurstConcurrency
	}
	if c.BurstConcurrency > 32 {
		c.BurstConcurrency = 32
	}
	if c.LongConnDurationSec < 0 {
		c.LongConnDurationSec = 0
	}
	if c.LongConnDurationSec > 180 {
		c.LongConnDurationSec = 180
	}
	if c.LongConnIntervalSec <= 0 {
		c.LongConnIntervalSec = 3
	}
	if c.TimeoutMs <= 0 {
		c.TimeoutMs = def.TimeoutMs
	}
	if c.TimeoutMs < 1500 {
		c.TimeoutMs = 1500
	}
	if c.TargetURL == "" {
		c.TargetURL = def.TargetURL
	}
}

// StartRunRequest kicks off a multi-node health check run.
type StartRunRequest struct {
	RawYAML   string      `json:"rawYaml"`
	NodeNames []string    `json:"nodeNames,omitempty"` // empty = test all nodes
	Config    ProbeConfig `json:"config"`
}

// StartRunResponse returns the run ID to stream progress via SSE.
type StartRunResponse struct {
	RunID      string `json:"runId"`
	TotalNodes int    `json:"totalNodes"`
}

// DimensionScores breaks down the 0-100 health score into 4 core areas.
type DimensionScores struct {
	Connectivity   int `json:"connectivity"`
	LongConnection int `json:"longConnection"`
	Protocol       int `json:"protocol"`
	ExitQuality    int `json:"exitQuality"`
}

// TagItem is an actionable scenario badge assigned to a node.
type TagItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Kind  string `json:"kind"` // "positive" | "warning" | "negative"
}

// LatencySample records one end-to-end handshake + HTTP probe round.
type LatencySample struct {
	Round          int    `json:"round"`
	Origin         string `json:"origin,omitempty"`
	OK             bool   `json:"ok"`
	ProxyDialMs    int64  `json:"proxyDialMs"`
	TLSHandshakeMs int64  `json:"tlsHandshakeMs"`
	TTFBMs         int64  `json:"ttfbMs"`
	TotalMs        int64  `json:"totalMs"`
	HTTPStatus     int    `json:"httpStatus"`
	Error          string `json:"error,omitempty"`
}

// OriginStat summarizes TLS + HTTP handshake health against one real-world upstream origin.
type OriginStat struct {
	Name        string  `json:"name"`
	URL         string  `json:"url"`
	Attempts    int     `json:"attempts"`
	Successes   int     `json:"successes"`
	SuccessRate float64 `json:"successRate"`
	P95Ms       int64   `json:"p95Ms"`
	AvgTLSMs    int64   `json:"avgTlsMs"`
	LastError   string  `json:"lastError,omitempty"`
}

// BurstResult summarizes concurrent lightweight request stress on a node.
type BurstResult struct {
	Tested      bool     `json:"tested"`
	Concurrency int      `json:"concurrency"`
	Succeeded   int      `json:"succeeded"`
	Failed      int      `json:"failed"`
	AvgMs       int64    `json:"avgMs"`
	MaxMs       int64    `json:"maxMs"`
	Errors      []string `json:"errors,omitempty"`
}

// ConnectivityResult covers Dimension 1: multi-origin TLS stability, latency percentiles, jitter, and burst stress.
type ConnectivityResult struct {
	Attempts          int             `json:"attempts"`
	Successes         int             `json:"successes"`
	Failures          int             `json:"failures"`
	SuccessRate       float64         `json:"successRate"`
	TLSErrorCount     int             `json:"tlsErrorCount"`
	TimeoutCount      int             `json:"timeoutCount"`
	P50Ms             int64           `json:"p50Ms"`
	P95Ms             int64           `json:"p95Ms"`
	P99Ms             int64           `json:"p99Ms"`
	MinMs             int64           `json:"minMs"`
	MaxMs             int64           `json:"maxMs"`
	AvgMs             int64           `json:"avgMs"`
	JitterMs          int64           `json:"jitterMs"`
	AvgProxyDialMs    int64           `json:"avgProxyDialMs"`
	AvgTLSHandshakeMs int64           `json:"avgTlsHandshakeMs"`
	AvgTTFBMs         int64           `json:"avgTtfbMs"`
	Samples           []LatencySample `json:"samples"`
	OriginStats       []OriginStat    `json:"originStats,omitempty"`
	Burst             BurstResult     `json:"burst"`
}

// HeartbeatSample records a single heartbeat on a persistent long-lived connection.
type HeartbeatSample struct {
	Seq        int     `json:"seq"`
	ElapsedSec float64 `json:"elapsedSec"`
	OK         bool    `json:"ok"`
	RTTMs      int64   `json:"rttMs"`
	IsPostIdle bool    `json:"isPostIdle,omitempty"`
	Error      string  `json:"error,omitempty"`
}

// LongConnResult covers Dimension 2: keep-alive / WebSocket / idle-silence survival resilience.
type LongConnResult struct {
	Tested           bool              `json:"tested"`
	Protocol         string            `json:"protocol"` // e.g. "wss-echo+idle" | "tls-keepalive+idle"
	Target           string            `json:"target"`
	PlannedSec       int               `json:"plannedSec"`
	HeldSec          float64           `json:"heldSec"`
	HoldRatio        float64           `json:"holdRatio"`
	HeartbeatsSent   int               `json:"heartbeatsSent"`
	HeartbeatsAcked  int               `json:"heartbeatsAcked"`
	AvgHeartbeatMs   int64             `json:"avgHeartbeatMs"`
	MaxHeartbeatMs   int64             `json:"maxHeartbeatMs"`
	JitterMs         int64             `json:"jitterMs"`
	IdleTested       bool              `json:"idleTested"`
	IdleDurationSec  int               `json:"idleDurationSec"`
	IdleSurvived     bool              `json:"idleSurvived"`
	PostIdleRTTMs    int64             `json:"postIdleRttMs"`
	DropCount        int               `json:"dropCount"`
	RSTCount         int               `json:"rstCount"`
	HangCount        int               `json:"hangCount"`
	DisconnectReason string            `json:"disconnectReason,omitempty"`
	Beats            []HeartbeatSample `json:"beats,omitempty"`
}

// UDPResult tests UDP relay forwarding, loss, and NAT behavior via STUN + UDP DNS.
type UDPResult struct {
	Tested          bool    `json:"tested"`
	Supported       bool    `json:"supported"`
	PacketsSent     int     `json:"packetsSent"`
	PacketsReceived int     `json:"packetsReceived"`
	LossRate        float64 `json:"lossRate"`
	AvgRTTMs        int64   `json:"avgRttMs"`
	NATType         string  `json:"natType"` // "cone" | "symmetric" | "blocked" | "unknown"
	MappedAddr      string  `json:"mappedAddr,omitempty"`
	Error           string  `json:"error,omitempty"`
}

// DNSResult checks DNS resolution speed and poisoning/hijack anomalies through the proxy.
type DNSResult struct {
	Tested        bool     `json:"tested"`
	OK            bool     `json:"ok"`
	AvgRTTMs      int64    `json:"avgRttMs"`
	Poisoned      bool     `json:"poisoned"`
	HijackDetails string   `json:"hijackDetails,omitempty"`
	ResolvedIPs   []string `json:"resolvedIps,omitempty"`
	HasAAAA       bool     `json:"hasAaaa"`
	Error         string   `json:"error,omitempty"`
}

// StackResult checks IPv4 or IPv6 outbound reachability.
type StackResult struct {
	Tested bool   `json:"tested"`
	OK     bool   `json:"ok"`
	RTTMs  int64  `json:"rttMs"`
	ExitIP string `json:"exitIp,omitempty"`
	Error  string `json:"error,omitempty"`
}

// TLSIntegrityResult checks TLS handshake protocol version and certificate chain sanity.
type TLSIntegrityResult struct {
	Tested        bool   `json:"tested"`
	OK            bool   `json:"ok"`
	TLSVersion    string `json:"tlsVersion,omitempty"`
	CipherSuite   string `json:"cipherSuite,omitempty"`
	Issuer        string `json:"issuer,omitempty"`
	Subject       string `json:"subject,omitempty"`
	MITMSuspected bool   `json:"mitmSuspected"`
	Error         string `json:"error,omitempty"`
}

// MTUResult checks medium-sized downlink and large-packet uplink payload integrity
// to catch PMTU/MSS blackholes, PQ-TLS ClientHello drops, or mid-stream RSTs.
type MTUResult struct {
	Tested            bool   `json:"tested"`
	OK                bool   `json:"ok"`
	ExpectedBytes     int    `json:"expectedBytes"`
	ReceivedBytes     int    `json:"receivedBytes"`
	RTTMs             int64  `json:"rttMs"`
	UplinkTested      bool   `json:"uplinkTested,omitempty"`
	UplinkOK          bool   `json:"uplinkOk,omitempty"`
	UplinkPacketBytes int    `json:"uplinkPacketBytes,omitempty"`
	UplinkAttempts    int    `json:"uplinkAttempts,omitempty"`
	UplinkSuccesses   int    `json:"uplinkSuccesses,omitempty"`
	UplinkBlackhole   bool   `json:"uplinkBlackhole,omitempty"`
	Error             string `json:"error,omitempty"`
}

// ProtocolResult covers Dimension 3: protocol & transport completeness.
type ProtocolResult struct {
	UDP           UDPResult          `json:"udp"`
	DNS           DNSResult          `json:"dns"`
	IPv4          StackResult        `json:"ipv4"`
	IPv6          StackResult        `json:"ipv6"`
	DualStackTrap bool               `json:"dualStackTrap"`
	IPv6Blackhole bool               `json:"ipv6Blackhole"`
	TLSIntegrity  TLSIntegrityResult `json:"tlsIntegrity"`
	MTUPayload    MTUResult          `json:"mtuPayload"`
}

// ColdDomainSample compares first-hit vs immediate second-hit on an uncached cold domain.
type ColdDomainSample struct {
	Domain          string `json:"domain"`
	FirstMs         int64  `json:"firstMs"`
	FirstOK         bool   `json:"firstOk"`
	SecondMs        int64  `json:"secondMs"`
	SecondOK        bool   `json:"secondOk"`
	StalledThenFast bool   `json:"stalledThenFast"`
	Error           string `json:"error,omitempty"`
}

// StallBlackholeResult captures "hangs forever -> retry opens instantly" failure modes:
// zombie session-pool reuse, cold-domain first-hit stalls, and concurrent burst tail spikes.
type StallBlackholeResult struct {
	Tested              bool               `json:"tested"`
	PoolReuseTested     bool               `json:"poolReuseTested"`
	PoolIdleSec         int                `json:"poolIdleSec"`
	PoolReuseAttempts   int                `json:"poolReuseAttempts"`
	PoolReuseStalls     int                `json:"poolReuseStalls"`
	PoolReuseFailures   int                `json:"poolReuseFailures"`
	PoolReuseMaxMs      int64              `json:"poolReuseMaxMs"`
	PoolRetryRecovered  int                `json:"poolRetryRecovered"`
	PoolErrors          []string           `json:"poolErrors,omitempty"`
	ColdDomainTested    bool               `json:"coldDomainTested"`
	ColdAttempts        int                `json:"coldAttempts"`
	ColdStalls          int                `json:"coldStalls"`
	ColdRetryRecovered  int                `json:"coldRetryRecovered"`
	ColdFirstAvgMs      int64              `json:"coldFirstAvgMs"`
	ColdSecondAvgMs     int64              `json:"coldSecondAvgMs"`
	ColdSamples         []ColdDomainSample `json:"coldSamples,omitempty"`
	BurstSpikeRatio     float64            `json:"burstSpikeRatio"`
	BlackholeEvents     int                `json:"blackholeEvents"`
	RetryRecoveredTotal int                `json:"retryRecoveredTotal"`
}

// UplinkProbeResult measures tiered sustained outbound throughput (512KB -> 1.5MB) and concurrent
// UDP latency inflation (Bufferbloat) under upload load — catching nodes with fast downloads
// but throttled, stalled, or bloated uplinks.
type UplinkProbeResult struct {
	Tested          bool    `json:"tested"`
	OK              bool    `json:"ok"`
	Endpoint        string  `json:"endpoint,omitempty"`
	SmallBytes      int     `json:"smallBytes"`
	SmallOK         bool    `json:"smallOk"`
	SmallMbps       float64 `json:"smallMbps"`
	SmallDurationMs int64   `json:"smallDurationMs"`
	SustainedBytes  int     `json:"sustainedBytes"`
	SustainedOK     bool    `json:"sustainedOk"`
	SustainedMbps   float64 `json:"sustainedMbps"`
	SustainedDurMs  int64   `json:"sustainedDurMs"`
	IdleUDPRTTMs    int64   `json:"idleUdpRttMs"`
	LoadedUDPP50Ms  int64   `json:"loadedUdpP50Ms"`
	LoadedUDPP95Ms  int64   `json:"loadedUdpP95Ms"`
	LoadedUDPMaxMs  int64   `json:"loadedUdpMaxMs"`
	LoadedUDPSent   int     `json:"loadedUdpSent"`
	LoadedUDPRecv   int     `json:"loadedUdpRecv"`
	BufferbloatMs   int64   `json:"bufferbloatMs"`
	Stalled         bool    `json:"stalled"`
	Error           string  `json:"error,omitempty"`
}

// UDPPacingResult sends an asynchronous stream of ~1200B padded UDP datagrams (WebRTC/RTP frame size)
// at steady pacing to expose UDP-over-TCP head-of-line blocking, queue bloat, jitter, and UDP MTU drops.
type UDPPacingResult struct {
	Tested          bool    `json:"tested"`
	OK              bool    `json:"ok"`
	Target          string  `json:"target,omitempty"`
	PacketSize      int     `json:"packetSize"`
	PacketsSent     int     `json:"packetsSent"`
	PacketsReceived int     `json:"packetsReceived"`
	LossRate        float64 `json:"lossRate"`
	OutOfOrder      int     `json:"outOfOrder"`
	IdleRTTMs       int64   `json:"idleRttMs"`
	P50Ms           int64   `json:"p50Ms"`
	P95Ms           int64   `json:"p95Ms"`
	MaxMs           int64   `json:"maxMs"`
	JitterMs        int64   `json:"jitterMs"`
	LatencyRatio    float64 `json:"latencyRatio"`
	LargeMTUOK      bool    `json:"largeMtuOk"`
	Error           string  `json:"error,omitempty"`
}

// RealtimeMediaResult evaluates general-purpose uplink throughput, Bufferbloat, and real-time
// UDP media stream resilience (video calls, screen sharing, remote desktop, voice, cloud push).
type RealtimeMediaResult struct {
	Tested            bool              `json:"tested"`
	Score             int               `json:"score"`
	Ready             bool              `json:"ready"`
	Uplink            UplinkProbeResult `json:"uplink"`
	UDPPacing         UDPPacingResult   `json:"udpPacing"`
	SuspectedUoTBloat bool              `json:"suspectedUotBloat"`
}

// CaptchaResult checks WAF / anti-bot friction on high-signal endpoints.
type CaptchaResult struct {
	Tested              bool   `json:"tested"`
	GoogleStatus        int    `json:"googleStatus"`
	GoogleCaptcha       bool   `json:"googleCaptcha"`
	CloudflareStatus    int    `json:"cloudflareStatus"`
	CloudflareChallenge bool   `json:"cloudflareChallenge"`
	FrictionLevel       string `json:"frictionLevel"` // "none" | "low" | "high" | "unknown"
	Note                string `json:"note,omitempty"`
}

// ServiceCheck checks reachability of a target service (AI, Dev, Global, Media).
type ServiceCheck struct {
	Name       string `json:"name"`
	Category   string `json:"category"` // "ai" | "dev" | "global" | "media"
	URL        string `json:"url"`
	Reachable  bool   `json:"reachable"`
	Blocked    bool   `json:"blocked"`
	StatusCode int    `json:"statusCode"`
	RTTMs      int64  `json:"rttMs"`
	Note       string `json:"note,omitempty"`
}

// ExitQualityResult covers Dimension 4: exit IP reputation, drift, geo consistency, and service access.
type ExitQualityResult struct {
	Tested             bool              `json:"tested"`
	ExitIP             string            `json:"exitIp,omitempty"`
	ASN                string            `json:"asn,omitempty"`
	Org                string            `json:"org,omitempty"`
	ISP                string            `json:"isp,omitempty"`
	Country            string            `json:"country,omitempty"`
	CountryCode        string            `json:"countryCode,omitempty"`
	Region             string            `json:"region,omitempty"`
	City               string            `json:"city,omitempty"`
	IPType             string            `json:"ipType"`    // "residential" | "isp" | "datacenter" | "unknown"
	RiskLevel          string            `json:"riskLevel"` // "low" | "medium" | "high" | "unknown"
	RiskScore          int               `json:"riskScore"` // 0-100 lower=cleaner, -1=unknown
	GeoMatchesDeclared *bool             `json:"geoMatchesDeclared,omitempty"`
	IPDrifted          bool              `json:"ipDrifted"`
	ObservedIPs        []string          `json:"observedIps,omitempty"`
	CloudflareTrace    map[string]string `json:"cloudflareTrace,omitempty"`
	CaptchaCheck       CaptchaResult     `json:"captchaCheck"`
	Services           []ServiceCheck    `json:"services,omitempty"`
	Error              string            `json:"error,omitempty"`
}

// NodeHealthReport is the complete diagnostic report for one proxy node.
type NodeHealthReport struct {
	NodeID             string               `json:"nodeId"`
	ProfileID          string               `json:"profileId,omitempty"`
	ProfileName        string               `json:"profileName,omitempty"`
	NodeName           string               `json:"nodeName"`
	NodeType           string             `json:"nodeType"`
	Server             string             `json:"server"`
	Port               int                `json:"port"`
	DeclaredRegion     string             `json:"declaredRegion"`
	TestedAt           time.Time          `json:"testedAt"`
	DurationMs         int64              `json:"durationMs"`
	Mode               ProbeMode          `json:"mode"`
	Status             HealthStatus       `json:"status"`
	GatePassed         bool               `json:"gatePassed"`
	GateFailureReasons []string           `json:"gateFailureReasons,omitempty"`
	OverallScore       int                `json:"overallScore"`
	Grade              string             `json:"grade"`
	DimensionScores    DimensionScores    `json:"dimensionScores"`
	Tags               []TagItem          `json:"tags"`
	Connectivity       ConnectivityResult   `json:"connectivity"`
	LongConnection     LongConnResult       `json:"longConnection"`
	Protocol           ProtocolResult       `json:"protocol"`
	ExitQuality        ExitQualityResult    `json:"exitQuality"`
	StallBlackhole     StallBlackholeResult `json:"stallBlackhole"`
	RealtimeMedia      RealtimeMediaResult  `json:"realtimeMedia"`
}

// RunEvent is pushed over SSE while a health check run is executing.
type RunEvent struct {
	Type           string            `json:"type"` // "run_started" | "node_stage" | "node_completed" | "run_completed" | "run_cancelled" | "error"
	RunID          string            `json:"runId"`
	NodeID         string            `json:"nodeId,omitempty"`
	NodeName       string            `json:"nodeName,omitempty"`
	Stage          string            `json:"stage,omitempty"` // "connectivity" | "burst" | "long_conn" | "protocol" | "exit_quality" | "scoring"
	CompletedNodes int               `json:"completedNodes"`
	TotalNodes     int               `json:"totalNodes"`
	Message        string            `json:"message,omitempty"`
	Report         *NodeHealthReport `json:"report,omitempty"`
}

package probe

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	C "github.com/metacubex/mihomo/constant"
	"github.com/proxypulse/healthcore/internal/types"
)

// RunExitQuality executes Dimension 4: exit IP metadata, ASN/ISP vs Datacenter classification,
// geo consistency against declared region, exit IP drift, WAF/Captcha friction, and target service reachability.
func RunExitQuality(
	ctx context.Context,
	proxy C.Proxy,
	node types.ProxyNode,
	cfg types.ProbeConfig,
	ipv4Exit string,
) types.ExitQualityResult {
	res := types.ExitQualityResult{
		Tested:    true,
		IPType:    "unknown",
		RiskLevel: "unknown",
		RiskScore: -1,
		CaptchaCheck: types.CaptchaResult{
			FrictionLevel: "unknown",
		},
	}

	timeout := time.Duration(cfg.TimeoutMs) * time.Millisecond
	client := NewHTTPClient(proxy, timeout, false)

	observedV4 := make(map[string]struct{})
	observedV6 := make(map[string]struct{})
	observedAll := make(map[string]struct{})
	addObservedIP := func(ip string) {
		ip = strings.TrimSpace(ip)
		if ip == "" {
			return
		}
		if _, ok := observedAll[ip]; !ok {
			observedAll[ip] = struct{}{}
			res.ObservedIPs = append(res.ObservedIPs, ip)
		}
		if strings.Contains(ip, ":") {
			observedV6[ip] = struct{}{}
		} else {
			observedV4[ip] = struct{}{}
		}
	}
	if ipv4Exit != "" {
		addObservedIP(ipv4Exit)
	}

	// 1. Cloudflare trace (fast, gives IP, country loc, edge colo, warp status)
	traceMap := fetchCloudflareTrace(ctx, client)
	if len(traceMap) > 0 {
		res.CloudflareTrace = traceMap
		if ip := traceMap["ip"]; ip != "" {
			res.ExitIP = ip
			addObservedIP(ip)
		}
		if loc := traceMap["loc"]; loc != "" {
			res.CountryCode = strings.ToUpper(loc)
		}
	}

	// 2. Detailed GeoIP + ASN/Org/ISP lookup via ipwho.is (with ip-api/ipapi fallback)
	if err := fetchIPMetadata(ctx, client, &res); err == nil && res.ExitIP != "" {
		addObservedIP(res.ExitIP)
	}

	// Compare against previous run exit IP from history if available (same IP family)
	if prevIP, ok := cfg.PreviousExitIPs[node.Name]; ok && prevIP != "" && res.ExitIP != "" {
		sameFamily := strings.Contains(prevIP, ":") == strings.Contains(res.ExitIP, ":")
		if sameFamily && prevIP != res.ExitIP {
			res.IPDrifted = true
			addObservedIP(prevIP)
		}
	}
	if len(observedV4) > 1 || len(observedV6) > 1 {
		res.IPDrifted = true
	}

	// Classify IP Type (Residential / ISP vs Datacenter) & Risk heuristics
	classifyIPReputation(&res)

	// Geo consistency vs node declared region
	if node.DeclaredRegion != "" && res.CountryCode != "" {
		match := strings.EqualFold(node.DeclaredRegion, res.CountryCode)
		res.GeoMatchesDeclared = &match
	}

	// 3. Captcha / WAF friction + Target Services concurrently
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		res.CaptchaCheck = probeCaptchaFriction(ctx, client)
	}()

	if cfg.EnableServices {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// Use a dedicated no-keepalive client for service checks with bounded concurrency and retry
			svcClient := NewHTTPClient(proxy, timeout, true)
			res.Services = probeTargetServices(ctx, svcClient)
		}()
	}

	wg.Wait()
	return res
}

func fetchCloudflareTrace(ctx context.Context, client *http.Client) map[string]string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.cloudflare.com/cdn-cgi/trace", nil)
	if err != nil {
		return nil
	}
	req.Header.Set("User-Agent", "ProxyPulse-HealthTester/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if err != nil {
		return nil
	}
	out := make(map[string]string)
	for _, line := range strings.Split(string(body), "\n") {
		if k, v, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			out[k] = v
		}
	}
	return out
}

type ipWhoIsResp struct {
	Success     bool   `json:"success"`
	IP          string `json:"ip"`
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
	Region      string `json:"region"`
	City        string `json:"city"`
	Connection  struct {
		ASN int    `json:"asn"`
		Org string `json:"org"`
		ISP string `json:"isp"`
	} `json:"connection"`
}

type ipInfoResp struct {
	IP      string `json:"ip"`
	City    string `json:"city"`
	Region  string `json:"region"`
	Country string `json:"country"`
	Org     string `json:"org"`
}

func fetchIPMetadata(ctx context.Context, client *http.Client, dst *types.ExitQualityResult) error {
	// Primary: ipwho.is (HTTPS, rich ASN/ISP/Org)
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ipwho.is/", nil); err == nil {
		req.Header.Set("User-Agent", "ProxyPulse-HealthTester/1.0")
		if resp, err := client.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == 200 {
				var parsed ipWhoIsResp
				if err := json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&parsed); err == nil && parsed.Success && parsed.IP != "" {
					dst.ExitIP = parsed.IP
					dst.Country = parsed.Country
					dst.CountryCode = strings.ToUpper(parsed.CountryCode)
					dst.Region = parsed.Region
					dst.City = parsed.City
					if parsed.Connection.ASN > 0 {
						dst.ASN = fmt.Sprintf("AS%d", parsed.Connection.ASN)
					}
					dst.Org = parsed.Connection.Org
					dst.ISP = parsed.Connection.ISP
					return nil
				}
			}
		}
	}

	// Fallback: ipinfo.io/json
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://ipinfo.io/json", nil); err == nil {
		req.Header.Set("User-Agent", "curl/8.4.0")
		if resp, err := client.Do(req); err == nil {
			defer resp.Body.Close()
			if resp.StatusCode == 200 {
				var parsed ipInfoResp
				if err := json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&parsed); err == nil && parsed.IP != "" {
					dst.ExitIP = parsed.IP
					dst.CountryCode = strings.ToUpper(parsed.Country)
					dst.Region = parsed.Region
					dst.City = parsed.City
					if parts := strings.SplitN(parsed.Org, " ", 2); len(parts) == 2 && strings.HasPrefix(parts[0], "AS") {
						dst.ASN = parts[0]
						dst.Org = parts[1]
						dst.ISP = parts[1]
					} else {
						dst.Org = parsed.Org
					}
					return nil
				}
			}
		}
	}

	return fmt.Errorf("未能获取出口 IP 元数据")
}

var datacenterKeywords = []string{
	"amazon", "aws", "google cloud", "google llc", "microsoft", "azure",
	"digitalocean", "vultr", "choopa", "linode", "akamai connected", "hetzner",
	"ovh", "oracle", "alibaba", "aliyun", "tencent", "huawei cloud",
	"racknerd", "colocrossing", "clouvider", "datacamp", "m247", "leaseweb",
	"contabo", "hostinger", "zenlayer", "dmit", "bandwagon", "it7", "xtom",
	"cloudflare", "fastly", "scaleway", "kamatera", "upcloud", "ionos",
	"datacenter", "data center", "hosting", "cloud", "vps", "server", "cdn",
	"stacks", "prime security", "avenstore", "private customer", "akari",
	"misaka", "gcore", "cogent", "hurricane", "psychz", "quadranet", "eons",
	"assets", "holdings", "security corp", "network solutions", "global transit",
}

var residentialKeywords = []string{
	"telecom", "broadband", "comcast", "verizon", "at&t", "spectrum", "charter",
	"ntt communications", "ntt east", "ntt west", "ocn", "kddi", "softbank bb",
	"hinet", "chunghwa", "pccw", "hkt", "hkbn", "smartone", "three hk",
	"singtel", "starhub", "m1 limited", "myrepublic", "kt corporation",
	"sk broadband", "lg uplus", "deutsche telekom", "vodafone", "bt plc",
	"virgin media", "orange s.a.", "free sas", "rogers", "bell canada",
	"telus", "telstra", "optus", "mobile", "fiber", "cable", "residential",
}

func classifyIPReputation(dst *types.ExitQualityResult) {
	combined := strings.ToLower(dst.Org + " " + dst.ISP)
	if strings.TrimSpace(combined) == "" {
		dst.IPType = "unknown"
		dst.RiskLevel = "unknown"
		dst.RiskScore = -1
		return
	}

	isDC := false
	for _, kw := range datacenterKeywords {
		if strings.Contains(combined, kw) {
			isDC = true
			break
		}
	}

	isRes := false
	if !isDC {
		for _, kw := range residentialKeywords {
			if strings.Contains(combined, kw) {
				isRes = true
				break
			}
		}
	}

	if isDC {
		dst.IPType = "datacenter"
		dst.RiskLevel = "medium"
		dst.RiskScore = 48
		if dst.CloudflareTrace != nil && dst.CloudflareTrace["warp"] == "on" {
			dst.RiskScore = 58
		}
	} else if isRes {
		dst.IPType = "residential"
		dst.RiskLevel = "low"
		dst.RiskScore = 12
	} else {
		// Unverified commercial/transit ASN — do NOT falsely reward as residential home ISP
		dst.IPType = "commercial"
		dst.RiskLevel = "medium"
		dst.RiskScore = 36
	}
}

func probeCaptchaFriction(ctx context.Context, client *http.Client) types.CaptchaResult {
	res := types.CaptchaResult{
		Tested:        true,
		FrictionLevel: "none",
	}

	// Disable redirects on a shallow copy so we can observe /sorry/ captcha redirects cleanly
	noRedirectClient := *client
	noRedirectClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}

	// 1. Google Search anti-bot check
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://www.google.com/search?q=cloudflare", nil); err == nil {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		if resp, err := noRedirectClient.Do(req); err == nil {
			res.GoogleStatus = resp.StatusCode
			loc := strings.ToLower(resp.Header.Get("Location"))
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
			_ = resp.Body.Close()
			lowerBody := strings.ToLower(string(body))
			if resp.StatusCode == 429 ||
				strings.Contains(loc, "/sorry/") ||
				strings.Contains(lowerBody, "g-recaptcha") ||
				strings.Contains(lowerBody, "unusual traffic") {
				res.GoogleCaptcha = true
			}
		}
	}

	// 2. Cloudflare WAF / Turnstile challenge check
	if req, err := http.NewRequestWithContext(ctx, http.MethodGet, "https://chatgpt.com/", nil); err == nil {
		req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
		if resp, err := noRedirectClient.Do(req); err == nil {
			res.CloudflareStatus = resp.StatusCode
			cfMitigated := strings.ToLower(resp.Header.Get("cf-mitigated"))
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
			_ = resp.Body.Close()
			lowerBody := strings.ToLower(string(body))
			if strings.Contains(cfMitigated, "challenge") ||
				(resp.StatusCode == 403 && (strings.Contains(lowerBody, "just a moment") || strings.Contains(lowerBody, "cf-turnstile"))) {
				res.CloudflareChallenge = true
			}
		}
	}

	switch {
	case res.GoogleCaptcha && res.CloudflareChallenge:
		res.FrictionLevel = "high"
		res.Note = "Google 与 Cloudflare 均触发人机验证"
	case res.GoogleCaptcha:
		res.FrictionLevel = "high"
		res.Note = "Google 搜索触发人机验证 (/sorry)"
	case res.CloudflareChallenge:
		res.FrictionLevel = "low"
		res.Note = "Cloudflare 站点触发 Challenge 验证"
	default:
		res.FrictionLevel = "none"
		res.Note = "未触发明显人机验证或 WAF 拦截"
	}

	return res
}

type serviceTarget struct {
	Name     string
	Category string
	URL      string
	Check    func(status int, headers http.Header, body string) (reachable bool, blocked bool, note string)
}

// RunTargetServices probes key AI, dev, and media service reachability without running GeoIP/Captcha checks.
func RunTargetServices(ctx context.Context, proxy C.Proxy, timeout time.Duration) []types.ServiceCheck {
	client := NewHTTPClient(proxy, timeout, true)
	return probeTargetServices(ctx, client)
}

func checkGeminiResponse(status int, _ http.Header, body string) (bool, bool, string) {
	lower := strings.ToLower(body)
	if strings.Contains(lower, "location is not supported") ||
		(strings.Contains(lower, "country") && strings.Contains(lower, "not supported")) {
		return false, true, "地区不支持 Gemini"
	}
	if status == 400 && (strings.Contains(lower, "api key not valid") || strings.Contains(lower, "api_key_invalid")) {
		return true, false, "API 正常可达"
	}
	if status == 403 && (strings.Contains(lower, "api key") ||
		strings.Contains(lower, "permission denied on the service") ||
		strings.Contains(lower, "access_denied")) {
		return true, false, "API 正常可达"
	}
	if status == 400 || status == 401 || status == 200 {
		return true, false, "API 正常可达"
	}
	if status == 403 {
		return false, true, "返回 403 拦截"
	}
	return status > 0 && status < 500, false, fmt.Sprintf("HTTP %d", status)
}

var defaultServiceTargets = func() []serviceTarget {
	return []serviceTarget{
		{
			Name:     "OpenAI API",
			Category: "ai",
			URL:      "https://api.openai.com/v1/models",
			Check: func(status int, h http.Header, body string) (bool, bool, string) {
				lower := strings.ToLower(body)
				if strings.Contains(lower, "unsupported_country_region_territory") {
					return false, true, "地区受限 (Unsupported Region)"
				}
				if status == 401 || status == 200 {
					return true, false, "API 正常可达"
				}
				if status == 403 {
					return false, true, "返回 403 风控/地区拦截"
				}
				return status > 0 && status < 500, false, fmt.Sprintf("HTTP %d", status)
			},
		},
		{
			Name:     "Claude",
			Category: "ai",
			URL:      "https://api.anthropic.com/v1/messages",
			Check: func(status int, h http.Header, body string) (bool, bool, string) {
				lower := strings.ToLower(body)
				if strings.Contains(lower, "not available") || strings.Contains(lower, "country") {
					return false, true, "地区受限"
				}
				if status == 401 || status == 405 || status == 400 || status == 200 {
					return true, false, "API 正常可达"
				}
				if status == 403 {
					return false, true, "返回 403 拦截"
				}
				return status > 0 && status < 500, false, fmt.Sprintf("HTTP %d", status)
			},
		},
		{
			Name:     "Google Gemini",
			Category: "ai",
			// Pass a dummy key so Google returns HTTP 400 API_KEY_INVALID in supported regions
			// vs HTTP 400 "User location is not supported" in blocked regions (instead of generic keyless 403).
			URL:   "https://generativelanguage.googleapis.com/v1beta/models?key=AIzaSyProxyPulseReachabilityCheck00",
			Check: checkGeminiResponse,
		},
		{
			Name:     "GitHub",
			Category: "dev",
			URL:      "https://api.github.com/zen",
			Check: func(status int, h http.Header, body string) (bool, bool, string) {
				if status == 200 || status == 403 {
					if status == 403 && strings.Contains(strings.ToLower(body), "rate limit") {
						return true, false, "可达（匿名 IP 已达限流）"
					}
					if status == 200 {
						return true, false, "正常可达"
					}
				}
				return status >= 200 && status < 400, status == 403, fmt.Sprintf("HTTP %d", status)
			},
		},
		{
			Name:     "Google",
			Category: "global",
			URL:      "https://www.google.com/generate_204",
			Check: func(status int, h http.Header, body string) (bool, bool, string) {
				if status == 204 || status == 200 {
					return true, false, "正常可达"
				}
				return false, status == 403 || status == 429, fmt.Sprintf("HTTP %d", status)
			},
		},
		{
			Name:     "YouTube",
			Category: "media",
			URL:      "https://www.youtube.com/premium",
			Check: func(status int, h http.Header, body string) (bool, bool, string) {
				lower := strings.ToLower(body)
				if status == 200 {
					if strings.Contains(lower, `"gl":"cn"`) || strings.Contains(lower, "youtube premium is not available in your country") {
						return true, true, "可达但疑似送中/无 Premium"
					}
					return true, false, "正常解锁"
				}
				return status >= 200 && status < 400, false, fmt.Sprintf("HTTP %d", status)
			},
		},
		{
			Name:     "Netflix",
			Category: "media",
			URL:      "https://www.netflix.com/title/80018499",
			Check: func(status int, h http.Header, body string) (bool, bool, string) {
				if status == 200 {
					return true, false, "支持完整/自制剧访问"
				}
				if status == 404 {
					return true, true, "仅自制剧或受限"
				}
				if status == 403 {
					return false, true, "IP 被 Netflix 拦截"
				}
				return status >= 200 && status < 400, false, fmt.Sprintf("HTTP %d", status)
			},
		},
	}
}

func probeTargetServices(ctx context.Context, client *http.Client) []types.ServiceCheck {
	targets := defaultServiceTargets()
	return probeTargetServicesList(ctx, client, targets, 3)
}

func probeTargetServicesList(ctx context.Context, client *http.Client, targets []serviceTarget, maxConcurrent int) []types.ServiceCheck {
	if maxConcurrent <= 0 {
		maxConcurrent = 3
	}
	results := make([]types.ServiceCheck, len(targets))
	sem := make(chan struct{}, maxConcurrent)
	var wg sync.WaitGroup
	for i, tgt := range targets {
		wg.Add(1)
		go func(idx int, t serviceTarget) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = types.ServiceCheck{
					Name:     t.Name,
					Category: t.Category,
					URL:      t.URL,
					Note:     "检测已中止",
				}
				return
			}

			sc := types.ServiceCheck{
				Name:     t.Name,
				Category: t.Category,
				URL:      t.URL,
			}

			const maxAttempts = 2
			var resp *http.Response
			var err error
			for attempt := 1; attempt <= maxAttempts; attempt++ {
				if ctx.Err() != nil {
					err = ctx.Err()
					break
				}
				t0 := time.Now()
				req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
				if reqErr != nil {
					sc.Note = reqErr.Error()
					results[idx] = sc
					return
				}
				req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
				req.Header.Set("Accept-Language", "en-US,en;q=0.9")

				resp, err = client.Do(req)
				sc.RTTMs = time.Since(t0).Milliseconds()
				if err == nil {
					break
				}
				// Retry once on transient transport/TLS EOF errors so single-shot handshake jitter
				// isn't falsely reported as the target service blocking the exit IP.
				if attempt < maxAttempts && ctx.Err() == nil {
					select {
					case <-ctx.Done():
					case <-time.After(150 * time.Millisecond):
					}
				}
			}

			if err != nil {
				sc.Note = "连接失败/超时"
				results[idx] = sc
				return
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 24576))
			_ = resp.Body.Close()

			sc.StatusCode = resp.StatusCode
			sc.Reachable, sc.Blocked, sc.Note = t.Check(resp.StatusCode, resp.Header, string(body))
			results[idx] = sc
		}(i, tgt)
	}
	wg.Wait()
	return results
}

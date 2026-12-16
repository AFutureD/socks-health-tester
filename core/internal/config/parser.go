package config

import (
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/metacubex/mihomo/adapter"
	"github.com/metacubex/mihomo/common/convert"
	"github.com/metacubex/mihomo/common/utils"
	"github.com/metacubex/mihomo/component/resolver"
	"github.com/metacubex/mihomo/component/trie"
	C "github.com/metacubex/mihomo/constant"
	"github.com/proxypulse/healthcore/internal/types"
	"gopkg.in/yaml.v3"
)

type clashDoc struct {
	GlobalClientFingerprint string           `yaml:"global-client-fingerprint,omitempty"`
	Hosts                   map[string]any   `yaml:"hosts,omitempty"`
	Proxies                 []map[string]any `yaml:"proxies"`
}

// FetchSubscription downloads a remote Clash YAML or base64 subscription URL.
func FetchSubscription(ctx context.Context, subURL, userAgent string) (string, string, error) {
	u, err := url.Parse(strings.TrimSpace(subURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", errors.New("订阅链接无效，仅支持 http/https")
	}
	if strings.TrimSpace(userAgent) == "" {
		userAgent = "clash.meta/v1.19.29 FlClash/0.9"
	}

	client := &http.Client{Timeout: 20 * time.Second}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "*/*")

	resp, err := client.Do(req)
	if err != nil {
		return "", "", fmt.Errorf("拉取订阅失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", "", fmt.Errorf("订阅服务器返回异常状态码: HTTP %d", resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return "", "", fmt.Errorf("读取订阅内容失败: %w", err)
	}

	sourceName := extractFilename(resp.Header.Get("Content-Disposition"))
	if sourceName == "" {
		sourceName = u.Host
	}
	return string(body), sourceName, nil
}

func extractFilename(cd string) string {
	if cd == "" {
		return ""
	}
	for _, part := range strings.Split(cd, ";") {
		part = strings.TrimSpace(part)
		lower := strings.ToLower(part)
		if strings.HasPrefix(lower, "filename*=") {
			val := strings.TrimPrefix(part[len("filename*="):], "UTF-8''")
			val = strings.TrimPrefix(val, "utf-8''")
			if dec, err := url.QueryUnescape(strings.Trim(val, `"`)); err == nil && dec != "" {
				return dec
			}
		}
		if strings.HasPrefix(lower, "filename=") {
			return strings.Trim(part[len("filename="):], `"`)
		}
	}
	return ""
}

// ParseRawConfig parses Clash/mihomo YAML, base64-encoded YAML, or V2Ray/share-link lists
// into normalized proxy nodes and a canonical Clash YAML representation.
// It reuses official mihomo UnmarshalRawConfig, HostValue/DomainTrie hosts matching,
// ConvertsV2Ray, and adapter.ParseProxy without starting mihomo's global listeners/TUN/DNS.
func ParseRawConfig(raw string) (*types.ParseProfileResponse, []map[string]any, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil, errors.New("配置内容为空")
	}

	var mappings []map[string]any
	var rawHosts map[string]any
	var globalFP string
	var warnings []string

	tryExtractClash := func(buf []byte) bool {
		var doc clashDoc
		if err := yaml.Unmarshal(buf, &doc); err == nil && len(doc.Proxies) > 0 {
			mappings = doc.Proxies
			rawHosts = doc.Hosts
			globalFP = strings.TrimSpace(doc.GlobalClientFingerprint)
			return true
		}
		return false
	}

	// 1. Try direct Clash/mihomo YAML
	tryExtractClash([]byte(trimmed))

	// 2. Try raw YAML array of proxies
	if len(mappings) == 0 {
		var list []map[string]any
		if err := yaml.Unmarshal([]byte(trimmed), &list); err == nil && len(list) > 0 && hasProxyFields(list[0]) {
			mappings = list
		}
	}

	// 3. Try base64-decoded Clash YAML or official mihomo share-link converter
	if len(mappings) == 0 {
		if decoded, ok := tryDecodeBase64(trimmed); ok {
			tryExtractClash(decoded)
		}
	}
	if len(mappings) == 0 {
		if converted, err := convert.ConvertsV2Ray([]byte(trimmed)); err == nil && len(converted) > 0 {
			mappings = converted
		}
	}

	if len(mappings) == 0 {
		return nil, nil, errors.New("未在配置中解析到任何代理节点（请确认包含 proxies 字段或有效的节点订阅）")
	}

	hostsMatcher, hostWarnings := buildProfileHosts(rawHosts)
	warnings = append(warnings, hostWarnings...)

	nodes := make([]types.ProxyNode, 0, len(mappings))
	canonicalMappings := make([]map[string]any, 0, len(mappings))
	validMappings := make([]map[string]any, 0, len(mappings))
	protocolCounts := make(map[string]int)
	seenNames := make(map[string]int)

	for i, m := range mappings {
		normalized := normalizeMapping(m)
		if globalFP != "" && asString(normalized["client-fingerprint"]) == "" {
			normalized["client-fingerprint"] = globalFP
		}
		name := asString(normalized["name"])
		if name == "" {
			name = fmt.Sprintf("节点-%d", i+1)
			normalized["name"] = name
		}
		if cnt := seenNames[name]; cnt > 0 {
			name = fmt.Sprintf("%s #%d", name, cnt+1)
			normalized["name"] = name
		}
		seenNames[asString(m["name"])]++

		origServer := asString(normalized["server"])
		dialMapping := applyProfileHostMapping(normalized, hostsMatcher)

		// Validate via official mihomo adapter.ParseProxy so unsupported/malformed entries are caught early.
		proxy, err := adapter.ParseProxy(dialMapping)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("节点「%s」解析跳过: %v", name, err))
			continue
		}
		_ = proxy.Close()

		pType := strings.ToLower(asString(dialMapping["type"]))
		if pType == "" {
			pType = strings.ToLower(proxy.Type().String())
		}
		effectiveServer := asString(dialMapping["server"])
		port := asInt(dialMapping["port"])
		udp := asBool(dialMapping["udp"]) || proxy.SupportUDP()

		node := types.ProxyNode{
			ID:             stableNodeID(name, pType, origServer, port),
			Name:           name,
			Type:           pType,
			Server:         effectiveServer,
			Port:           port,
			UDPEnabled:     udp,
			DeclaredRegion: InferRegion(name),
		}
		nodes = append(nodes, node)
		canonicalMappings = append(canonicalMappings, normalized)
		validMappings = append(validMappings, dialMapping)
		protocolCounts[pType]++
	}

	if len(nodes) == 0 {
		return nil, nil, fmt.Errorf("所有节点均无法通过 mihomo 校验: %s", strings.Join(warnings, "; "))
	}

	canonicalBytes, _ := yaml.Marshal(clashDoc{
		GlobalClientFingerprint: globalFP,
		Hosts:                   rawHosts,
		Proxies:                 canonicalMappings,
	})
	resp := &types.ParseProfileResponse{
		Nodes:          nodes,
		ProtocolCounts: protocolCounts,
		Warnings:       warnings,
		RawYAML:        string(canonicalBytes),
	}
	return resp, validMappings, nil
}

// buildProfileHosts reuses mihomo's official DomainTrie and resolver.HostValue
// to build an isolated per-profile hosts matcher (supporting domain aliases, IPs, and wildcards).
func buildProfileHosts(rawHosts map[string]any) (*resolver.Hosts, []string) {
	if len(rawHosts) == 0 {
		return nil, nil
	}
	tree := trie.New[resolver.HostValue]()
	var warnings []string

	for domain, anyValue := range rawHosts {
		hosts, err := utils.ToStringSlice(anyValue)
		if err != nil || len(hosts) == 0 {
			continue
		}
		val, err := resolver.NewHostValue(hosts)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("hosts 规则「%s」解析跳过: %v", domain, err))
			continue
		}
		if val.IsDomain {
			// Guard against cyclic domain aliases (mirrors mihomo config.parseHosts)
			cycle := strings.EqualFold(val.Domain, domain)
			node := tree.Search(val.Domain)
			for depth := 0; !cycle && node != nil && node.Data().IsDomain && depth < 16; depth++ {
				if strings.EqualFold(node.Data().Domain, domain) {
					cycle = true
					break
				}
				node = tree.Search(node.Data().Domain)
			}
			if cycle {
				warnings = append(warnings, fmt.Sprintf("hosts 规则「%s」存在循环引用，已跳过", domain))
				continue
			}
		}
		_ = tree.Insert(domain, val)
	}
	tree.Optimize()
	h := resolver.NewHosts(tree)
	return &h, warnings
}

// applyProfileHostMapping resolves a proxy server hostname against the profile's mihomo Hosts trie
// while preserving the original hostname as TLS SNI / servername / plugin host when rewriting `server`.
func applyProfileHostMapping(m map[string]any, hosts *resolver.Hosts) map[string]any {
	if hosts == nil {
		return m
	}
	origServer := asString(m["server"])
	if origServer == "" {
		return m
	}
	if _, err := netip.ParseAddr(strings.Trim(origServer, "[]")); err == nil {
		return m
	}

	// Search with isDomain=false walks the full alias chain in mihomo's Hosts trie and returns
	// the terminal HostValue (either IPs with isIP=true, or terminal domain with hv.IsDomain=true).
	hv, isIP := hosts.Search(origServer, false)
	if hv == nil {
		return m
	}

	mappedServer := ""
	if isIP && len(hv.IPs) > 0 {
		mappedServer = hv.IPs[0].String()
		for _, ip := range hv.IPs {
			if ip.Is4() {
				mappedServer = ip.String()
				break
			}
		}
	} else if hv.IsDomain && hv.Domain != "" {
		mappedServer = hv.Domain
	}

	if mappedServer == "" || strings.EqualFold(mappedServer, origServer) {
		return m
	}

	cp := make(map[string]any, len(m)+2)
	for k, v := range m {
		cp[k] = v
	}

	// Preserve original hostname as SNI/servername before redirecting `server` to relay host/IP.
	pType := strings.ToLower(asString(cp["type"]))
	switch pType {
	case "trojan", "anytls", "hysteria", "hysteria2", "tuic", "juicity", "mieru":
		if asString(cp["sni"]) == "" {
			cp["sni"] = origServer
		}
	case "vmess", "vless":
		if asString(cp["servername"]) == "" && asString(cp["sni"]) == "" {
			cp["servername"] = origServer
		}
	case "ss":
		if plugin := strings.ToLower(asString(cp["plugin"])); plugin != "" {
			if opts, ok := cp["plugin-opts"].(map[string]any); ok && asString(opts["host"]) == "" {
				optsCopy := make(map[string]any, len(opts)+1)
				for k, v := range opts {
					optsCopy[k] = v
				}
				optsCopy["host"] = origServer
				cp["plugin-opts"] = optsCopy
			}
		}
	}

	cp["server"] = mappedServer
	return cp
}

// BuildProxy compiles a single normalized mapping into a live mihomo constant.Proxy.
func BuildProxy(mapping map[string]any) (C.Proxy, error) {
	return adapter.ParseProxy(normalizeMapping(mapping))
}

func normalizeMapping(m map[string]any) map[string]any {
	cp := make(map[string]any, len(m))
	for k, v := range m {
		cp[k] = v
	}
	// Ensure UDP probing is allowed when not explicitly disabled for protocols supporting it
	if _, exists := cp["udp"]; !exists {
		t := strings.ToLower(asString(cp["type"]))
		switch t {
		case "ss", "socks5", "vmess", "vless", "trojan", "hysteria", "hysteria2", "tuic", "anytls", "wireguard":
			cp["udp"] = true
		}
	}
	return cp
}

func hasProxyFields(m map[string]any) bool {
	return asString(m["type"]) != "" && asString(m["server"]) != ""
}

func tryDecodeBase64(s string) ([]byte, bool) {
	clean := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(s), "\n", ""), "\r", "")
	if len(clean) < 16 {
		return nil, false
	}
	for _, enc := range []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	} {
		if b, err := enc.DecodeString(clean); err == nil && len(b) > 0 {
			return b, true
		}
	}
	return nil, false
}

func stableNodeID(name, pType, server string, port int) string {
	h := sha1.Sum([]byte(fmt.Sprintf("%s|%s|%s|%d", name, pType, server, port)))
	return hex.EncodeToString(h[:8])
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return strconv.FormatInt(int64(x), 10)
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", v))
	}
}

func asInt(v any) int {
	switch x := v.(type) {
	case int:
		return x
	case int64:
		return int(x)
	case uint16:
		return int(x)
	case float64:
		return int(x)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	default:
		return 0
	}
}

func asBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(strings.TrimSpace(x), "true")
	default:
		return false
	}
}

type regionRule struct {
	code     string
	keywords []string
	wordRe   *regexp.Regexp
}

var regionRules = []regionRule{
	{code: "HK", keywords: []string{"🇭🇰", "香港", "港", "hong kong", "hongkong"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])hk([^a-z]|$)`)},
	{code: "TW", keywords: []string{"🇹🇼", "台湾", "台灣", "台北", "taiwan", "taipei"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])tw([^a-z]|$)`)},
	{code: "JP", keywords: []string{"🇯🇵", "日本", "东京", "大阪", "tokyo", "osaka", "japan"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])jp([^a-z]|$)`)},
	{code: "SG", keywords: []string{"🇸🇬", "新加坡", "狮城", "singapore"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])sg([^a-z]|$)`)},
	{code: "US", keywords: []string{"🇺🇸", "美国", "美國", "洛杉矶", "圣何塞", "西雅图", "纽约", "硅谷", "united states", "america", "los angeles", "san jose", "seattle", "new york", "dallas", "chicago"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])us([^a-z]|$)`)},
	{code: "KR", keywords: []string{"🇰🇷", "韩国", "韓國", "首尔", "korea", "seoul"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])kr([^a-z]|$)`)},
	{code: "GB", keywords: []string{"🇬🇧", "英国", "英國", "伦敦", "london", "united kingdom", "britain"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])(uk|gb)([^a-z]|$)`)},
	{code: "DE", keywords: []string{"🇩🇪", "德国", "德國", "法兰克福", "germany", "frankfurt"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])de([^a-z]|$)`)},
	{code: "FR", keywords: []string{"🇫🇷", "法国", "法國", "巴黎", "france", "paris"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])fr([^a-z]|$)`)},
	{code: "NL", keywords: []string{"🇳🇱", "荷兰", "荷蘭", "阿姆斯特丹", "netherlands", "amsterdam"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])nl([^a-z]|$)`)},
	{code: "CA", keywords: []string{"🇨🇦", "加拿大", "多伦多", "温哥华", "canada", "toronto", "vancouver"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])ca([^a-z]|$)`)},
	{code: "AU", keywords: []string{"🇦🇺", "澳大利亚", "澳洲", "悉尼", "australia", "sydney"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])au([^a-z]|$)`)},
	{code: "IN", keywords: []string{"🇮🇳", "印度", "孟买", "india", "mumbai"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])in([^a-z]|$)`)},
	{code: "TR", keywords: []string{"🇹🇷", "土耳其", "turkey", "istanbul"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])tr([^a-z]|$)`)},
	{code: "RU", keywords: []string{"🇷🇺", "俄罗斯", "俄羅斯", "莫斯科", "russia", "moscow"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])ru([^a-z]|$)`)},
	{code: "MY", keywords: []string{"🇲🇾", "马来西亚", "吉隆坡", "malaysia"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])my([^a-z]|$)`)},
	{code: "TH", keywords: []string{"🇹🇭", "泰国", "曼谷", "thailand", "bangkok"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])th([^a-z]|$)`)},
	{code: "VN", keywords: []string{"🇻🇳", "越南", "vietnam"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])vn([^a-z]|$)`)},
	{code: "PH", keywords: []string{"🇵🇭", "菲律宾", "philippines"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])ph([^a-z]|$)`)},
	{code: "AR", keywords: []string{"🇦🇷", "阿根廷", "argentina"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])ar([^a-z]|$)`)},
	{code: "BR", keywords: []string{"🇧🇷", "巴西", "brazil"}, wordRe: regexp.MustCompile(`(?i)(^|[^a-z])br([^a-z]|$)`)},
}

// InferRegion infers the ISO-3166-1 alpha-2 region code from a node's display name.
func InferRegion(nodeName string) string {
	lower := strings.ToLower(nodeName)
	for _, r := range regionRules {
		for _, kw := range r.keywords {
			if strings.Contains(lower, kw) {
				return r.code
			}
		}
		if r.wordRe != nil && r.wordRe.MatchString(nodeName) {
			return r.code
		}
	}
	return ""
}

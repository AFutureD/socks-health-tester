package config

import (
	"testing"
)

func TestParseRawConfigMultiProtocol(t *testing.T) {
	yamlCfg := `
proxies:
  - name: "🇭🇰 香港-IPLC-01"
    type: ss
    server: 198.51.100.10
    port: 8388
    cipher: aes-128-gcm
    password: secret-password
    udp: true
  - name: "🇯🇵 东京 AnyTLS"
    type: anytls
    server: jp.example.com
    port: 443
    password: anytls-password
    sni: jp.example.com
    skip-cert-verify: true
  - name: "🇺🇸 洛杉矶住宅 SOCKS5"
    type: socks5
    server: 127.0.0.1
    port: 1080
    udp: true
  - name: "坏节点-缺少密码"
    type: ss
    server: 198.51.100.20
    port: 8388
    cipher: invalid-cipher-xyz
`

	resp, mappings, err := ParseRawConfig(yamlCfg)
	if err != nil {
		t.Fatalf("ParseRawConfig failed: %v", err)
	}
	if len(resp.Nodes) != 3 || len(mappings) != 3 {
		t.Fatalf("expected 3 valid nodes, got %d (warnings: %v)", len(resp.Nodes), resp.Warnings)
	}
	if len(resp.Warnings) != 1 {
		t.Fatalf("expected 1 warning for invalid node, got %d: %v", len(resp.Warnings), resp.Warnings)
	}

	if resp.ProtocolCounts["ss"] != 1 || resp.ProtocolCounts["anytls"] != 1 || resp.ProtocolCounts["socks5"] != 1 {
		t.Fatalf("unexpected protocol counts: %+v", resp.ProtocolCounts)
	}

	if resp.Nodes[0].DeclaredRegion != "HK" {
		t.Errorf("expected HK region, got %q", resp.Nodes[0].DeclaredRegion)
	}
	if resp.Nodes[1].DeclaredRegion != "JP" {
		t.Errorf("expected JP region, got %q", resp.Nodes[1].DeclaredRegion)
	}
	if resp.Nodes[2].DeclaredRegion != "US" {
		t.Errorf("expected US region, got %q", resp.Nodes[2].DeclaredRegion)
	}
}

func TestInferRegion(t *testing.T) {
	cases := map[string]string{
		"香港 BGP 01":     "HK",
		"Tokyo-JP-02":   "JP",
		"🇸🇬 狮城原生":       "SG",
		"US-SanJose-03": "US",
		"英国伦敦":          "GB",
		"Unknown Node":  "",
	}
	for name, want := range cases {
		if got := InferRegion(name); got != want {
			t.Errorf("InferRegion(%q) = %q, want %q", name, got, want)
		}
	}
}

func TestParseRawConfigHostsMappingAndPersistence(t *testing.T) {
	yamlCfg := `
hosts:
  qp5831zn46.feishupkg.net: pn4729qx54.larkenterprise.net
  hop1.example.com: hop2.example.com
  hop2.example.com: final-relay.example.com
  static-ip.example.com:
    - 2001:db8::1
    - 183.134.24.2
  '*.wild.example.com': wild-relay.example.com
  cycle-a.example.com: cycle-b.example.com
  cycle-b.example.com: cycle-a.example.com
proxies:
  - name: "🇸🇬 新加坡 01丨1x SG"
    type: ss
    server: qp5831zn46.feishupkg.net
    port: 12000
    cipher: aes-128-gcm
    password: pw
    plugin: obfs
    plugin-opts:
      mode: http
      host: 6881dcdff2d8.microsoft.com
  - name: "🇯🇵 日本 AnyTLS"
    type: anytls
    server: hop1.example.com
    port: 443
    password: pw
  - name: "🇭🇰 香港 Static IP"
    type: trojan
    server: static-ip.example.com
    port: 443
    password: pw
  - name: "🇺🇸 美国 Wildcard"
    type: ss
    server: edge1.wild.example.com
    port: 8388
    cipher: aes-128-gcm
    password: pw
`

	resp, mappings, err := ParseRawConfig(yamlCfg)
	if err != nil {
		t.Fatalf("ParseRawConfig failed: %v", err)
	}
	if len(resp.Nodes) != 4 || len(mappings) != 4 {
		t.Fatalf("expected 4 nodes, got %d (warnings: %v)", len(resp.Nodes), resp.Warnings)
	}

	// 1. Domain alias (TAG-style)
	if got := asString(mappings[0]["server"]); got != "pn4729qx54.larkenterprise.net" {
		t.Errorf("SG mapping server = %q, want pn4729qx54.larkenterprise.net", got)
	}
	if resp.Nodes[0].Server != "pn4729qx54.larkenterprise.net" {
		t.Errorf("SG node.Server = %q, want pn4729qx54.larkenterprise.net", resp.Nodes[0].Server)
	}
	// Stable ID must stay anchored to original server so favorites/monitor keys survive host updates
	wantID := stableNodeID("🇸🇬 新加坡 01丨1x SG", "ss", "qp5831zn46.feishupkg.net", 12000)
	if resp.Nodes[0].ID != wantID {
		t.Errorf("SG node.ID = %q, want %q", resp.Nodes[0].ID, wantID)
	}

	// 2. Multi-hop chained alias + SNI preservation on AnyTLS
	if got := asString(mappings[1]["server"]); got != "final-relay.example.com" {
		t.Errorf("AnyTLS mapping server = %q, want final-relay.example.com", got)
	}
	if got := asString(mappings[1]["sni"]); got != "hop1.example.com" {
		t.Errorf("AnyTLS preserved sni = %q, want hop1.example.com", got)
	}

	// 3. Multi-IP list prefers IPv4 + preserves SNI on Trojan
	if got := asString(mappings[2]["server"]); got != "183.134.24.2" {
		t.Errorf("Trojan mapping server = %q, want 183.134.24.2", got)
	}
	if got := asString(mappings[2]["sni"]); got != "static-ip.example.com" {
		t.Errorf("Trojan preserved sni = %q, want static-ip.example.com", got)
	}

	// 4. Wildcard match via mihomo DomainTrie
	if got := asString(mappings[3]["server"]); got != "wild-relay.example.com" {
		t.Errorf("Wildcard mapping server = %q, want wild-relay.example.com", got)
	}

	// 5. Canonical RawYAML must persist hosts: so re-parsing is 100% lossless & idempotent
	resp2, mappings2, err := ParseRawConfig(resp.RawYAML)
	if err != nil {
		t.Fatalf("re-parse canonical RawYAML failed: %v", err)
	}
	if asString(mappings2[0]["server"]) != "pn4729qx54.larkenterprise.net" || resp2.Nodes[0].ID != resp.Nodes[0].ID {
		t.Fatalf("round-trip lost hosts mapping: server=%q id=%q", asString(mappings2[0]["server"]), resp2.Nodes[0].ID)
	}
}

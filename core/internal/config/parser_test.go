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

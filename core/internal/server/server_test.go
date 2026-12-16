package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/proxypulse/healthcore/internal/types"
)

func TestAuthAndParseProfileAPI(t *testing.T) {
	srv := New("test-secret-token", nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Unauthorized should fail with 401
	resp, err := http.Get(ts.URL + "/api/v1/health")
	if err != nil {
		t.Fatalf("GET health: %v", err)
	}
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Authorized health check
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/health", nil)
	req.Header.Set("Authorization", "Bearer test-secret-token")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("authorized GET health: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	_ = resp.Body.Close()

	// Parse Clash YAML with SS + AnyTLS + SOCKS5
	payload, _ := json.Marshal(types.ParseProfileRequest{
		Content: `
proxies:
  - name: "香港 SS"
    type: ss
    server: 198.51.100.1
    port: 8388
    cipher: aes-128-gcm
    password: pass
  - name: "日本 AnyTLS"
    type: anytls
    server: jp.example.com
    port: 443
    password: pass
  - name: "美国 SOCKS5"
    type: socks5
    server: 198.51.100.2
    port: 1080
`,
	})
	req, _ = http.NewRequest(http.MethodPost, ts.URL+"/api/v1/profile/parse", bytes.NewReader(payload))
	req.Header.Set("Authorization", "Bearer test-secret-token")
	req.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST parse: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 parse, got %d", resp.StatusCode)
	}
	var parsed types.ParseProfileResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		t.Fatalf("decode parse response: %v", err)
	}
	if len(parsed.Nodes) != 3 {
		t.Fatalf("expected 3 nodes, got %d", len(parsed.Nodes))
	}
}
